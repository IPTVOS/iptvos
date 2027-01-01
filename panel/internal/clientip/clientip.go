// Package clientip tells who a request came from: the remote address, or –
// behind a trusted proxy (the local Caddy) – the client in X-Forwarded-For,
// or – when that hop is one of Cloudflare's – the visitor in
// CF-Connecting-IP; and whether the client used HTTPS. It carries nothing
// else, so the load balancers' agent and the streaming servers may use it.
package clientip

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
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
// when that hop is one of Cloudflare's, the visitor in CF-Connecting-IP.
func ClientIP(r *http.Request) string {
	ip := clientHop(r)
	if c := edgeClient(r, ip); c != "" {
		return c // the visitor behind Cloudflare
	}
	return ip
}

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

// Edge networks (Cloudflare): requests whose last hop is one of them carry
// the visitor's address in CF-Connecting-IP. Only those hops are believed – a
// request straight to the server with a made-up header keeps its own address.
//
// The networks are believed whether the Cloudflare mode is on or off. With
// the mode off and a domain behind Cloudflare, every visitor would else have
// one of Cloudflare's addresses, and one ban or limit would hit them all.
// Leaving Cloudflare's addresses out of bans and limits instead would give
// anyone who comes through Cloudflare unlimited tries. The header is as safe
// off as on: Cloudflare sets it itself and takes no value from the visitor.

var (
	edge     atomic.Pointer[[]netip.Prefix]
	edgeMode atomic.Bool
	// requests since the mode last changed: through the CDN, and straight
	// from public addresses (Seen)
	viaEdge, direct atomic.Int64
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
		viaEdge.Store(0)
		direct.Store(0)
	}
}

// EdgeOn reports whether the operator runs the panel behind the CDN (edge mode).
func EdgeOn() bool { return edgeMode.Load() }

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

// edgeClient is the visitor behind the CDN hop ip ("" = not from the CDN).
func edgeClient(r *http.Request, ip string) string {
	if !fromEdge(ip) {
		return ""
	}
	v := strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))
	if a, err := netip.ParseAddr(v); err == nil {
		return a.Unmap().String()
	}
	return ""
}

// ViaEdge reports whether the request came through the CDN.
func ViaEdge(r *http.Request) bool { return fromEdge(clientHop(r)) }

// Note counts a request for Seen: through the CDN, or straight from a public
// address. This server's own requests and private networks count as neither.
func Note(r *http.Request) {
	hop := clientHop(r)
	if fromEdge(hop) {
		viaEdge.Add(1)
		return
	}
	if a, err := netip.ParseAddr(hop); err == nil && a.Unmap().IsGlobalUnicast() && !a.Unmap().IsPrivate() {
		direct.Add(1)
	}
}

// Seen tells how many requests came through the CDN and how many straight
// from public addresses since the mode last changed (or the panel started).
func Seen() (throughEdge, straight int64) { return viaEdge.Load(), direct.Load() }
