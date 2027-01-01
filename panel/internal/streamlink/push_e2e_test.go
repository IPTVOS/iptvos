package streamlink

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestChannelPush: one of a channel's servers sends it to a platform and
// keeps it running without a viewer; when that server leaves, the other one
// does; the stream key is sealed, never given out and bound to its address.
func TestChannelPush(t *testing.T) {
	n := &notes{}
	r := newRig(t, func(o *Options) { o.Notify, o.RecordAlarmAfter = n, time.Millisecond })
	r.setup = func(_ *testLB, a *agent.Agent) { a.StartPushes() }
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close)
	ch := r.tempChannel("pushed", src.URL, 0)
	one, two := r.addServer("push-one"), r.addServer("push-two")
	url := fmt.Sprintf("/api/admin/engine/channels/%d/pushes", ch)
	type list struct {
		Pushes []ChannelPush
		Max    int
	}
	body := func(name, addr, key string, more ...any) map[string]any {
		m := map[string]any{"name": name, "url": addr, "stream_key": key}
		for i := 0; i+1 < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}
	const addr = "rtmp://127.0.0.1:9/live" // nobody listens
	for what, in := range map[string]map[string]any{
		"no key": body("A", addr, ""), "no name": body(" ", addr, "k"), "http": body("A", "http://example.test/live", "k"), "no path": body("A", "rtmp://example.test", "k"),
		"login in the address": body("A", "rtmp://u:p@example.test/live", "k"), "key in the address": body("A", addr+"?key=x", "k"), "a space": body("A", addr, "k -f x")} {
		if c := r.call("POST", url, in, nil); c != http.StatusBadRequest {
			t.Errorf("%s: %d", what, c)
		}
	}
	if c := r.call("POST", "/api/admin/engine/channels/999999999/pushes", body("A", addr, "k"), nil); c != http.StatusNotFound {
		t.Errorf("no such channel: %d", c)
	}
	var raw map[string]any
	if c := r.call("POST", url, body("Partner", addr+"/", "very-secret"), &raw); c != http.StatusOK || strings.Contains(fmt.Sprint(raw), "secret") {
		t.Fatalf("add: %d %v", c, raw)
	}
	get := func() ChannelPush {
		t.Helper()
		var l list
		if c := r.call("GET", url, nil, &l); c != http.StatusOK || len(l.Pushes) != 1 || l.Max != maxPushes {
			t.Fatalf("list: %d %+v", c, l)
		}
		return l.Pushes[0]
	}
	var key string
	if err := r.st.Pool().QueryRow(r.ctx, `SELECT stream_key_enc FROM engine_channel_pushes WHERE stream_id = $1`, ch).Scan(&key); err != nil || strings.Contains(key, "secret") {
		t.Fatalf("stored key %v", err)
	}
	waitUntil(t, "it is tried", 90*time.Second, func() bool { p := get(); return p.State == "failed" && p.Error != "" && p.Since != nil })
	p := get()
	if p.URL != addr || strings.Contains(p.Error, "secret") {
		t.Errorf("push %+v", p)
	}
	waitUntil(t, "the alarm", 10*time.Second, func() bool { return n.count("notify.push_failed") == 1 })
	running := func(l *testLB) bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		return len(r.e.live[l.id].rep.Pushes) == 1 && r.e.live[l.id].rep.ChannelsRunning == 1
	}
	now, next := one, two
	if p.ServerName == "push-two" {
		now, next = two, one
	}
	waitUntil(t, "one server runs it, without a viewer", 10*time.Second, func() bool { return running(now) && !running(next) })

	item := fmt.Sprintf("%s/%d", url, p.ID)
	if c := r.call("PUT", item, body("Partner", "rtmp://127.0.0.2:9/live", ""), nil); c != http.StatusBadRequest {
		t.Errorf("another address with the old key: %d", c)
	}
	if c := r.call("PUT", item, body("Renamed", addr, ""), nil); c != http.StatusOK || get().Name != "Renamed" {
		t.Errorf("rename: %d %+v", c, get())
	}
	r.e.mu.Lock()
	to := r.e.pushTo[chanID(ch)]
	r.e.mu.Unlock()
	if len(to) != 1 || to[0].URL != addr+"/very-secret" {
		t.Errorf("%d targets after the rename", len(to))
	}

	// drained: it ends there, then the other one begins
	drain := func(l *testLB, on bool) {
		t.Helper()
		if _, err := r.st.Pool().Exec(r.ctx, `UPDATE engine_servers SET drain = $2 WHERE id = $1`, l.id, on); err != nil {
			t.Fatal(err)
		}
	}
	sends := func(l *testLB) bool { return len(l.a.Pushes()) > 0 }
	drain(now, true)
	waitUntil(t, "the other server", 30*time.Second, func() bool {
		r.e.Refresh(r.ctx)
		r.e.route(r.ctx)
		if sends(now) && sends(next) {
			t.Fatal("two servers send with one key")
		}
		return running(next) && !sends(now) && get().ServerName != p.ServerName
	})
	// both drained: none sends, and it says so
	drain(next, true)
	waitUntil(t, "none that can", 30*time.Second, func() bool {
		r.e.Refresh(r.ctx)
		r.e.route(r.ctx)
		return !sends(now) && !sends(next) && get().State == "no_server"
	})
	drain(next, false)
	waitUntil(t, "back", 30*time.Second, func() bool {
		r.e.Refresh(r.ctx)
		r.e.route(r.ctx)
		return sends(next)
	})
	if c := n.count("notify.push_ok"); c != 0 {
		t.Errorf("%d all-clears though nothing was ever sent", c)
	}
	if c := r.call("PUT", item, body("Renamed", addr, "", "enabled", false), nil); c != http.StatusOK || get().State != "off" {
		t.Errorf("off: %d %+v", c, get())
	}
	waitUntil(t, "nothing sent", 10*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		return len(r.e.live[next.id].rep.Pushes) == 0
	})
	waitUntil(t, "the alarm ends", 10*time.Second, func() bool { return n.count("notify.push_off") == 1 })
	if c := n.count("notify.push_ok"); c != 0 {
		t.Errorf("switched off: %d times sent again", c)
	}
	for range maxPushes - 1 {
		if c := r.call("POST", url, body("More", addr, "k", "enabled", false), nil); c != http.StatusOK {
			t.Fatalf("more: %d", c)
		}
	}
	if c := r.call("POST", url, body("Too many", addr, "k"), nil); c == http.StatusOK {
		t.Error("more than the limit")
	}
	if c := r.call("DELETE", item, nil, nil); c != http.StatusOK {
		t.Errorf("delete: %d", c)
	}
	if c := r.call("DELETE", item, nil, nil); c != http.StatusNotFound {
		t.Errorf("delete again: %d", c)
	}
}

func TestPushServer(t *testing.T) {
	can := func(ids ...uint32) func(uint32) bool {
		return func(id uint32) bool {
			for _, x := range ids {
				if x == id {
					return true
				}
			}
			return false
		}
	}
	plan := &seed.Plan{Seed: lbID(2)}
	for _, c := range []struct {
		plan    *seed.Plan
		current uint32
		can     func(uint32) bool
		want    uint32
	}{{plan, 0, can(1, 2, 3), 2}, {plan, 3, can(1, 2, 3), 3}, {plan, 3, can(1, 2), 2}, {plan, 3, can(1), 1}, {nil, 3, can(1), 1}, {plan, 3, can(), 0}} {
		if got := pushServer(c.plan, c.current, []uint32{1, 2, 3}, c.can); got != c.want {
			t.Errorf("%+v: %d", c, got)
		}
	}
}

// TestPushWaitsForTheOther: a server out of reach may still send for a while;
// another one is told only after that, and one that came back says first what
// it sends.
func TestPushWaitsForTheOther(t *testing.T) {
	now := time.Now()
	live := func(pushes ...uplink.PushState) *lbLive {
		return &lbLive{connected: true, upSince: now.Add(-time.Hour), repAt: now, carry: map[string]bool{"c1": true}, rep: uplink.Report{Protocol: pushProtocol, Pushes: pushes}}
	}
	sending := uplink.PushState{ID: 7, Channel: "c1"}
	e := &Engine{pushTo: map[string][]uplink.PushTarget{"c1": {{ID: 7, Channel: "c1"}}}, chanSrc: map[string][]uplink.Source{"c1": {{URL: "x"}}},
		servers: map[uint32]Server{1: {Status: StatusActive}, 2: {Status: StatusActive}}, live: map[uint32]*lbLive{1: live(sending), 2: live()}, pushAt: map[string]uint32{"c1": 1}}
	plan := func(at time.Time, up ...uint32) map[uint32][]uplink.PushTarget {
		ups, carry := map[uint32]bool{}, map[uint32]map[string]bool{}
		for _, id := range up {
			ups[id], carry[id] = true, map[string]bool{"c1": true}
		}
		return e.planPushes(nil, map[string][]uint32{"c1": {1, 2}}, carry, ups, at)
	}
	check := func(what string, got map[uint32][]uplink.PushTarget, at uint32, one, two int) {
		t.Helper()
		n := func(id uint32) int {
			if got[id] == nil {
				return -1
			}
			return len(got[id])
		}
		if e.pushAt["c1"] != at || n(1) != one || n(2) != two {
			t.Errorf("%s: at %d, told %d and %d; want %d, %d and %d", what, e.pushAt["c1"], n(1), n(2), at, one, two)
		}
	}
	check("as it is", plan(now, 1, 2), 1, 1, 0)
	check("a late report", plan(now, 2), 1, 1, 0)
	e.live[1].rep.Draining = true
	check("drained, still sending", plan(now, 2), 2, 0, 0)
	e.live[1].rep.Pushes = nil
	check("it ended", plan(now, 2), 2, 0, 1)
	e.live[1], e.live[2], e.pushAt = live(sending), live(), map[string]uint32{"c1": 1}
	e.live[1].connected, e.live[1].lostAt = false, now
	check("out of reach", plan(now.Add(uplink.PushMove-time.Second), 2), 1, -1, 0)
	check("for long", plan(now.Add(uplink.PushMove), 2), 2, -1, 1)
	e.live[1].connected, e.live[1].upSince = true, now.Add(time.Minute)
	e.live[2].rep.Pushes = []uplink.PushState{sending}
	check("back, no report yet", plan(now.Add(time.Minute), 1, 2), 2, -1, 1)
	if uplink.PushMove < uplink.PushLinkless+20*time.Second {
		t.Error("the other server begins before the first one has surely ended")
	}
}
