package worker

import (
	"context"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy/proxytest"
)

// A source with a route that a worker reads: the agent's pool chooses the
// proxy, the worker goes through that one and says how it went. A proxy
// that refuses the login is set aside here and the next one carries the
// session; the worker never reads such a source directly.
func TestWorkerReadsThroughTheAgentsProxy(t *testing.T) {
	src := patternSource(t)
	bad, good := proxytest.Start(t, "http"), proxytest.Start(t, "socks5")
	bad.Set(proxytest.NoLogin)
	p := testPool(t, Config{CAFile: src.caFile})
	local := source.NewReader()
	local.Proxies = srcproxy.NewPool()
	local.Proxies.SetTable([]srcproxy.Proxy{{ID: 1, Kind: "http", Addr: bad.Addr}, {ID: 2, Kind: "socks5", Addr: good.Addr}}, nil)
	spec := source.Spec{URL: src.URL, Route: &srcproxy.Route{Group: 1, Proxies: []int64{1, 2}}, RouteKey: "c1"}

	// without a proxy named the worker refuses: never directly by oversight
	c0 := &collector{}
	ctx0, cancel0 := context.WithTimeout(context.Background(), 5*time.Second)
	err := p.Run(ctx0, "c0", spec, stallOf(2*time.Second), c0.sink)
	cancel0()
	if source.KindOf(err) != source.KindTransient || c0.len() != 0 || src.conns.Load() != 0 {
		t.Fatalf("a routed source without its proxy: %v, %d bytes, %d connections at the source", err, c0.len(), src.conns.Load())
	}

	c := &collector{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	r := p.Runner("c1", local)
	go func() { done <- r.Run(ctx, spec, stallOf(2*time.Second), c.sink) }()
	waitFor(t, 10*time.Second, "data through the second proxy", func() bool { return c.len() > 0 })
	if good.Through.Load() != 1 || src.conns.Load() != 1 {
		t.Fatalf("the session did not go through the second proxy: %d, %d connections at the source", good.Through.Load(), src.conns.Load())
	}
	waitFor(t, 3*time.Second, "the proxies' state", func() bool {
		st := local.Proxies.States()
		return len(st) == 2 && st[0].Aside && st[0].Why == srcproxy.WhyLogin && st[1].Open == 1 && !st[1].LastOK.IsZero()
	})
	cancel()
	if err := <-done; source.KindOf(err) != source.KindStopped {
		t.Fatalf("ended %v", err)
	}
	if st := local.Proxies.States(); st[1].Open != 0 {
		t.Fatalf("the connection is still counted: %+v", st)
	}
}

// A session that goes on in its worker while the agent is replaced is counted
// for its proxy by the next agent too, and ends the count when it ends.
func TestAdoptedSessionKeepsItsProxy(t *testing.T) {
	src := patternSource(t)
	one, two := proxytest.Start(t, "http"), proxytest.Start(t, "http")
	one.Set(proxytest.NoLogin)
	cfg := Config{CAFile: src.caFile, RuntimeDir: shortDir(t)}
	table := []srcproxy.Proxy{{ID: 1, Kind: "http", Addr: one.Addr}, {ID: 2, Kind: "http", Addr: two.Addr}}
	spec := source.Spec{URL: src.URL, Route: &srcproxy.Route{Group: 1, Proxies: []int64{1, 2}}, RouteKey: "ch1"}
	agent := func() (*Pool, *source.Reader) {
		p := testPool(t, cfg)
		rd := source.NewReader()
		rd.Proxies = srcproxy.NewPool()
		rd.Proxies.SetTable(table, nil)
		return p, rd
	}
	open := func(rd *source.Reader) int {
		for _, st := range rd.Proxies.States() {
			if st.ID == 2 {
				return st.Open
			}
		}
		return 0
	}
	p1, r1 := agent()
	c1 := &collector{}
	go func() { _ = p1.Runner("ch1", r1).Run(context.Background(), spec, stallOf(2*time.Second), c1.sink) }()
	waitFor(t, 10*time.Second, "data", func() bool { return c1.len() > 50_000 })
	p1.Detach()
	p2, r2 := agent()
	t.Cleanup(p2.Shutdown)
	waitFor(t, 5*time.Second, "the worker to be free", func() bool {
		return len(p2.Adopt(func(ch, hash string) bool { return ch == "ch1" && hash == SpecHash(spec) })) == 1
	})
	c2 := &collector{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- p2.Runner("ch1", r2).Run(ctx, spec, stallOf(2*time.Second), c2.sink) }()
	waitFor(t, 10*time.Second, "data again", func() bool { return c2.len() > 50_000 })
	if two.Through.Load() != 1 {
		t.Fatalf("%d connections through the proxy: the session did not go on", two.Through.Load())
	}
	if open(r2) != 1 {
		t.Fatalf("the session that went on is not counted: %+v", r2.Proxies.States())
	}
	cancel()
	<-done
	waitFor(t, 3*time.Second, "the end of its count", func() bool { return open(r2) == 0 })
}
