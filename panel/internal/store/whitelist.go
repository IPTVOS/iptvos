package store

import (
	"context"
	"net/netip"
	"time"
)

// WhitelistEntry is one allowed address of a line with its use: when an IP
// of the entry was last seen, which one, and how often.
type WhitelistEntry struct {
	Value    string     `json:"value"`
	LastSeen *time.Time `json:"last_seen"`
	LastIP   string     `json:"last_ip,omitempty"`
	Hits     int        `json:"hits"`
	IPs      int        `json:"ips"` // different addresses seen (networks)
}

// WhitelistUsage reports the use of a line's allowed IPs / networks.
func (s *Store) WhitelistUsage(ctx context.Context, userID int64, allowed []string) ([]WhitelistEntry, error) {
	seen, err := s.LineIPs(ctx, userID, 2000)
	if err != nil {
		return nil, err
	}
	out := make([]WhitelistEntry, 0, len(allowed))
	for _, v := range allowed {
		e := WhitelistEntry{Value: v}
		p, perr := netip.ParsePrefix(v)
		if perr != nil {
			if a, aerr := netip.ParseAddr(v); aerr == nil {
				p = netip.PrefixFrom(a, a.BitLen())
			}
		}
		for _, l := range seen {
			a, err := netip.ParseAddr(l.IP)
			if err != nil || !p.IsValid() || !p.Contains(a.Unmap()) {
				continue
			}
			e.Hits += l.Hits
			e.IPs++
			if e.LastSeen == nil || l.LastSeen.After(*e.LastSeen) {
				t := l.LastSeen
				e.LastSeen, e.LastIP = &t, l.IP
			}
		}
		out = append(out, e)
	}
	return out, nil
}
