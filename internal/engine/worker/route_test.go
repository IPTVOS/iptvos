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
