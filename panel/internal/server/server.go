// Package server wires handlers into the public and internal HTTP muxes.
package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/altcha"
	"github.com/IPTVOS/iptvos/panel/internal/xtream/account"

	"github.com/IPTVOS/iptvos/panel/internal/admin"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/apiv1"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/branding"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
	"github.com/IPTVOS/iptvos/panel/internal/web"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

type Deps struct {
	Bundle  *i18n.Bundle
	Log     *i18n.Logger
	Store   *store.Store
	Cache   *cache.Cache
	Xtream  *xtream.Handler
	Account *account.Handler // customer area and shop
	Admin   *admin.Handler
	APIv1   *apiv1.API // Reseller API v1 (/api/v1/…)
	Auth    *adminauth.Service
	Billing *billing.Service
	Set     *settings.Service
	Brands  *branding.Service
	Domains *domains.Service
	Altcha  *altcha.Service
	// Storefronts: which one a host belongs to, their rendered pages and the
	// panel's API for them.
	Fronts   *storefront.Resolver
	Site     SiteService
	SFManage ManageService
	// PublicURL: with https, panel pages are redirected from http to https.
	PublicURL string
	// Engine is the stream engine's admin API (package streamlink); nil: off.
	Engine EngineAPI
	// EngineOff: with Engine nil, the error key its API answers with (404,
	// so the pages still treat the engine as off) when the engine is off
	// for a reason the operator can fix (#170); empty: a plain 404.
	EngineOff string
	// Move: whether this panel moved to another server (#147, mainmove);
	// nil: never.
	Move MovedState
}

// MovedState tells whether the panel moved to another server.
type MovedState interface {
	Moved() (bool, string)
}

// MainHostAPI tells whether a host is one of Main's play domains and
// whether it serves the panels (owner, 19 Dec 2026: a Main name serves
// viewers only unless it is marked for the panel).
type MainHostAPI interface {
	MainHost(host string) (known, panel bool)
}

// EngineAPI registers the stream servers' admin routes.
type EngineAPI interface {
	Register(mux *http.ServeMux, protect, view func(http.HandlerFunc) http.HandlerFunc, b *i18n.Bundle)
}

// SiteService renders the pages of storefronts on their own hosts.
type SiteService interface {
	Middleware(next http.Handler) http.Handler
	Register(mux *http.ServeMux)
}

// ManageService is the panel's API for storefronts.
type ManageService interface {
	Register(mux *http.ServeMux, guard *adminauth.Service)
}

// Public serves players, the admin API and the web player (port 8080).
func Public(d Deps) http.Handler {
	mux := http.NewServeMux()
	d.Xtream.Register(mux)
	d.Account.Register(mux)
	d.Admin.Register(mux)
	var routes http.Handler = mux
	if d.APIv1 != nil {
		d.APIv1.Register(mux)
		routes = d.APIv1.NotFound(mux, mux)
	}
	d.Auth.Register(mux)
	d.Auth.RegisterAdmins(mux)
	d.Billing.Register(mux, d.Auth)
	web.Register(mux)
	if d.Site != nil {
		d.Site.Register(mux)
	}
	if d.SFManage != nil {
		d.SFManage.Register(mux, d.Auth)
	}
	d.Brands.Register(mux)
	registerMyDomain(mux, d) // a reseller's domain: a CNAME to Main
	if d.Altcha != nil {
		d.Altcha.Register(mux) // challenges for the public forms
	}
	if d.Engine != nil {
		d.Engine.Register(mux, func(f http.HandlerFunc) http.HandlerFunc { return d.Auth.Protect("admin", f) },
			func(f http.HandlerFunc) http.HandlerFunc {
				return d.Auth.Protect("viewer", func(w http.ResponseWriter, r *http.Request) {
					if p := adminauth.PrincipalFrom(r.Context()); p == nil || p.Role == "viewer" {
						r = r.WithContext(streamlink.WithoutAddresses(r.Context()))
					}
					f(w, r)
				})
			}, d.Bundle)
	} else if d.EngineOff != "" {
		off := d.Auth.Protect("admin", engineOff(d.Bundle, d.EngineOff))
		// the overview (Servers) and the two ways to add a server
		for _, p := range []string{"GET /api/admin/engine", "POST /api/admin/engine/install", "POST /api/admin/engine/servers"} {
			mux.HandleFunc(p, off)
		}
	}
	mux.HandleFunc("GET /api/i18n", func(w http.ResponseWriter, r *http.Request) {
		// The pages start in the panel's language (Settings › General), not the
		// browser's: the user picks another one with the language button.
		lang := d.Bundle.Resolve(r.URL.Query().Get("lang"))
		httpx.JSON(w, http.StatusOK, map[string]any{
			"lang":      lang,
			"supported": d.Bundle.Supported(),
			"messages":  d.Bundle.Messages(lang, "ui.", "error.", "admin.", "account.", "vendor.ed_", "m."), // + the e-mail editor's (newsletter), + the paid modules' own (m.<key>.…)
		})
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := d.Store.Ping(ctx); err != nil {
			httpx.JSON(w, http.StatusServiceUnavailable, map[string]string{"status": "db_down"})
			return
		}
		if err := d.Cache.Ping(ctx); err != nil {
			httpx.JSON(w, http.StatusServiceUnavailable, map[string]string{"status": "cache_down"})
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	paths := func() (string, string) {
		v := d.Set.Get()
		return v.AdminPath, v.ResellerPath
	}
	rules, viewerOnly := web.Hosts(d.Domains.Rules), func(string) bool { return false }
	if mh, ok := d.Engine.(MainHostAPI); ok {
		rules, viewerOnly = mainHostRules(d.Domains.Rules, mh, d.Domains.PanelDomain)
	}
	panels := web.Panels(routes, d.PublicURL, paths, rules, func(host string) (string, bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		name := ""
		if b := d.Brands.ForHost(ctx, host); b != nil {
			name = b.Name
		}
		return name, d.Brands.Domain(ctx, host)
	})
	// Every request carries its storefront (by host); on a storefront's own
	// host its rendered pages answer before the panel's routes.
	var public = mainViewerOnly(panels, viewerOnly, paths)
	if d.Site != nil {
		public = d.Site.Middleware(public)
	}
	if d.Fronts != nil {
		public = d.Fronts.Middleware(public)
	}
	if d.Move != nil {
		public = movedGuard(d.Bundle, d.Move, public)
	}
	return httpx.Middleware(d.Bundle, d.Log, d.Domains.Middleware(public)) // Domains: the domain check knows this panel by its answer
}

// movedGuard keeps a panel that moved to another server (#147) read only:
// its database is no longer the one in use, so a change made here would be
// lost. Signing in and out, keeping a session alive and the move's own
// routes stay; the viewers are refused by the stream engine (no tokens).
// The customer area (/api/account/) gets the moved notice for everything
// else, reading too: its pages show where the panel went (movedNotice).
func movedGuard(b *i18n.Bundle, m MovedState, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		moved, to := m.Moved()
		if !moved || !strings.HasPrefix(r.URL.Path, "/api/") || movedAllowed(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		account := strings.HasPrefix(r.URL.Path, "/api/account/")
		write := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
		if !account && !write {
			next.ServeHTTP(w, r)
			return
		}
		status := http.StatusConflict
		if account {
			status = http.StatusGone
		}
		movedNotice(w, r, b, status, to)
	})
}

// movedNotice: the error body every page shows, with the new panel's
// address in its message and in moved_to.
func movedNotice(w http.ResponseWriter, r *http.Request, b *i18n.Bundle, status int, to string) {
	if httpx.IsV1(r.URL.Path) { // the reseller API keeps its stable codes
		httpx.Error(w, r, b, status, "error.move_moved")
		return
	}
	key, msg := "error.move_moved", ""
	if to != "" {
		key = "error.move_moved_to"
		msg = b.T(i18n.LangFrom(r.Context()), key, "url", to)
	} else {
		msg = b.T(i18n.LangFrom(r.Context()), key)
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		MovedTo string `json:"moved_to,omitempty"`
	}
	body.Error.Code, body.Error.Message, body.MovedTo = key, msg, to
	httpx.JSON(w, status, body)
}

// movedAllowed: the routes a moved panel still serves as before.
func movedAllowed(p string) bool {
	switch p {
	case "/api/admin/move", "/api/auth/login", "/api/auth/login/2fa", "/api/auth/logout", "/api/auth/touch",
		"/api/auth/passkeys/login/begin", "/api/auth/passkeys/login/finish",
		"/api/account/login", "/api/account/logout", "/api/account/touch":
		return true
	}
	return strings.HasPrefix(p, "/api/admin/move/")
}

// mainHostRules adds Main's play domains to the panel's host rules (owner,
// 19 Dec 2026): a Main name serves the panels only when it is marked so (or
// is a panel domain of Settings › Domains); viewerOnly tells the others.
// The panel's own address and IP addresses are never Main's alone
// (MainHost): the operator is never locked out.
func mainHostRules(rules web.Hosts, mh MainHostAPI, panelDomain func(string) bool) (web.Hosts, func(host string) bool) {
	viewerOnly := func(host string) bool {
		known, panel := mh.MainHost(host)
		return known && !panel && !panelDomain(host)
	}
	return func(host string) (bool, bool) {
		shop, panels := rules(host)
		if known, panel := mh.MainHost(host); known && !shop {
			panels = panel || panelDomain(host)
		}
		return shop, panels
	}, viewerOnly
}

// mainViewerOnly answers 404 on a Main name that serves viewers only, over
// HTTP and HTTPS alike, for the panels' API and their sign-in
// (/api/admin/, /api/reseller/, /api/auth/) and the panels' pages (their
// access codes): no redirect to the panel's address, nothing that tells
// such a name belongs to a panel. Players, the portal, streams and the
// customer area answer as everywhere.
func mainViewerOnly(next http.Handler, viewerOnly func(host string) bool, paths web.Paths) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if viewerOnly(r.Host) && panelPath(r.URL.Path, paths) {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// panelPath: a path of the admin and reseller panels (their API, sign-in
// or pages).
func panelPath(path string, paths web.Paths) bool {
	for _, p := range []string{"/api/admin/", "/api/reseller/", "/api/auth/"} {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	admin, reseller := paths()
	return first != "" && (first == admin || first == reseller)
}

// engineOff answers the engine's routes while it is off (#170): 404, so the
// pages treat the engine as off, with the error key saying why.
func engineOff(b *i18n.Bundle, key string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		httpx.Error(w, r, b, http.StatusNotFound, key)
	}
}
