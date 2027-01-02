package clientip

import (
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func edgeSetup(t *testing.T) {
	t.Helper()
	if err := SetTrustedProxies("127.0.0.1,::1"); err != nil {
		t.Fatal(err)
	}
	SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("173.245.48.0/20"), netip.MustParsePrefix("2606:4700::/32")})
	SetEdgeHosts([]string{"Panel.Example.Test"}, nil)
	t.Cleanup(func() {
		_ = SetTrustedProxies("")
		SetEdgeNetworks(nil)
		SetEdgeHosts(nil, nil)
		SetEdgeMode(false)
	})
}

// TestFrom is the table of whose word counts for the visitor's address:
// the mode (on, off) × the Host (an own name the panel found proxied, an
// own name that is not, a foreign one, none) × the header (missing, a
// visitor's, private, carrier NAT, loopback, link-local, one of Cloudflare's, garbage),
// and the hops a request can come over.
func TestFrom(t *testing.T) {
	edgeSetup(t)
	const cf4, cf6 = "173.245.48.10", "2606:4700:10::6814:1"
	const visitor, visitor6 = "203.0.113.10", "2001:db8:1::5"
	hosts := map[string]string{"own proxied": "panel.example.test", "own proxied, port and capitals": "PANEL.example.test:443",
		"own, not proxied": "direct.example.test", "foreign": "other.example.net", "none": ""}
	headers := map[string]string{"missing": "", "visitor": visitor, "visitor IPv6": visitor6, "private": "10.1.2.3", "private IPv6": "fd00::7",
		"carrier NAT": "100.64.0.9", "loopback": "127.0.0.1", "loopback IPv6": "::1", "link-local": "169.254.1.1", "link-local IPv6": "fe80::1",
		"Cloudflare's own": "173.245.48.200", "Cloudflare's own IPv6": "2606:4700::1", "mapped private": "::ffff:10.0.0.1",
		"unspecified": "0.0.0.0", "multicast": "224.0.0.1", "garbage": "not-an-address", "two addresses": visitor + ", 198.51.100.1", "zone": "fe80::1%eth0"}
	usable := map[string]string{"visitor": visitor, "visitor IPv6": visitor6}
	for _, mode := range []bool{false, true} {
		SetEdgeMode(mode)
		for hn, host := range hosts {
			for hd, header := range headers {
				for hopName, hop := range map[string]string{"IPv4": cf4, "IPv6": cf6} {
					r := httptest.NewRequest("GET", "/", nil)
					r.RemoteAddr = "127.0.0.1:5000"
					r.Host = host
					r.Header.Set("X-Forwarded-For", hop)
					if header != "" {
						r.Header.Set("CF-Connecting-IP", header)
					}
					counts := mode || hn == "own proxied" || hn == "own proxied, port and capitals"
					want := Who{IP: hop, Hop: hop, Edge: true}
					if v, ok := usable[hd]; ok && counts {
						want.IP, want.Named = v, true
					}
					if got := From(r); got != want {
						t.Errorf("mode %v, host %s, header %s, over %s: %+v, want %+v", mode, hn, hd, hopName, got, want)
					}
					if ClientIP(r) != want.IP || !ViaEdge(r) {
						t.Errorf("mode %v, host %s, header %s: ClientIP %s, ViaEdge %v", mode, hn, hd, ClientIP(r), ViaEdge(r))
					}
					_, isUsable := usable[hd]
					if EdgeNames(r) != isUsable {
						t.Errorf("header %s: EdgeNames %v", hd, EdgeNames(r))
					}
				}
			}
		}
		// the hops: only Cloudflare's own networks, as the server sees them
		for name, c := range map[string]struct {
			remote, xff, cf string
			want            Who
		}{
			"direct, no proxy":                      {"198.51.100.7:4000", "", "", Who{IP: "198.51.100.7", Hop: "198.51.100.7"}},
			"direct with a made-up header":          {"198.51.100.7:4000", "", visitor, Who{IP: "198.51.100.7", Hop: "198.51.100.7"}},
			"direct with made-up forwarding":        {"198.51.100.7:4000", cf4, visitor, Who{IP: "198.51.100.7", Hop: "198.51.100.7"}},
			"local proxy, direct visitor":           {"127.0.0.1:5000", "198.51.100.7", "", Who{IP: "198.51.100.7", Hop: "198.51.100.7"}},
			"local proxy, made-up header":           {"127.0.0.1:5000", "198.51.100.7", visitor, Who{IP: "198.51.100.7", Hop: "198.51.100.7"}},
			"local proxy, made-up Cloudflare hop":   {"127.0.0.1:5000", cf4 + ", 198.51.100.7", visitor, Who{IP: "198.51.100.7", Hop: "198.51.100.7"}},
			"Cloudflare, mapped IPv4 hop":           {"127.0.0.1:5000", "::ffff:" + cf4, visitor, Who{IP: visitor, Hop: cf4, Edge: true, Named: true}},
			"Cloudflare, made-up forwarding before": {"127.0.0.1:5000", "1.2.3.4, 10.0.0.1, " + cf4, visitor, Who{IP: visitor, Hop: cf4, Edge: true, Named: true}},
			"Cloudflare straight to the panel":      {cf4 + ":443", "", visitor, Who{IP: visitor, Hop: cf4, Edge: true, Named: true}},
			"a neighbour of Cloudflare's networks":  {"127.0.0.1:5000", "173.245.64.1", visitor, Who{IP: "173.245.64.1", Hop: "173.245.64.1"}},
		} {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr, r.Host = c.remote, "panel.example.test"
			if c.xff != "" {
				r.Header.Set("X-Forwarded-For", c.xff)
			}
			if c.cf != "" {
				r.Header.Set("CF-Connecting-IP", c.cf)
			}
			if got := From(r); got != c.want {
				t.Errorf("%s (mode %v): %+v, want %+v", name, mode, got, c.want)
			}
		}
	}
	// no networks known: nothing is Cloudflare's
	SetEdgeNetworks(nil)
	SetEdgeMode(true)
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr, r.Host = "127.0.0.1:5000", "panel.example.test"
	r.Header.Set("X-Forwarded-For", cf4)
	r.Header.Set("CF-Connecting-IP", visitor)
	if got := From(r); got != (Who{IP: cf4, Hop: cf4}) {
		t.Errorf("no networks known: %+v", got)
	}
}

// TestSeen: only requests through Cloudflare to a name the panel found
// proxied count as through Cloudflare; a request from its networks with any
// other Host counts as nothing, this server's own neither; the count covers
// this hour and the one before, and a change of the mode starts again.
func TestSeen(t *testing.T) {
	edgeSetup(t)
	SetEdgeMode(true)
	SetEdgeMode(false)
	at := time.Unix(1_800_000_000, 0).Truncate(time.Hour)
	n := func(host, xff string, when time.Time) {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr, r.Host = "127.0.0.1:1", host
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		note(r, when)
	}
	n("panel.example.test", "173.245.48.10", at)
	n("other.example.net", "173.245.48.10", at) // a foreign Host through Cloudflare's networks
	n("", "173.245.48.10", at)
	n("203.0.113.5", "173.245.48.10", at) // the server's address as Host
	n("panel.example.test", "198.51.100.7", at)
	n("other.example.net", "198.51.100.8", at)
	n("panel.example.test", "", at)         // the local proxy asking for itself
	n("panel.example.test", "10.0.0.5", at) // a private network
	if e, d := seenAt(at); e != 1 || d != 2 {
		t.Fatalf("seen %d through Cloudflare, %d straight", e, d)
	}
	n("panel.example.test", "173.245.48.10", at.Add(time.Hour))
	if e, d := seenAt(at.Add(90 * time.Minute)); e != 2 || d != 2 {
		t.Fatalf("the hour before counts: %d, %d", e, d)
	}
	if e, d := seenAt(at.Add(2 * time.Hour)); e != 1 || d != 0 {
		t.Fatalf("two hours on: %d, %d", e, d)
	}
	if e, d := seenAt(at.Add(5 * time.Hour)); e != 0 || d != 0 {
		t.Fatalf("five hours on: %d, %d", e, d)
	}
	n("panel.example.test", "173.245.48.10", at.Add(5*time.Hour))
	SetEdgeMode(true)
	if e, d := seenAt(at.Add(5 * time.Hour)); e != 0 || d != 0 {
		t.Fatalf("after the mode changed: %d, %d", e, d)
	}
}
