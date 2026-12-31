// Package domains keeps the installation's domains in memory and checks
// them: what each serves (panel, customer area, shop, login DNS) and
// whether its DNS and certificate work.
package domains

import (
	"context"
	"net"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Roles a domain can have.
var Roles = []string{"panel", "customer", "shop", "login"}

// hostRe is a host name such as tv.example.com (no scheme, port or path).
var hostRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// ValidHost reports whether h is a valid domain name (lower case).
func ValidHost(h string) bool { return len(h) <= 253 && hostRe.MatchString(h) }

// HostOnly lower-cases a Host header and drops the port.
func HostOnly(h string) string {
	if x, _, err := net.SplitHostPort(h); err == nil {
		h = x
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

type Service struct {
	st         *store.Store
	publicHost string // host of PUBLIC_URL: the panels are always reachable there

	mu     sync.Mutex
	list   []store.Domain
	byHost map[string]*store.Domain
	loaded time.Time

	notify Notifier

	checker // check.go
}

func New(st *store.Store, publicURL string) *Service {
	s := &Service{st: st, checker: newChecker()}
	s.client.Transport = s.transport()
	if u, err := url.Parse(publicURL); err == nil {
		s.publicHost = HostOnly(u.Host)
	}
	return s
}

// Invalidate reloads the domains on the next lookup.
func (s *Service) Invalidate() {
	s.mu.Lock()
	s.loaded = time.Time{}
	s.mu.Unlock()
}

// snapshot returns the domains (cached for 30 s).
func (s *Service) snapshot(ctx context.Context) ([]store.Domain, map[string]*store.Domain) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.loaded) < 30*time.Second && s.byHost != nil {
		return s.list, s.byHost
	}
	list, err := s.st.ListDomains(ctx)
	if err != nil {
		if s.byHost == nil {
			s.byHost = map[string]*store.Domain{}
		}
		return s.list, s.byHost // keep the last good list
	}
	by := make(map[string]*store.Domain, len(list))
	for i := range list {
		by[list[i].Host] = &list[i]
	}
	s.list, s.byHost, s.loaded = list, by, time.Now()
	return list, by
}

// Known reports whether host is an enabled domain (it gets a certificate).
func (s *Service) Known(host string) bool {
	_, by := s.snapshot(context.Background())
	d := by[HostOnly(host)]
	return d != nil && d.Enabled
}

// Storefront reports whether host is a storefront's own domain: its pages
// are rendered by the panel.
func (s *Service) Storefront(host string) bool {
	_, by := s.snapshot(context.Background())
	d := by[HostOnly(host)]
	return d != nil && d.Enabled && d.StorefrontID != nil
}

// Rules tells how a request host is served: shop = "/" opens the shop and
// the panels are not served; panels = the admin / reseller panel may be
// served (once panel domains exist, only on those, the PUBLIC_URL host and
// bare IP addresses or localhost – so the operator is never locked out).
func (s *Service) Rules(host string) (shop, panels bool) {
	h := HostOnly(host)
	list, by := s.snapshot(context.Background())
	d := by[h]
	if d != nil && d.Enabled && d.HasRole("shop") {
		return true, false
	}
	return false, PanelAllowed(list, h, s.publicHost)
}

// PanelDomain reports whether host is an enabled domain with the panel role.
func (s *Service) PanelDomain(host string) bool {
	_, by := s.snapshot(context.Background())
	d := by[HostOnly(host)]
	return d != nil && d.Enabled && d.HasRole("panel")
}

// PanelAllowed applies the panel rule to a list of domains.
func PanelAllowed(list []store.Domain, host, publicHost string) bool {
	host = HostOnly(host)
	if host == "localhost" || net.ParseIP(host) != nil || (publicHost != "" && host == publicHost) {
		return true
	}
	any := false
	for i := range list {
		if list[i].Enabled && list[i].HasRole("panel") {
			if list[i].Host == host {
				return true
			}
			any = true
		}
	}
	return !any
}

// PublicHost is the host of PUBLIC_URL ("" = none).
func (s *Service) PublicHost() string { return s.publicHost }

// ---- checks -------------------------------------------------------------------------------

func overlap(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if net.ParseIP(x).Equal(net.ParseIP(y)) {
				return true
			}
		}
	}
	return false
}

// Notifier sends a notification (notify.Service).
type Notifier = alert.Notifier

// SetNotifier plugs in the notifications (domain down / back, certificate expiring).
func (s *Service) SetNotifier(n Notifier) { s.notify = n }

const (
	checkEvery  = 15 * time.Minute // healthy domains
	recheck     = 2 * time.Minute  // domains whose last check failed
	certWarning = 14 * 24 * time.Hour
)

// CheckAll checks every enabled domain that is due (failed ones every 2
// minutes, the others every 15) and reports changes. force = all of them.
func (s *Service) CheckAll(ctx context.Context, force bool) {
	list, err := s.st.ListDomains(ctx)
	if err != nil {
		return
	}
	for i := range list {
		d := list[i]
		if !d.Enabled {
			continue
		}
		every := checkEvery
		if d.Fails > 0 {
			every = recheck
		}
		if !force && d.CheckedAt != nil && time.Since(*d.CheckedAt) < every-30*time.Second {
			continue
		}
		st, detail, exp := s.Check(ctx, &d)
		if err := s.st.SetDomainStatus(ctx, d.ID, st, detail, exp); err != nil {
			continue
		}
		s.report(&d, st, detail, exp)
	}
	s.Invalidate()
}

// report notifies when a domain goes down (the second failed check in a
// row, when delivery stops using it), comes back, or its certificate expires soon.
func (s *Service) report(d *store.Domain, status, detail string, exp *time.Time) {
	if s.notify == nil {
		return
	}
	args := map[string]string{"host": d.Host, "status": status, "detail": detail}
	switch {
	case status != "ok" && d.Fails >= 1: // now 2 in a row; each further one keeps the incident open
		s.notify.Notify(alert.Event{Type: alert.TypeHealth, Level: alert.LevelCritical, Key: "notify.domain_down", Args: args,
			Link: "/settings#domains", Dedupe: "domain_down:" + d.Host, Window: 6 * time.Hour, Repeat: d.Fails > 1, Incident: "domain:" + d.Host})
	case status == "ok" && d.Fails >= 2:
		s.notify.Notify(alert.Event{Type: alert.TypeHealth, Level: alert.LevelResolved, Key: "notify.domain_up", Args: args,
			Link: "/settings#domains", Dedupe: "domain_up:" + d.Host, Incident: "domain:" + d.Host})
	}
	if status == "ok" && exp != nil && time.Until(*exp) < certWarning {
		args["date"] = exp.UTC().Format("2006-01-02")
		s.notify.Notify(alert.Event{Type: alert.TypeHealth, Level: alert.LevelWarning, Key: "notify.domain_cert", Args: args,
			Link: "/settings#domains", Dedupe: "domain_cert:" + d.Host, Window: 24 * time.Hour, ResolveAfter: 25 * time.Hour})
	}
}

// Run checks the domains: shortly after the start, then every minute what is due.
func (s *Service) Run(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(30 * time.Second):
	}
	s.CheckAll(ctx, false)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.CheckAll(ctx, false)
		}
	}
}

// Report sends the notifications of a check result (d = the domain before the check).
func (s *Service) Report(d *store.Domain, status, detail string, exp *time.Time) {
	s.report(d, status, detail, exp)
}

// OperatorPanel excludes delegated domains from shared customer email links.
func (s *Service) OperatorPanel(host string) bool {
	_, by := s.snapshot(context.Background())
	d := by[HostOnly(host)]
	return d != nil && d.Enabled && d.OwnerID == nil && d.StorefrontID == nil && d.HasRole("panel")
}

// Reserved includes disabled domains. Do not learn them as a fallback.
func (s *Service) Reserved(host string) bool {
	_, by := s.snapshot(context.Background())
	return by[HostOnly(host)] != nil
}
