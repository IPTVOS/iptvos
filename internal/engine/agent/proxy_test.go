package agent

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// caddyFront is a reverse proxy in front of the agent's proxy listener, as
// Caddy on the panel's own server is (#69): it streams (no buffering) and
// adds the client's address to X-Forwarded-For.
func caddyFront(t *testing.T, backend string) *httptest.Server {
	t.Helper()
	u, _ := url.Parse(backend)
	rp := httputil.NewSingleHostReverseProxy(u)
	rp.FlushInterval = -1
	front := httptest.NewServer(rp)
	t.Cleanup(front.Close)
	return front
}

// TestLBBehindProxy: Main's agent behind Caddy (#69). Its proxy listener
// takes the viewer's address from X-Forwarded-For, so the token's address
// check and the session see the viewer; only loopback peers are served.
func TestLBBehindProxy(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 12, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	backend := httptest.NewServer(r.lb.ProxyServer("").Handler)
	t.Cleanup(backend.Close)
	front := caddyFront(t, backend.URL)

	// a viewer through the proxy: token, 302 to the session (through the
	// proxy again), MPEG-TS; the session carries the viewer's address
	v := play(t, front.URL+"/live/101.ts?t="+m.token(12, 1, testNum, "127.0.0.1"))
	v.stillPlaying(t)
	waitUntil(t, "session reported", 5*time.Second, func() bool {
		rep, ok := m.lastReport(12)
		return ok && len(rep.Sessions) == 1 && rep.Sessions[0].IP == "127.0.0.1"
	})
	if rep, _ := m.lastReport(12); rep.Proxied {
		t.Fatal("reports a proxy it was not told of")
	}

	// the proxy's X-Forwarded-For names the viewer: a token for another
	// address is refused, one for the forwarded address passes
	hdr := func(xff string) []string { return []string{"X-Forwarded-For", xff} }
	if resp, _ := get(t, noRedirect, backend.URL+"/live/101.ts?t="+m.token(12, 2, testNum, "192.0.2.5"), hdr("192.0.2.6")...); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("token for another address: %d", resp.StatusCode)
	}
	resp, _ := get(t, noRedirect, backend.URL+"/live/101.ts?t="+m.token(12, 3, testNum, "192.0.2.5"), hdr("198.51.100.1, 192.0.2.5")...)
	if resp.StatusCode != http.StatusFound || !strings.HasPrefix(resp.Header.Get("Location"), "/live/101.ts?s=") {
		t.Fatalf("token for the forwarded address: %d %v", resp.StatusCode, resp.Header)
	}
	if resp, _ := get(t, noRedirect, backend.URL+"/live/101.ts?t="+m.token(12, 4, testNum, "127.0.0.1")); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("no X-Forwarded-For: %d", resp.StatusCode)
	}
	if resp, _ := get(t, noRedirect, backend.URL+"/live/101.ts", hdr("not-an-ip")...); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a bad X-Forwarded-For: %d", resp.StatusCode)
	}
	// a peer that is not on loopback (the listener is, but the handler checks)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/live/101.ts?t=x", nil)
	req.RemoteAddr = "192.0.2.1:4000"
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	BehindProxy(r.a.PlayHandler()).ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("a peer off loopback: %d", w.Code)
	}
	// relays need the link certificate: never through the proxy
	if resp, _ := get(t, noRedirect, front.URL+"/relay/v1/demo.ts"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("relay through the proxy: %d", resp.StatusCode)
	}
}

// TestPlayHandlerServesRelays: the play port carries the relays of the
// seed tree (RelayTLSConfig picks the link certificate by server name), so
// its handler has the relay route.
func TestPlayHandlerServesRelays(t *testing.T) {
	a := New(Config{BufferBudgetMB: 64}, channel.Timing{}, nil)
	defer a.Close()
	w := httptest.NewRecorder()
	a.PlayHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/relay/v1/demo.ts", nil))
	if w.Code != http.StatusForbidden { // no TLS: refused, not unknown
		t.Fatalf("relay on the play handler: %d", w.Code)
	}
}

func TestProxyListenLoopbackOnly(t *testing.T) {
	for addr, ok := range map[string]bool{"127.0.0.1:8447": true, "[::1]:8447": true, "localhost:8447": true, ":8447": false, "0.0.0.0:8447": false, "192.0.2.1:8447": false} {
		path := filepath.Join(t.TempDir(), "agent.json")
		if err := os.WriteFile(path, []byte(`{"main": {"state_dir": "/tmp/x", "proxy_listen": "`+addr+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(path); (err == nil) != ok {
			t.Errorf("proxy_listen %s: %v", addr, err)
		}
	}
}
