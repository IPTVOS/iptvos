package httpx

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestEdgeClientIP(t *testing.T) {
	if err := SetTrustedProxies("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	defer SetTrustedProxies("")
	SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("173.245.48.0/20")})
	defer SetEdgeNetworks(nil)
	SetEdgeMode(true) // the operator says Main runs behind Cloudflare
	defer SetEdgeMode(false)

	// Cloudflare -> Caddy (127.0.0.1) -> core: the visitor from CF-Connecting-IP.
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-Forwarded-For", "173.245.48.10")
	r.Header.Set("CF-Connecting-IP", "203.0.113.10")
	if got := ClientIP(r); got != "203.0.113.10" {
		t.Fatalf("behind Cloudflare: %s", got)
	}
	if !ViaEdge(r) {
		t.Fatal("ViaEdge")
	}
	// Straight to the server with a made-up header: its own address.
	r = httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-Forwarded-For", "198.51.100.7")
	r.Header.Set("CF-Connecting-IP", "203.0.113.10")
	if got := ClientIP(r); got != "198.51.100.7" {
		t.Fatalf("spoofed header believed: %s", got)
	}
	// A forged X-Forwarded-For in front of the Cloudflare hop changes nothing.
	r = httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 173.245.48.10")
	r.Header.Set("CF-Connecting-IP", "203.0.113.10")
	if got := ClientIP(r); got != "203.0.113.10" {
		t.Fatalf("forged XFF: %s", got)
	}
	// No networks known: the Cloudflare hop is the client.
	SetEdgeNetworks(nil)
	if got := ClientIP(r); got != "173.245.48.10" {
		t.Fatalf("no networks: %s", got)
	}
}
