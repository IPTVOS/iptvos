package adminauth

import (
	"fmt"
	"net/netip"
	"strings"
)

// The panel's ADMIN_TOKEN is an owner-level key without two-factor sign-in,
// scopes or an allow-list. It is meant for the host command (sudo iptvos …,
// which calls 127.0.0.1) and for the first-run setup page; scripts and shops
// use personal API keys. So it is accepted only from ADMIN_TOKEN_FROM (by
// default the server itself): a token that leaked from the installer's output
// is of no use from elsewhere.

// tokenNets is the parsed ADMIN_TOKEN_FROM; any: "any" (every address).
type tokenNets struct {
	any  bool
	nets []netip.Prefix
}

// parseTokenFrom reads "127.0.0.1,::1,10.0.0.0/8" or "any"; "" is the server itself.
func parseTokenFrom(list string) (tokenNets, error) {
	if strings.TrimSpace(list) == "" {
		list = "127.0.0.1,::1"
	}
	var out tokenNets
	for _, f := range strings.Split(list, ",") {
		f = strings.TrimSpace(f)
		switch {
		case f == "":
			continue
		case strings.EqualFold(f, "any"):
			out.any = true
			continue
		case !strings.Contains(f, "/"):
			a, err := netip.ParseAddr(f)
			if err != nil {
				return tokenNets{}, fmt.Errorf("ADMIN_TOKEN_FROM: not an IP address or CIDR range: %q", f)
			}
			a = a.Unmap()
			out.nets = append(out.nets, netip.PrefixFrom(a, a.BitLen()))
		default:
			p, err := netip.ParsePrefix(f)
			if err != nil {
				return tokenNets{}, fmt.Errorf("ADMIN_TOKEN_FROM: not an IP address or CIDR range: %q", f)
			}
			out.nets = append(out.nets, p.Masked())
		}
	}
	return out, nil
}

// allows: the token may be used from ip (the client address the panel sees).
func (t tokenNets) allows(ip string) bool {
	if t.any {
		return true
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, p := range t.nets {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
