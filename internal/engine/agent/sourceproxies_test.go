package agent

import (
	"fmt"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy/proxytest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// A channel whose proxy has a limit, and this server holds none of its
// connections: the start asks Main for one and goes on. After an agent
// upgrade a proxy that was set aside still is.
func TestProxyLimitAskedOfMainAndKeptOverAnUpgrade(t *testing.T) {
	src, _ := countedSource(t)
	m := newTestMain(t)
	asked := make(chan string, 10)
	m.hub.OnSourceProxy = func(lb uint32, req uplink.SourceProxyRequest) (uplink.SourceProxyGrant, error) {
		asked <- fmt.Sprint(lb, req.IDs)
		if req.IDs[0] == 3 {
			return uplink.SourceProxyGrant{}, uplink.ErrSlotFull
		}
		return uplink.SourceProxyGrant{ID: 2, Conns: 1}, nil
	}
	r := newLBRig(t, m, 31, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	gone, good, full := proxytest.Start(t, "http"), proxytest.Start(t, "socks5"), proxytest.Start(t, "http")
	gone.Stop()
	table := []uplink.SourceProxy{
		{Proxy: srcproxy.Proxy{ID: 1, Kind: "http", Addr: gone.Addr}},
		{Proxy: srcproxy.Proxy{ID: 2, Kind: "socks5", Addr: good.Addr}, Limited: true},
		{Proxy: srcproxy.Proxy{ID: 3, Kind: "http", Addr: full.Addr}, Limited: true},
	}
	via := func(ids ...int64) *srcproxy.Route { return &srcproxy.Route{Group: 1, Proxies: ids} }
	if !m.hub.Send(31, uplink.Message{Type: uplink.MsgSourceProxies, SourceProxies: &uplink.SourceProxies{List: table}}) ||
		!m.hub.Send(31, uplink.Message{Type: uplink.MsgChannels, Channels: []uplink.Channel{
			{ID: "c601", Num: 601, Sources: []uplink.Source{{URL: src.URL, Via: via(1, 2)}}},
			{ID: "c602", Num: 602, Sources: []uplink.Source{{URL: src.URL, Via: via(3)}}}}}) {
		t.Fatal("not sent")
	}
	waitUntil(t, "list applied", 5*time.Second, func() bool { return len(r.a.tab().configs["c602"].Sources) == 1 })
	v := play(t, r.srv.URL+"/live/601.ts?t="+m.token(31, 1, 601, "127.0.0.1"))
	if got := <-asked; got != "31 [2]" || good.Through.Load() != 1 {
		t.Fatalf("asked %q, %d through the proxy", got, good.Through.Load())
	}
	v.stillPlaying(t)
	waitUntil(t, "the report with both proxies", 5*time.Second, func() bool {
		rep, ok := m.lastReport(31)
		return ok && rep.SourceProxies != nil && len(rep.SourceProxies.States) == 2 && rep.SourceProxies.States[0].Aside && rep.SourceProxies.States[1].Open == 1
	})
	// refused: no connection past the limit
	if c := status(t, r.srv.URL+"/live/602.ts?t="+m.token(31, 2, 602, "127.0.0.1")); c == 200 || full.Conns.Load() != 0 {
		t.Fatalf("a proxy whose limit is reached: %d, %d connections to it", c, full.Conns.Load())
	}

	v.cancel()
	res, err := r.a.Freeze(Freezing{})
	if err != nil {
		t.Fatal(err)
	}
	r2 := newLBRig(t, m, 32, uplink.Policy{})
	if err := r2.a.ResumeFrom(res.State, nil); err != nil {
		t.Fatal(err)
	}
	st := r2.a.proxies.States()
	if len(st) == 0 || st[0].ID != 1 || !st[0].Aside || st[0].Why != srcproxy.WhyUnreachable {
		t.Fatalf("after the upgrade: %+v", st)
	}
}
