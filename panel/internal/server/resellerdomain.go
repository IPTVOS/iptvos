package server

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A reseller's own domain is a CNAME to Main only (owner, 20 Dec 2026: "Bayi
// => sadece Main domaine CNAME çakar.. MAİNDEN herşey çalışmalı BU XUI de de
// böyledi"). Everything its viewers use answers on Main under that name:
// the player API, playlists and the guide (their links take the name the
// viewer came in on), the set-top box portal, the customer area with the
// reseller's brand, and the streams, which Main sends on to the load
// balancers as for every viewer. HTTP always (old set-top boxes); HTTPS
// once Caddy got the name's certificate on its first visit (on-demand TLS,
// branding's /api/tls/allowed). The reseller never
// sees a stream server's address.
//
//	GET /api/admin/my-domain  the reseller's domain, where to point it and whether it does

// MainTargetsAPI tells Main's names and public addresses (package
// streamlink).
type MainTargetsAPI interface {
	MainTargets() (names, ips []string)
}

// MyDomain is the answer of GET /api/admin/my-domain.
type MyDomain struct {
	// URL: the address the reseller's lines use (its own DNS, or the one of
	// an account above it: Inherited); "" none.
	URL       string `json:"url"`
	Domain    string `json:"domain"`
	Inherited bool   `json:"inherited"`
	// Port: a port the address names other than 80 and 443, where Main does
	// not answer; "" none.
	Port string `json:"port,omitempty"`
	// Targets: Main's names (point a CNAME record at the first); IPs: Main's
	// addresses (an A record when Main has no name).
	Targets []string `json:"targets"`
	IPs     []string `json:"ips"`
	// HTTPS: Main gets a certificate for the name on its first visit (Caddy
	// runs beside the panel, or the panel has a domain); else HTTP only.
	HTTPS bool `json:"https"`
	// Check: where the name points now (nil: no domain, or an IP address).
	Check *domains.Pointing `json:"check"`
}

type myDomain struct {
	st        *store.Store
	b         *i18n.Bundle
	main      MainTargetsAPI // nil: the engine is off (the panel's own address only)
	publicURL string
	caddy     bool // installed with Caddy (CADDY_CERT_DIR in core.env)
	resolver  domains.Resolver

	mu    sync.Mutex
	cache map[string]cachedPointing
}

type cachedPointing struct {
	p  domains.Pointing
	at time.Time
}

// pointingTTL: a domain's check is reused this long (the page asks every 30 s).
const pointingTTL = time.Minute

func registerMyDomain(mux *http.ServeMux, d Deps) {
	h := &myDomain{st: d.Store, b: d.Bundle, publicURL: d.PublicURL, caddy: os.Getenv("CADDY_CERT_DIR") != "", resolver: net.DefaultResolver, cache: map[string]cachedPointing{}}
	if mt, ok := d.Engine.(MainTargetsAPI); ok && d.Engine != nil {
		h.main = mt
	}
	mux.HandleFunc("GET /api/admin/my-domain", d.Auth.ProtectAny(h.get))
}

func (h *myDomain) get(w http.ResponseWriter, r *http.Request) {
	p := adminauth.PrincipalFrom(r.Context())
	if p == nil || p.IsStaff() || p.Admin == nil || !store.IsResellerRole(p.Admin.Role) {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
		return
	}
	dns, err := h.st.EffectiveDNS(r.Context(), p.Admin.ID)
	if err != nil {
		httpx.Error(w, r, h.b, http.StatusInternalServerError, "error.internal")
		return
	}
	httpx.JSON(w, http.StatusOK, h.view(r.Context(), dns, !strings.EqualFold(strings.TrimRight(dns, "/"), strings.TrimRight(p.Admin.DNS, "/"))))
}

func (h *myDomain) view(ctx context.Context, dns string, inherited bool) MyDomain {
	v := MyDomain{URL: dns, Inherited: inherited && dns != "", Targets: []string{}, IPs: []string{}}
	var mainIPs []string // compared with, shown only when Main has no name
	if h.main != nil {
		v.Targets, mainIPs = h.main.MainTargets()
		if len(v.Targets) == 0 {
			v.IPs = mainIPs
		}
	} else if u, err := url.Parse(h.publicURL); err == nil {
		if host := domains.HostOnly(u.Host); host != "" && net.ParseIP(strings.Trim(host, "[]")) == nil {
			v.Targets = []string{host}
		} else if host != "" {
			v.IPs = []string{strings.Trim(host, "[]")}
		}
	}
	if u, err := url.Parse(h.publicURL); err == nil {
		host := domains.HostOnly(u.Host)
		v.HTTPS = h.caddy || host != "" && net.ParseIP(strings.Trim(host, "[]")) == nil
	}
	if dns == "" {
		return v
	}
	host, port := domains.HostPort(dns)
	v.Domain = host
	if port != "" && port != "80" && port != "443" {
		v.Port = port
	}
	// a public name only: the panel's own resolver also knows names such
	// as localhost or its containers', whose addresses no reseller sees
	if !domains.ValidHost(host) || strings.HasSuffix(host, ".localhost") {
		return v
	}
	if h.main == nil {
		mainIPs = v.IPs
	}
	pt := h.pointing(ctx, host, v.Targets, mainIPs)
	v.Check = &pt
	return v
}

func (h *myDomain) pointing(ctx context.Context, host string, targets, ips []string) domains.Pointing {
	h.mu.Lock()
	c, ok := h.cache[host]
	h.mu.Unlock()
	if ok && time.Since(c.at) < pointingTTL {
		return c.p
	}
	p := domains.CheckPointing(ctx, h.resolver, host, targets, ips)
	h.mu.Lock()
	for k, v := range h.cache { // the cache stays small: old answers leave
		if time.Since(v.at) >= pointingTTL {
			delete(h.cache, k)
		}
	}
	h.cache[host] = cachedPointing{p: p, at: time.Now()}
	h.mu.Unlock()
	return p
}
