package agent

import (
	"bytes"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// relayFront serves an LB rig's handler over mutual TLS with its link
// certificate, as its play port does for relays and proxies.
func relayFront(t *testing.T, r *lbRig) string {
	t.Helper()
	id := r.lb.id
	r.a.SetRelayIdentity(id.LB, id.TLS, id.CAs)
	srv := httptest.NewUnstartedServer(r.a.Handler())
	srv.TLS = r.a.RelayTLSConfig(nil)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

// TestProxyServer (#191): a viewer reaches a stream server through a proxy
// server; the token is bound to the viewer's address, which the proxy
// passes inside its mutual-TLS link; the stream server's redirect stays on
// the proxy; the header is refused from anyone but a proxy Main named;
// without Main the proxy admits nobody new (K-251).
func TestProxyServer(t *testing.T) {
	m := newTestMain(t)
	stream := newLBRig(t, m, 12, uplink.Policy{})
	proxy := newLBRig(t, m, 13, uplink.Policy{Unreachable: 300 * time.Millisecond})
	other := newLBRig(t, m, 14, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, func() bool { return connected(stream)() && connected(proxy)() && connected(other)() })
	streamTLS := relayFront(t, stream)
	relayFront(t, proxy) // the proxy's link identity
	relayFront(t, other)

	// viewers reach the proxy on ::1, the proxy reaches the stream server
	// from 127.0.0.1: only the passed address lets the token in
	ln6, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("no ::1")
	}
	front := &http.Server{Handler: proxy.a.Handler()}
	go front.Serve(ln6)
	t.Cleanup(func() { front.Close() })
	proxyURL := "http://" + ln6.Addr().String()

	// not told yet: the proxy forwards nothing
	if c := status(t, proxyURL+"/x/12/live/101.ts?t="+m.token(12, 1, testNum, "::1")); c != http.StatusNotFound {
		t.Fatalf("before Main's proxy message: %d", c)
	}
	m.hub.Send(13, uplink.Message{Type: uplink.MsgProxy, Proxy: &uplink.ProxyConfig{Upstreams: []uplink.ProxyUpstream{{LB: 12, Addr: streamTLS}}}})
	waitUntil(t, "proxy settings", 5*time.Second, func() bool { st := proxy.lb.proxy.Load(); return st != nil && st.ups[12] != "" })
	// the stream server does not trust the proxy yet: the header is refused
	if c := status(t, proxyURL+"/x/12/live/101.ts?t="+m.token(12, 2, testNum, "::1")); c != http.StatusForbidden {
		t.Fatalf("an untrusted proxy: %d", c)
	}
	m.hub.Send(12, uplink.Message{Type: uplink.MsgProxy, Proxy: &uplink.ProxyConfig{Peers: []uint32{13}}})
	waitUntil(t, "trusted proxies", 5*time.Second, func() bool { return stream.lb.proxyPeers()[13] })

	// through the proxy: the 302 to the session keeps the /x/12 prefix
	resp, _ := get(t, noRedirect, proxyURL+"/x/12/live/101.ts?t="+m.token(12, 3, testNum, "::1"))
	if resp.StatusCode != http.StatusFound || !strings.HasPrefix(resp.Header.Get("Location"), "/x/12/live/101.ts?s=") {
		t.Fatalf("through the proxy: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	v := play(t, proxyURL+"/x/12/live/101.ts?t="+m.token(12, 4, testNum, "::1"))
	v.stillPlaying(t)
	waitUntil(t, "the viewer's address in the stream server's report", 5*time.Second, func() bool {
		rep, ok := m.lastReport(12)
		for _, s := range rep.Sessions {
			if s.IP == "::1" {
				return ok
			}
		}
		return false
	})
	// a token for another address does not pass the proxy
	if c := status(t, proxyURL+"/x/12/live/101.ts?t="+m.token(12, 5, testNum, "2001:db8::9")); c != http.StatusForbidden {
		t.Fatalf("a token for another address: %d", c)
	}
	// the proxy's report counts the forwards
	waitUntil(t, "proxy report", 5*time.Second, func() bool {
		rep, ok := m.lastReport(13)
		return ok && rep.Proxy != nil && rep.Proxy.Forwarded >= 3 && rep.Proxy.Bytes > 0
	})
	// only viewer routes are forwarded
	if c := status(t, proxyURL+"/x/12/relay/v1/demo.ts"); c != http.StatusNotFound {
		t.Fatalf("a relay through the proxy: %d", c)
	}
	if c := status(t, proxyURL+"/x/99/live/101.ts?t=x"); c != http.StatusNotFound {
		t.Fatalf("a server the proxy does not front: %d", c)
	}

	// a forged header straight to the stream server: refused on its plain
	// port, and over mutual TLS from a server that is no trusted proxy
	if resp, _ := get(t, noRedirect, stream.srv.URL+"/live/101.ts?t="+m.token(12, 6, testNum, "192.0.2.9"), uplink.ViewerHeader, "192.0.2.9"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a forged header: %d", resp.StatusCode)
	}
	oid := other.lb.id
	mtls := &http.Client{Transport: &http.Transport{TLSClientConfig: relayClientTLS(oid.TLS, oid.CAs, 12)},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if resp, _ := get(t, mtls, "https://"+streamTLS+"/live/101.ts?t="+m.token(12, 7, testNum, "192.0.2.9"), uplink.ViewerHeader, "192.0.2.9"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a forged header from another server's link: %d", resp.StatusCode)
	}
	// a viewer's own header to the proxy is replaced by its real address
	if resp, _ := get(t, noRedirect, proxyURL+"/x/12/live/101.ts?t="+m.token(12, 8, testNum, "2001:db8::9"), uplink.ViewerHeader, "2001:db8::9"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a header sent to the proxy: %d", resp.StatusCode)
	}

	// the stream server away: 502, counted per stream server
	streamDown := proxy.lb.proxy.Load().ups[12]
	m.hub.Send(13, uplink.Message{Type: uplink.MsgProxy, Proxy: &uplink.ProxyConfig{Upstreams: []uplink.ProxyUpstream{{LB: 12, Addr: deadAddr(t)}}}})
	waitUntil(t, "new upstream", 5*time.Second, func() bool { return proxy.lb.proxy.Load().ups[12] != streamDown })
	if c := status(t, proxyURL+"/x/12/live/101.ts?t="+m.token(12, 9, testNum, "::1")); c != http.StatusBadGateway {
		t.Fatalf("stream server not reached: %d", c)
	}
	waitUntil(t, "failure reported", 5*time.Second, func() bool {
		rep, _ := m.lastReport(13)
		return rep.Proxy != nil && len(rep.Proxy.Upstreams) == 1 && rep.Proxy.Upstreams[0].Failures >= 1 && rep.Proxy.Upstreams[0].LastError != ""
	})

	// Main away: the proxy admits nobody new (K-251)
	m.hub.Send(13, uplink.Message{Type: uplink.MsgProxy, Proxy: &uplink.ProxyConfig{Upstreams: []uplink.ProxyUpstream{{LB: 12, Addr: streamTLS}}}})
	m.goAway(13)
	waitUntil(t, "proxy sees Main away", 5*time.Second, func() bool { return !proxy.lb.decide().AllowNew })
	if c := status(t, proxyURL+"/x/12/live/101.ts?t="+m.token(12, 10, testNum, "::1")); c != http.StatusServiceUnavailable {
		t.Fatalf("without Main: %d", c)
	}
}

// deadAddr is a local address nothing listens on.
func deadAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a := ln.Addr().String()
	ln.Close()
	return a
}

// proxyPair is a stream server (12) and a proxy (13) that fronts it, the
// stream server trusting the proxy; viewers reach the proxy on ::1.
func proxyPair(t *testing.T) (m *testMain, stream, proxy *lbRig, proxyURL string) {
	t.Helper()
	m = newTestMain(t)
	stream = newLBRig(t, m, 12, uplink.Policy{})
	proxy = newLBRig(t, m, 13, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, func() bool { return connected(stream)() && connected(proxy)() })
	relayFront(t, proxy) // the proxy's link identity
	ln6, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("no ::1")
	}
	front := &http.Server{Handler: proxy.a.Handler()}
	go front.Serve(ln6)
	t.Cleanup(func() { front.Close() })
	m.hub.Send(12, uplink.Message{Type: uplink.MsgProxy, Proxy: &uplink.ProxyConfig{Peers: []uint32{13}}})
	waitUntil(t, "trusted proxies", 5*time.Second, func() bool { return stream.lb.proxyPeers()[13] })
	return m, stream, proxy, "http://" + ln6.Addr().String()
}

// frontAt serves an LB rig over mutual TLS on addr (as relayFront).
func frontAt(t *testing.T, r *lbRig, addr string) {
	t.Helper()
	id := r.lb.id
	r.a.SetRelayIdentity(id.LB, id.TLS, id.CAs)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(r.a.Handler())
	srv.Listener.Close()
	srv.Listener = ln
	srv.TLS = r.a.RelayTLSConfig(nil)
	srv.StartTLS()
	t.Cleanup(srv.Close)
}

func proxyFailures(m *testMain) int {
	rep, ok := m.lastReport(13)
	if !ok || rep.Proxy == nil || len(rep.Proxy.Upstreams) != 1 {
		return -1
	}
	return rep.Proxy.Upstreams[0].Failures
}

// TestProxyRecovers (H1): a stream server the proxy failed to reach three
// times is probed, and once it answers again the count is reset (Main
// uses the proxy for it again) and viewers pass, without a restart; an
// old failure stops counting after the window.
func TestProxyRecovers(t *testing.T) {
	m, stream, proxy, proxyURL := proxyPair(t)
	proxy.lb.fwd.probeEvery.Store(int64(50 * time.Millisecond))
	addr := deadAddr(t)
	m.hub.Send(13, uplink.Message{Type: uplink.MsgProxy, Proxy: &uplink.ProxyConfig{Upstreams: []uplink.ProxyUpstream{{LB: 12, Addr: addr}}}})
	waitUntil(t, "proxy settings", 5*time.Second, func() bool { st := proxy.lb.proxy.Load(); return st != nil && st.ups[12] == addr })
	for i := range 3 {
		if c := status(t, proxyURL+"/x/12/live/101.ts?t="+m.token(12, uint64(20+i), testNum, "::1")); c != http.StatusBadGateway {
			t.Fatalf("down %d: %d", i, c)
		}
	}
	waitUntil(t, "three failures reported", 5*time.Second, func() bool { return proxyFailures(m) >= 3 })
	// the stream server comes back on the same address
	frontAt(t, stream, addr)
	waitUntil(t, "the probe resets the count", 5*time.Second, func() bool { return proxyFailures(m) == 0 })
	resp, _ := get(t, noRedirect, proxyURL+"/x/12/live/101.ts?t="+m.token(12, 30, testNum, "::1"))
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("after recovery: %d", resp.StatusCode)
	}

	// an old failure does not count
	proxy.lb.upResult(12, errors.New("test"))
	proxy.lb.fwd.mu.Lock()
	proxy.lb.fwd.ups[12].lastFail = time.Now().Add(-proxyFailWindow - time.Second)
	proxy.lb.fwd.mu.Unlock()
	if rep := proxy.lb.proxyReport(); rep == nil || rep.Upstreams[0].Failures != 0 {
		t.Fatalf("an old failure counted: %+v", rep)
	}
}

// TestProxyPathClean (L6): a path that is not clean or climbs with ".."
// (also escaped) is not forwarded.
func TestProxyPathClean(t *testing.T) {
	for _, c := range []struct {
		in string
		ok bool
	}{
		{"live/101.ts", true},
		{"live/u/p/101.ts", true},
		{"live/../relay/v1/demo.ts", false},
		{"live//../relay/v1/demo.ts", false},
		{"live/./101.ts", false},
		{"live//101.ts", false},
		{"live/a..b.ts", false},
	} {
		if _, ok := cleanRest(c.in); ok != c.ok {
			t.Errorf("cleanRest(%q) = %v", c.in, ok)
		}
	}
	m, stream, proxy, proxyURL := proxyPair(t)
	streamTLS := relayFront(t, stream)
	m.hub.Send(13, uplink.Message{Type: uplink.MsgProxy, Proxy: &uplink.ProxyConfig{Upstreams: []uplink.ProxyUpstream{{LB: 12, Addr: streamTLS}}}})
	waitUntil(t, "proxy settings", 5*time.Second, func() bool { st := proxy.lb.proxy.Load(); return st != nil && st.ups[12] != "" })
	for _, p := range []string{"/x/12/live/%2f..%2frelay/v1/demo.ts", "/x/12/live/%2F..%2Fvod/queue.json", "/x/12/live%2f..%2f..%2frelay/v1/demo.ts"} {
		if c := status(t, proxyURL+p); c != http.StatusNotFound && c != http.StatusMovedPermanently {
			t.Fatalf("%s: %d", p, c)
		}
	}
	if n := proxy.lb.fwd.forwarded.Load(); n != 0 {
		t.Fatalf("forwarded %d", n)
	}
}

// TestProxyDrain (L9): a draining proxy takes no new viewers on /x/, and
// its viewers in flight count for WaitDrained.
func TestProxyDrain(t *testing.T) {
	m, stream, proxy, proxyURL := proxyPair(t)
	streamTLS := relayFront(t, stream)
	m.hub.Send(13, uplink.Message{Type: uplink.MsgProxy, Proxy: &uplink.ProxyConfig{Upstreams: []uplink.ProxyUpstream{{LB: 12, Addr: streamTLS}}}})
	waitUntil(t, "proxy settings", 5*time.Second, func() bool { st := proxy.lb.proxy.Load(); return st != nil && st.ups[12] != "" })
	if n := proxy.a.Viewers(); n != 0 {
		t.Fatalf("viewers before: %d", n)
	}
	v := play(t, proxyURL+"/x/12/live/101.ts?t="+m.token(12, 40, testNum, "::1"))
	v.stillPlaying(t)
	if n := proxy.a.Viewers(); n < 1 {
		t.Fatalf("a proxied viewer not counted: %d", n)
	}
	proxy.a.SetDraining(true)
	if c := status(t, proxyURL+"/x/12/live/101.ts?t="+m.token(12, 41, testNum, "::1")); c != http.StatusServiceUnavailable {
		t.Fatalf("a new viewer on a draining proxy: %d", c)
	}
	v.stillPlaying(t) // the viewer already watching goes on
	v.cancel()
	if left := proxy.a.WaitDrained(5 * time.Second); left != 0 {
		t.Fatalf("left: %d", left)
	}
}

// TestProxyIdentityChange (L10): a new link certificate gives the
// forwarding a new transport (the old one presented the old certificate).
func TestProxyIdentityChange(t *testing.T) {
	m := newTestMain(t)
	proxy := newLBRig(t, m, 13, uplink.Policy{})
	other := newLBRig(t, m, 14, uplink.Policy{})
	id := proxy.lb.id
	proxy.a.SetRelayIdentity(id.LB, id.TLS, id.CAs)
	up1, err := proxy.lb.upstream(12, "127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	proxy.lb.upResult(12, errors.New("test"))
	if up, _ := proxy.lb.upstream(12, "127.0.0.1:1"); up != up1 {
		t.Fatal("a new transport without a change")
	}
	oid := other.lb.id // another certificate from the same CA
	proxy.a.SetRelayIdentity(id.LB, oid.TLS, id.CAs)
	up2, err := proxy.lb.upstream(12, "127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if up2 == up1 || len(up2.tr.TLSClientConfig.Certificates) != 1 ||
		!bytes.Equal(up2.tr.TLSClientConfig.Certificates[0].Certificate[0], oid.TLS.Certificate[0]) {
		t.Fatal("the transport kept the old certificate")
	}
	if up2.failures != 1 {
		t.Fatalf("the count was lost: %d", up2.failures)
	}
}
