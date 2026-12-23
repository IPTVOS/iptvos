package streamlink

// HTTPS or HTTP for a viewer (#192): the choice is package playscheme's;
// here the engine knows whether a server serves HTTPS for its play address
// now and turns the address it hands out to the chosen scheme.

import (
	"context"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
)

// withScheme turns base (a server's play address, no path) to the scheme
// playscheme.Choose picks for the request in ctx (e.mu held). An address with
// a port of its own stays as it is: the other scheme would need another
// port.
func (e *Engine) withScheme(ctx context.Context, lb uint32, base string) string {
	p, ok := playscheme.From(ctx)
	if !ok {
		return base
	}
	u, err := url.Parse(base)
	if err != nil || u.Port() != "" || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return base
	}
	u.Scheme = playscheme.Choose(p.Line, p.Client, e.servesHTTPS(lb, u.Hostname(), time.Now()))
	return u.String()
}

// servesHTTPS tells whether server lb serves HTTPS for host now (e.mu
// held): the certificate its agent reports names the host and is valid
// (protocol 20), or – on Main, behind Caddy – Caddy serves HTTPS for it
// (mainServesHTTPS: the panel's own HTTPS address, the IP certificate of
// an IP-only panel while it is valid, one of Main's names with its
// certificate).
func (e *Engine) servesHTTPS(lb uint32, host string, now time.Time) bool {
	host = strings.ToLower(strings.Trim(host, "[]"))
	if s, ok := e.servers[lb]; ok && s.Role == RoleMain && e.mainServesHTTPS(lb, host, now) {
		return true
	}
	l := e.live[lb]
	if l == nil || l.repAt.IsZero() {
		return false
	}
	if certNames(l.rep.Cert, host, now) {
		return true
	}
	for i := range l.rep.NamedCerts { // a play address's own certificate (#190)
		if certNames(&l.rep.NamedCerts[i], host, now) {
			return true
		}
	}
	return false
}

// certNames tells whether c is valid at now and names host (a DNS name,
// one wildcard level, or an IP address).
func certNames(c *uplink.CertInfo, host string, now time.Time) bool {
	if c == nil || now.Before(c.NotBefore) || !now.Before(c.NotAfter) || host == "" {
		return false
	}
	ip := net.ParseIP(host)
	for _, n := range c.Names {
		n = strings.ToLower(strings.TrimSpace(n))
		if ip != nil {
			if m := net.ParseIP(n); m != nil && m.Equal(ip) {
				return true
			}
			continue
		}
		if n == host {
			return true
		}
		if rest, ok := strings.CutPrefix(n, "*."); ok {
			if _, tail, ok := strings.Cut(host, "."); ok && tail == rest {
				return true
			}
		}
	}
	return false
}
