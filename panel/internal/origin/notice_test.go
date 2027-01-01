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
	on := false
	come := func(n int, from string) {
		for range n {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = "127.0.0.1:1"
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
	if n := notice(on); n != "" {
		t.Fatalf("mode off, nobody through Cloudflare: %q", n)
	}
	come(seenEnough-1, "104.16.0.9")
	if n := notice(on); n != "" {
		t.Fatalf("mode off, a request or two through Cloudflare: %q", n)
	}
	come(1, "104.16.0.9")
	if n := notice(on); n != NoticeModeOff {
		t.Fatalf("mode off, visitors through Cloudflare: %q", n)
	}
	mode(true)
	if n := notice(on); n != "" {
		t.Fatalf("just switched on: %q", n)
	}
	come(directEnough, "198.51.100.7")
	if n := notice(on); n != NoticeModeUnused {
		t.Fatalf("mode on, everyone comes straight: %q", n)
	}
	come(1, "104.16.0.9")
	if n := notice(on); n != "" {
		t.Fatalf("mode on, one came through Cloudflare: %q", n)
	}
}
