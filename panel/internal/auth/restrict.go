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

// Used notes the first use of the lines (users.first_used_at) where the use is
// not recorded as an address: a portal app's calls from its vendor's servers,
// and lines a stream server reports watching. A line costs one write per run
// of the panel, not one per request: what this process has noted, it skips.
func (s *Service) Used(ctx context.Context, ids ...int64) {
	var fresh []int64
	for _, id := range ids {
		if _, seen := s.used.Load(id); !seen && id != 0 {
			fresh = append(fresh, id)
		}
	}
	if len(fresh) == 0 || s.st == nil {
		return
	}
	if err := s.st.MarkLinesUsed(ctx, fresh); err != nil {
		return // tried again with the next use
	}
	for _, id := range fresh {
		s.used.Store(id, struct{}{})
	}
}

// SetCountries enables country rules (nil = country rules are not enforced).
func (s *Service) SetCountries(c Countries) { s.geo = c }

// PanelRule is the panel's own country rule (Security › Countries) and its
// never-block list (settings.Service).
type PanelRule interface {
	CountryRule() bool // whether the rule is on
	CountryRefused(country string) bool
	Allowed(ip string) bool // never blocked
}

// SetPanelRule applies the panel's country rule to every line without
// countries of its own (nil = none).
func (s *Service) SetPanelRule(p PanelRule) { s.panel = p }

// CheckClient applies the line's access rules to a client. ua "" skips the
// user agent rule (the stream server does not see it). Without a GeoIP
// database country rules are not enforced, and private / unknown addresses
// pass them (LAN tests, proxies on the same host).
func (s *Service) CheckClient(ctx context.Context, u *store.User, ip, ua string) error {
	err := s.checkClient(ctx, u, ip, ua, true)
	s.deny(ctx, u, err, ip)
	return err
}

// CheckFetch is CheckClient for a playlist that is only fetched
// (often by a service of the app, not from where the line is watched): the
// same rules, but a line whose provider is not known yet stays open.
func (s *Service) CheckFetch(ctx context.Context, u *store.User, ip, ua string) error {
	err := s.checkClient(ctx, u, ip, ua, false)
	s.deny(ctx, u, err, ip)
	return err
}

// CheckGuide applies the line's allowed addresses and countries to a guide
// fetch (its app does not count) and stores nothing. A list that names only addresses of the other IP
// version says nothing about this one.
func (s *Service) CheckGuide(ctx context.Context, u *store.User, ip, _ string) error {
	err := s.LookGuide(u, ip)
	s.deny(ctx, u, err, ip)
	return err
}

// LookGuide is CheckGuide without counting a refusal, for a caller that goes
// with Peek.
func (s *Service) LookGuide(u *store.User, ip string) error {
	if len(u.AllowedIPs) > 0 && !IPAllowed(u.AllowedIPs, ip) && sameFamily(u.AllowedIPs, ip) {
		return ErrIPNotAllowed
	}
	return s.checkCountry(u, ip)
}

// checkCountry applies the line's countries, or else the panel's country
// rule (a line's own list wins, and so does the never-block list). An
// unknown country passes, as does everybody without the GeoIP database.
func (s *Service) checkCountry(u *store.User, ip string) error {
	own := len(u.AllowedCountries) > 0
	if s.geo == nil || !s.geo.Ready() || (!own && (s.panel == nil || !s.panel.CountryRule())) {
		return nil
	}
	c := s.geo.Country(ip)
	switch {
	case c == "":
	case own:
		if !containsFold(u.AllowedCountries, c) {
			return ErrCountryNotAllowed
		}
	case s.panel.CountryRefused(c) && !s.panel.Allowed(ip):
		return ErrCountryNotAllowed
	}
	return nil
}

func (s *Service) checkClient(ctx context.Context, u *store.User, ip, ua string, lock bool) error {
	if len(u.AllowedIPs) > 0 && !IPAllowed(u.AllowedIPs, ip) {
		return ErrIPNotAllowed
	}
	if err := s.checkCountry(u, ip); err != nil {
		return err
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
	return s.checkNetwork(ctx, u, ip, lock)
}

// checkNetwork applies the ISP lock (lock: the first provider is stored) and
// the VPN block. Unknown networks (private IPs, no database) pass.
func (s *Service) checkNetwork(ctx context.Context, u *store.User, ip string, lock bool) error {
	if s.net == nil {
		return nil
	}
	if u.ISPLock {
		if asn, name := s.net.Network(ctx, ip); asn != 0 {
			switch {
			case u.ISPASN == 0 && !lock:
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

// sameFamily: one of the rules is of ip's version (IPv4 or IPv6); true for
// an address that cannot be read.
func sameFamily(rules []string, ip string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return true
	}
	v4 := addr.Unmap().Is4()
	for _, r := range rules {
		a, err := netip.ParseAddr(r)
		if p, perr := netip.ParsePrefix(r); perr == nil {
			a, err = p.Addr(), nil
		}
		if err == nil && a.Unmap().Is4() == v4 {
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
