// Package origin keeps the main server's address hidden: the Cloudflare
// mode (the visitor's real address behind Cloudflare, believed only from
// Cloudflare's networks) and a leak check that looks for places revealing
// the address.
package origin

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Cloudflare's networks (https://www.cloudflare.com/ips/), used until the
// first download and when it fails.
var builtin = []string{
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18", "108.162.192.0/18",
	"190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13",
	"104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
	"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32",
}

var rangeURLs = []string{"https://www.cloudflare.com/ips-v4", "https://www.cloudflare.com/ips-v6"}

type Service struct {
	set       *settings.Service
	st        *store.Store
	log       *i18n.Logger
	publicURL string
	client    *http.Client

	mu      sync.Mutex
	ranges  []netip.Prefix
	updated time.Time // last download ("" = built-in list)

	mainStreams func() int // live channels Main serves viewers for (nil: no stream engine)
	resolve     func(ctx context.Context, host string) []string
	nameServers func(ctx context.Context, name string) []string
	playHosts   func() []PlayHost              // the stream servers' play names (nil: no stream engine)
	token       func(ctx context.Context) bool // a Cloudflare API token is stored
	looked      map[string]lookedUp            // lookup
	zone        bool                           // a name's zone is at Cloudflare,
	zoneAt      time.Time                      // asked then
	kick        chan struct{}                  // the mode was switched on: fetch the networks now
	names       atomic.Pointer[names]          // what the last look at the panel's names found (watch.go)
	lookNow     chan struct{}                  // look at the names now
}

// SetMainStreams plugs in the stream engine's count for the leak check.
func (s *Service) SetMainStreams(f func() int) { s.mainStreams = f }

func New(set *settings.Service, st *store.Store, log *i18n.Logger, publicURL string) *Service {
	s := &Service{set: set, st: st, log: log, publicURL: publicURL, client: &http.Client{Timeout: 15 * time.Second}, resolve: resolve, nameServers: nameServers}
	s.ranges = parse(builtin)
	s.kick = make(chan struct{}, 1)
	s.lookNow = make(chan struct{}, 1)
	set.OnChange(func(v *settings.Values) {
		if v.CFMode && !httpx.EdgeOn() {
			select {
			case s.kick <- struct{}{}:
			default:
			}
		}
		s.apply(v)
	})
	s.apply(set.Get())
	return s
}

func parse(list []string) []netip.Prefix {
	out := []netip.Prefix{}
	for _, l := range list {
		if p, err := netip.ParsePrefix(strings.TrimSpace(l)); err == nil {
			out = append(out, p.Masked())
		}
	}
	return out
}

// Ranges returns Cloudflare's networks and when they were last downloaded.
func (s *Service) Ranges() ([]netip.Prefix, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]netip.Prefix(nil), s.ranges...), s.updated
}

// apply tells the request handling Cloudflare's networks and whether the
// Cloudflare mode is on. The networks are known either way; whose word
// counts for a visitor's address is decided in clientip.From.
func (s *Service) apply(v *settings.Values) {
	r, _ := s.Ranges()
	httpx.SetEdgeNetworks(r)
	httpx.SetEdgeMode(v.CFMode)
}

// refresh downloads Cloudflare's current networks.
func (s *Service) refresh(ctx context.Context) {
	var list []string
	for _, u := range rangeURLs {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		resp, err := s.client.Do(req)
		if err != nil {
			return
		}
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			list = append(list, sc.Text())
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return
		}
	}
	p := parse(list)
	if len(p) < 10 { // something odd came back: keep what we have
		return
	}
	s.mu.Lock()
	s.ranges, s.updated = p, time.Now()
	s.mu.Unlock()
	s.apply(s.set.Get())
}

// Run keeps Cloudflare's networks current (daily, only in Cloudflare mode:
// a panel that does not use Cloudflare asks it for nothing) and looks at the
// panel's own names every few minutes (watch.go).
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	look := time.NewTicker(lookEvery)
	defer look.Stop()
	s.Look(ctx)
	if s.set.Get().CFMode {
		s.refresh(ctx)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.kick:
			s.refresh(ctx)
			s.Look(ctx)
		case <-look.C:
			s.Look(ctx)
		case <-s.lookNow:
			s.Look(ctx)
		case <-t.C:
			if s.set.Get().CFMode {
				s.refresh(ctx)
			}
		}
	}
}

// ---- leak check -----------------------------------------------------------------------------

func resolve(ctx context.Context, host string) []string {
	if host == "" {
		return nil
	}
	if net.ParseIP(host) != nil {
		return []string{host}
	}
	var r net.Resolver
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, _ := r.LookupHost(ctx, host)
	return ips
}

// Finding is one result of the leak check (level ok | warn | info; the page words it by key).
type Finding struct {
	Key   string            `json:"key"`
	Level string            `json:"level"`
	Args  map[string]string `json:"args,omitempty"`
}

// MainIPs are the main server's public addresses: its network interfaces
// (the core runs in the host network) and the one set for DNS records.
func (s *Service) MainIPs(ctx context.Context) []string {
	seen := map[string]bool{}
	var out []string
	add := func(ip string) {
		a, err := netip.ParseAddr(ip)
		if err != nil || seen[a.String()] || !a.IsGlobalUnicast() || a.IsPrivate() {
			return
		}
		seen[a.String()] = true
		out = append(out, a.String())
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				add(n.IP.String())
			}
		}
	}
	if ip, _ := s.st.Setting(ctx, "dns_main_ip", ""); ip != "" {
		add(ip)
	}
	return out
}

// IsCloudflare tells whether ip is one of Cloudflare's.
func (s *Service) IsCloudflare(ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	r, _ := s.Ranges()
	for _, p := range r {
		if p.Contains(a.Unmap()) {
			return true
		}
	}
	return false
}

// Leaks looks for places that reveal the main server's address.
func (s *Service) Leaks(ctx context.Context) []Finding {
	out := []Finding{}
	v := s.set.Get()
	main := s.MainIPs(ctx)
	isMain := func(ip string) bool {
		for _, m := range main {
			if net.ParseIP(m).Equal(net.ParseIP(ip)) {
				return true
			}
		}
		return false
	}
	if len(main) == 0 {
		out = append(out, Finding{Key: "main_ip_unknown", Level: "warn"})
	}
	anyCF := false
	// Domains on the main server.
	check := func(host, what string) {
		ips := s.resolve(ctx, host)
		if len(ips) == 0 {
			out = append(out, Finding{Key: "domain_unresolved", Level: "info", Args: map[string]string{"host": host, "what": what}})
			return
		}
		cf := true
		direct := false
		for _, ip := range ips {
			if !s.IsCloudflare(ip) {
				cf = false
			}
			if isMain(ip) {
				direct = true
			}
		}
		switch {
		case cf:
			anyCF = true
			out = append(out, Finding{Key: "domain_proxied", Level: "ok", Args: map[string]string{"host": host, "what": what}})
		case direct && what == "delivery":
			out = append(out, Finding{Key: "delivery_on_main", Level: "warn", Args: map[string]string{"host": host}})
		case direct:
			out = append(out, Finding{Key: "domain_direct", Level: "warn", Args: map[string]string{"host": host, "what": what}})
		default: // another address: a proxy of the operator's, or this server's own unknown one
			out = append(out, Finding{Key: "domain_elsewhere", Level: "info", Args: map[string]string{"host": host, "what": what, "ip": strings.Join(ips, ", ")}})
		}
	}
	if doms, err := s.st.ListDomains(ctx); err == nil {
		for _, d := range doms {
			if !d.Enabled || d.NodeID != nil {
				continue
			}
			what := "domain"
			if len(d.Roles) > 0 {
				what = d.Roles[0]
			}
			check(d.Host, what)
		}
	}
	if u, err := url.Parse(s.publicURL); err == nil && u.Hostname() != "" {
		check(u.Hostname(), "public_url")
	}
	if hosts, err := s.st.ResellerDNSHosts(ctx); err == nil {
		for _, h := range hosts {
			check(h, "reseller")
		}
	}
	if s.mainStreams != nil {
		if n := s.mainStreams(); n > 0 {
			out = append(out, Finding{Key: "streams_on_main", Level: "warn", Args: map[string]string{"count": strconv.Itoa(n)}})
		}
	}
	if anyCF && !v.CFMode {
		out = append(out, Finding{Key: "cf_mode_off", Level: "warn"})
	}
	if v.CFMode && !anyCF {
		out = append(out, Finding{Key: "cf_mode_unused", Level: "info"})
	}
	if !v.LinksBound() {
		out = append(out, Finding{Key: "token_not_bound", Level: "info"})
	}
	s.noteLeaks(ctx, out)
	return out
}
