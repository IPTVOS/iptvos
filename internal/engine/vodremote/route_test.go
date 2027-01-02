package vodremote

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy/proxytest"
)

// A title of a provider with a proxy group: the first proxy refuses the
// login, the second one carries the film; the title stays with it, its
// requests reuse their connection, and without a usable proxy nothing is
// read directly.
func TestTitleThroughProxyGroup(t *testing.T) {
	data := film(300_000)
	var hits atomic.Int32
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/f.mp4" {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "f.mp4", time.Time{}, bytes.NewReader(data))
	}))
	defer src.Close()
	bad, good := proxytest.Start(t, "socks5"), proxytest.Start(t, "http")
	bad.Set(proxytest.NoLogin)
	pool := srcproxy.NewPool()
	route := &srcproxy.Route{Group: 3, Proxies: []int64{1, 2}, Table: []srcproxy.Proxy{
		{ID: 1, Kind: "socks5", Addr: bad.Addr, User: "u", Pass: "p"}, {ID: 2, Kind: "http", Addr: good.Addr}}}

	rl := New([]byte("a key"))
	rl.Proxies = pool
	var last atomic.Value
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := rl.Serve(w, r, Request{Source: Source{URL: src.URL + "/f.mp4", Private: true, Route: route}, ID: "m1",
			Link: func(s, ext string) string { return "x" + ext + "?u=" + url.QueryEscape(s) }})
		if err != nil {
			last.Store(err)
			http.Error(w, err.Error(), http.StatusBadGateway)
		}
	}))
	defer s.Close()

	resp, got := get(t, s.URL+"/m1", "")
	if resp.StatusCode != 200 || !bytes.Equal(got, data) {
		t.Fatalf("status %d, %d bytes", resp.StatusCode, len(got))
	}
	if bad.Conns.Load() != 1 || good.Through.Load() != 1 {
		t.Fatalf("proxies: %d tries at the first, %d through the second", bad.Conns.Load(), good.Through.Load())
	}
	st := pool.States()
	if len(st) != 2 || !st[0].Aside || st[0].Why != srcproxy.WhyLogin || st[1].Aside || st[1].Open != 0 {
		t.Fatalf("states %+v", st)
	}
	for i := 0; i < 3; i++ { // the player's next requests: the same proxy, the same connection, no try at the first
		if resp, got := get(t, s.URL+"/m1", "bytes=100-199"); resp.StatusCode != 206 || !bytes.Equal(got, data[100:200]) {
			t.Fatalf("range: %d", resp.StatusCode)
		}
	}
	if bad.Conns.Load() != 1 || good.Conns.Load() != 1 {
		t.Fatalf("after three more requests: %d and %d connections to the proxies", bad.Conns.Load(), good.Conns.Load())
	}

	// the source's own refusal is not the proxy's fault
	gone := &srcproxy.Route{Proxies: []int64{2}, Table: route.Table}
	rl2 := New([]byte("a key"))
	rl2.Proxies = pool
	s2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := rl2.Serve(w, r, Request{Source: Source{URL: src.URL + "/none.mp4", Private: true, Route: gone}, ID: "m2"}); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
		}
	}))
	defer s2.Close()
	if resp, _ := get(t, s2.URL+"/m2", ""); resp.StatusCode != http.StatusBadGateway || pool.States()[1].Aside {
		t.Fatalf("a source's 404: %d, %+v", resp.StatusCode, pool.States())
	}

	// every proxy gone: the film is refused, the source is not asked
	good.Stop()
	before := hits.Load()
	resp, body := get(t, s.URL+"/m1", "")
	if resp.StatusCode != http.StatusBadGateway || hits.Load() != before {
		t.Fatalf("without a proxy: %d, %d requests at the source", resp.StatusCode, hits.Load()-before)
	}
	if strings.Contains(string(body), "u:p") || !strings.Contains(string(body), "proxy") {
		t.Fatalf("the refusal: %q", body)
	}
	// and a relay without a pool reads no routed source
	rl.Proxies = nil
	if resp, _ := get(t, s.URL+"/m1", ""); resp.StatusCode != http.StatusBadGateway || hits.Load() != before {
		t.Fatal("a relay without a pool read the source")
	}
}
