package provider

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy/proxytest"
	"github.com/IPTVOS/iptvos/panel/internal/probe"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

func privateSources(t *testing.T, on bool) {
	before := webhooks.AllowPrivateSources
	webhooks.AllowPrivateSources = on
	t.Cleanup(func() { webhooks.AllowPrivateSources = before })
}

func twoProxies(kind string, one, two *proxytest.Proxy, direct bool) Conn {
	return Conn{Route: &srcproxy.Route{Group: 1, Direct: direct, Proxies: []int64{1, 2},
		Table: []srcproxy.Proxy{{ID: 1, Kind: kind, Addr: one.Addr}, {ID: 2, Kind: kind, Addr: two.Addr}}}}
}

// The panel's own requests go past a silent proxy after three seconds, and
// from then on at once.
func TestPanelRequestPastASilentProxy(t *testing.T) {
	privateSources(t, true)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("#EXTM3U\n")) }))
	defer src.Close()
	for _, kind := range []string{"socks5", "http"} {
		one, two := proxytest.Start(t, kind), proxytest.Start(t, kind)
		one.Set(proxytest.Silent)
		g := newGate(nil, nil, nil)
		for i, bound := range []time.Duration{4500 * time.Millisecond, time.Second} {
			c, done := g.client(15*time.Second, twoProxies(kind, one, two, false), 1)
			began := time.Now()
			resp, err := c.Get(src.URL)
			if err != nil {
				t.Fatalf("%s: request %d: %v", kind, i+1, err)
			}
			resp.Body.Close()
			done()
			if took := time.Since(began); took > bound || int(two.Through.Load()) != i+1 {
				t.Fatalf("%s: request %d after %v, %d through the second proxy", kind, i+1, took, two.Through.Load())
			}
		}
	}
}

// A proxy in the server's own network is not entered by the panel, and that
// is not taken for a broken proxy: nothing is read directly because of it.
func TestProxyInAPrivateNetwork(t *testing.T) {
	privateSources(t, false)
	asked := false
	src := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked = true }))
	defer src.Close()
	one, two := proxytest.Start(t, "http"), proxytest.Start(t, "http")
	g := newGate(nil, nil, nil)
	c, done := g.client(10*time.Second, twoProxies("http", one, two, true), 1)
	defer done()
	if resp, err := c.Get(src.URL); err == nil {
		resp.Body.Close()
		t.Fatal("answered")
	}
	if asked || one.Conns.Load()+two.Conns.Load() != 0 {
		t.Fatal("the source or a proxy in the private network was asked")
	}
	for _, st := range g.pool.States() {
		if st.Why != srcproxy.WhyPrivate {
			t.Fatalf("states %+v", g.pool.States())
		}
	}
	if res := g.CheckProxy(context.Background(), srcproxy.Proxy{ID: 1, Kind: "http", Addr: one.Addr}); res.OK || res.Why != srcproxy.WhyPrivate {
		t.Fatalf("the check: %+v", res)
	}
}

// The check of a channel hears a station that answers "ICY 200 OK" through
// every kind of proxy.
func TestCheckOfAnOlderRadioServer(t *testing.T) {
	privateSources(t, true)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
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
				for range 2000 {
					if _, err := c.Write(frame); err != nil {
						return
					}
				}
			}()
		}
	}()
	for _, kind := range []string{"http", "socks5"} { // an HTTPS stand-in's certificate is not one the panel trusts
		p := proxytest.Start(t, kind)
		g := newGate(nil, nil, nil)
		tr, done := g.transport(Conn{Route: &srcproxy.Route{Proxies: []int64{1}, Table: []srcproxy.Proxy{{ID: 1, Kind: kind, Addr: p.Addr}}}}, 1)
		res := probe.Probe(context.Background(), "http://"+ln.Addr().String()+"/one", probe.Options{Transport: tr, Timeout: 8 * time.Second})
		done()
		if !res.OK || p.Through.Load() != 1 {
			t.Fatalf("%s: %+v", kind, res)
		}
	}
}
