package streamlink

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy/proxytest"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/proxyset"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestChannelThroughAProxyGroup: a provider's channel is read through its
// group on the stream server. The server gets the proxies the channel needs
// with their logins, and not the one no provider uses; the first proxy
// refuses the login, so the next one carries the channel at once, and the
// Proxies page hears from the server that the first is set aside and why.
func TestChannelThroughAProxyGroup(t *testing.T) {
	own := srcproxy.NewPool()
	var r *rig
	r = newRig(t, func(o *Options) {
		o.OwnProxies = own
		o.SourceProxies = func(ctx context.Context) (*proxyset.Set, error) { return proxyset.Load(ctx, r.st, r.box.Open) }
	})
	tag := fmt.Sprintf("%d", time.Now().UnixNano()%1e9)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := r.st.Pool().Exec(r.ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`DELETE FROM source_proxy_groups`)
	exec(`DELETE FROM source_proxies`)
	bad, good, unused := proxytest.Start(t, srcproxy.KindHTTP), proxytest.Start(t, srcproxy.KindSOCKS5), proxytest.Start(t, srcproxy.KindHTTP)
	bad.Set(proxytest.NoLogin)
	bad.User, bad.Pass = "first", "wrong"
	good.User, good.Pass = "second", "right word"
	entry := func(name string, p *proxytest.Proxy, max int) int64 {
		t.Helper()
		host, port, _ := net.SplitHostPort(p.Addr)
		n, _ := strconv.Atoi(port)
		pass := r.box.Seal(p.Pass)
		row, err := r.st.CreateSourceProxy(r.ctx, store.SourceProxyInput{Name: &name, Kind: &p.Kind, Host: &host, Port: &n, Username: &p.User, PasswordEnc: &pass, MaxConnections: &max})
		if err != nil {
			t.Fatal(err)
		}
		return row.ID
	}
	p1, p2, p3 := entry("first", bad, 0), entry("second", good, 3), entry("unused", unused, 0)
	group, err := r.st.SaveProxyGroup(r.ctx, store.ProxyGroup{Name: "group" + tag, Mode: "ordered", Proxies: []int64{p1, p2}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM source_proxy_groups`)
		_, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM source_proxies`)
	})
	var prov, ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO providers (name, url_enc, proxy_group_id) VALUES ($1, '', $2) RETURNING id`, "prov"+tag, group).Scan(&prov); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM providers WHERE id = $1`, prov) })
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, provider_id) VALUES ($1, $1, $2, $3) RETURNING id`,
		"via-"+tag, src.URL, prov).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })

	// what goes to the servers: the route by ids, no login in the channel
	msg := r.message(ch)
	if via := msg.Sources[0].Via; via == nil || via.Group != group || fmt.Sprint(via.Proxies) != fmt.Sprint([]int64{p1, p2}) || len(via.Table) != 0 || via.Direct {
		t.Fatalf("the source's route: %+v", msg.Sources[0].Via)
	}
	// a server that knows no routes keeps the single HTTP proxy: the group's first is one
	if want := "http://" + bad.User + ":" + bad.Pass + "@" + bad.Addr; msg.Sources[0].Proxy != want {
		t.Fatalf("the single proxy for an older server: %q", msg.Sources[0].Proxy)
	}

	l := r.addServer("via-one")
	waitUntil(t, "connected", 10*time.Second, func() bool { return r.servers()[l.id].Connected })
	waitUntil(t, "the server has its proxies", 10*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		need := r.e.sourceProxyNeed()[l.id]
		return r.e.live[l.id].srcProxyHash != [32]byte{} && len(need) == 2 && need[p1] && need[p2] && !need[p3]
	})

	u := r.line("vialine"+tag, "secret-one", 2)
	code, loc := r.panelPlay(u.Username, "secret-one", ch, "127.0.0.1")
	if code != http.StatusFound {
		t.Fatalf("panel: %d %q", code, loc)
	}
	v := r.play(loc, false)
	v.playing(t)
	if good.Through.Load() != 1 || bad.Through.Load() != 0 || unused.Conns.Load() != 0 {
		t.Fatalf("through the proxies: first %d, second %d, unused touched %d times", bad.Through.Load(), good.Through.Load(), unused.Conns.Load())
	}
	waitUntil(t, "the first proxy is set aside on the server, the second carries the channel", 10*time.Second, func() bool {
		st := r.e.SourceProxyStates()
		var first, second SourceProxyOn
		for _, on := range st[p1] {
			if on.Server == l.id {
				first = on
			}
		}
		for _, on := range st[p2] {
			if on.Server == l.id {
				second = on
			}
		}
		return first.Aside && first.Why == srcproxy.WhyLogin && second.Open == 1 && !second.Aside
	})
	// the second proxy's limit of 3: the server uses one and holds one more;
	// the panel holds none, and asks for what it needs
	waitUntil(t, "the limit is shared", 10*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		_, limits := own.Table()
		return r.e.live[l.id].srcCaps[p2].n == 2 && limits[p2] == 0
	})
	one, err := own.Start(srcproxy.Route{Proxies: []int64{p2}, Table: []srcproxy.Proxy{{ID: p2, Kind: good.Kind, Addr: good.Addr}}}, "", src.URL).Next(r.ctx)
	if err != nil {
		t.Fatalf("the panel's own request with one connection free: %v", err)
	}
	if _, err := own.Start(srcproxy.Route{Proxies: []int64{p2}, Table: []srcproxy.Proxy{{ID: p2, Kind: good.Kind, Addr: good.Addr}}}, "", src.URL).Next(r.ctx); !errors.Is(err, srcproxy.ErrFull) {
		t.Fatalf("a fourth connection: %v", err)
	}
	one.Release()

	// a title of the same provider for a server that knows routes, and for one that does not
	title := vodremote.Source{URL: "http://t.example/1.mp4", Route: &srcproxy.Route{Proxies: []int64{p2}}, Proxy: ""}
	if !r.e.titleRoute(l.id, &title) || title.Route == nil {
		t.Fatalf("a title for a server that knows routes: %+v", title)
	}
	r.e.mu.Lock()
	r.e.live[l.id].rep.SourceProxies = nil
	r.e.mu.Unlock()
	socksOnly := vodremote.Source{URL: "http://t.example/1.mp4", Route: &srcproxy.Route{Proxies: []int64{p2}}}
	if r.e.titleRoute(l.id, &socksOnly) {
		t.Fatal("a server that knows no routes got a title whose proxy it cannot use")
	}
	single := vodremote.Source{URL: "http://t.example/1.mp4", Route: &srcproxy.Route{Proxies: []int64{p1}}, Proxy: "http://p.example:1"}
	if !r.e.titleRoute(l.id, &single) || single.Route != nil || single.Proxy == "" {
		t.Fatalf("a title for a server that knows no routes: %+v", single)
	}
}

// An agent that does not say it knows routes is sent no source that needs
// them, and keeps the single HTTP proxy where the route's first proxy is one.
func TestRoutesAndOlderAgents(t *testing.T) {
	set := &proxyset.Set{Proxies: map[int64]proxyset.Entry{
		1: {Proxy: srcproxy.Proxy{ID: 1, Kind: srcproxy.KindHTTP, Addr: "p.example:3128", User: "u", Pass: "p w"}, Usable: true},
		2: {Proxy: srcproxy.Proxy{ID: 2, Kind: srcproxy.KindSOCKS5, Addr: "s.example:1080"}, Usable: true},
		3: {Proxy: srcproxy.Proxy{ID: 3, Kind: srcproxy.KindHTTP, Addr: "off.example:3128"}, Off: true},
		4: {Proxy: srcproxy.Proxy{ID: 4, Kind: srcproxy.KindHTTP, Addr: "sealed.example:3128"}}, // its password cannot be read
	}, Groups: map[int64]store.ProxyGroup{
		7: {ID: 7, Mode: "shared", Direct: true, Proxies: []int64{3, 2, 1}},
		8: {ID: 8, Mode: "ordered", Proxies: []int64{3}},
		9: {ID: 9, Mode: "ordered", Direct: true, Proxies: []int64{4, 2}},
	}}
	id := func(n int64) *int64 { return &n }
	httpFirst, socksFirst, none := set.Route(id(1), nil), set.Route(nil, id(7)), set.Route(nil, id(8))
	if fmt.Sprint(socksFirst.Proxies) != "[2 1]" || !socksFirst.Shared || !socksFirst.Direct || socksFirst.Group != 7 {
		t.Fatalf("the group's route: %+v", socksFirst)
	}
	if set.Single(httpFirst) != "http://u:p%20w@p.example:3128" || set.Single(socksFirst) != "" || set.Single(none) != "" {
		t.Fatalf("single proxies: %q %q %q", set.Single(httpFirst), set.Single(socksFirst), set.Single(none))
	}
	if none == nil || len(none.Proxies) != 0 || none.Direct {
		t.Fatalf("a group whose only proxy is off must stay a route without a way: %+v", none)
	}
	// a proxy whose password cannot be read stays in the route, unknown to its
	// readers: a group is not down because of it
	if r := set.WithTable(set.Route(nil, id(9))); fmt.Sprint(r.Proxies) != "[4 2]" || len(r.Table) != 1 || r.Table[0].ID != 2 || set.Single(set.Route(id(4), nil)) != "" {
		t.Fatalf("a proxy whose password cannot be read: %+v", r)
	}
	c := liveChannel{Source: "http://a.example/1.ts", Backups: []string{"udp://239.0.0.1:1234", "https://b.example/2.ts", "http://c.example/3.ts"}, Provider: 1, BackupPrv: []int64{1, 2, 3}}
	provs := map[int64]sourceProvider{1: {Via: httpFirst, Proxy: set.Single(httpFirst)}, 2: {Via: socksFirst}, 3: {Via: none}}
	list, _, _ := channelSources(c, nil, provs, func(int64) bool { return false })
	if list[0].Via != httpFirst || list[0].Proxy == "" || list[1].Via != nil || list[2].Via != socksFirst || list[3].Via != none {
		t.Fatalf("routes of the sources: %+v", list)
	}
	old, now := uplink.Report{Protocol: 27}, uplink.Report{Protocol: viaProtocol, SourceProxies: &uplink.SourceProxyReport{}}
	silent := uplink.Report{Protocol: viaProtocol} // protocol 28 without the part that knows routes
	if srcProto(&old) != 27 || srcProto(&now) != viaProtocol || srcProto(&silent) != viaProtocol-1 {
		t.Fatalf("protocols: %d %d %d", srcProto(&old), srcProto(&now), srcProto(&silent))
	}
	if got := fmt.Sprint(sentSources(list, srcProto(&silent))); got != "[0 1]" {
		t.Fatalf("sources for an agent without routes: %s", got)
	}
	if got := fmt.Sprint(sentSources(list, srcProto(&now))); got != "[0 1 2 3]" {
		t.Fatalf("sources for an agent with routes: %s", got)
	}
}

// proxyRig is a rig with one proxy entry, and a provider that goes through it.
type proxyRig struct {
	*rig
	own   *srcproxy.Pool
	tag   string
	proxy *proxytest.Proxy
	id    int64
	prov  int64
	src   *httptest.Server
	seen  atomic.Int32 // connections the source saw
}

func newProxyRig(t *testing.T, kind string, limit int, direct bool) *proxyRig {
	t.Helper()
	g := &proxyRig{own: srcproxy.NewPool(), tag: fmt.Sprintf("%d", time.Now().UnixNano()%1e9), proxy: proxytest.Start(t, kind)}
	g.rig = newRig(t, func(o *Options) {
		o.OwnProxies = g.own
		o.SourceProxies = func(ctx context.Context) (*proxyset.Set, error) { return proxyset.Load(ctx, g.st, g.box.Open) }
	})
	host, port, _ := net.SplitHostPort(g.proxy.Addr)
	n, _ := strconv.Atoi(port)
	name := "only" + g.tag
	row, err := g.st.CreateSourceProxy(g.ctx, store.SourceProxyInput{Name: &name, Kind: &kind, Host: &host, Port: &n, MaxConnections: &limit})
	if err != nil {
		t.Fatal(err)
	}
	g.id = row.ID
	group, err := g.st.SaveProxyGroup(g.ctx, store.ProxyGroup{Name: "g" + g.tag, Mode: "ordered", Direct: direct, Proxies: []int64{row.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.st.Pool().QueryRow(g.ctx, `INSERT INTO providers (name, url_enc, proxy_group_id, max_connections) VALUES ($1, '', $2, 0) RETURNING id`, "prov"+g.tag, group).Scan(&g.prov); err != nil {
		t.Fatal(err)
	}
	gen := tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond)
	g.src = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { g.seen.Add(1); gen.ServeHTTP(w, q) }))
	t.Cleanup(g.src.Close)
	t.Cleanup(func() {
		for _, q := range []string{`DELETE FROM streams WHERE provider_id = $1`, `DELETE FROM providers WHERE id = $1`} {
			_, _ = g.st.Pool().Exec(context.Background(), q, g.prov)
		}
		_, _ = g.st.Pool().Exec(context.Background(), `DELETE FROM source_proxy_groups WHERE id = $1`, group)
		_, _ = g.st.Pool().Exec(context.Background(), `DELETE FROM source_proxies WHERE id = $1`, row.ID)
	})
	return g
}

func (g *proxyRig) channel(n int, options string) int64 {
	g.t.Helper()
	var id int64
	if err := g.st.Pool().QueryRow(g.ctx, `INSERT INTO streams (name, stream_slug, source_url, provider_id, engine_options) VALUES ($1, $1, $2, $3, $4::jsonb) RETURNING id`,
		fmt.Sprintf("px-%s-%d", g.tag, n), g.src.URL, g.prov, options).Scan(&id); err != nil {
		g.t.Fatal(err)
	}
	return id
}

// TestProxyLimitIsUsedWhole: of a proxy with a limit every connection can be
// used wherever it is needed, with one server and the panel beside it, and
// none more than the limit.
func TestProxyLimitIsUsedWhole(t *testing.T) {
	for _, limit := range []int{1, 2, 3} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			g := newProxyRig(t, srcproxy.KindHTTP, limit, true)
			var chs []int64
			for i := range limit + 1 {
				chs = append(chs, g.channel(i, `{}`))
			}
			g.message(chs[0])
			l := g.addServer("whole")
			waitUntil(t, "the server has the proxy", 10*time.Second, func() bool {
				g.e.mu.Lock()
				defer g.e.mu.Unlock()
				return g.e.live[l.id] != nil && g.e.live[l.id].srcProxyHash != [32]byte{} && len(g.e.sourceProxyNeed()[l.id]) == 1
			})
			u := g.line("whole"+g.tag, "secret-one", 9)
			for i := range limit {
				code, loc := g.panelPlay(u.Username, "secret-one", chs[i], "127.0.0.1")
				if code != http.StatusFound {
					t.Fatalf("channel %d: panel %d", i+1, code)
				}
				g.play(loc, false).playing(t)
				if got := g.proxy.Through.Load(); int(got) != i+1 {
					t.Fatalf("channel %d: %d connections through the proxy", i+1, got)
				}
			}
			// one more: refused here and for the panel, not past the limit and not directly
			if code, loc := g.panelPlay(u.Username, "secret-one", chs[limit], "127.0.0.1"); code == http.StatusFound {
				ctx, cancel := context.WithTimeout(g.ctx, 4*time.Second)
				defer cancel()
				req, _ := http.NewRequestWithContext(ctx, "GET", loc, nil)
				if resp, err := http.DefaultClient.Do(req); err == nil {
					resp.Body.Close()
				}
			}
			if _, err := g.own.Start(srcproxy.Route{Proxies: []int64{g.id}, Direct: true, Table: []srcproxy.Proxy{{ID: g.id, Kind: g.proxy.Kind, Addr: g.proxy.Addr}}}, "", g.src.URL).Next(g.ctx); !errors.Is(err, srcproxy.ErrFull) {
				t.Fatalf("the panel past the limit: %v", err)
			}
			if got := g.proxy.Through.Load(); int(got) != limit || int(g.seen.Load()) != limit {
				t.Fatalf("limit %d: %d connections through the proxy, %d at the source", limit, got, g.seen.Load())
			}
		})
	}
}

// TestProxyTableBeforeTheChannels: channels that start by themselves as soon
// as a server has them go through the healthy proxy from the first one on,
// also when the provider got its group a moment ago, and also where the group
// may read directly.
func TestProxyTableBeforeTheChannels(t *testing.T) {
	for _, connected := range []bool{false, true} {
		t.Run(fmt.Sprintf("server connected first: %v", connected), func(t *testing.T) {
			g := newProxyRig(t, srcproxy.KindHTTP, 0, true)
			if connected {
				l := g.addServer("order")
				waitUntil(t, "connected", 10*time.Second, func() bool { return g.servers()[l.id].Connected })
			}
			var ch int64
			for i := range 8 {
				ch = g.channel(i, `{"keep_running":true}`)
			}
			g.message(ch)
			if !connected {
				g.addServer("order")
			}
			waitUntil(t, "eight channels", 20*time.Second, func() bool { return g.seen.Load() >= 8 })
			time.Sleep(time.Second)
			if seen, through := g.seen.Load(), g.proxy.Through.Load(); seen != through {
				t.Fatalf("the source saw %d connections, %d of them through the proxy", seen, through)
			}
		})
	}
}

// TestProxyLimitCountsEveryServer: what a server that is cut off reads on
// counts for a while, and so do the running channels of an agent that knows
// no routes; a proxy is not lent out a second time meanwhile.
func TestProxyLimitCountsEveryServer(t *testing.T) {
	now := time.Now()
	id := func(n int64) *int64 { return &n }
	set := &proxyset.Set{Proxies: map[int64]proxyset.Entry{1: {Proxy: srcproxy.Proxy{ID: 1, Kind: srcproxy.KindHTTP, Addr: "p.example:3128"}, Usable: true, Max: 3}}}
	via := set.Route(id(1), nil)
	routes := func(open int) uplink.Report {
		return uplink.Report{Protocol: viaProtocol, SourceProxies: &uplink.SourceProxyReport{States: []srcproxy.State{{ID: 1, Open: open}}}}
	}
	newEngine := func() *Engine {
		src := uplink.Source{URL: "http://a.example/1.ts", Via: via, Proxy: set.Single(via)}
		return &Engine{srcSet: set, srcVia: map[string][]int64{"c1": {1}, "c2": {1}}, orders: map[string][]uint32{"c1": {1, 2, 3}, "c2": {1, 2, 3}},
			servers: map[uint32]Server{1: {ID: 1, Status: StatusActive}, 2: {ID: 2, Status: StatusActive}, 3: {ID: 3, Status: StatusActive}},
			chanSrc: map[string][]uplink.Source{"c1": {src}, "c2": {src}}, chanRows: map[string][]int{"c1": {0}, "c2": {0}}, chanFirst: map[string]chanSources{},
			live: map[uint32]*lbLive{1: {connected: true, repAt: now, rep: routes(0)}}}
	}
	grants := func(e *Engine) (n int) {
		for {
			if _, err := e.onSourceProxy(1, uplink.SourceProxyRequest{IDs: []int64{1}}); err != nil {
				return n
			}
			n++
		}
	}
	if n := grants(newEngine()); n != 3 {
		t.Fatalf("alone: %d of 3 connections", n)
	}
	e := newEngine()
	e.live[2] = &lbLive{repAt: now.Add(-slotGone / 2), rep: routes(2)} // cut off
	if n := grants(e); n != 1 {
		t.Fatalf("beside a server that is cut off and reads two sources: %d connections", n)
	}
	e = newEngine()
	e.live[2] = &lbLive{repAt: now.Add(-slotGone - time.Second), rep: routes(2)}
	if n := grants(e); n != 3 {
		t.Fatalf("beside a server that is long gone: %d connections", n)
	}
	e = newEngine()
	e.live[3] = &lbLive{connected: true, repAt: now, rep: uplink.Report{Protocol: viaProtocol - 1, ChannelStates: []uplink.ChannelState{{ID: "c1", State: uplink.ChannelRunning}, {ID: "c2", State: uplink.ChannelDown}}}}
	if n := grants(e); n != 2 {
		t.Fatalf("beside an older agent that reads one source: %d connections", n)
	}
	if on := e.SourceProxyStates()[1]; len(on) != 1 || on[0].Server != 3 || on[0].Open != 1 { // server 1 only holds a part
		t.Fatalf("what the page shows of it: %+v", on)
	}
	if _, err := e.onSourceProxy(3, uplink.SourceProxyRequest{IDs: []int64{1}}); err == nil {
		t.Fatal("an agent without routes was given a connection")
	}
}

// grantEngine is an engine with one proxy of limit max and servers 1 to n
// connected, each with what it has open.
func grantEngine(max int, own *srcproxy.Pool, open ...int) *Engine {
	now := time.Now()
	id := int64(1)
	set := &proxyset.Set{Proxies: map[int64]proxyset.Entry{1: {Proxy: srcproxy.Proxy{ID: 1, Kind: srcproxy.KindHTTP, Addr: "p.example:3128"}, Usable: true, Max: max}}}
	e := &Engine{o: Options{OwnProxies: own}, hub: &uplink.Hub{}, srcSet: set, srcVia: map[string][]int64{"c1": set.Route(&id, nil).Proxies}, orders: map[string][]uint32{},
		servers: map[uint32]Server{}, live: map[uint32]*lbLive{}, poolSince: now.Add(-time.Hour)}
	for i, n := range open {
		s := uint32(i + 1)
		e.orders["c1"] = append(e.orders["c1"], s)
		e.servers[s] = Server{ID: s, Status: StatusActive, CertFP: "x"}
		e.live[s] = &lbLive{connected: true, repAt: now, rep: uplink.Report{Protocol: viaProtocol, SourceProxies: &uplink.SourceProxyReport{States: []srcproxy.State{{ID: 1, Open: n}}}}}
	}
	return e
}

// A server that still goes by a larger part than the one on its way to it, and
// uses all of it, gets one more than that and not one more than the new part.
func TestGrantAboveWhatTheServerHolds(t *testing.T) {
	e := grantEngine(10, nil, 1)
	e.live[1].srcCaps = map[int64]srcCap{1: {n: 1, hi: 3, at: time.Now()}}
	if g, err := e.onSourceProxy(1, uplink.SourceProxyRequest{IDs: []int64{1}}); err != nil || g.Conns != 4 {
		t.Fatalf("%+v, %v", g, err)
	}
}

// A server may still use the part it got before Main started anew. It counts
// until a report says that the server goes by its new one.
func TestPartFromBeforeMainsStart(t *testing.T) {
	e := grantEngine(2, nil, 1, 0)
	part := &e.live[1].rep.SourceProxies.States[0]
	part.Conns = 2
	ask := func() error {
		_, err := e.onSourceProxy(2, uplink.SourceProxyRequest{IDs: []int64{1}})
		return err
	}
	if ask() == nil {
		t.Fatal("given out, and server 1 may open it without asking")
	}
	e.sourceProxyTick(time.Now())
	if c := e.live[1].srcCaps[1]; c.n != 1 || c.hi != 2 {
		t.Fatalf("its new part: %+v", c)
	}
	if ask() == nil {
		t.Fatal("given out before server 1 said that it goes by its new part")
	}
	part.Conns = 1
	e.live[1].repAt = time.Now().Add(reportLag + time.Second)
	if err := ask(); err != nil {
		t.Fatalf("after its report: %v", err)
	}
}

// After a start of Main a connection is given out once every server has said
// what it holds; one that stays away is waited for a short while.
func TestNoGrantBeforeEveryServerWasHeard(t *testing.T) {
	ask := func(e *Engine) error {
		_, err := e.onSourceProxy(1, uplink.SourceProxyRequest{IDs: []int64{1}})
		return err
	}
	e := grantEngine(1, nil, 0, 0)
	heard := e.live[2]
	e.poolSince = time.Now().Add(-time.Second)
	delete(e.live, 2)
	if ask(e) == nil {
		t.Fatal("given out while a server was not heard yet")
	}
	e.live[2] = heard
	if err := ask(e); err != nil {
		t.Fatalf("every server was heard: %v", err)
	}
	e = grantEngine(1, nil, 0, 0)
	e.poolSince = time.Now().Add(-reportFresh - time.Second)
	delete(e.live, 2)
	if err := ask(e); err != nil {
		t.Fatalf("a server that stays away: %v", err)
	}
	e = grantEngine(1, nil, 0, 0)
	e.poolSince = time.Now().Add(-time.Second)
	e.servers[2] = Server{ID: 2, Status: StatusActive} // was never set up
	delete(e.live, 2)
	if err := ask(e); err != nil {
		t.Fatalf("beside a server that was never set up: %v", err)
	}
}

// Channels with the same proxies share one list, and every server needs the
// proxies of each list its channels have.
func TestProxyNeedByList(t *testing.T) {
	src := func(ids ...int64) uplink.Source { return uplink.Source{Via: &srcproxy.Route{Proxies: ids}} }
	e := grantEngine(0, nil, 0, 0)
	e.srcVia = viaChannels([]uplink.Channel{{ID: "a", Sources: []uplink.Source{src(1, 2), src(2)}}, {ID: "b", Sources: []uplink.Source{{}, src(1, 2)}},
		{ID: "c", Sources: []uplink.Source{src(1), src(3)}}, {ID: "d", Sources: []uplink.Source{{}}}})
	if len(e.srcVia) != 3 || &e.srcVia["a"][0] != &e.srcVia["b"][0] || fmt.Sprint(e.srcVia["a"]) != "[1 2]" {
		t.Fatalf("lists: %v", e.srcVia)
	}
	e.orders = map[string][]uint32{"a": {1}, "b": {1, 2}, "c": {2}, "d": {1}}
	if got := fmt.Sprint(e.sourceProxyNeed()); got != "map[1:map[1:true 2:true] 2:map[1:true 2:true 3:true]]" {
		t.Fatalf("need: %s", got)
	}
}

// The panel's own start and a server ask for the last connection at the same
// time, while the engine shares out: one of them gets it.
func TestLastConnectionForThePanelOrAServer(t *testing.T) {
	route := srcproxy.Route{Proxies: []int64{1}, Table: []srcproxy.Proxy{{ID: 1, Kind: srcproxy.KindHTTP, Addr: "p.example:3128"}}}
	both, none := 0, 0
	for range 3000 {
		own := srcproxy.NewPool()
		e := grantEngine(1, own, 0)
		e.shareOwnProxies()
		e.sourceProxyTick(time.Now())
		var wg sync.WaitGroup
		var l *srcproxy.Lease
		var err error
		wg.Add(1)
		go func() {
			defer wg.Done()
			l, _ = own.Start(route, "", "http://a.example/1.ts").Next(context.Background())
		}()
		for range 3 {
			e.sourceProxyTick(time.Now())
			if _, err = e.onSourceProxy(1, uplink.SourceProxyRequest{IDs: []int64{1}}); err == nil {
				break
			}
		}
		wg.Wait()
		switch {
		case l != nil && err == nil:
			both++
		case l == nil && err != nil:
			none++
		}
	}
	if both > 0 || none > 0 {
		t.Fatalf("of 3000 times both got it %d times, nobody %d times", both, none)
	}
}
