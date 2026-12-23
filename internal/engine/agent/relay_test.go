package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// lbCert issues a link certificate for LB id.
func lbCert(t *testing.T, ca *uplink.CA, id uint32) tls.Certificate {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ca.IssueLB(id, pub, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{c.Raw}, PrivateKey: priv, Leaf: c}
}

type testLB struct {
	id    uint32
	name  string
	a     *Agent
	view  *httptest.Server // viewers (plain HTTP)
	relay *httptest.Server // relays (mutual TLS)
	once  sync.Once
}

func (l *testLB) up() Upstream { return Upstream{LB: l.id, Addr: l.relay.Listener.Addr().String()} }

func (l *testLB) kill() {
	l.once.Do(func() {
		l.relay.CloseClientConnections()
		l.view.CloseClientConnections()
		l.a.Close()
		l.relay.Close()
		l.view.Close()
	})
}

func startLB(t *testing.T, ca *uplink.CA, id uint32, provider string) *testLB {
	t.Helper()
	a := New(Config{BufferBudgetMB: 256, Channels: []channel.Config{{ID: "ch", Sources: []source.Spec{{URL: provider}}}}},
		channel.Timing{}, nil)
	a.relay.retryBase = 50 * time.Millisecond
	cas := x509.NewCertPool()
	cas.AddCert(ca.Cert)
	a.SetRelayIdentity(id, lbCert(t, ca, id), cas)
	l := &testLB{id: id, name: fmt.Sprintf("lb-%d", id), a: a, view: httptest.NewServer(a.Handler())}
	l.relay = httptest.NewUnstartedServer(a.Handler())
	l.relay.TLS = a.RelayTLSConfig(nil)
	l.relay.StartTLS()
	t.Cleanup(l.kill)
	return l
}

// countingProvider serves the test pattern and counts connections.
type countingProvider struct {
	total, open atomic.Int64
	h           http.HandlerFunc
}

func (p *countingProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.total.Add(1)
	p.open.Add(1)
	defer p.open.Add(-1)
	p.h(w, r)
}

// tsViewer reads a channel's TS output until stopped and keeps every byte.
type tsViewer struct {
	mu   sync.Mutex
	data []byte
	err  error
	done chan struct{}
	stop context.CancelFunc
}

func watchTS(t *testing.T, base string) *tsViewer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	v := &tsViewer{done: make(chan struct{}), stop: cancel}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/live/ch.ts", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		cancel()
		t.Fatalf("viewer: HTTP %d", resp.StatusCode)
	}
	go func() {
		defer close(v.done)
		defer resp.Body.Close()
		buf := make([]byte, 64*1024)
		for {
			n, err := resp.Body.Read(buf)
			v.mu.Lock()
			v.data = append(v.data, buf[:n]...)
			if err != nil {
				v.err = err
				v.mu.Unlock()
				return
			}
			v.mu.Unlock()
		}
	}()
	t.Cleanup(func() { cancel(); <-v.done })
	return v
}

func (v *tsViewer) bytes() []byte {
	v.mu.Lock()
	defer v.mu.Unlock()
	return bytes.Clone(v.data)
}

func (v *tsViewer) videoFrames() int {
	r, _ := tstest.Check(v.bytes(), norm.OutFirstPID, 0x1B)
	return len(r.DTS)
}

func eventually(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	end := time.Now().Add(d)
	for !cond() {
		if time.Now().After(end) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// apply tells every LB in the plan its route, as Main would.
func apply(plan *seed.Plan, lbs map[string]*testLB, only []string) {
	for _, id := range only {
		l := lbs[id]
		if par := plan.Parent[id]; par == "" {
			l.a.AssignSeed("ch")
		} else {
			l.a.AssignParent("ch", lbs[par].up())
		}
	}
}

// TestSeedTreeOneProviderConnection: single source mode; three agents
// (source node, child, grandchild by pin) serve viewers from one provider
// connection; when the middle one
// dies, the hop health breaks, the planner rebuilds the subtree and the
// grandchild's viewer keeps one continuous stream.
func TestSeedTreeOneProviderConnection(t *testing.T) {
	prov := &countingProvider{h: tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)}
	src := httptest.NewServer(prov)
	t.Cleanup(src.Close) // after the agents (cleanups run last-in first-out)
	ca, err := uplink.NewCA("test link CA")
	if err != nil {
		t.Fatal(err)
	}
	a, b, c := startLB(t, ca, 1, src.URL), startLB(t, ca, 2, src.URL), startLB(t, ca, 3, src.URL)
	lbs := map[string]*testLB{a.name: a, b.name: b, c.name: c}

	nodes := []seed.Node{
		{ID: "lb-1", Up: true, Viewers: 1},
		{ID: "lb-2", Up: true, Viewers: 1},
		{ID: "lb-3", Up: true, Viewers: 1},
	}
	in := seed.Input{Channel: "ch", Order: []string{"lb-1", "lb-2", "lb-3"}, Mode: seed.Single, Nodes: nodes,
		ParentPins: map[string][]string{"lb-3": {"lb-2"}}}
	plan := seed.Compute(in, seed.Params{})
	if plan.Seed != "lb-1" || plan.ProviderConns != 1 || plan.Parent["lb-2"] != "lb-1" || plan.Parent["lb-3"] != "lb-2" || plan.Depth["lb-3"] != 3 {
		t.Fatalf("plan %+v", plan)
	}
	lease := &seed.MemLease{}
	if _, err := lease.Acquire(context.Background(), "ch", plan.Seed); err != nil {
		t.Fatal(err)
	}
	apply(plan, lbs, seed.Changed(nil, plan))

	// the grandchild's viewer first: its demand starts the whole chain
	vc := watchTS(t, c.view.URL)
	vb := watchTS(t, b.view.URL)
	va := watchTS(t, a.view.URL)
	for name, v := range map[string]*tsViewer{"a": va, "b": vb, "c": vc} {
		eventually(t, "frames at "+name, 10*time.Second, func() bool { return v.videoFrames() >= 50 })
	}
	if n := prov.total.Load(); n != 1 {
		t.Fatalf("provider connections: %d, want 1", n)
	}
	st := c.a.RelayStatus()["ch"]
	if st.Parent == nil || st.Parent.LB != 2 || !st.Connected || st.RTT <= 0 {
		t.Fatalf("c's route %+v", st)
	}
	if b.a.RelayStatus()["ch"].Served != 1 || a.a.RelayStatus()["ch"].Served != 1 {
		t.Fatalf("served: a %+v b %+v", a.a.RelayStatus()["ch"], b.a.RelayStatus()["ch"])
	}

	// the middle node dies
	b.kill()
	health := &seed.HopHealth{}
	eventually(t, "the hop c→b breaks", 10*time.Second, func() bool {
		return c.a.RelayStatus()["ch"].Failures >= 3
	})
	for range c.a.RelayStatus()["ch"].Failures {
		health.Record(seed.Hop{Child: "lb-3", Parent: "lb-2"}, false)
	}
	in.Nodes[1].Up = false // b's reports stopped
	in.Broken = health.Broken()
	next := seed.Compute(in, seed.Params{})
	changed := seed.Changed(plan, next)
	if next.Parent["lb-3"] != "lb-1" || len(changed) != 1 || changed[0] != "lb-3" {
		t.Fatalf("rebuilt plan %+v changed %v", next, changed)
	}
	before := vc.videoFrames()
	apply(next, lbs, changed)
	eventually(t, "c plays again", 10*time.Second, func() bool { return vc.videoFrames() >= before+50 })
	if st := c.a.RelayStatus()["ch"]; st.Parent == nil || st.Parent.LB != 1 || !st.Connected {
		t.Fatalf("c's route after the rebuild %+v", st)
	}
	eventually(t, "a serves c", 5*time.Second, func() bool { return a.a.RelayStatus()["ch"].Served == 1 })
	if n := prov.total.Load(); n != 1 {
		t.Fatalf("provider connections after the rebuild: %d, want 1", n)
	}
	// the grandchild's viewer never broke: one continuous stream
	vc.stop()
	<-vc.done
	if r, err := tstest.Check(vc.bytes(), norm.OutFirstPID, 0x1B); err != nil || r.Keyframes < 2 {
		t.Fatalf("c's stream across the rebuild: %v (%d keyframes)", err, r.Keyframes)
	}
	if _, err := tstest.Check(va.bytes(), norm.OutFirstPID, 0x1B); err != nil {
		t.Fatalf("a's stream: %v", err)
	}
	if lease.Check(context.Background(), "ch", 1) != nil {
		t.Fatal("the seed lost its lease")
	}
}

// TestSeedHandOver: the operator flags the second server is_source, so the
// source moves to it and the old source node pulls from it; the channel
// stays on one open provider connection and the viewers' streams stay
// continuous.
func TestSeedHandOver(t *testing.T) {
	prov := &countingProvider{h: tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)}
	src := httptest.NewServer(prov)
	t.Cleanup(src.Close) // after the agents (cleanups run last-in first-out)
	ca, _ := uplink.NewCA("test link CA")
	a, b := startLB(t, ca, 1, src.URL), startLB(t, ca, 2, src.URL)
	lbs := map[string]*testLB{a.name: a, b.name: b}
	in := seed.Input{Channel: "ch", Order: []string{"lb-1", "lb-2"},
		Nodes: []seed.Node{{ID: "lb-1", Up: true, Viewers: 1}, {ID: "lb-2", Up: true, Viewers: 1}}}
	plan := seed.Compute(in, seed.Params{})
	if plan.Seed != "lb-1" || plan.Parent["lb-2"] != "lb-1" {
		t.Fatalf("plan %+v", plan)
	}
	apply(plan, lbs, seed.Changed(nil, plan))
	va, vb := watchTS(t, a.view.URL), watchTS(t, b.view.URL)
	eventually(t, "frames", 10*time.Second, func() bool { return va.videoFrames() >= 50 && vb.videoFrames() >= 50 })
	if prov.total.Load() != 1 {
		t.Fatalf("provider connections %d", prov.total.Load())
	}
	// is_source on lb-2: it holds the source, lb-1 pulls from it
	in.Source = "lb-2"
	next := seed.Compute(in, seed.Params{})
	changed := seed.Changed(plan, next)
	if next.Seed != "lb-2" || next.SeedBy != seed.ByFlag || next.Parent["lb-1"] != "lb-2" || len(changed) != 2 {
		t.Fatalf("plan %+v changed %v", next, changed)
	}
	apply(next, lbs, changed)
	eventually(t, "a pulls from b", 10*time.Second, func() bool {
		st := a.a.RelayStatus()["ch"]
		return st.Connected && st.Parent != nil && st.Parent.LB == 2
	})
	fa, fb := va.videoFrames(), vb.videoFrames()
	eventually(t, "frames after the hand-over", 10*time.Second, func() bool {
		return va.videoFrames() >= fa+50 && vb.videoFrames() >= fb+50
	})
	if n := prov.open.Load(); n != 1 {
		t.Fatalf("open provider connections %d, want 1", n)
	}
	if prov.total.Load() != 2 {
		t.Fatalf("provider connections %d, want 2 (one per seed)", prov.total.Load())
	}
	va.stop()
	vb.stop()
	<-va.done
	<-vb.done
	for name, v := range map[string]*tsViewer{"a": va, "b": vb} {
		if _, err := tstest.Check(v.bytes(), norm.OutFirstPID, 0x1B); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestRelayRefusals(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close) // after the agents (cleanups run last-in first-out)
	ca, _ := uplink.NewCA("test link CA")
	a := startLB(t, ca, 1, src.URL)
	cas := x509.NewCertPool()
	cas.AddCert(ca.Cert)
	get := func(cert tls.Certificate, lb uint32, path string) (int, error) {
		tr := &http.Transport{TLSClientConfig: relayClientTLS(cert, cas, lb)}
		defer tr.CloseIdleConnections()
		resp, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Get("https://" + a.up().Addr + path)
		if err != nil {
			return 0, err
		}
		resp.Body.Close()
		return resp.StatusCode, nil
	}
	peer := lbCert(t, ca, 7)

	// not in the channel's tree: no second provider connection
	if code, err := get(peer, 1, "/relay/v1/ch.ts"); err != nil || code != http.StatusConflict {
		t.Fatalf("unassigned: %d %v", code, err)
	}
	a.a.AssignParent("ch", Upstream{LB: 7, Addr: "127.0.0.1:1"})
	if code, _ := get(peer, 1, "/relay/v1/ch.ts"); code != http.StatusConflict {
		t.Fatalf("cycle: %d", code)
	}
	a.a.AssignSeed("ch")
	if code, _ := get(lbCert(t, ca, 1), 1, "/relay/v1/ch.ts"); code != http.StatusConflict {
		t.Fatalf("self pull: %d", code)
	}
	if code, _ := get(peer, 1, "/relay/v1/nope.ts"); code != http.StatusNotFound {
		t.Fatalf("unknown channel: %d", code)
	}
	// the client refuses a server that is not the LB it meant
	if _, err := get(peer, 9, "/relay/v1/ch.ts"); err == nil || !strings.Contains(err.Error(), "instead of lb-9") {
		t.Fatalf("wrong LB accepted: %v", err)
	}
	// a certificate from another CA is refused in the handshake
	other, _ := uplink.NewCA("other")
	if _, err := get(lbCert(t, other, 7), 1, "/relay/v1/ch.ts"); err == nil {
		t.Fatal("a foreign certificate got in")
	}
	// no client certificate at all
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	if _, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Get("https://" + a.up().Addr + "/relay/v1/ch.ts"); err == nil {
		t.Fatal("no client certificate got in")
	}
	tr.CloseIdleConnections()
	// the plain viewer port refuses the relay
	resp, err := http.Get(a.view.URL + "/relay/v1/ch.ts")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("plain HTTP: %d", resp.StatusCode)
	}
	// the served stream for a real peer
	tr2 := &http.Transport{TLSClientConfig: relayClientTLS(peer, cas, 1)}
	defer tr2.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+a.up().Addr+"/relay/v1/ch.ts", nil)
	resp, err = (&http.Client{Transport: tr2}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 200*ts.PacketSize)
	_, err = io.ReadFull(resp.Body, buf)
	resp.Body.Close()
	if err != nil || ts.PID(buf) != ts.PIDPAT {
		t.Fatalf("relay stream: %v pid %#x", err, ts.PID(buf))
	}
	if _, err := tstest.Check(buf, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatal(err)
	}
}

// TestRelayTLSConfigSharesAListener: the relay SNI gets the link
// certificate, any other name the base configuration.
func TestRelayTLSConfigSharesAListener(t *testing.T) {
	ca, _ := uplink.NewCA("test link CA")
	a := New(Config{}, channel.Timing{}, nil)
	defer a.Close()
	cas := x509.NewCertPool()
	cas.AddCert(ca.Cert)
	a.SetRelayIdentity(4, lbCert(t, ca, 4), cas)
	base := &tls.Config{MinVersion: tls.VersionTLS12}
	cfg := a.RelayTLSConfig(base)
	got, err := cfg.GetConfigForClient(&tls.ClientHelloInfo{ServerName: RelayServerName(4)})
	if err != nil || got == nil || got.ClientAuth != tls.RequireAndVerifyClientCert {
		t.Fatalf("relay name: %+v %v", got, err)
	}
	if got, _ := cfg.GetConfigForClient(&tls.ClientHelloInfo{ServerName: "play.example.com"}); got != nil {
		t.Fatal("the play name got the relay configuration")
	}
}

// TestRelayIdentityRenewed: an identity set after the listener was built
// (or renewed) is used at the next handshake.
func TestRelayIdentityRenewed(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close)
	ca, _ := uplink.NewCA("test link CA")
	a := New(Config{Channels: []channel.Config{{ID: "ch", Sources: []source.Spec{{URL: src.URL}}}}}, channel.Timing{}, nil)
	srv := httptest.NewUnstartedServer(a.Handler())
	srv.TLS = a.RelayTLSConfig(nil) // before the identity
	srv.StartTLS()
	t.Cleanup(func() { a.Close(); srv.Close() })
	cas := x509.NewCertPool()
	cas.AddCert(ca.Cert)
	a.SetRelayIdentity(5, lbCert(t, ca, 5), cas)
	a.AssignSeed("ch")
	tr := &http.Transport{TLSClientConfig: relayClientTLS(lbCert(t, ca, 6), cas, 5)}
	defer tr.CloseIdleConnections()
	resp, err := (&http.Client{Transport: tr, Timeout: 10 * time.Second}).Get("https://" + srv.Listener.Addr().String() + "/relay/v1/nope.ts")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("HTTP %d", resp.StatusCode)
	}
}

// TestApplyRoutes: Main's routes message sets the roles, a lower fencing
// token is ignored, a channel missing from the list loses its route, and
// the report lists the hops to parents.
func TestApplyRoutes(t *testing.T) {
	a := New(Config{BufferBudgetMB: 64}, channel.Timing{}, nil)
	t.Cleanup(a.Close)
	a.SetRelayIdentity(7, tls.Certificate{}, x509.NewCertPool())
	applied, ignored := a.ApplyRoutes([]uplink.Route{
		{Channel: "c1", Role: uplink.RoleSeed, Token: 3},
		{Channel: "c2", Role: uplink.RoleRelay, ParentLB: 2, ParentAddr: "192.0.2.2:443", Token: 5},
		{Channel: "c3", Role: "boss", Token: 1},
		{Channel: "c4", Role: uplink.RoleRelay, ParentLB: 7, ParentAddr: "192.0.2.7:443", Token: 1}, // itself
		{Channel: "c5", Role: uplink.RoleRelay, Token: 1},                                           // no parent
	})
	if applied != 2 || ignored != 3 {
		t.Fatalf("applied %d, ignored %d", applied, ignored)
	}
	st := a.RelayStatus()
	if !st["c1"].Seed || st["c2"].Parent == nil || st["c2"].Parent.LB != 2 || len(st) != 2 {
		t.Fatalf("routes %+v", st)
	}
	if hops := a.relayHops(); len(hops) != 1 || hops[0].Channel != "c2" || hops[0].ParentLB != 2 {
		t.Fatalf("hops %+v", hops)
	}
	// an attempt that reaches nobody counts as unreachable, one that
	// reaches the parent without data does not
	_, _, changed := a.relay.snapshot("c2")
	a.relay.record("c2", changed, false, false, errors.New("dial"), 0)
	a.relay.record("c2", changed, false, false, errors.New("dial"), 0)
	if h := a.relayHops()[0]; h.Unreachable != 2 || h.Failures != 2 {
		t.Fatalf("after two unreachable attempts %+v", h)
	}
	a.relay.record("c2", changed, false, true, errors.New("no data"), time.Millisecond)
	if h := a.relayHops()[0]; h.Unreachable != 0 || h.Failures != 3 || h.RTTMillis != 1 {
		t.Fatalf("after a reached attempt %+v", h)
	}

	// a stale token (a plan Main replaced) changes nothing; the current one
	// and a newer one apply; c2 is not listed any more: unassigned
	applied, ignored = a.ApplyRoutes([]uplink.Route{
		{Channel: "c1", Role: uplink.RoleRelay, ParentLB: 2, ParentAddr: "192.0.2.2:443", Token: 2},
		{Channel: "c6", Role: uplink.RoleSeed, Token: 9},
	})
	if applied != 1 || ignored != 1 {
		t.Fatalf("second message: applied %d, ignored %d", applied, ignored)
	}
	st = a.RelayStatus()
	if !st["c1"].Seed || !st["c6"].Seed {
		t.Fatalf("after a stale route %+v", st)
	}
	if _, ok := st["c2"]; ok {
		t.Fatalf("c2 keeps its route %+v", st["c2"])
	}
	// a new control stream: the tokens start over, a lower one applies
	a.resetRouteTokens()
	if applied, _ := a.ApplyRoutes([]uplink.Route{{Channel: "c1", Role: uplink.RoleSeed, Token: 1}, {Channel: "c6", Role: uplink.RoleSeed, Token: 1}}); applied != 2 {
		t.Fatalf("after a new stream: applied %d", applied)
	}
	a.ApplyRoutes([]uplink.Route{{Channel: "c1", Role: uplink.RoleSeed, Token: 3}, {Channel: "c6", Role: uplink.RoleSeed, Token: 9}})
	// the same token moves c1 under a parent (a new plan of the same holder)
	a.ApplyRoutes([]uplink.Route{{Channel: "c1", Role: uplink.RoleRelay, ParentLB: 3, ParentAddr: "192.0.2.3:443", Token: 3}})
	if p := a.RelayStatus()["c1"].Parent; p == nil || p.LB != 3 {
		t.Fatalf("c1 with the same token: %+v", a.RelayStatus()["c1"])
	}
}

// TestRelayFallsBackToProvider (#188): a relay whose parent cannot be
// reached reads the provider itself when Main's route allows it and Main is
// connected, so its viewer plays on; without Main, or without the
// permission, it waits for the parent. The next route ends the fallback.
func TestRelayFallsBackToProvider(t *testing.T) {
	prov := &countingProvider{h: tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)}
	src := httptest.NewServer(prov)
	t.Cleanup(src.Close)
	ca, _ := uplink.NewCA("test link CA")
	a, b, c := startLB(t, ca, 1, src.URL), startLB(t, ca, 2, src.URL), startLB(t, ca, 3, src.URL)
	var mainUp atomic.Bool
	mainUp.Store(true)
	b.a.mainUp, c.a.mainUp = mainUp.Load, func() bool { return false }
	a.a.AssignSeed("ch")
	b.a.ApplyRoutes([]uplink.Route{{Channel: "ch", Role: uplink.RoleRelay, ParentLB: 1, ParentAddr: a.up().Addr, Fallback: true}})
	c.a.ApplyRoutes([]uplink.Route{{Channel: "ch", Role: uplink.RoleRelay, ParentLB: 1, ParentAddr: a.up().Addr, Fallback: true}})
	vb, vc := watchTS(t, b.view.URL), watchTS(t, c.view.URL)
	eventually(t, "both relays play", 10*time.Second, func() bool { return vb.videoFrames() > 20 && vc.videoFrames() > 20 })
	if n := prov.total.Load(); n != 1 {
		t.Fatalf("%d provider connections before the parent died, want 1", n)
	}
	if st := b.a.RelayStatus()["ch"]; st.Fallback || st.Parent == nil {
		t.Fatalf("relay before: %+v", st)
	}

	a.kill()
	// b (Main connected, allowed) reads the provider; its viewer plays on
	before := vb.videoFrames()
	eventually(t, "b falls back", 10*time.Second, func() bool { return b.a.RelayStatus()["ch"].Fallback })
	eventually(t, "b's viewer plays on", 10*time.Second, func() bool { return vb.videoFrames() > before+50 })
	if hops := b.a.relayHops(); len(hops) != 1 || !hops[0].Fallback || hops[0].Unreachable < fallbackAfter {
		t.Fatalf("b's hop report: %+v", hops)
	}
	// c (Main away) waits for its parent: no provider connection of its own
	if c.a.RelayStatus()["ch"].Fallback {
		t.Fatal("c fell back without Main")
	}
	if n := prov.total.Load(); n != 2 {
		t.Fatalf("%d provider connections, want 2 (a's, then b's fallback)", n)
	}

	// the next plan: b becomes the seed; the fallback ends with it
	b.a.ApplyRoutes([]uplink.Route{{Channel: "ch", Role: uplink.RoleSeed, Token: 2}})
	eventually(t, "b is the seed", 5*time.Second, func() bool {
		st := b.a.RelayStatus()["ch"]
		return st.Seed && !st.Fallback
	})
	before = vb.videoFrames()
	eventually(t, "b's viewer plays on as the seed", 10*time.Second, func() bool { return vb.videoFrames() > before+50 })

	// without the permission a relay never falls back
	d := startLB(t, ca, 4, src.URL)
	d.a.mainUp = mainUp.Load
	d.a.ApplyRoutes([]uplink.Route{{Channel: "ch", Role: uplink.RoleRelay, ParentLB: 1, ParentAddr: a.up().Addr}})
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, d.view.URL+"/live/ch.ts", nil)
	go func() {
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	eventually(t, "d's parent unreachable", 10*time.Second, func() bool {
		hops := d.a.relayHops()
		return len(hops) == 1 && hops[0].Unreachable >= fallbackAfter
	})
	cancel()
	if d.a.RelayStatus()["ch"].Fallback {
		t.Fatal("d fell back without the permission")
	}
}
