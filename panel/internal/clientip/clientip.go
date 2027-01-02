// Package clientip tells who a request came from: the remote address, or –
// behind a trusted proxy (the local Caddy) – the client in X-Forwarded-For,
// or – when that hop is one of Cloudflare's and its word counts (From) – the
// visitor in CF-Connecting-IP; and whether the client used HTTPS. It carries
// nothing else, so the load balancers' agent and the streaming servers may
// use it.
package clientip

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// trusted holds the proxies (e.g. the local Caddy) whose X-Forwarded-*
// headers are believed. Everyone else's are ignored, so clients cannot fake
// their IP to dodge bans and limits.
var trusted []netip.Prefix

// SetTrustedProxies parses "127.0.0.1,::1,10.0.0.0/8" (IPs or CIDR ranges).
func SetTrustedProxies(list string) error {
	trusted = nil
	for _, f := range strings.Split(list, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if !strings.Contains(f, "/") {
			a, err := netip.ParseAddr(f)
			if err != nil {
				return err
			}
			f = netip.PrefixFrom(a, a.BitLen()).String()
		}
		p, err := netip.ParsePrefix(f)
		if err != nil {
			return err
		}
		trusted = append(trusted, p.Masked())
	}
	return nil
}

func isTrusted(ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// FromTrustedProxy reports whether the request came through a trusted proxy.
func FromTrustedProxy(r *http.Request) bool { return isTrusted(remoteIP(r)) }

// ClientIP returns the client's IP: the remote address, or – behind a trusted
// proxy – the right-most X-Forwarded-For entry that is not a trusted proxy;
// when that hop is one of Cloudflare's and its word counts, the visitor in
// CF-Connecting-IP (From).
func ClientIP(r *http.Request) string { return From(r).IP }

// clientHop is the remote address, or – behind a trusted proxy – the
// right-most X-Forwarded-For entry that is not a trusted proxy.
func clientHop(r *http.Request) string {
	ip := remoteIP(r)
	if !isTrusted(ip) {
		return ip
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		h := strings.TrimSpace(hops[i])
		if a, err := netip.ParseAddr(h); err == nil && !isTrusted(h) {
			return a.Unmap().String()
		}
	}
	return ip
}

// IsHTTPS reports whether the client used HTTPS (directly or via a trusted proxy).
func IsHTTPS(r *http.Request) bool {
	return r.TLS != nil || (FromTrustedProxy(r) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"))
}

// Scheme is "https" or "http" as seen by the client.
func Scheme(r *http.Request) string {
	if IsHTTPS(r) {
		return "https"
	}
	return "http"
}

// Edge networks (Cloudflare). A request whose last hop is one of them may
// carry the visitor's address in CF-Connecting-IP. Whether that header
// counts is decided in one place, From.

var (
	edge      atomic.Pointer[[]netip.Prefix]
	edgeMode  atomic.Bool
	edgeHosts atomic.Pointer[map[string]bool] // own name → proxied (true) or found not proxied (false)
)

// SetEdgeNetworks sets the networks of the CDN (nil / empty = none known).
func SetEdgeNetworks(list []netip.Prefix) {
	if len(list) == 0 {
		edge.Store(nil)
		return
	}
	cp := append([]netip.Prefix(nil), list...)
	edge.Store(&cp)
}

// SetEdgeMode says whether the operator runs the panel behind the CDN
// (Settings › Origin protection, Cloudflare mode).
func SetEdgeMode(on bool) {
	if edgeMode.Swap(on) != on {
		seen.reset()
	}
}

// EdgeOn reports whether the operator runs the panel behind the CDN (edge mode).
func EdgeOn() bool { return edgeMode.Load() }

// SetEdgeHosts sets what the panel's own lookup found about its own names
// (origin; never looked up inside a request): the ones the CDN proxies, and
// the ones that resolve straight to a server. A name in neither list is not
// known.
func SetEdgeHosts(proxied, direct []string) {
	if proxied == nil && direct == nil {
		edgeHosts.Store(nil) // not looked up
		return
	}
	m := make(map[string]bool, len(proxied)+len(direct))
	for _, n := range direct {
		if n = hostOnly(n); n != "" {
			m[n] = false
		}
	}
	for _, n := range proxied {
		if n = hostOnly(n); n != "" {
			m[n] = true
		}
	}
	edgeHosts.Store(&m)
}

// EdgeHost reports whether host (a port is ignored) is one of the panel's
// own names that the CDN proxies.
func EdgeHost(host string) bool {
	m := edgeHosts.Load()
	return m != nil && (*m)[hostOnly(host)]
}

// EdgeLooked reports whether the panel's names were looked up at all yet.
func EdgeLooked() bool { return edgeHosts.Load() != nil }

// DirectHost reports whether host is one of the panel's own names that the
// lookup found not proxied.
func DirectHost(host string) bool {
	m := edgeHosts.Load()
	if m == nil {
		return false
	}
	proxied, known := (*m)[hostOnly(host)]
	return known && !proxied
}

// hostOnly is host without a port, in lower case and without the root's dot.
func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]")), ".")
}

// EdgeAddr reports whether ip belongs to the CDN.
func EdgeAddr(ip string) bool { return fromEdge(ip) }

// fromEdge reports whether ip belongs to the CDN.
func fromEdge(ip string) bool {
	p := edge.Load()
	if p == nil {
		return false
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, n := range *p {
		if n.Contains(a) {
			return true
		}
	}
	return false
}

// Who is where a request came from.
type Who struct {
	IP    string // the address bans, limits, country rules and links go by
	Hop   string // who connected: the last hop that is not a trusted proxy
	Edge  bool   // the hop is one of the CDN's
	Named bool   // IP is the visitor the CDN named; false: IP is the hop
}

// From tells where r came from. This is the one place that decides whether
// CF-Connecting-IP counts:
//
//   - the hop must be one of the CDN's networks. That says the request came
//     through the CDN; it does not say through whose zone there;
//   - with the edge mode on, the operator says Main runs behind the CDN: the
//     header counts for every request from those networks;
//   - with the mode off it counts only for a request to one of the panel's
//     own names that the panel's own lookup found proxied (SetEdgeHosts);
//   - the header must name an address a visitor can have: not a private,
//     shared (carrier NAT), loopback or link-local one, and none of the
//     CDN's own.
//
// In every other case the hop is the address. What makes it certain that
// only the operator's zone reaches the server is outside the panel: the
// server's firewall and Authenticated Origin Pulls.
func From(r *http.Request) Who {
	hop := clientHop(r)
	w := Who{IP: hop, Hop: hop, Edge: fromEdge(hop)}
	if !w.Edge || !(edgeMode.Load() || EdgeHost(r.Host)) {
		return w
	}
	if v, ok := edgeHeader(r); ok {
		w.IP, w.Named = v, true
	}
	return w
}

// carrierNAT is the shared address space of providers (RFC 6598): private
// like the networks of RFC 1918, never a visitor's address on the Internet.
var carrierNAT = netip.MustParsePrefix("100.64.0.0/10")

// edgeHeader is the visitor CF-Connecting-IP names, if it is an address a
// visitor can have.
func edgeHeader(r *http.Request) (string, bool) {
	a, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("CF-Connecting-IP")))
	if err != nil || a.Zone() != "" {
		return "", false
	}
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || carrierNAT.Contains(a) || fromEdge(a.String()) {
		return "", false
	}
	return a.String(), true
}

// ViaEdge reports whether the request came through the CDN's networks.
func ViaEdge(r *http.Request) bool { return fromEdge(clientHop(r)) }

// EdgeNames reports whether the request came from the CDN's networks with a
// usable visitor address in its header, whether or not that counts (the
// Cloudflare check of a domain).
func EdgeNames(r *http.Request) bool {
	_, ok := edgeHeader(r)
	return ok && fromEdge(clientHop(r))
}

// Requests of the last hour or two, for the notices about the mode: through
// the CDN to one of the panel's own proxied names, and straight from public
// addresses. Anything else from the CDN's networks (a scanner with a made-up
// or foreign Host) counts as neither.
type window struct {
	mu           sync.Mutex
	hour         int64
	edge, direct [2]int64 // this hour, the one before
}

var seen window

func (w *window) turn(now time.Time) {
	h := now.Unix() / 3600
	switch {
	case h == w.hour:
	case h == w.hour+1:
		w.edge[1], w.direct[1] = w.edge[0], w.direct[0]
		w.edge[0], w.direct[0] = 0, 0
	default:
		w.edge, w.direct = [2]int64{}, [2]int64{}
	}
	w.hour = h
}

func (w *window) reset() {
	w.mu.Lock()
	w.edge, w.direct = [2]int64{}, [2]int64{}
	w.mu.Unlock()
}

// Note counts a request for Seen.
func Note(r *http.Request) { note(r, time.Now()) }

func note(r *http.Request, now time.Time) {
	hop := clientHop(r)
	e := fromEdge(hop)
	if e && !EdgeHost(r.Host) {
		return
	}
	if !e {
		if a, err := netip.ParseAddr(hop); err != nil || !a.Unmap().IsGlobalUnicast() || a.Unmap().IsPrivate() {
			return // this server's own requests, private networks
		}
	}
	seen.mu.Lock()
	seen.turn(now)
	if e {
		seen.edge[0]++
	} else {
		seen.direct[0]++
	}
	seen.mu.Unlock()
}

// Seen tells how many requests of this hour and the one before came through
// the CDN to the panel's proxied names, and how many straight from public
// addresses (both since the mode last changed).
func Seen() (throughEdge, straight int64) { return seenAt(time.Now()) }

func seenAt(now time.Time) (throughEdge, straight int64) {
	seen.mu.Lock()
	defer seen.mu.Unlock()
	seen.turn(now)
	return seen.edge[0] + seen.edge[1], seen.direct[0] + seen.direct[1]
}
