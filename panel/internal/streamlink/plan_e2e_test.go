package streamlink

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// countingProvider serves the test pattern and counts its open connections.
type countingProvider struct {
	open atomic.Int64
	h    http.Handler
}

func (p *countingProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.open.Add(1)
	defer p.open.Add(-1)
	p.h.ServeHTTP(w, r)
}

// plan returns the channel's plan in force.
func (r *rig) plan(ch int64) (ChannelPlan, bool) {
	p, ok := r.e.Plans()[ch]
	return p, ok
}

// setServers sets a channel's servers on the admin API.
func (r *rig) setServers(ch int64, body map[string]any) {
	r.t.Helper()
	var out channelOut
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/channels/%d", ch), body, &out); c != http.StatusOK {
		r.t.Fatalf("channel servers: %d", c)
	}
}

// routeOf is a server's route for the channel: "seed", "relay:<parent>"
// or "" (none).
func routeOf(l *testLB, ch int64) string {
	rt, ok := l.a.RelayStatus()[fmt.Sprintf("c%d", ch)]
	switch {
	case !ok:
		return ""
	case rt.Seed:
		return "seed"
	case rt.Parent != nil:
		return fmt.Sprintf("relay:%d", rt.Parent.LB)
	}
	return ""
}

// flowing waits until the viewer gets data again (a new route is a new
// source session: a short gap), then checks that it plays.
func (v *viewer) flowing(t *testing.T) {
	t.Helper()
	n := v.bytes.Load()
	waitUntil(t, fmt.Sprintf("data for the viewer on server %d", v.lb.id), 10*time.Second, func() bool {
		select {
		case err := <-v.ended:
			t.Fatalf("a viewer on server %d ended: %v", v.lb.id, err)
		default:
		}
		return v.bytes.Load() > n+100*188
	})
	v.playing(t)
}

func carries(l *testLB, ch int64) bool {
	for _, c := range l.a.Status().Channels {
		if c.ID == fmt.Sprintf("c%d", ch) {
			return true
		}
	}
	return false
}

// TestChannelServers runs the panel with three stream servers
// (IPTVOS_TEST_DATABASE_URL) and checks the seed plan end to end: a channel
// without a list runs on every server with the first as its source node;
// an ordered list puts the source on #1 and the others relay from it with
// one provider connection; #1 killed: #2 takes over in priority order, and
// #1 back: the source moves back at once (K-220) with a higher fencing
// token; a stale token is ignored; a parent pin builds level 3; viewers go
// only to the servers that carry the channel; multi mode opens one provider
// connection per server.
func TestChannelServers(t *testing.T) {
	r := newRig(t)
	prov := &countingProvider{h: tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond)}
	src := httptest.NewServer(prov)
	t.Cleanup(src.Close)
	slug := fmt.Sprintf("seed-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
		slug, src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	l1, l2, l3 := r.addServer("one"), r.addServer("two"), r.addServer("three")
	waitUntil(t, "three servers connected", 10*time.Second, func() bool {
		s := r.servers()
		return s[l1.id].Connected && s[l2.id].Connected && s[l3.id].Connected
	})
	providerConns := func(want int64, what string) {
		t.Helper()
		waitUntil(t, fmt.Sprintf("%s: %d provider connection(s) (now %d)", what, want, prov.open.Load()), 15*time.Second,
			func() bool { return prov.open.Load() == want })
		time.Sleep(300 * time.Millisecond) // and it stays so
		if n := prov.open.Load(); n != want {
			t.Fatalf("%s: %d provider connections, want %d", what, n, want)
		}
	}
	routes := func(what string, want map[*testLB]string) {
		t.Helper()
		waitUntil(t, what, 10*time.Second, func() bool {
			for l, w := range want {
				if routeOf(l, ch) != w || (w != "") != carries(l, ch) {
					return false
				}
			}
			return true
		})
	}
	relayFrom := func(l *testLB) string { return fmt.Sprintf("relay:%d", l.id) }

	// no list: every server, the first by id holds the source
	routes("default plan", map[*testLB]string{l1: "seed", l2: relayFrom(l1), l3: relayFrom(l1)})

	// an ordered list: #1 (l2) holds the source, the others relay from it
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": l2.id}, {"id": l1.id}, {"id": l3.id}}, "distribution": "strict_rr"})
	routes("ordered list", map[*testLB]string{l2: "seed", l1: relayFrom(l2), l3: relayFrom(l2)})
	if p, _ := r.plan(ch); p.Source != l2.id || p.SourceBy != "order" {
		t.Fatalf("plan %+v", p)
	}
	tok1 := func() uint64 { p, _ := r.plan(ch); return p.Token }()

	u := r.line("seedline", "seed-pass", 0)
	on := map[uint32]*viewer{}
	for range 3 { // strict_rr in the channel's order: one viewer per server
		code, loc := r.panelPlay(u.Username, "seed-pass", ch, "127.0.0.1")
		if code != http.StatusFound {
			t.Fatalf("panel: %d", code)
		}
		v := r.play(loc, false)
		on[v.lb.id] = v
	}
	if len(on) != 3 {
		t.Fatalf("viewers on %d servers, want 3", len(on))
	}
	for _, v := range on {
		v.playing(t)
	}
	providerConns(1, "single mode, three servers")

	// #1 killed: #2 in the order (l1) takes over, l3 relays from it
	l2.kill()
	on[l2.id].waitEnded(t, 5*time.Second)
	routes("takeover", map[*testLB]string{l1: "seed", l3: relayFrom(l1)})
	p, _ := r.plan(ch)
	if p.Source != l1.id || p.SourceBy != "takeover" || p.Token <= tok1 {
		t.Fatalf("takeover plan %+v (token before %d)", p, tok1)
	}
	tok2 := p.Token
	on[l1.id].flowing(t)
	on[l3.id].flowing(t)
	providerConns(1, "after the takeover")

	// #1 back: the source moves back at once, l1 relays from it again
	l2.restart()
	routes("source back on #1", map[*testLB]string{l2: "seed", l1: relayFrom(l2), l3: relayFrom(l2)})
	p, _ = r.plan(ch)
	if p.Source != l2.id || p.Token <= tok2 {
		t.Fatalf("plan after #1 came back %+v (token before %d)", p, tok2)
	}
	on[l1.id].flowing(t)
	on[l3.id].flowing(t)
	providerConns(1, "after #1 came back")

	// a route with an older fencing token (a plan replaced since) is ignored
	if !r.e.hub.Send(l1.id, uplink.Message{Type: uplink.MsgRoutes, Routes: []uplink.Route{
		{Channel: fmt.Sprintf("c%d", ch), Role: uplink.RoleSeed, Token: tok2}}}) {
		t.Fatal("stale routes not sent")
	}
	time.Sleep(300 * time.Millisecond)
	if got := routeOf(l1, ch); got != relayFrom(l2) {
		t.Fatalf("a stale token changed the route: %s", got)
	}

	// a parent pin: l3 pulls from l1 (level 3)
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": l2.id}, {"id": l1.id}, {"id": l3.id, "parent": l1.id}}})
	routes("parent pin", map[*testLB]string{l2: "seed", l1: relayFrom(l2), l3: relayFrom(l1)})
	if p, _ := r.plan(ch); p.Levels[l3.id] != 3 || p.Parents[l3.id] != l1.id {
		t.Fatalf("pinned plan %+v", p)
	}
	on[l3.id].flowing(t)
	providerConns(1, "level 3")

	// only l3 carries the channel: the others lose it, viewers go to l3 only
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": l3.id}}})
	routes("one server", map[*testLB]string{l3: "seed", l1: "", l2: ""})
	on[l1.id].waitEnded(t, 5*time.Second)
	for range 3 {
		code, loc := r.panelPlay(u.Username, "seed-pass", ch, "127.0.0.1")
		if code != http.StatusFound || !strings.Contains(loc, "//"+l3.v4+"/") {
			t.Fatalf("a viewer not sent to the only server: %d %q", code, loc)
		}
	}
	on[l3.id].flowing(t)
	providerConns(1, "one server")

	// multi mode: every server reads the provider itself, once it has a viewer
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": l1.id}, {"id": l2.id}, {"id": l3.id}},
		"source_mode": "multi", "distribution": "strict_rr"})
	routes("multi mode", map[*testLB]string{l1: "seed", l2: "seed", l3: "seed"})
	if p, _ := r.plan(ch); p.ProviderConns != 3 || len(p.Warnings) == 0 {
		t.Fatalf("multi plan %+v", p)
	}
	seen := map[uint32]bool{l3.id: true}
	for len(seen) < 3 {
		code, loc := r.panelPlay(u.Username, "seed-pass", ch, "127.0.0.1")
		if code != http.StatusFound {
			t.Fatalf("panel: %d", code)
		}
		v := r.play(loc, false)
		seen[v.lb.id] = true
	}
	providerConns(3, "multi mode, a viewer on each server")

	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/channels/%d", ch), map[string]any{"servers": []map[string]any{{"id": l1.id, "is_source": true},
		{"id": l2.id, "is_source": true}}}, nil); c != http.StatusBadRequest {
		t.Fatalf("two source flags: %d", c)
	}
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/channels/%d", ch), map[string]any{"servers": []map[string]any{{"id": l1.id, "parent": l1.id}}}, nil); c != http.StatusBadRequest {
		t.Fatalf("a server pinned to itself: %d", c)
	}
}

// Mass Edit › Servers (#143): many channels' servers at once, and "Restart
// agent" for a connected server.
func TestBulkChannelServers(t *testing.T) {
	r := newRig(t)
	var chs []int64
	for i := range 3 {
		var id int64
		slug := fmt.Sprintf("bulk-%d-%d", i, time.Now().UnixNano()%1e9)
		if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, 'http://127.0.0.1:9/x') RETURNING id`,
			slug).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
		chs = append(chs, id)
	}
	l1, l2 := r.addServer("one"), r.addServer("two")
	waitUntil(t, "two servers connected", 10*time.Second, func() bool {
		s := r.servers()
		return s[l1.id].Connected && s[l2.id].Connected
	})
	list := func(ch int64) []uint32 {
		var out channelOut
		if c := r.call("GET", fmt.Sprintf("/api/admin/engine/channels/%d", ch), nil, &out); c != http.StatusOK {
			t.Fatalf("channel %d: %d", ch, c)
		}
		return ids(out.Config)
	}
	bulk := func(mode string, servers []uint32) bulkServersOut {
		t.Helper()
		var out bulkServersOut
		if c := r.call("POST", "/api/admin/engine/channels/servers", map[string]any{"ids": append(chs, 999999999), "mode": mode, "servers": servers}, &out); c != http.StatusOK {
			t.Fatalf("bulk %s: %d", mode, c)
		}
		return out
	}
	r.setServers(chs[0], map[string]any{"servers": []map[string]any{{"id": l1.id}}})
	// add: onto the list, and onto no server (#188: the two without one get it)
	if out := bulk("add", []uint32{l2.id}); out.Changed != 3 || out.Unchanged != 0 || len(out.Skipped) != 1 {
		t.Fatalf("add: %+v", out)
	}
	if got := list(chs[0]); len(got) != 2 || got[0] != l1.id || got[1] != l2.id {
		t.Fatalf("after add: %v", got)
	}
	if out := bulk("set", []uint32{l2.id, l1.id}); out.Changed != 3 {
		t.Fatalf("set: %+v", out)
	}
	if out := bulk("remove", []uint32{l2.id}); out.Changed != 3 {
		t.Fatalf("remove: %+v", out)
	}
	for _, ch := range chs {
		if got := list(ch); len(got) != 1 || got[0] != l1.id {
			t.Fatalf("channel %d after remove: %v", ch, got)
		}
	}
	if out := bulk("remove", []uint32{l1.id}); out.Changed != 0 || len(out.Skipped) != 4 {
		t.Fatalf("remove the last: %+v", out)
	}
	if c := r.call("POST", "/api/admin/engine/channels/servers", map[string]any{"ids": chs, "mode": "set", "servers": []uint32{4242}}, nil); c != http.StatusBadRequest {
		t.Fatalf("an unknown server: %d", c)
	}

	// set with the tree of Mass Edit (#146): the pins and the source mode
	// are stored as sent and read back; a pin outside the list, a pin with
	// add and an unknown mode are refused
	tree := map[string]any{"ids": chs, "mode": "set", "servers": []uint32{l1.id, l2.id}, "parents": map[string]uint32{fmt.Sprint(l2.id): l1.id}, "source_mode": "multi"}
	var tout bulkServersOut
	if c := r.call("POST", "/api/admin/engine/channels/servers", tree, &tout); c != http.StatusOK || tout.Changed != 3 {
		t.Fatalf("set a tree: %d %+v", c, tout)
	}
	for _, ch := range chs {
		var out channelOut
		if c := r.call("GET", fmt.Sprintf("/api/admin/engine/channels/%d", ch), nil, &out); c != http.StatusOK {
			t.Fatalf("channel %d: %d", ch, c)
		}
		if out.Config.Mode != "multi" || len(out.Config.Servers) != 2 || out.Config.Servers[0] != (chanServer{ID: l1.id}) || out.Config.Servers[1] != (chanServer{ID: l2.id, Parent: l1.id}) {
			t.Fatalf("channel %d after the tree: %+v", ch, out.Config)
		}
	}
	if c := r.call("POST", "/api/admin/engine/channels/servers", tree, &tout); c != http.StatusOK || tout.Changed != 0 || tout.Unchanged != 3 {
		t.Fatalf("the same tree again: %d %+v", c, tout)
	}
	tree["source_mode"] = "single"
	tree["parents"] = map[string]uint32{}
	if c := r.call("POST", "/api/admin/engine/channels/servers", tree, &tout); c != http.StatusOK || tout.Changed != 3 {
		t.Fatalf("set a flat tree: %d %+v", c, tout)
	}
	for _, bad := range []map[string]any{
		{"ids": chs, "mode": "set", "servers": []uint32{l1.id}, "parents": map[string]uint32{fmt.Sprint(l1.id): l2.id}},
		{"ids": chs, "mode": "add", "servers": []uint32{l2.id}, "parents": map[string]uint32{fmt.Sprint(l2.id): l1.id}},
		{"ids": chs, "mode": "set", "servers": []uint32{l1.id}, "source_mode": "many"},
	} {
		if c := r.call("POST", "/api/admin/engine/channels/servers", bad, nil); c != http.StatusBadRequest {
			t.Fatalf("%v: %d", bad, c)
		}
	}
	for _, ch := range chs {
		r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": l1.id}}})
	}

	// the report carries the server's load where /proc exists; the restart
	// goes to a connected agent of protocol 17 (the test agent has no
	// upgrade: it logs and goes on)
	load := hostLoadMeasured()
	waitUntil(t, "a report (with the load where /proc exists)", 10*time.Second, func() bool {
		v := r.servers()[l1.id]
		return v.Protocol >= restartProtocol && (!load || v.Host != nil && v.Host.MemTotal > 0)
	})
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/servers/%d/restart", l1.id), nil, nil); c != http.StatusAccepted {
		t.Fatalf("restart: %d", c)
	}
	l2.kill()
	waitUntil(t, "server two away", 10*time.Second, func() bool { return !r.servers()[l2.id].Connected })
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/servers/%d/restart", l2.id), nil, nil); c != http.StatusConflict {
		t.Fatalf("restart of a server away: %d", c)
	}
}

// TestRelayFallbackToProvider (#188): the parent of a relaying server
// cannot be reached any more (its relay port is gone; it stays connected to
// the panel). The relay reads the provider itself at once (its route
// allows it while the panel is connected), and the next plan, which cuts
// the broken hop, keeps it reading the provider instead of taking the
// channel away: its viewer plays on throughout.
func TestRelayFallbackToProvider(t *testing.T) {
	r := newRig(t)
	prov := &countingProvider{h: tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond)}
	src := httptest.NewServer(prov)
	t.Cleanup(src.Close)
	slug := fmt.Sprintf("fallback-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
		slug, src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	l1, l2 := r.addServer("one"), r.addServer("two")
	waitUntil(t, "two servers connected", 10*time.Second, func() bool {
		s := r.servers()
		return s[l1.id].Connected && s[l2.id].Connected
	})
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": l1.id}, {"id": l2.id}}, "distribution": "strict_rr"})
	waitUntil(t, "l2 relays from l1", 10*time.Second, func() bool {
		return routeOf(l1, ch) == "seed" && routeOf(l2, ch) == fmt.Sprintf("relay:%d", l1.id) && carries(l2, ch)
	})
	u := r.line("fallbackline", "fb-pass", 2)
	var v *viewer
	for range 4 { // strict_rr: until a viewer lands on l2
		code, loc := r.panelPlay(u.Username, "fb-pass", ch, "127.0.0.1")
		if code != http.StatusFound {
			t.Fatalf("panel: %d", code)
		}
		if strings.Contains(loc, "//"+l2.v4+"/") {
			v = r.play(loc, false)
			break
		}
	}
	if v == nil {
		t.Fatal("no viewer on l2")
	}
	v.flowing(t)
	if n := prov.open.Load(); n != 1 {
		t.Fatalf("%d provider connections before, want 1", n)
	}
	if p, _ := r.plan(ch); len(p.Fallback) != 0 {
		t.Fatalf("fallback before: %+v", p)
	}

	l1.cutRelay()
	waitUntil(t, "l2 reads the provider in the plan", 20*time.Second, func() bool {
		p, _ := r.plan(ch)
		return len(p.Fallback) == 1 && p.Fallback[0] == l2.id && routeOf(l2, ch) == "seed" && p.Source == l1.id
	})
	for range 3 { // its viewer plays on
		v.flowing(t)
	}
	waitUntil(t, "two provider connections (the source and the fallback)", 10*time.Second, func() bool { return prov.open.Load() == 2 })
}
