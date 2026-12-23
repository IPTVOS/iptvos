package uplink

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

// TestProtocolNMinusOne: a newer Main's unknown message types and fields
// reach the LB without breaking its stream, and an older or newer agent's
// report decodes on Main (unknown fields dropped, missing ones zero).
func TestProtocolNMinusOne(t *testing.T) {
	r := newRig(t)
	id, err := Enroll(context.Background(), r.enrollS.URL, r.enroll.NewCode(4), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []Message
	reports := make(chan Report, 20)
	r.hub.OnReport = func(rep Report) { reports <- rep }
	c := &Client{ID: id, ReportEvery: 100 * time.Millisecond,
		OnMessage: func(m Message) { mu.Lock(); got = append(got, m); mu.Unlock() },
		Report:    func() Report { return Report{AgentVersion: "v-new", Protocol: ProtocolVersion, Draining: true} }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	waitFor(t, "connected", func() bool { return len(r.hub.Connected()) == 1 })
	if a := r.hub.Addr(4); a != "127.0.0.1" || r.hub.Addr(5) != "" { // where the control stream comes from (#145)
		t.Errorf("control stream address %q", a)
	}
	r.hub.Send(4, Message{Type: "from-the-future"})
	r.hub.Send(4, Message{Type: MsgClose, Close: []SessionClose{{Session: "s1", At: time.Now()}}})
	waitFor(t, "messages", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 2 })
	if got[1].Type != MsgClose || len(r.hub.Connected()) != 1 {
		t.Fatalf("stream after an unknown type: %+v", got)
	}
	var m Message
	if err := json.Unmarshal([]byte(`{"type":"close","close":[{"session":"a"}],"new_field":{"x":1}}`), &m); err != nil || len(m.Close) != 1 {
		t.Fatalf("unknown field in a message: %v %+v", err, m)
	}

	rep := <-reports
	if rep.Protocol != ProtocolVersion || !rep.Draining || rep.AgentVersion != "v-new" {
		t.Fatalf("report %+v", rep)
	}
	// an agent one version older (no protocol, no draining) and one newer (extra fields)
	for _, body := range []string{
		`{"lb":4,"agent_version":"v-old","channels_running":1,"viewers":2,"sessions":[]}`,
		`{"lb":4,"agent_version":"v-next","protocol":3,"viewers":5,"sessions":[],"something_new":[1,2]}`,
	} {
		resp, err := c.http.Post(id.MainURL+"/lb/v1/report", "application/json", bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("report %s: HTTP %d", body, resp.StatusCode)
		}
	}
	seen := map[string]Report{}
	for len(seen) < 2 {
		select {
		case rep := <-reports:
			if rep.AgentVersion != "v-new" {
				seen[rep.AgentVersion] = rep
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("reports %v", seen)
		}
	}
	if o := seen["v-old"]; o.Protocol != 0 || o.Draining || o.Viewers != 2 {
		t.Fatalf("older agent's report %+v", o)
	}
	if n := seen["v-next"]; n.Protocol != 3 || n.Viewers != 5 {
		t.Fatalf("newer agent's report %+v", n)
	}
}

func TestSetLastContact(t *testing.T) {
	c := &Client{}
	c.SetLastContact(time.Time{})
	if !c.LastContact().IsZero() {
		t.Fatal("zero contact set")
	}
	at := time.Now().Add(-20 * time.Second)
	b, _ := json.Marshal(at) // carried as JSON: no monotonic reading
	var back time.Time
	_ = json.Unmarshal(b, &back)
	c.SetLastContact(back)
	if d := time.Since(c.LastContact()); d < 19*time.Second || d > 21*time.Second {
		t.Fatalf("contact %s ago", d)
	}
}

// TestPingRoundTrip (protocol 19, #156): an agent answers Main's numbered
// pings and Main keeps the round trip; an answer to another ping is dropped.
func TestPingRoundTrip(t *testing.T) {
	r := newRig(t)
	id, err := Enroll(context.Background(), r.enrollS.URL, r.enroll.NewCode(4), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if r.hub.RTT(4) != 0 {
		t.Fatal("a round trip before a connection")
	}
	c := &Client{ID: id, ReportEvery: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	waitFor(t, "a round trip", func() bool { return r.hub.RTT(4) > 0 })
	if d := r.hub.RTT(4); d > 5*time.Second {
		t.Fatalf("round trip %v", d)
	}
	// a pong for a ping that was never sent changes nothing; a bad body is refused
	before := r.hub.RTT(4)
	r.hub.mu.Lock()
	r.hub.conns[4].pingAt = time.Now().Add(-time.Hour)
	seq := r.hub.conns[4].seq
	r.hub.mu.Unlock()
	for body, want := range map[string]int{fmt.Sprintf(`{"seq":%d}`, seq+100): http.StatusNoContent, `{"seq":0}`: http.StatusBadRequest, `x`: http.StatusBadRequest} {
		resp, err := c.http.Post(id.MainURL+"/lb/v1/pong", "application/json", bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("pong %s: HTTP %d", body, resp.StatusCode)
		}
	}
	if got := r.hub.RTT(4); got > before+time.Minute && got > time.Minute {
		t.Fatalf("a stray pong counted: %v", got)
	}
	cancel()
	waitFor(t, "disconnected", func() bool { return len(r.hub.Connected()) == 0 })
	if r.hub.RTT(4) != 0 {
		t.Fatal("a round trip without a connection")
	}
}
