// Package web embeds the React panel (admin and reseller panel under their
// access codes), the customer area with the web player (/account,
// /account/player) and the shop (/shop).
//
// All are built from ui/ (Vite, three pages) into admin_dist and embedded at
// compile time, so the running container needs no Node.js. Build it with
// `npm --prefix ui run build` before `go build` outside Docker.
package web

import (
	"bytes"
	"embed"
	"encoding/json"
	"html"
	"net"
	"net/http"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/webasset"
)

//go:embed all:admin_dist
var adminFS embed.FS

type asset = webasset.Asset

func loadAdmin() map[string]asset { return webasset.Load(adminFS, "admin_dist") }

func serveAsset(w http.ResponseWriter, r *http.Request, a asset, cache string) {
	webasset.Serve(w, r, a, cache)
}

func Register(mux *http.ServeMux) { register(mux, loadAdmin()) }

func register(mux *http.ServeMux, assets map[string]asset) {
	notBuilt := asset{Data: []byte("UI not built: run `npm --prefix panel/ui run build`"), CType: "text/plain; charset=utf-8"}
	page := func(name string) asset {
		if a, ok := assets[name]; ok {
			return a
		}
		return notBuilt
	}
	// The web player is part of the customer area (ui/player.html).
	playerPage := page("player.html")
	player := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		serveAsset(w, r, playerPage, "no-cache")
	}
	mux.HandleFunc("GET /account/player", player)
	// Search engines index the shop only (never the panels; their paths stay unnamed).
	mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("User-agent: *\nAllow: /shop\nDisallow: /account\nDisallow: /api/\nDisallow: /static/\n"))
	})
	// Customer area and shop: the third page of the build (ui/account.html).
	accountPage := page("account.html")
	account := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		serveAsset(w, r, accountPage, "no-cache")
	}
	for _, p := range []string{"/account", "/account/{page}", "/account/lines/{id}", "/account/tickets/{id}", "/account/help/{id}", "/status"} {
		mux.HandleFunc("GET "+p, account)
	}
	// A typed or pasted trailing slash lands on the page instead of a 404.
	for _, p := range []string{"/account", "/shop", "/status"} {
		mux.Handle("GET "+p+"/{$}", http.RedirectHandler(p, http.StatusMovedPermanently))
	}
	// The shop is the same page with its own tab title.
	shopPage := accountPage
	shopPage.GZ = nil // the compressed copy still has the customer title
	shopPage.Data = bytes.Replace(accountPage.Data, []byte("<title>IPTVOS | Customer</title>"), []byte("<title>IPTVOS | Shop</title>"), 1)
	shop := func(w http.ResponseWriter, r *http.Request) { serveAsset(w, r, shopPage, "no-cache") }
	for _, p := range []string{"/shop", "/shop/{page}", "/shop/order/{ref}"} {
		mux.HandleFunc("GET "+p, shop)
	}
	// Static files of all pages. Content-hashed build output is cached forever.
	mux.HandleFunc("GET /static/assets/{file}", func(w http.ResponseWriter, r *http.Request) {
		a, ok := assets["assets/"+r.PathValue("file")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		serveAsset(w, r, a, "public, max-age=31536000, immutable")
	})
	mux.HandleFunc("GET /static/{file}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("file")
		a, ok := assets[name]
		if !ok || strings.HasSuffix(name, ".html") {
			http.NotFound(w, r)
			return
		}
		serveAsset(w, r, a, "public, max-age=3600")
	})
	// the logo's font (ui/public/fonts, named by the pages' CSS)
	mux.HandleFunc("GET /static/fonts/{file}", func(w http.ResponseWriter, r *http.Request) {
		a, ok := assets["fonts/"+r.PathValue("file")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		serveAsset(w, r, a, "public, max-age=86400")
	})
	panelIndex = page("index.html")
}

// panelIndex is the admin / reseller panel page (ui/index.html).
var panelIndex asset

// panelAPI: the panels' own API (sign-in, admin, reseller, customer
// area), the billing API WHMCS calls with its bearer key (/api/v1/) and the
// shop's orders and trials (/api/shop/: a customer's details, a trial
// line's credentials); not the player APIs.
func panelAPI(path string) bool {
	for _, p := range []string{"/api/auth/", "/api/admin/", "/api/reseller/", "/api/account/", "/api/v1/", "/api/shop/"} {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// Paths returns the access codes of the panels (first path segments).
type Paths func() (admin, reseller string)

// Hosts tells how a request host is served: shop = its "/" opens the shop
// and no panel is served there; panels = the panels may be served there.
type Hosts func(host string) (shop, panels bool)

// Brands tells whether host is a reseller domain and its brand name ("" =
// none); nil = no reseller branding.
type Brands func(host string) (name string, domain bool)

// Panels serves the admin panel under its access code and the reseller panel
// under its own, like XUI: /<admin-code>/… and /<reseller-code>/…. The codes
// can change at runtime (Settings), so this sits in front of the router
// instead of being a route. Each page learns only its own base path (the
// reseller page never sees the admin code); the admin page also gets the
// reseller path to show it. With an https publicURL, panel, customer area and
// shop are redirected from plain http to https.
func Panels(next http.Handler, publicURL string, paths Paths, hosts Hosts, brands Brands) http.Handler {
	secure := strings.HasPrefix(publicURL, "https://")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// #192: once the panel has HTTPS, its sign-ins, its panels' API, the
		// billing API (WHMCS) and the shop refuse plain HTTP from the proxy
		// (a password, a session or an API key must not travel in clear
		// text); the player API (get.php, player_api.php,
		// the stream paths, the portal) stays on HTTP for old set-top boxes.
		if secure && httpx.FromTrustedProxy(r) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "http") && panelAPI(r.URL.Path) {
			http.Error(w, "HTTPS required: open the panel at "+publicURL, http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		first, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		admin, reseller := paths()
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.ToLower(host)
		onShop, panelsOK := false, true
		if hosts != nil {
			onShop, panelsOK = hosts(host)
		}
		kind := ""
		switch first {
		case admin:
			kind = "admin"
		case reseller:
			kind = "reseller"
		}
		brand, domain := "", false
		if brands != nil {
			brand, domain = brands(r.Host)
		}
		if secure && httpx.FromTrustedProxy(r) && httpx.Scheme(r) == "http" &&
			(kind != "" || first == "account" || first == "shop" || first == "") {
			target := publicURL
			if domain || onShop { // reseller and shop domains keep their name (Caddy gets the certificate on demand)
				target = "https://" + host
			}
			http.Redirect(w, r, target+r.URL.RequestURI(), http.StatusMovedPermanently)
			return
		}
		// "/" opens the shop on its own domain, else the customer area.
		if r.URL.Path == "/" {
			to := "/account"
			if onShop {
				to = "/shop"
			}
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		// The panels only answer on their domains (resellers also on their own).
		if kind != "" && (onShop || !panelsOK && !(kind == "reseller" && domain)) {
			http.NotFound(w, r)
			return
		}
		if kind == "" {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/"+first {
			http.Redirect(w, r, "/"+first+"/", http.StatusFound)
			return
		}
		cfg := map[string]string{"base": "/" + first, "kind": kind}
		if kind == "admin" {
			cfg["reseller"] = "/" + reseller
		}
		js, _ := json.Marshal(cfg) // json.Marshal escapes "<"
		title := "IPTVOS | Admin"
		if kind == "reseller" {
			title = "IPTVOS | Reseller"
			if brand != "" {
				title = html.EscapeString(brand) + " | Reseller"
			}
		}
		data := bytes.Replace(panelIndex.Data, []byte("<title>IPTVOS | Admin</title>"), []byte("<title>"+title+"</title>"), 1)
		page := asset{CType: panelIndex.CType, Data: bytes.Replace(data, []byte("</head>"),
			[]byte(`<script type="application/json" id="panel-data">`+string(js)+"</script></head>"), 1)} // data, not code: the pages allow no inline scripts
		h := w.Header()
		h.Set("X-Robots-Tag", "noindex, nofollow")
		h.Set("Referrer-Policy", "no-referrer") // the access code stays out of other sites' logs
		serveAsset(w, r, page, "no-store")
	})
}
