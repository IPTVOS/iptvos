package auth

import (
	"net/netip"
	"strings"
)

// CleanServerIPs checks the server addresses of a restream line (IPs or
// networks of at most /16 or /48) and returns them normalised and without
// duplicates. On a problem it returns the message key and the bad entry:
// error.restream_ip_invalid, error.restream_network_too_big or
// error.restream_ip_count (bad = "").
func CleanServerIPs(in []string, max int) (out []string, errKey, bad string) {
	out = []string{}
	seen := map[string]bool{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		n := ""
		if p, err := netip.ParsePrefix(v); err == nil {
			if p.Bits() < 16 && p.Addr().Is4() || p.Bits() < 48 && p.Addr().Is6() {
				return nil, "error.restream_network_too_big", v
			}
			n = p.Masked().String()
		} else if a, err := netip.ParseAddr(v); err == nil {
			n = a.Unmap().String()
		} else {
			return nil, "error.restream_ip_invalid", v
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if len(out) > max {
		return nil, "error.restream_ip_count", ""
	}
	return out, "", ""
}
