package source

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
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
	key  string // the channel ("": c1)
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

// product gives the reader the time limits it has in the agent.
func (g *rig) product() *rig {
	d := NewReader()
	g.rd.ConnectTimeout = d.ConnectTimeout
	tr, dt := g.rd.Client.Transport.(*http.Transport), d.Client.Transport.(*http.Transport)
	tr.ResponseHeaderTimeout, tr.TLSHandshakeTimeout = dt.ResponseHeaderTimeout, dt.TLSHandshakeTimeout
	return g
}

// refused is for how many source addresses a proxy is passed over.
func (g *rig) refused(id int64) int {
	for _, s := range g.pool.States() {
		if s.ID == id {
			return s.Refused
		}
	}
	return 0
}

func (g *rig) route(ids ...int64) *srcproxy.Route { return &srcproxy.Route{Group: 1, Proxies: ids} }

// read runs one session for at most d and returns its bytes and its end.
func (g *rig) read(url string, route *srcproxy.Route, d time.Duration) (int, error, time.Duration) {
	var n atomic.Int64
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	began := time.Now()
	err := g.rd.Run(ctx, Spec{URL: url, Route: route, RouteKey: cmp.Or(g.key, "c1")}, func() time.Duration { return 2 * time.Second }, func(b []byte) {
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
// carries the start, and the failed one is set aside (the one that refuses
// this source is passed over for it).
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
				if mode == proxytest.Refuses {
					if aside, _ := g.aside(1); aside || g.refused(1) != 1 {
						t.Fatalf("%s secure=%v: a proxy that refuses one source: aside %v, %+v", kind, secure, aside, g.pool.States())
					}
				} else if aside, got := g.aside(1); !aside || got != why {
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

// A proxy that accepts and never answers, with the product's own time limits:
// the first start goes through the next proxy after three seconds, and the
// silent one is set aside, so the second start is as quick as ever.
func TestSilentProxy(t *testing.T) {
	for _, kind := range []string{"http", "https", "socks5"} {
		for _, secure := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s secure=%v", kind, secure), func(t *testing.T) {
				t.Parallel()
				src := tsSource(t, secure)
				g := newRig(t, src, kind, kind).product()
				g.all[0].Set(proxytest.Silent)
				n, err, took := g.read(src.URL, g.route(1, 2), 12*time.Second)
				if n == 0 || KindOf(err) != KindStopped || took > 4500*time.Millisecond {
					t.Fatalf("%d bytes, %v after %v", n, err, took)
				}
				if aside, why := g.aside(1); !aside || why != srcproxy.WhySilent {
					t.Fatalf("the silent proxy: aside %v, %q", aside, why)
				}
				n, _, again := g.read(src.URL, g.route(1, 2), 12*time.Second)
				if n == 0 || again > time.Second {
					t.Fatalf("the second start: %d bytes after %v", n, again)
				}
				t.Logf("first start %v, second %v", took.Round(10*time.Millisecond), again.Round(10*time.Millisecond))
			})
		}
	}
	t.Run("alone", func(t *testing.T) { // without another one it is found out all the same
		t.Parallel()
		src := tsSource(t, false)
		g := newRig(t, src, "http").product()
		g.all[0].Set(proxytest.Silent)
		if _, err, took := g.read(src.URL, g.route(1), 12*time.Second); KindOf(err) != KindTransient || took > 4*time.Second {
			t.Fatalf("%v after %v", err, took)
		}
	})
}

// A source that takes its time through a healthy proxy is waited for as long
// as without one, and the proxy is neither set aside nor passed over, also
// when it allows one connection only and turns the sign of life away.
func TestSlowSourceThroughAHealthyProxy(t *testing.T) {
	inner := tstest.Serve(&tstest.Gen{}, -1, 2*time.Millisecond)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(4 * time.Second)
		inner(w, r)
	}))
	t.Cleanup(src.Close)
	for _, kind := range []string{"http", "https", "socks5"} {
		for _, most := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s most=%d", kind, most), func(t *testing.T) {
				t.Parallel()
				g := newRig(t, src, kind, kind).product()
				g.all[0].Most(most)
				n, err, took := g.read(src.URL, g.route(1, 2), 12*time.Second)
				if n == 0 || KindOf(err) != KindStopped || took > 5500*time.Millisecond {
					t.Fatalf("%d bytes, %v after %v", n, err, took)
				}
				if aside, _ := g.aside(1); aside || g.refused(1) != 0 || g.all[1].Conns.Load() != 0 {
					t.Fatalf("the proxy was blamed for a slow source: %+v", g.pool.States())
				}
			})
		}
	}
}

// A proxy that works but never gets an answer from this source: the first
// start moves on after the source's own time, the next ones at once, and the
// proxy goes on carrying everybody else.
func TestProxyThatDoesNotReachTheSource(t *testing.T) {
	for _, kind := range []string{"http", "socks5"} {
		for _, secure := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s secure=%v", kind, secure), func(t *testing.T) {
				t.Parallel()
				src := tsSource(t, secure)
				g := newRig(t, src, kind, kind).product()
				g.all[0].Set(proxytest.Stuck)
				n, err, took := g.read(src.URL, g.route(1, 2), 14*time.Second)
				if n == 0 || KindOf(err) != KindStopped || took > 6500*time.Millisecond {
					t.Fatalf("%d bytes, %v after %v", n, err, took)
				}
				if aside, _ := g.aside(1); aside || g.refused(1) != 1 {
					t.Fatalf("states %+v", g.pool.States())
				}
				if n, _, took := g.read(src.URL, g.route(1, 2), 12*time.Second); n == 0 || took > time.Second {
					t.Fatalf("the next start: %d bytes after %v", n, took)
				}
				g.all[0].Set(proxytest.Works)
				other := tsSource(t, false)
				g.key = "c2"
				before := g.all[0].Through.Load()
				if n, _, _ := g.read(other.URL, g.route(1, 2), 3*time.Second); n == 0 || g.all[0].Through.Load() != before+1 {
					t.Fatal("another source does not go through the first proxy any more")
				}
			})
		}
	}
}

// One channel at an address the proxies refuse: the others go on through
// them, and nothing is read directly although the group allows it.
func TestRefusedChannelHarmsNoOther(t *testing.T) {
	for _, kind := range []string{"http", "socks5"} {
		src := tsSource(t, true)
		u, _ := url.Parse(src.URL)
		g := newRig(t, src, kind, kind)
		g.all[0].Only(u.Host)
		g.all[1].Only(u.Host)
		r := g.route(1, 2)
		r.Direct = true
		other := tsSource(t, true)
		g.rd.Client.Transport.(*http.Transport).TLSClientConfig.RootCAs.AddCert(other.Certificate())
		if n, err, _ := g.read(other.URL, r, 3*time.Second); n != 0 || KindOf(err) != KindTransient {
			t.Fatalf("%s: the refused channel: %d bytes, %v", kind, n, err)
		}
		for i := 0; i < 3; i++ {
			if n, _, _ := g.read(src.URL, r, 3*time.Second); n == 0 || g.all[0].Through.Load() != int32(i+1) {
				t.Fatalf("%s: another channel went past the first proxy: %d bytes, %d through it", kind, n, g.all[0].Through.Load())
			}
		}
	}
}

// A station that answers "ICY 200 OK" plays through every kind of proxy.
func TestOlderRadioServerThroughProxies(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	frame := make([]byte, 417) // MPEG-1 layer III, 128 kbit/s, 44.1 kHz
	copy(frame, []byte{0xFF, 0xFB, 0x90, 0x00})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				if _, err := http.ReadRequest(bufio.NewReader(c)); err != nil {
					return
				}
				_, _ = c.Write([]byte("ICY 200 OK\r\nContent-Type: audio/mpeg\r\n\r\n"))
				for i := 0; i < 1500; i++ {
					if _, err := c.Write(frame); err != nil {
						return
					}
					time.Sleep(time.Millisecond)
				}
			}()
		}
	}()
	for _, kind := range []string{"http", "https", "socks5"} {
		g := newRig(t, nil, kind)
		if n, err, _ := g.read("http://"+ln.Addr().String()+"/one", g.route(1), 5*time.Second); n == 0 {
			t.Fatalf("through %s: %v", kind, err)
		}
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

// A DASH source goes through the proxy with all it asks for, also when only
// the answer says that it is a manifest. A time server that its manifest names
// and the proxy does not go to costs the stream nothing, and is not asked
// directly.
func TestDASHThroughProxies(t *testing.T) {
	var clockAsked atomic.Int32
	clock := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { clockAsked.Add(1) }))
	t.Cleanup(clock.Close)
	for _, kind := range []string{"http", "https", "socks5"} {
		for _, file := range []string{"manifest.mpd", "live"} {
			t.Run(kind+" "+file, func(t *testing.T) {
				t.Parallel()
				d := &tstest.DASH{}
				var mu sync.Mutex
				from := map[string]bool{}
				src := dashServer(t, d, func(next http.Handler) http.Handler {
					return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						mu.Lock()
						from[r.RemoteAddr] = true
						mu.Unlock()
						if !strings.HasSuffix(r.URL.Path, "/"+file) {
							next.ServeHTTP(w, r)
							return
						}
						body := d.Manifest("number")
						i := strings.Index(body, "<UTCTiming")
						w.Header().Set("Content-Type", "application/dash+xml")
						_, _ = io.WriteString(w, body[:i]+`<UTCTiming schemeIdUri="urn:mpeg:dash:utc:http-xsdate:2014" value="`+clock.URL+`/now"/>`+body[i:])
					})
				})
				g := newRig(t, src, kind, kind)
				g.all[0].Only(strings.TrimPrefix(src.URL, "http://"))
				route := g.route(1, 2)
				route.Direct = true
				p := playDASH(t, g.rd, Spec{URL: src.URL + "/dash/number/1/" + file, Route: route, RouteKey: "c1"}, 4*time.Second)
				if KindOf(p.err) != KindStopped || len(p.video) == 0 {
					t.Fatalf("%d pictures, %v", len(p.video), p.err)
				}
				mu.Lock()
				defer mu.Unlock()
				for addr := range from {
					if !g.all[0].Carried(addr) {
						t.Fatalf("a connection from %s did not come through the proxy", addr)
					}
				}
				if aside, _ := g.aside(1); aside || g.refused(1) != 0 || g.all[1].Conns.Load() != 0 {
					t.Fatalf("states %+v", g.pool.States())
				}
			})
		}
	}
	t.Cleanup(func() {
		if n := clockAsked.Load(); n != 0 {
			t.Errorf("the time server was asked %d times past the proxy", n)
		}
	})
}
