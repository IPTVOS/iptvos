package origin

import (
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/clientip"
)

// TestNotice: the panel notices by itself that the Cloudflare mode does not
// fit the requests it gets – off with visitors coming through Cloudflare, on
// with none doing so – and says nothing on a request or two.
func TestNotice(t *testing.T) {
	if err := clientip.SetTrustedProxies("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	defer clientip.SetTrustedProxies("")
	clientip.SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("104.16.0.0/13")})
	defer clientip.SetEdgeNetworks(nil)
	defer clientip.SetEdgeMode(false)
	clientip.SetEdgeHosts([]string{"panel.example.test"}, nil)
	defer clientip.SetEdgeHosts(nil, nil)
	on := false
	host := "panel.example.test"
	come := func(n int, from string) {
		for range n {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr, r.Host = "127.0.0.1:1", host
			r.Header.Set("X-Forwarded-For", from)
			r.Header.Set("CF-Connecting-IP", "203.0.113.9")
			clientip.Note(r)
		}
	}
	mode := func(to bool) {
		on = to
		clientip.SetEdgeMode(to)
	}
	mode(true)
	mode(false) // the counts start again
	come(200, "198.51.100.7")
	if n := notice(on, 0, true); n != "" {
		t.Fatalf("mode off, nobody through Cloudflare: %q", n)
	}
	// a scanner through Cloudflare's networks: another Host, the server's
	// address as Host, as many requests as it likes
	for _, h := range []string{"scanner.example.net", "203.0.113.5", ""} {
		host = h
		come(10*seenEnough, "104.16.0.9")
	}
	host = "panel.example.test"
	if n := notice(on, 0, true); n != "" {
		t.Fatalf("mode off, requests through Cloudflare's networks for other names: %q", n)
	}
	come(seenEnough-1, "104.16.0.9")
	if n := notice(on, 0, true); n != "" {
		t.Fatalf("mode off, a request or two through Cloudflare: %q", n)
	}
	come(1, "104.16.0.9")
	if n := notice(on, 0, true); n != NoticeModeOff {
		t.Fatalf("mode off, visitors through Cloudflare: %q", n)
	}
	mode(true)
	if n := notice(on, 0, true); n != "" {
		t.Fatalf("just switched on: %q", n)
	}
	come(directEnough, "198.51.100.7")
	if n := notice(on, 0, true); n != NoticeModeUnused {
		t.Fatalf("mode on, everyone comes straight: %q", n)
	}
	come(1, "104.16.0.9")
	if n := notice(on, 0, true); n != "" {
		t.Fatalf("mode on, one came through Cloudflare: %q", n)
	}
	// what the look at the names knows counts before any request
	mode(false)
	if n := notice(on, 1, true); n != NoticeModeOff {
		t.Fatalf("mode off, a name proxied, no request yet: %q", n)
	}
	mode(true)
	come(directEnough, "198.51.100.7")
	if n := notice(on, 1, true); n != "" {
		t.Fatalf("mode on, a name proxied, a quiet hour with only direct requests: %q", n)
	}
	if n := notice(on, 0, false); n != "" {
		t.Fatalf("mode on, the names not looked at yet: %q", n)
	}
	if n := notice(on, 0, true); n != NoticeModeUnused {
		t.Fatalf("mode on, no name proxied: %q", n)
	}
}
