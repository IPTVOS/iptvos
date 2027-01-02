package streamlink

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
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
	// the second proxy's limit of 3: the server holds one and gets its part
	// of the two that are free; the panel's own requests get the other
	waitUntil(t, "the limit is shared", 10*time.Second, func() bool {
		_, limits := own.Table()
		return limits[p2] == 1
	})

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
		3: {Proxy: srcproxy.Proxy{ID: 3, Kind: srcproxy.KindHTTP, Addr: "off.example:3128"}},
	}, Groups: map[int64]store.ProxyGroup{
		7: {ID: 7, Mode: "shared", Direct: true, Proxies: []int64{3, 2, 1}},
		8: {ID: 8, Mode: "ordered", Proxies: []int64{3}},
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
