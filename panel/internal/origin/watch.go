package origin

import (
	"context"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/clientip"
)

// The panel looks at its own names in the background: which of them
// Cloudflare proxies. Requests are never held up for a lookup; they go by
// what the last look found (clientip.SetEdgeHosts): whether a visitor's
// address from Cloudflare counts while the mode is off, which requests the
// notices count, and whether the panel's address is a default for viewers.

// lookEvery is how often the names are looked at; a record switched to
// "Proxied" or back is known after that time at the latest.
const lookEvery = 2 * time.Minute

// names is what one look found.
type names struct {
	at      time.Time
	proxied []string        // Main's names that run through Cloudflare
	state   map[string]bool // every name that was resolved: proxied or not
}

// Look resolves the panel's names now and keeps what it found: Main's own
// (the page shows those) and the resellers' DNS names, which the panel
// answers on as well. A name that does not resolve this time keeps what the
// last look found.
func (s *Service) Look(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	main := s.MainNames(ctx)
	all := append([]string(nil), main...)
	if hosts, err := s.st.ResellerDNSHosts(ctx); err == nil {
		all = append(all, hosts...)
	}
	const unknown, direct, proxied = 0, 1, 2
	is := make([]int, len(all))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i, h := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			ips := s.resolve(ctx, h)
			if len(ips) == 0 {
				return
			}
			is[i] = proxied
			for _, ip := range ips {
				if !s.IsCloudflare(ip) {
					is[i] = direct
				}
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return // cut short: keep what the last look found
	}
	var before map[string]bool
	if old := s.names.Load(); old != nil {
		before = old.state
	}
	n := &names{at: time.Now(), proxied: []string{}, state: map[string]bool{}}
	var edge, straight []string
	for i, h := range all {
		switch is[i] {
		case unknown:
			was, ok := before[h]
			if !ok {
				continue
			}
			n.state[h] = was
		default:
			n.state[h] = is[i] == proxied
		}
		if !n.state[h] {
			straight = append(straight, h)
			continue
		}
		edge = append(edge, h)
		if i < len(main) {
			n.proxied = append(n.proxied, h)
		}
	}
	s.names.Store(n)
	if edge == nil {
		edge = []string{} // looked, and none
	}
	clientip.SetEdgeHosts(edge, straight)
}

// LookSoon asks for a look in the background (a domain was saved, the page
// was opened): nothing waits for it.
func (s *Service) LookSoon() {
	select {
	case s.lookNow <- struct{}{}:
	default:
	}
}

// ProxiedNames are Main's names the last look found proxied, and when it
// was (the zero time: not looked yet).
func (s *Service) ProxiedNames() ([]string, time.Time) {
	n := s.names.Load()
	if n == nil {
		return nil, time.Time{}
	}
	return append([]string(nil), n.proxied...), n.at
}
