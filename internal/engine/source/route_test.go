package source

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy/proxytest"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// rig is a reader with a pool of stand-in proxies.
type rig struct {
	rd   *Reader
	pool *srcproxy.Pool
	all  []*proxytest.Proxy
}

func newRig(t *testing.T, source *httptest.Server, kinds ...string) *rig {
	t.Helper()
	g := &rig{rd: NewReader(), pool: srcproxy.NewPool()}
	g.rd.Proxies = g.pool
	g.rd.ConnectTimeout = time.Second
	tr := g.rd.Client.Transport.(*http.Transport)
	tr.ResponseHeaderTimeout, tr.TLSHandshakeTimeout = time.Second, time.Second
	roots := x509.NewCertPool()
	if source != nil && source.TLS != nil {
		roots.AddCert(source.Certificate())
		tr.TLSClientConfig = &tls.Config{RootCAs: roots}
	}
	var table []srcproxy.Proxy
	for i, k := range kinds {
		p := proxytest.Start(t, k)
		if k == "https" {
			roots.AddCert(p.Cert)
		}
		g.all = append(g.all, p)
		table = append(table, srcproxy.Proxy{ID: int64(i + 1), Kind: k, Addr: p.Addr})
	}
	g.rd.ProxyTLS = &tls.Config{RootCAs: roots}
	g.pool.SetTable(table, nil)
	return g
}

func (g *rig) route(ids ...int64) *srcproxy.Route { return &srcproxy.Route{Group: 1, Proxies: ids} }

// read runs one session for at most d and returns its bytes and its end.
func (g *rig) read(url string, route *srcproxy.Route, d time.Duration) (int, error, time.Duration) {
	var n atomic.Int64
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	began := time.Now()
	err := g.rd.Run(ctx, Spec{URL: url, Route: route, RouteKey: "c1"}, func() time.Duration { return 2 * time.Second }, func(b []byte) {
		n.Add(int64(len(b)))
		if n.Load() > 40_000 {
			cancel() // enough to know it plays
		}
		PutBatch(b)
	})
	return int(n.Load()), err, time.Since(began)
}

func (g *rig) aside(id int64) (bool, string) {
	for _, s := range g.pool.States() {
		if s.ID == id {
			return s.Aside, s.Why
		}
	}
	return false, ""
}

func tsSource(t *testing.T, secure bool) *httptest.Server {
	t.Helper()
	h := tstest.Serve(&tstest.Gen{}, -1, 2*time.Millisecond)
	var s *httptest.Server
	if secure {
		s = httptest.NewTLSServer(h)
	} else {
		s = httptest.NewServer(h)
	}
	t.Cleanup(s.Close)
	return s
}

// Every kind of proxy carries a source over HTTP and over HTTPS, with and
// without a login, and a healthy start costs no more than it must: one
// connection to the proxy, and only the turns its protocol needs before the
// source's bytes flow.
func TestSourceThroughEveryKindOfProxy(t *testing.T) {
	for _, c := range []struct {
		kind          string
		secure, login bool
		turns         int32
	}{
		{"http", false, false, 1}, // the request itself
		{"http", true, true, 1},   // CONNECT, with the login at once
		{"https", false, true, 1},
		{"https", true, false, 1},
		{"socks5", false, false, 2}, // greeting, connect
		{"socks5", true, true, 3},   // greeting, login, connect
	} {
		src := tsSource(t, c.secure)
		g := newRig(t, src, c.kind)
		p := g.all[0]
		if c.login {
			p.User, p.Pass = "operator", "s3cret"
			g.pool.SetTable([]srcproxy.Proxy{{ID: 1, Kind: c.kind, Addr: p.Addr, User: "operator", Pass: "s3cret"}}, nil)
		}
		n, err, took := g.read(src.URL, g.route(1), 3*time.Second)
		if n == 0 || KindOf(err) != KindStopped {
			t.Fatalf("%s secure=%v: %d bytes, %v", c.kind, c.secure, n, err)
		}
		if conns, turns := p.Conns.Load(), p.Turns.Load(); conns != 1 || turns != c.turns || p.Through.Load() != 1 {
			t.Fatalf("%s secure=%v login=%v: %d connections and %d turns to the proxy, want 1 and %d", c.kind, c.secure, c.login, conns, turns, c.turns)
		}
		if took > 2*time.Second {
			t.Fatalf("%s: the start took %v", c.kind, took)
		}
		var e *Error
		if !errors.As(err, &e) || !e.ProxyAnswered || e.ProxyFault != srcproxy.FaultNone {
			t.Fatalf("%s: the session does not say that its proxy answered: %+v", c.kind, e)
		}
	}
}

// A proxy that refuses the login (407), one that refuses to connect, and
// one that is gone are passed over at once: the next one of the group
// carries the start, and the failed one is set aside.
func TestProxyFaultFailsOverAtOnce(t *testing.T) {
	for _, kind := range []string{"http", "https", "socks5"} {
		for _, secure := range []bool{false, true} {
			for mode, why := range map[int]string{proxytest.NoLogin: srcproxy.WhyLogin, proxytest.Refuses: srcproxy.WhyRefused, -1: srcproxy.WhyUnreachable} {
				if mode == proxytest.Refuses && kind != "socks5" && !secure {
					continue // a plain request an HTTP proxy answers with 403 looks like the source's own 403
				}
				src := tsSource(t, secure)
				g := newRig(t, src, kind, kind)
				if mode < 0 {
					g.all[0].Stop()
				} else {
					g.all[0].Set(mode)
				}
				n, err, took := g.read(src.URL, g.route(1, 2), 3*time.Second)
				if n == 0 || KindOf(err) != KindStopped {
					t.Fatalf("%s secure=%v mode %d: %d bytes, %v", kind, secure, mode, n, err)
				}
				if took > time.Second {
					t.Fatalf("%s mode %d: the next proxy was not used at once: %v", kind, mode, took)
				}
				if aside, got := g.aside(1); !aside || got != why {
					t.Fatalf("%s secure=%v mode %d: set aside %v for %q, want %q", kind, secure, mode, aside, got, why)
				}
				if aside, _ := g.aside(2); aside || g.all[1].Through.Load() != 1 {
					t.Fatalf("%s mode %d: the second proxy did not carry it", kind, mode)
				}
				// the next start does not try the failed one again
				before := g.all[0].Conns.Load()
				if n, _, _ := g.read(src.URL, g.route(1, 2), 3*time.Second); n == 0 || g.all[0].Conns.Load() != before {
					t.Fatalf("%s mode %d: a proxy set aside was tried again", kind, mode)
				}
			}
		}
	}
}

// What the source answers is not the proxy's fault: nothing is set aside
// and no other proxy is tried.
func TestSourceStatusIsNotTheProxysFault(t *testing.T) {
	for _, status := range []int{404, 403, 500, 401} {
		for _, kind := range []string{"http", "socks5"} {
			for _, secure := range []bool{false, true} {
				h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
				var src *httptest.Server
				if secure {
					src = httptest.NewTLSServer(h)
				} else {
					src = httptest.NewServer(h)
				}
				g := newRig(t, src, kind, kind)
				_, err, _ := g.read(src.URL, g.route(1, 2), 3*time.Second)
				src.Close()
				var e *Error
				if !errors.As(err, &e) || e.Status != status || e.ProxyFault != srcproxy.FaultNone || !e.ProxyAnswered {
					t.Fatalf("%s %d: %+v", kind, status, e)
				}
				if aside, _ := g.aside(1); aside || g.all[1].Conns.Load() != 0 {
					t.Fatalf("%s secure=%v: a %d of the source set the proxy aside or went to the next one", kind, secure, status)
				}
			}
		}
	}
	// a source that is not there at all, through a tunnel: the proxy says
	// so, and nobody can tell from here. The next one is tried once; as it
	// gets no answer either, none is set aside
	g := newRig(t, nil, "socks5", "http", "http")
	_, err, _ := g.read("https://127.0.0.1:1/x.ts", g.route(1, 2, 3), 3*time.Second)
	if KindOf(err) != KindTransient {
		t.Fatalf("a dead source: %v", err)
	}
	for id := int64(1); id <= 3; id++ {
		if aside, _ := g.aside(id); aside {
			t.Fatalf("proxy %d was set aside for a source that is down", id)
		}
	}
	if g.all[2].Conns.Load() != 0 {
		t.Fatal("a third proxy was tried for a source two proxies could not reach")
	}
}

// A proxy that accepts and never answers costs the start its connect time
// at most: the next one carries it, and as that one got an answer the
// silent one is set aside.
func TestSilentProxy(t *testing.T) {
	for _, kind := range []string{"http", "https", "socks5"} {
		for _, secure := range []bool{false, true} {
			src := tsSource(t, secure)
			g := newRig(t, src, kind, kind)
			g.all[0].Set(proxytest.Silent)
			n, err, took := g.read(src.URL, g.route(1, 2), 6*time.Second)
			if n == 0 || KindOf(err) != KindStopped {
				t.Fatalf("%s secure=%v: %d bytes, %v after %v", kind, secure, n, err, took)
			}
			if took > 4*time.Second {
				t.Fatalf("%s secure=%v: the start took %v", kind, secure, took)
			}
			if aside, why := g.aside(1); !aside || (why != srcproxy.WhyNoAnswer && why != srcproxy.WhySilent) {
				t.Fatalf("%s secure=%v: the silent proxy: aside %v, %q", kind, secure, aside, why)
			}
		}
	}
	// alone it is not set aside by a silence that the source may have caused
	src := tsSource(t, false)
	g := newRig(t, src, "http")
	g.all[0].Set(proxytest.Silent)
	if _, err, took := g.read(src.URL, g.route(1), 6*time.Second); KindOf(err) != KindTransient || took > 3*time.Second {
		t.Fatalf("a single silent proxy: %v after %v", err, took)
	}
}

// A proxy that breaks in the middle ends the session like a source that
// broke; nothing hangs. Broken once it is not set aside, and the channel's
// next start goes through it again. When it is gone for good, the next
// start goes through the next proxy at once.
func TestProxyBreaksInTheMiddle(t *testing.T) {
	for _, kind := range []string{"http", "socks5"} {
		src := tsSource(t, false)
		g := newRig(t, src, kind, kind)
		g.all[0].BreakAfter(10_000)
		n, err, took := g.read(src.URL, g.route(1, 2), 5*time.Second)
		if KindOf(err) != KindTransient || n == 0 || took > 3*time.Second {
			t.Fatalf("%s: %d bytes, %v after %v", kind, n, err, took)
		}
		if aside, _ := g.aside(1); aside || g.all[1].Conns.Load() != 0 {
			t.Fatalf("%s: one break set the proxy aside or moved the session", kind)
		}
		g.all[0].BreakAfter(0)
		if n, err, _ := g.read(src.URL, g.route(1, 2), 3*time.Second); n == 0 || KindOf(err) != KindStopped || g.all[0].Through.Load() != 2 {
			t.Fatalf("%s: the next start: %d bytes, %v", kind, n, err)
		}

		// gone while a session plays
		done := make(chan error, 1)
		var got atomic.Int64
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		go func() {
			done <- g.rd.Run(ctx, Spec{URL: src.URL, Route: g.route(1, 2), RouteKey: "c1"}, func() time.Duration { return 2 * time.Second },
				func(b []byte) { got.Add(int64(len(b))); PutBatch(b) })
		}()
		for i := 0; got.Load() == 0 && i < 300; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		g.all[0].Stop()
		select {
		case err := <-done:
			if KindOf(err) != KindTransient {
				t.Fatalf("%s: a proxy that went away: %v", kind, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the session hangs on a proxy that went away", kind)
		}
		cancel()
		n, err, took = g.read(src.URL, g.route(1, 2), 3*time.Second)
		if n == 0 || KindOf(err) != KindStopped || took > time.Second || g.all[1].Through.Load() != 1 {
			t.Fatalf("%s: after the proxy went away: %d bytes, %v after %v", kind, n, err, took)
		}
		if aside, why := g.aside(1); !aside || why != srcproxy.WhyUnreachable {
			t.Fatalf("%s: the proxy that went away: aside %v, %q", kind, aside, why)
		}
	}
}

// Without a proxy that can be used a source is not read directly, unless
// the group says so; then it is, at once.
func TestNeverDirectlyUnlessAllowed(t *testing.T) {
	var hits atomic.Int32
	inner := tstest.Serve(&tstest.Gen{}, -1, 2*time.Millisecond)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); inner(w, r) }))
	defer src.Close()

	g := newRig(t, src, "http", "socks5")
	g.all[0].Stop()
	g.all[1].Stop()
	if n, err, _ := g.read(src.URL, g.route(1, 2), 3*time.Second); n != 0 || KindOf(err) != KindTransient || hits.Load() != 0 {
		t.Fatalf("both proxies gone: %d bytes, %v, %d requests at the source", n, err, hits.Load())
	}
	// all set aside: the one set aside the longest is tried, nothing else
	if n, _, _ := g.read(src.URL, g.route(1, 2), 3*time.Second); n != 0 || hits.Load() != 0 {
		t.Fatal("read past the proxies")
	}
	// a route whose proxies this process does not know, and a reader without a pool
	if n, err, _ := g.read(src.URL, g.route(7), time.Second); n != 0 || !errors.Is(err, srcproxy.ErrNoProxy) || hits.Load() != 0 {
		t.Fatalf("unknown proxies: %v", err)
	}
	g.rd.Proxies = nil
	if n, err, _ := g.read(src.URL, g.route(1), time.Second); n != 0 || KindOf(err) != KindTransient || hits.Load() != 0 {
		t.Fatalf("no pool: %v", err)
	}
	g.rd.Proxies = g.pool

	direct := &srcproxy.Route{Group: 1, Proxies: []int64{1, 2}, Direct: true}
	n, err, took := g.read(src.URL, direct, 3*time.Second)
	if n == 0 || KindOf(err) != KindStopped || hits.Load() != 1 || took > time.Second {
		t.Fatalf("the direct way: %d bytes, %v after %v", n, err, took)
	}
	var e *Error
	if errors.As(err, &e); e.ProxyAnswered {
		t.Fatal("a direct session says a proxy answered")
	}
}

// An HLS session goes through one proxy with all of it, and ends at once
// when that proxy fails.
func TestHLSThroughOneProxy(t *testing.T) {
	h := &tstest.HLS{Segs: genSegs(&tstest.Gen{}, 30), Window: 5, Initial: 5, Target: 1, Start: time.Now(), Cookie: true}
	src := httptest.NewServer(h)
	defer src.Close()
	g := newRig(t, src, "http", "socks5")
	g.pool.SetTable([]srcproxy.Proxy{{ID: 1, Kind: "http", Addr: g.all[0].Addr}, {ID: 2, Kind: "socks5", Addr: g.all[1].Addr}}, nil)
	spec := Spec{URL: src.URL + "/redirect.m3u8", Route: &srcproxy.Route{Group: 1, Proxies: []int64{1, 2}, Shared: true}, RouteKey: "c1"}

	var mu sync.Mutex
	got := 0
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- g.rd.Run(ctx, spec, func() time.Duration { return 2500 * time.Millisecond }, func(b []byte) {
			mu.Lock()
			got += len(b)
			mu.Unlock()
			PutBatch(b)
		})
	}()
	time.Sleep(2500 * time.Millisecond)
	used, other := g.all[0], g.all[1]
	if used.Through.Load() == 0 {
		used, other = other, used
	}
	mu.Lock()
	n := got
	mu.Unlock()
	if n == 0 || other.Conns.Load() != 0 || h.Hits("/redirect.m3u8") < 2 {
		t.Fatalf("%d bytes; the other proxy saw %d connections", n, other.Conns.Load())
	}
	if st := g.pool.States(); len(st) != 1 || st[0].Open != 1 {
		t.Fatalf("one source reads through one proxy: %+v", st)
	}
	used.Stop()
	select {
	case err := <-done:
		if KindOf(err) != KindTransient {
			t.Fatalf("the proxy went away: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("the HLS session goes on without its proxy")
	}
	if other.Conns.Load() != 0 {
		t.Fatal("a running session was moved to another proxy")
	}
	if st := g.pool.States(); len(st) == 0 || !st[0].Aside || st[0].Open != 0 {
		t.Fatalf("the proxy that went away: %+v", st)
	}
}
