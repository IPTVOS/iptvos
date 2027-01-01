package server

import (
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/admin"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/apiv1"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/branding"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
	"github.com/IPTVOS/iptvos/panel/internal/xtream/account"
)

// TestPublicRoutes builds the public mux with every handler registered: a
// conflicting pattern panics here, not when the panel starts. A v1 path the
// API has no route for gets a v1 not_found (the GET side, past the panels'
// pages, is covered by apiv1's TestNotFound).
func TestPublicRoutes(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.DiscardHandler))
	guard := &adminauth.Service{}
	adm := &admin.Handler{}
	v1 := apiv1.New(guard, nil, b, log, "v0.0.0-test")
	v1.SetLines(adm.Lines())
	d := Deps{
		Bundle:  b,
		Log:     log,
		Xtream:  &xtream.Handler{},
		Account: &account.Handler{},
		Admin:   adm,
		APIv1:   v1,
		Auth:    guard,
		Billing: &billing.Service{},
		Set:     &settings.Service{},
		Brands:  &branding.Service{},
		Domains: &domains.Service{},
	}
	h := Public(d)
	for _, path := range []string{"/api/v1/lines/7", "/api/v1/ping", "/api/v1/lines/7/nothing"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", path, nil))
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"not_found"`) {
			t.Errorf("POST %s: %d %s, want 404 not_found", path, rec.Code, rec.Body.String())
		}
	}

	// the engine off without a link host (#170): its API is still there, for
	// admins only, to say what is missing: the guard answers here (this
	// test's empty guard with an error), not the mux's 404
	d.EngineOff = "error.engine_no_link_host"
	h = Public(d)
	for _, r := range [][2]string{{"GET", "/api/admin/engine"}, {"POST", "/api/admin/engine/install"}, {"POST", "/api/admin/engine/servers"}} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(r[0], r[1], nil))
		if rec.Code == http.StatusNotFound || rec.Code == http.StatusOK {
			t.Errorf("%s %s without a session: %d, want the guard's refusal", r[0], r[1], rec.Code)
		}
	}
	if b.T("en", "error.engine_no_link_host") == "error.engine_no_link_host" {
		t.Error("error.engine_no_link_host has no English text")
	}
}

// TestEngineOff: an admin gets 404 (the pages' "engine off") with the key and
// its text (#170).
func TestEngineOff(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	engineOff(b, "error.engine_no_link_host")(rec, httptest.NewRequest("POST", "/api/admin/engine/install", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusNotFound || !strings.Contains(body, `"code":"error.engine_no_link_host"`) || !strings.Contains(body, "iptvos engine on") {
		t.Errorf("%d %s, want 404 with the key and its text", rec.Code, body)
	}
}

type movedTo string

func (m movedTo) Moved() (bool, string) { return m != "", string(m) }

// TestMovedGuard: a panel that moved to another server (#147) takes no
// changes; reading, signing in and out, keeping a session and the move's
// own routes stay; the customer area gets the moved notice with the new
// address for everything else.
func TestMovedGuard(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	const to = "https://new.example.com"
	for _, c := range []struct {
		moved        movedTo
		method, path string
		want         int
	}{
		{"", "POST", "/api/admin/lines", http.StatusTeapot},
		{"", "GET", "/api/account/session", http.StatusTeapot},
		{to, "POST", "/api/admin/lines", http.StatusConflict},
		{to, "DELETE", "/api/admin/lines/3", http.StatusConflict},
		{to, "GET", "/api/admin/lines", http.StatusTeapot},
		{to, "POST", "/api/auth/login", http.StatusTeapot},
		{to, "POST", "/api/auth/login/2fa", http.StatusTeapot},
		{to, "POST", "/api/auth/logout", http.StatusTeapot},
		{to, "POST", "/api/auth/touch", http.StatusTeapot},
		{to, "POST", "/api/auth/loginx", http.StatusConflict},
		{to, "POST", "/api/admin/move/finish", http.StatusTeapot},
		{to, "POST", "/api/admin/move", http.StatusTeapot},
		{to, "POST", "/api/admin/movement", http.StatusConflict},
		{to, "POST", "/api/admin/moved", http.StatusConflict},
		{to, "GET", "/live/u/p/1.ts", http.StatusTeapot},
		// the customer area: sign in, out and keep the session; everything else the notice
		{to, "POST", "/api/account/login", http.StatusTeapot},
		{to, "POST", "/api/account/logout", http.StatusTeapot},
		{to, "POST", "/api/account/touch", http.StatusTeapot},
		{to, "POST", "/api/account/orders", http.StatusGone},
		{to, "POST", "/api/account/lines/4/renew", http.StatusGone},
		{to, "GET", "/api/account/session", http.StatusGone},
	} {
		w := httptest.NewRecorder()
		movedGuard(b, c.moved, ok).ServeHTTP(w, httptest.NewRequest(c.method, c.path, nil))
		if w.Code != c.want {
			t.Errorf("%v %s %s: %d, want %d", c.moved != "", c.method, c.path, w.Code, c.want)
			continue
		}
		if w.Code == http.StatusTeapot {
			continue
		}
		var body struct {
			Error   struct{ Code, Message string }
			MovedTo string `json:"moved_to"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.MovedTo != to || body.Error.Code != "error.move_moved_to" ||
			!strings.Contains(body.Error.Message, to) {
			t.Errorf("%s %s: the notice %s", c.method, c.path, w.Body.String())
		}
	}
}

// fakeMain is Main's play domains: name → marked for the panels.
type fakeMain map[string]bool

func (f fakeMain) MainHost(host string) (bool, bool) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	panel, known := f[strings.ToLower(host)]
	return known, panel
}

// TestMainViewerOnlyHosts (owner, 19 Dec 2026): on a Main name without the
// panel mark the panels' API, their sign-in and their pages answer 404,
// over HTTP (from Caddy, which would otherwise redirect or refuse) and over
// HTTPS; players and the customer area answer. The panel's own address, an
// IP address, a Main name marked for the panels and a panel domain of
// Settings › Domains are not affected.
func TestMainViewerOnlyHosts(t *testing.T) {
	mh := fakeMain{"tv.example.test": false, "admin.example.test": true, "dom.example.test": false}
	rules, viewerOnly := mainHostRules(func(string) (bool, bool) { return false, true }, mh,
		func(h string) bool { return strings.HasPrefix(h, "dom.example.test") })
	for host, want := range map[string]bool{"tv.example.test": false, "TV.example.test:443": false, "admin.example.test": true,
		"dom.example.test": true, "panel.example.test": true, "203.0.113.7": true} {
		if _, panels := rules(host); panels != want {
			t.Errorf("rules(%s): panels %v, want %v", host, panels, want)
		}
	}
	paths := func() (string, string) { return "adm1n", "res3ll" }
	h := mainViewerOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) }), viewerOnly, paths)
	for _, c := range []struct {
		method, host, path string
		proto              string
		want               int
	}{
		{"GET", "tv.example.test", "/api/admin/engine", "https", http.StatusNotFound},
		{"GET", "tv.example.test", "/api/admin/engine", "http", http.StatusNotFound},
		{"POST", "tv.example.test:80", "/api/auth/login", "http", http.StatusNotFound},
		{"POST", "tv.example.test", "/api/auth/login", "https", http.StatusNotFound},
		{"GET", "tv.example.test", "/api/reseller/lines", "https", http.StatusNotFound},
		{"GET", "tv.example.test", "/adm1n/", "http", http.StatusNotFound},
		{"GET", "tv.example.test", "/adm1n", "https", http.StatusNotFound},
		{"GET", "tv.example.test", "/res3ll/lines", "http", http.StatusNotFound},
		// players and the customer area
		{"GET", "tv.example.test", "/player_api.php", "http", http.StatusTeapot},
		{"GET", "tv.example.test", "/live/u/p/1.ts", "http", http.StatusTeapot},
		{"GET", "tv.example.test", "/account", "https", http.StatusTeapot},
		{"POST", "tv.example.test", "/api/account/login", "https", http.StatusTeapot},
		{"GET", "tv.example.test", "/", "http", http.StatusTeapot},
		// the hosts the panels answer on
		{"GET", "panel.example.test", "/api/admin/engine", "https", http.StatusTeapot},
		{"GET", "203.0.113.7", "/adm1n/", "http", http.StatusTeapot},
		{"POST", "admin.example.test", "/api/auth/login", "https", http.StatusTeapot},
		{"GET", "dom.example.test", "/adm1n/", "https", http.StatusTeapot},
	} {
		req := httptest.NewRequest(c.method, c.path, nil)
		req.Host = c.host
		req.Header.Set("X-Forwarded-Proto", c.proto)
		req.RemoteAddr = "127.0.0.1:5000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s %s%s (%s): %d, want %d", c.method, c.host, c.path, c.proto, rec.Code, c.want)
		}
	}
}
