package streamlink

import (
	"net"
	"net/url"
	"slices"
	"strings"
)

// MainStreams is the number of live channels whose viewers may be sent to
// Main: it is in their server list and has an address for viewers (the leak
// check, Settings › Origin protection).
func (e *Engine) MainStreams() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	id := e.mainID()
	if s := e.servers[id]; id == 0 || s.Status != StatusActive || s.PlayURL == "" {
		return 0
	}
	n := 0
	for _, order := range e.orders {
		if slices.Contains(order, id) {
			n++
		}
	}
	return n
}

// PlayHost is a name viewers are sent to: the server it belongs to and
// whether that is Main.
type PlayHost struct {
	Server string
	Main   bool
	Host   string
}

// PlayHosts lists the names in the play addresses of the active servers (the
// Cloudflare check, Settings › Origin protection: a stream server's name
// must not run through Cloudflare's proxy). Addresses that are IP addresses
// are left out.
func (e *Engine) PlayHosts() []PlayHost {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []PlayHost
	seen := map[string]bool{}
	for id, s := range e.servers {
		if s.Status != StatusActive {
			continue
		}
		urls := []string{s.PlayURL}
		for _, a := range e.addrs[id] {
			if a.Enabled {
				urls = append(urls, a.URL)
			}
		}
		for _, raw := range urls {
			u, err := url.Parse(raw)
			if err != nil || u.Hostname() == "" || net.ParseIP(u.Hostname()) != nil || seen[u.Hostname()] {
				continue
			}
			seen[u.Hostname()] = true
			out = append(out, PlayHost{Server: s.Name, Main: s.Role == RoleMain, Host: u.Hostname()})
		}
	}
	slices.SortFunc(out, func(a, b PlayHost) int { return strings.Compare(a.Host, b.Host) })
	return out
}
