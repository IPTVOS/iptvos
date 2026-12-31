package streamlink

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestProviderDecidesSources: every source is read as its own provider says,
// the main one and each backup separately: with that provider's user agent
// (a channel's own one wins for its main source, and only there), and not
// at all while the provider is disabled. The channel's referer is the main
// source's only. A channel whose sources are all left out does not run and
// the states say why.
func TestProviderDecidesSources(t *testing.T) {
	r := newRig(t)
	tag := fmt.Sprintf("%d", time.Now().UnixNano()%1e9)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := r.st.Pool().Exec(r.ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	provider := func(name, ua string) int64 {
		var id int64
		if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO providers (name, url_enc, user_agent) VALUES ($1, '', $2) RETURNING id`, name+tag, ua).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM providers WHERE id = $1`, id) })
		return id
	}
	a, b := provider("a", "agent-a/1"), provider("b", "agent-b/1")
	channel := func(name, ua string) int64 {
		var id int64
		if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, provider_id, source_user_agent, source_referer)
			VALUES ($1, $1, 'http://a.example/1.ts', $2, $3, 'http://ref.example/') RETURNING id`, name+"-"+tag, a, ua).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
		return id
	}
	two, own, one := channel("two", ""), channel("own", "own/1"), channel("one", "")
	for _, id := range []int64{two, own} {
		exec(`INSERT INTO stream_sources (stream_id, source_url, provider_id, sort_order) VALUES ($1, 'http://b.example/1.ts', $2, 0), ($1, 'http://a.example/2.ts', $3, 1), ($1, 'http://c.example/1.ts', NULL, 2)`, id, b, a)
	}
	agents := func(id int64) (out []string) {
		for i, s := range r.message(id).Sources {
			out = append(out, s.UserAgent)
			if ref := s.Headers["Referer"]; (ref != "") != (i == 0) {
				t.Errorf("source %d of channel %d: referer %q", i, id, ref)
			}
		}
		return out
	}
	if got := fmt.Sprintf("%q", agents(two)); got != `["agent-a/1" "agent-b/1" "agent-a/1" ""]` {
		t.Errorf("the providers' user agents: %s", got)
	}
	if got := fmt.Sprintf("%q", agents(own)); got != `["own/1" "agent-b/1" "agent-a/1" ""]` {
		t.Errorf("the channel's own user agent: %s", got)
	}

	l := r.addServer("prov-one")
	waitUntil(t, "connected", 10*time.Second, func() bool { return r.servers()[l.id].Connected })
	exec(`UPDATE providers SET enabled = false WHERE id = $1`, a)
	msg := r.message(two)
	if len(msg.Sources) != 2 || msg.Sources[0].URL != "http://b.example/1.ts" || msg.Sources[1].URL != "http://c.example/1.ts" || msg.Sources[0].Headers["Referer"] != "" {
		t.Fatalf("sources with provider a disabled: %+v", msg.Sources)
	}
	// the servers number what they got; the panel numbers the channel's list
	rep := uplink.Report{Protocol: uplink.ProtocolVersion, ChannelStates: []uplink.ChannelState{{ID: chanID(two), Source: 1, Sources: 2, FailedSource: 0}, {ID: chanID(own), Source: -1, Sources: 2}}}
	r.e.mu.Lock()
	r.e.sourceRows(&rep)
	r.e.mu.Unlock()
	if cs := rep.ChannelStates; cs[0].Source != 3 || cs[0].FailedSource != 1 || cs[1].Source != -1 {
		t.Fatalf("source numbers: %+v", cs)
	}
	r.e.mu.Lock()
	_, listed := r.e.chanInfo[chanID(one)]
	r.e.mu.Unlock()
	if listed {
		t.Fatal("a channel without an enabled provider is still sent to the servers")
	}
	var st struct {
		Channels map[string]ChannelView `json:"channels"`
	}
	if c := r.call("GET", "/api/admin/engine/states", nil, &st); c != 200 {
		t.Fatalf("states: %d", c)
	}
	if v := st.Channels[fmt.Sprint(one)]; v.State != uplink.ChannelDown || v.Reason != ReasonProviderDisabled {
		b, _ := json.Marshal(v)
		t.Fatalf("state of the channel: %s", b)
	}
	if att := r.e.StartChannel(r.ctx, one, true); att.OK || att.Reason != "provider_disabled" {
		t.Fatalf("start: %+v", att)
	}
	exec(`UPDATE providers SET enabled = true WHERE id = $1`, a)
	if msg := r.message(one); len(msg.Sources) != 1 {
		t.Fatalf("enabled again: %+v", msg)
	}
}
