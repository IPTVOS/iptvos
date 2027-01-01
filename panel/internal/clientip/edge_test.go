package clientip

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

// TestVisitorAddress: who a request came from, with the local proxy in
// front, Cloudflare in front of that, both, or neither – and never from a
// header that anyone else sent.
func TestVisitorAddress(t *testing.T) {
	if err := SetTrustedProxies("127.0.0.1,::1"); err != nil {
		t.Fatal(err)
	}
	defer SetTrustedProxies("")
	SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("173.245.48.0/20"), netip.MustParsePrefix("2606:4700::/32")})
	defer SetEdgeNetworks(nil)
	const cf4, cf6 = "173.245.48.10", "2606:4700:10::6814:1"
	for name, c := range map[string]struct {
		remote, xff, cf string
		want            string
		via             bool
	}{
		"direct, no proxy":                       {"198.51.100.7:4000", "", "", "198.51.100.7", false},
		"direct with a forged header":            {"198.51.100.7:4000", "", "203.0.113.10", "198.51.100.7", false},
		"direct with forged forwarding":          {"198.51.100.7:4000", "203.0.113.10", "203.0.113.10", "198.51.100.7", false},
		"local proxy, direct visitor":            {"127.0.0.1:5000", "198.51.100.7", "", "198.51.100.7", false},
		"local proxy, forged header":             {"127.0.0.1:5000", "198.51.100.7", "203.0.113.10", "198.51.100.7", false},
		"local proxy, forged Cloudflare hop":     {"127.0.0.1:5000", cf4 + ", 198.51.100.7", "203.0.113.10", "198.51.100.7", false},
		"Cloudflare, IPv4 visitor":               {"127.0.0.1:5000", cf4, "203.0.113.10", "203.0.113.10", true},
		"Cloudflare over IPv6, IPv6 visitor":     {"[::1]:5000", cf6, "2001:db8:1::5", "2001:db8:1::5", true},
		"Cloudflare over IPv6, IPv4 visitor":     {"[::1]:5000", cf6, "203.0.113.10", "203.0.113.10", true},
		"Cloudflare, mapped IPv4 hop":            {"127.0.0.1:5000", "::ffff:" + cf4, "203.0.113.10", "203.0.113.10", true},
		"Cloudflare, forged forwarding in front": {"127.0.0.1:5000", "1.2.3.4, 10.0.0.1, " + cf4, "203.0.113.10", "203.0.113.10", true},
		"Cloudflare without its header":          {"127.0.0.1:5000", cf4, "", cf4, true},
		"Cloudflare with a broken header":        {"127.0.0.1:5000", cf4, "not-an-address", cf4, true},
		"Cloudflare straight to the panel":       {cf4 + ":443", "", "203.0.113.10", "203.0.113.10", true},
		"a neighbour of Cloudflare's networks":   {"127.0.0.1:5000", "173.245.64.1", "203.0.113.10", "173.245.64.1", false},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if c.cf != "" {
			r.Header.Set("CF-Connecting-IP", c.cf)
		}
		// the mode changes nothing about whose header is believed
		for _, mode := range []bool{false, true} {
			SetEdgeMode(mode)
			if got := ClientIP(r); got != c.want {
				t.Errorf("%s (mode %v): %s, want %s", name, mode, got, c.want)
			}
			if got := ViaEdge(r); got != c.via {
				t.Errorf("%s (mode %v): via Cloudflare %v", name, mode, got)
			}
		}
	}
	SetEdgeMode(false)
}

// TestSeen: requests through Cloudflare and straight from outside are
// counted apart; this server's own are neither, and a change of the mode
// starts again.
func TestSeen(t *testing.T) {
	if err := SetTrustedProxies("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	defer SetTrustedProxies("")
	SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("173.245.48.0/20")})
	defer SetEdgeNetworks(nil)
	SetEdgeMode(true)
	SetEdgeMode(false)
	note := func(remote, xff string) {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		Note(r)
	}
	note("127.0.0.1:1", "173.245.48.10")
	note("127.0.0.1:1", "198.51.100.7")
	note("127.0.0.1:1", "198.51.100.8")
	note("127.0.0.1:1", "")         // the local proxy asking for itself
	note("127.0.0.1:1", "10.0.0.5") // a private network
	if e, d := Seen(); e != 1 || d != 2 {
		t.Fatalf("seen %d through Cloudflare, %d straight", e, d)
	}
	SetEdgeMode(true)
	defer SetEdgeMode(false)
	if e, d := Seen(); e != 0 || d != 0 {
		t.Fatalf("after the mode changed: %d, %d", e, d)
	}
}
