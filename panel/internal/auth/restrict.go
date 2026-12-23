package auth

import (
	"context"
	"errors"
	"net/netip"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

var (
	ErrIPNotAllowed      = errors.New("line not allowed from this IP")
	ErrCountryNotAllowed = errors.New("line not allowed from this country")
	ErrClientNotAllowed  = errors.New("line not allowed with this app")
	ErrISPNotAllowed     = errors.New("line locked to another internet provider")
	ErrVPNNotAllowed     = errors.New("VPN, proxy or data centre not allowed")
)

// NetworkGuard knows the provider of an IP and the VPN block (netguard).
type NetworkGuard interface {
	Network(ctx context.Context, ip string) (asn int64, name string)
	BlockedVPN(ctx context.Context, ip string) bool
}

// SetNetworkGuard enables the ISP lock and the VPN block (nil = off).
func (s *Service) SetNetworkGuard(g NetworkGuard) { s.net = g }

// Countries answers the country of an IP ("" = unknown).
type Countries interface {
	Country(ip string) string
	Ready() bool
}

// Observer learns where lines are used from (account sharing detection).
type Observer interface {
	Seen(ctx context.Context, u *store.User, ip, ua string)
}

// SetObserver registers the observer (nil = none).
func (s *Service) SetObserver(o Observer) { s.obs = o }

// Observe reports a successful use of line u.
func (s *Service) Observe(ctx context.Context, u *store.User, ip, ua string) {
	if s.obs != nil && u != nil {
		s.obs.Seen(ctx, u, ip, ua)
	}
}

// SetCountries enables country rules (nil = country rules are not enforced).
func (s *Service) SetCountries(c Countries) { s.geo = c }

// CheckClient applies the line's access rules to a client. ua "" skips the
// user agent rule (the stream server does not see it). Without a GeoIP
// database country rules are not enforced, and private / unknown addresses
// pass them (LAN tests, proxies on the same host).
func (s *Service) CheckClient(ctx context.Context, u *store.User, ip, ua string) error {
	err := s.checkClient(ctx, u, ip, ua)
	s.deny(ctx, u, err, ip)
	return err
}

func (s *Service) checkClient(ctx context.Context, u *store.User, ip, ua string) error {
	if len(u.AllowedIPs) > 0 && !IPAllowed(u.AllowedIPs, ip) {
		return ErrIPNotAllowed
	}
	if len(u.AllowedCountries) > 0 && s.geo != nil && s.geo.Ready() {
		if c := s.geo.Country(ip); c != "" && !containsFold(u.AllowedCountries, c) {
			return ErrCountryNotAllowed
		}
	}
	if len(u.AllowedUAs) > 0 && ua != "" {
		l := strings.ToLower(ua)
		ok := false
		for _, part := range u.AllowedUAs {
			if part != "" && strings.Contains(l, strings.ToLower(part)) {
				ok = true
				break
			}
		}
		if !ok {
			return ErrClientNotAllowed
		}
	}
	return s.checkNetwork(ctx, u, ip)
}

// checkNetwork applies the ISP lock (the first provider is stored) and the
// VPN block. Unknown networks (private IPs, no database) pass.
func (s *Service) checkNetwork(ctx context.Context, u *store.User, ip string) error {
	if s.net == nil {
		return nil
	}
	if u.ISPLock {
		if asn, name := s.net.Network(ctx, ip); asn != 0 {
			switch {
			case u.ISPASN == 0:
				if err := s.sink.LockLineISP(ctx, u.ID, asn, name); err != nil {
					return err
				}
				u.ISPASN, u.ISPName = asn, name
				if s.c != nil {
					_ = s.c.DropUser(ctx, u) // the cached profile still has no provider
				}
			case u.ISPASN != asn:
				return ErrISPNotAllowed
			}
		}
	}
	if !u.AllowVPN && s.net.BlockedVPN(ctx, ip) {
		return ErrVPNNotAllowed
	}
	return nil
}

// IPAllowed reports whether ip matches one of the rules (IPs or CIDRs).
func IPAllowed(rules []string, ip string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, r := range rules {
		if p, err := netip.ParsePrefix(r); err == nil {
			if p.Contains(addr) {
				return true
			}
		} else if a, err := netip.ParseAddr(r); err == nil && a.Unmap() == addr {
			return true
		}
	}
	return false
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}
