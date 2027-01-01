package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/clientip"
)

// testHosts: shop.example.com is the shop; panels only on panel.example.com, example.com (httptest) and hosts without a dot.
func testHosts(host string) (bool, bool) {
	if host == "shop.example.com" {
		return true, false
	}
	return false, host == "panel.example.com" || host == "example.com" || !strings.Contains(host, ".")
}

func TestPanels(t *testing.T) {
	panelIndex = asset{Data: []byte("<html><head></head><body></body></html>"), CType: "text/html"}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	h := Panels(next, "", func() (string, string) { return "x7k2p9q", "partners" }, testHosts, nil)
	get := func(p string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		return rec
	}
	if rec := get("/admin/"); rec.Code != http.StatusNotFound {
		t.Fatalf("/admin/ with another code: %d", rec.Code)
	}
	rec := get("/x7k2p9q/lines")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"base":"/x7k2p9q"`) || !strings.Contains(rec.Body.String(), `"kind":"admin"`) {
		t.Fatalf("admin page: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("headers: %v", rec.Header())
	}
	rec = get("/partners/register")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `"kind":"reseller"`) || strings.Contains(body, "x7k2p9q") {
		t.Fatalf("reseller page must not reveal the admin code: %s", body)
	}
	if rec := get("/x7k2p9q"); rec.Code != http.StatusFound || rec.Header().Get("Location") != "/x7k2p9q/" {
		t.Fatalf("redirect: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	post := httptest.NewRecorder()
	h.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/x7k2p9q/", nil))
	if post.Code != http.StatusNotFound {
		t.Fatalf("POST goes to the router: %d", post.Code)
	}
}

func TestPanelsDomains(t *testing.T) {
	panelIndex = asset{Data: []byte("<html><head></head><body></body></html>"), CType: "text/html"}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := Panels(next, "", func() (string, string) { return "x7k2p9q", "partners" }, testHosts, nil)
	get := func(host, p string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	// "/" opens the customer area, on the shop's domain the shop.
	if rec := get("panel.example.com", "/"); rec.Code != http.StatusFound || rec.Header().Get("Location") != "/account" {
		t.Fatalf("panel root: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := get("Shop.Example.com:443", "/"); rec.Code != http.StatusFound || rec.Header().Get("Location") != "/shop" {
		t.Fatalf("shop root: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	// The panels are not served on the shop's domain, the rest goes on.
	if rec := get("shop.example.com", "/x7k2p9q/"); rec.Code != http.StatusNotFound {
		t.Fatalf("admin on the shop domain: %d", rec.Code)
	}
	if rec := get("shop.example.com", "/partners/"); rec.Code != http.StatusNotFound {
		t.Fatalf("reseller panel on the shop domain: %d", rec.Code)
	}
	if rec := get("shop.example.com", "/shop/restream"); rec.Code != http.StatusTeapot {
		t.Fatalf("shop page: %d", rec.Code)
	}
	if rec := get("panel.example.com", "/x7k2p9q/"); rec.Code != http.StatusOK {
		t.Fatalf("admin on the panel domain: %d", rec.Code)
	}
}

func TestPanelsOnlyOnPanelDomains(t *testing.T) {
	panelIndex = asset{Data: []byte("<html><head></head><body></body></html>"), CType: "text/html"}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := Panels(next, "", func() (string, string) { return "x7k2p9q", "partners" }, testHosts,
		func(host string) (string, bool) { return "Brand", host == "reseller.example.org" })
	get := func(host, p string) int {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := get("other.example.com", "/x7k2p9q/"); c != http.StatusNotFound {
		t.Fatalf("admin on a non-panel domain: %d", c)
	}
	if c := get("reseller.example.org", "/partners/"); c != http.StatusOK {
		t.Fatalf("reseller panel on its reseller domain: %d", c)
	}
	if c := get("reseller.example.org", "/x7k2p9q/"); c != http.StatusNotFound {
		t.Fatalf("admin on a reseller domain: %d", c)
	}
	if c := get("other.example.com", "/account"); c != http.StatusTeapot {
		t.Fatalf("customer area elsewhere: %d", c)
	}
}

// TestPanelAPIOverHTTP (#192): with HTTPS, the panels' API refuses plain
// HTTP from the proxy; the player API and the stream paths stay on HTTP,
// and a local call without the proxy's header is not touched.
func TestPanelAPIOverHTTP(t *testing.T) {
	if err := clientip.SetTrustedProxies("192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientip.SetTrustedProxies("") })
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	paths := func() (string, string) { return "x7k2p9q", "partners" }
	call := func(h http.Handler, method, path, proto string) int {
		r := httptest.NewRequest(method, path, nil)
		r.RemoteAddr = "192.0.2.1:4000"
		if proto != "" {
			r.Header.Set("X-Forwarded-Proto", proto)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Code
	}
	h := Panels(next, "https://panel.example.com", paths, testHosts, nil)
	for _, c := range []struct {
		method, path, proto string
		want                int
	}{
		{"POST", "/api/auth/login", "http", http.StatusForbidden},
		{"GET", "/api/admin/lines", "http", http.StatusForbidden},
		{"POST", "/api/account/login", "http", http.StatusForbidden},
		// M4: the WHMCS module's bearer key and the shop's orders and trials
		{"GET", "/api/v1/ping", "http", http.StatusForbidden},
		{"POST", "/api/v1/lines", "http", http.StatusForbidden},
		{"POST", "/api/v1/sso", "http", http.StatusForbidden},
		{"POST", "/api/shop/order", "http", http.StatusForbidden},
		{"POST", "/api/shop/trial", "http", http.StatusForbidden},
		{"GET", "/api/shop/order/abc", "http", http.StatusForbidden},
		{"POST", "/api/v1/lines", "https", http.StatusTeapot},
		{"POST", "/api/shop/order", "https", http.StatusTeapot},
		{"GET", "/api/v1/ping", "", http.StatusTeapot}, // the host's own health check
		{"POST", "/api/auth/login", "https", http.StatusTeapot},
		{"POST", "/api/auth/login", "", http.StatusTeapot}, // no proxy header: a local call
		{"GET", "/player_api.php", "http", http.StatusTeapot},
		{"GET", "/get.php", "http", http.StatusTeapot},
		{"GET", "/live/a/b/1.ts", "http", http.StatusTeapot},
		{"GET", "/stalker_portal/server/load.php", "http", http.StatusTeapot},
	} {
		if got := call(h, c.method, c.path, c.proto); got != c.want {
			t.Errorf("%s %s over %q: %d, want %d", c.method, c.path, c.proto, got, c.want)
		}
	}
	// without HTTPS everything stays on HTTP
	if got := call(Panels(next, "", paths, testHosts, nil), "POST", "/api/auth/login", "http"); got != http.StatusTeapot {
		t.Errorf("without HTTPS: %d", got)
	}
}

// An access code that was saved before the panel took the word into use for
// a route of its own (/epg/…, /player_api/…) goes on opening the panel: the
// panels answer their code before the router sees the request.
func TestPanelsAnswerASavedCodeBeforeTheRouter(t *testing.T) {
	panelIndex = asset{Data: []byte("<html><head></head><body></body></html>"), CType: "text/html"}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := Panels(next, "", func() (string, string) { return "epg", "player_api" }, testHosts, nil)
	for path, kind := range map[string]string{"/epg/": "admin", "/epg/lines/12": "admin", "/player_api/": "reseller", "/player_api/lines/12": "reseller"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"kind":"`+kind+`"`) {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
}
