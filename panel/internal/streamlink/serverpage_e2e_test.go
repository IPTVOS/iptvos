package streamlink

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestServerPage (#145): a server's page (its addresses, disks and where
// its control stream comes from), its bandwidth and network card settings,
// the operator's drain (no new viewers; the dashboard calls it draining)
// and its load per minute.
func TestServerPage(t *testing.T) {
	if !hostLoadMeasured() {
		t.Skip("the agent measures a server's load from /proc (Linux only)")
	}
	r := newRig(t)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	slug := fmt.Sprintf("e2e-page-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
		slug, src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	lb1, lb2 := r.addServer("one"), r.addServer("two")
	waitUntil(t, "both servers report their load", 10*time.Second, func() bool {
		s := r.servers()
		return s[lb1.id].Connected && s[lb2.id].Connected && s[lb1.id].Host != nil && s[lb2.id].Host != nil &&
			len(s[lb1.id].Host.Disks) > 0 // measured apart from the first report
	})

	var page struct {
		Server   ServerView `json:"server"`
		Protocol int        `json:"protocol"`
	}
	if c := r.call("GET", fmt.Sprintf("/api/admin/engine/servers/%d", lb1.id), nil, &page); c != http.StatusOK {
		t.Fatalf("server page: %d", c)
	}
	v := page.Server
	if page.Protocol != uplink.ProtocolVersion || v.Protocol != uplink.ProtocolVersion || v.Detail == nil ||
		v.Detail.ControlAddr != "127.0.0.1" || v.Detail.Storage == nil {
		t.Fatalf("server page: %+v detail %+v", v, v.Detail)
	}
	if len(v.Host.Disks) == 0 || v.DiskPct == nil { // the test machine's own disks
		t.Errorf("no disks: %+v", v.Host)
	}
	for _, ip := range v.IPs {
		if ip.IP == "127.0.0.1" || ip.IP == "::1" {
			t.Errorf("loopback among the addresses: %+v", v.IPs)
		}
	}
	raw := httptest.NewRecorder()
	r.api.ServeHTTP(raw, httptest.NewRequest("GET", fmt.Sprintf("/api/admin/engine/servers/%d", lb1.id), nil))
	for _, secret := range []string{"cert_fp", "hmac", "ssh_host_key\"", "BEGIN"} { // nothing of its keys
		if strings.Contains(raw.Body.String(), secret) {
			t.Errorf("the server page carries %q", secret)
		}
	}
	if c := r.call("GET", "/api/admin/engine/servers/99999", nil, nil); c != http.StatusNotFound {
		t.Errorf("a server that does not exist: %d", c)
	}

	// bandwidth and network card: kept; a request without them leaves them
	base := map[string]any{"name": "one", "play_url": "http://" + lb1.v4, "relay_addr": lb1.relay}
	with := map[string]any{"max_mbps": 900, "nic_mbps": 1000}
	for k, x := range base {
		with[k] = x
	}
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d", lb1.id), with, nil); c != http.StatusNoContent {
		t.Fatalf("settings: %d", c)
	}
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d", lb1.id), base, nil); c != http.StatusNoContent {
		t.Fatalf("settings without the limits: %d", c)
	}
	if s := r.servers()[lb1.id]; s.MaxMbps != 900 || s.NICMbps != 1000 {
		t.Errorf("limits not kept: %d %d", s.MaxMbps, s.NICMbps)
	}
	with["nic_mbps"] = -2
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d", lb1.id), with, nil); c != http.StatusBadRequest {
		t.Errorf("a negative speed: %d", c)
	}
	with["max_mbps"], with["nic_mbps"] = -1, 1000
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d", lb1.id), with, nil); c != http.StatusBadRequest {
		t.Errorf("a negative bandwidth: %d", c)
	}
	// -1: the card speed is unknown, the detected one ignored (#189)
	with["max_mbps"], with["nic_mbps"] = 900, NICIgnore
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d", lb1.id), with, nil); c != http.StatusNoContent {
		t.Errorf("ignore the detected speed: %d", c)
	}
	if s := r.servers()[lb1.id]; s.NICMbps != NICIgnore {
		t.Errorf("ignore not kept: %d", s.NICMbps)
	}

	// the channel on both servers; server one drains: every viewer goes to two
	waitUntil(t, "channel list on the servers", 10*time.Second, func() bool { return carries(lb1, ch) && carries(lb2, ch) })
	u := r.line("pageline", "page-pass", 0)
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/drain", lb1.id), map[string]any{}, nil); c != http.StatusBadRequest {
		t.Errorf("drain without a value: %d", c)
	}
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/drain", lb1.id), map[string]bool{"drain": true}, nil); c != http.StatusNoContent {
		t.Fatalf("drain: %d", c)
	}
	// no source node; it keeps the channel for its own viewers
	r.e.Replan(r.ctx)
	waitUntil(t, "the source moves off the drained server", 10*time.Second, func() bool {
		p, ok := r.plan(ch)
		return ok && p.Source == lb2.id
	})
	if !carries(lb1, ch) {
		t.Error("the drained server dropped the channel")
	}
	for i := 0; i < 4; i++ {
		code, loc := r.panelPlay(u.Username, "page-pass", ch, fmt.Sprintf("192.0.2.%d", 20+i))
		if code != http.StatusFound || !strings.Contains(loc, lb2.v4) {
			t.Fatalf("viewer %d while one drains: %d %q", i, code, loc)
		}
	}
	var pv ProcessView
	if c := r.call("GET", fmt.Sprintf("/api/admin/engine/servers/%d/processes", lb1.id), nil, &pv); c != http.StatusOK || pv.Server.State != dashDraining {
		t.Errorf("process view of a drained server: %d %q", c, pv.Server.State)
	}
	if !r.servers()[lb1.id].Drain {
		t.Error("drain not kept")
	}
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/drain", lb1.id), map[string]bool{"drain": false}, nil); c != http.StatusNoContent {
		t.Fatalf("drain off: %d", c)
	}
	seen := map[string]bool{}
	for i := 0; i < 6 && len(seen) < 2; i++ {
		_, loc := r.panelPlay(u.Username, "page-pass", ch, fmt.Sprintf("192.0.2.%d", 40+i))
		for _, l := range []*testLB{lb1, lb2} {
			if strings.Contains(loc, l.v4) {
				seen[l.v4] = true
			}
		}
	}
	if !seen[lb1.v4] {
		t.Error("server one takes no viewers after its drain ended")
	}

	// the load per minute: kept, served for the last 24 h, pruned after loadKeep
	now := time.Now().Truncate(time.Minute)
	cpu, out := 12.5, int64(3_000_000)
	for _, at := range []time.Time{now.Add(-2 * time.Minute), now.Add(-time.Minute), now.Add(-26 * time.Hour)} {
		if err := r.e.d.saveLoad(r.ctx, lb1.id, LoadPoint{T: at, CPU: &cpu, NetOut: &out, Viewers: 3}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.e.d.saveLoad(r.ctx, 99999, LoadPoint{T: now, CPU: &cpu}); err != nil { // a server removed meanwhile
		t.Fatal(err)
	}
	var hist struct {
		Points []LoadPoint `json:"points"`
	}
	if c := r.call("GET", fmt.Sprintf("/api/admin/engine/servers/%d/load", lb1.id), nil, &hist); c != http.StatusOK {
		t.Fatalf("load: %d", c)
	}
	if len(hist.Points) != 2 || *hist.Points[0].CPU != 12.5 || *hist.Points[0].NetOut != out || hist.Points[0].Mem != nil || hist.Points[1].Viewers != 3 {
		t.Fatalf("load: %+v", hist.Points)
	}
	if err := r.e.d.pruneLoad(r.ctx, time.Now().Add(-loadKeep)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := r.st.Pool().QueryRow(r.ctx, `SELECT count(*) FROM engine_server_load WHERE server_id = $1`, int32(lb1.id)).Scan(&n); err != nil || n != 2 {
		t.Errorf("after pruning: %d rows (%v)", n, err)
	}

	// #156: every server's last hour at once (the list's sparklines); a bad window is refused
	var all struct {
		Minutes int                    `json:"minutes"`
		Servers map[uint32][]LoadPoint `json:"servers"`
	}
	if c := r.call("GET", "/api/admin/engine/load", nil, &all); c != http.StatusOK || all.Minutes != 60 || len(all.Servers[lb1.id]) != 2 {
		t.Fatalf("load of all: %d %+v", c, all)
	}
	for _, q := range []string{"0", "181", "x"} {
		if c := r.call("GET", "/api/admin/engine/load?minutes="+q, nil, nil); c != http.StatusBadRequest {
			t.Errorf("load of all, minutes=%s: %d", q, c)
		}
	}

	// #156: the round trip of the pings, and the agent is not behind the panel
	waitUntil(t, "a ping round trip", 10*time.Second, func() bool { p := r.servers()[lb1.id].PingMs; return p != nil && *p >= 0 })
	if s := r.servers()[lb1.id]; s.Behind || *s.PingMs > 5000 {
		t.Errorf("ping %v behind %v", *s.PingMs, s.Behind)
	}
}

// TestServerOrder (#156): the Servers list in the operator's order; a bad
// list is refused and changes nothing.
func TestServerOrder(t *testing.T) {
	r := newRig(t)
	a, b := r.addServer("order-a"), r.addServer("order-b")
	ids := func() []uint32 {
		var out struct {
			Servers []ServerView `json:"servers"`
		}
		if c := r.call("GET", "/api/admin/engine", nil, &out); c != http.StatusOK {
			t.Fatalf("overview: %d", c)
		}
		var l []uint32
		for _, s := range out.Servers {
			if s.ID == a.id || s.ID == b.id {
				l = append(l, s.ID)
			}
		}
		return l
	}
	if l := ids(); len(l) != 2 || l[0] != a.id {
		t.Fatalf("default order: %v", l)
	}
	if c := r.call("PUT", "/api/admin/engine/servers/order", map[string]any{"ids": []uint32{b.id, a.id}}, nil); c != http.StatusNoContent {
		t.Fatalf("order: %d", c)
	}
	if l := ids(); l[0] != b.id || l[1] != a.id {
		t.Fatalf("after the order: %v", l)
	}
	for _, body := range []any{map[string]any{"ids": []uint32{}}, map[string]any{"ids": []uint32{a.id, a.id}}, map[string]any{"ids": []int{-1}}, "x"} {
		if c := r.call("PUT", "/api/admin/engine/servers/order", body, nil); c != http.StatusBadRequest {
			t.Errorf("order %v: %d", body, c)
		}
	}
	if l := ids(); l[0] != b.id {
		t.Fatalf("a bad order changed it: %v", l)
	}
	// only a's id: a first, the rest after it
	if c := r.call("PUT", "/api/admin/engine/servers/order", map[string]any{"ids": []uint32{a.id}}, nil); c != http.StatusNoContent {
		t.Fatalf("order of one: %d", c)
	}
	if l := ids(); l[0] != a.id {
		t.Fatalf("after the order of one: %v", l)
	}
	// a server added after an order comes last, not first
	c := r.addServer("order-c")
	var out struct {
		Servers []ServerView `json:"servers"`
	}
	if code := r.call("GET", "/api/admin/engine", nil, &out); code != http.StatusOK || out.Servers[len(out.Servers)-1].ID != c.id {
		t.Fatalf("a new server after an order: %d %+v", code, out.Servers)
	}
}
