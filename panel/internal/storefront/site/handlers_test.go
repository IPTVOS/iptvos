package site

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// What stays the customer app on a storefront host: the shop page leads to
// the plans, the checkout and the account pass on, unseen by search engines.
func TestPassOn(t *testing.T) {
	pages := storefront.SamplePages("clean", []string{"en"}, store.SFAudience{})
	s := testService(t, &fakeSource{pg: pages})
	f := testFront("clean")
	passed := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { passed = true })
	for _, c := range []struct {
		path, to string
		noindex  bool
	}{
		{"/shop", "/pricing", false},
		{"/shop/", "/pricing", false},
		{"/shop/family", "/pricing#cat-family", false},
		{"/shop/faq", "/faq", false},
		{"/shop?trial=1", "", true},
		{"/shop/checkout?plan=line:1", "", true},
		{"/shop/order/AB12CD34", "", true},
		{"/shop/reseller", "", true},
		{"/account", "", true},
		{"/account/lines/3", "", true},
		{"/api/shop", "", false},
		{"/player_api.php", "", false},
	} {
		passed = false
		w := httptest.NewRecorder()
		s.passOn(w, httptest.NewRequest("GET", c.path, nil), f, next)
		if c.to != "" {
			if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != c.to || passed {
				t.Errorf("%s: %d to %q (passed on: %v), want a redirect to %q", c.path, w.Code, w.Header().Get("Location"), passed, c.to)
			}
			continue
		}
		if !passed {
			t.Errorf("%s: not passed on (%d)", c.path, w.Code)
		}
		if got := w.Header().Get("X-Robots-Tag") != ""; got != c.noindex {
			t.Errorf("%s: noindex = %v, want %v", c.path, got, c.noindex)
		}
	}
	// a storefront that is not open keeps its shop page (it says the shop is closed)
	f.Status = "draft"
	passed = false
	s.passOn(httptest.NewRecorder(), httptest.NewRequest("GET", "/shop", nil), f, next)
	if !passed {
		t.Error("the shop page of a draft is redirected")
	}
}

func TestMiddlewareWithoutStorefronts(t *testing.T) {
	s := testService(t, &fakeSource{})
	passed := 0
	h := s.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { passed++ }))
	for _, p := range []string{"/", "/pricing", "/shop", "/sitemap.xml", "/get.php"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", p, nil))
	}
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/shop/order", nil))
	if passed != 6 {
		t.Errorf("%d of 6 requests reached the panel's routes", passed)
	}
	// no preview without a valid token, on any method
	for _, m := range []string{"GET", "POST"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(m, "/_sf/north/render?preview=AbCdEf0123456789_-xyz", nil))
		if w.Code != http.StatusForbidden || w.Header().Get("X-Robots-Tag") == "" {
			t.Errorf("%s preview without a token store: %d", m, w.Code)
		}
	}
	if passed != 6 {
		t.Error("a preview request reached the panel's routes")
	}
	// an unknown review link never reaches the panel's routes
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/review/AbCdEf0123456789_-xyz", nil))
	if passed != 6 || w.Code != http.StatusNotFound {
		t.Errorf("review link without storefronts: %d (passed on: %v)", w.Code, passed != 6)
	}
}

// Serving a page: cached, revalidated, a variant per visitor when a hero
// runs a test.
func TestServePage(t *testing.T) {
	pg := allSections(t)
	s := testService(t, &fakeSource{pg: []store.StorefrontPage{pg}})
	f := testFront("bold")
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	get := func(path, cookie string, rt route) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("User-Agent", "Mozilla/5.0")
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		w := httptest.NewRecorder()
		s.page(w, r, f, rt, next)
		return w
	}
	w := get("/", "", route{Kind: routePage, Lang: "en"})
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("home: %d %v", w.Code, w.Header())
	}
	set := w.Header().Get("Set-Cookie")
	if !strings.HasPrefix(set, "sf_ab=hero-1:") || !strings.Contains(set, "Max-Age=2592000") || strings.Contains(set, "HttpOnly") {
		t.Errorf("A/B cookie: %q", set)
	}
	if w.Header().Get("Cache-Control") != cachePrivate {
		t.Errorf("a page under test is cached as %q", w.Header().Get("Cache-Control"))
	}
	// the visitor keeps its variant and gets no new cookie
	w = get("/", "sf_ab=hero-1:b", route{Kind: routePage, Lang: "en"})
	if w.Header().Get("Set-Cookie") != "" || !strings.Contains(w.Body.String(), "Your evening starts here") {
		t.Error("a returning visitor does not keep variant b")
	}
	if len(s.pages) == 0 {
		t.Error("the page is not cached")
	}
	// a search engine gets a variant, but no cookie
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("User-Agent", "Examplebot/1.0")
	rec := httptest.NewRecorder()
	s.page(rec, r, f, route{Kind: routePage, Lang: "en"}, next)
	if rec.Code != 200 || rec.Header().Get("Set-Cookie") != "" {
		t.Errorf("crawler: %d, cookie %q", rec.Code, rec.Header().Get("Set-Cookie"))
	}
	// a page the storefront does not have goes on to the panel's routes
	if w = get("/nope", "", route{Kind: routePage, Lang: "en", Path: "nope"}); w.Code != http.StatusTeapot {
		t.Errorf("unknown page: %d", w.Code)
	}
	// a storefront that is not open
	w = httptest.NewRecorder()
	s.closed(w, httptest.NewRequest("GET", "/", nil), f)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("X-Robots-Tag") == "" || !strings.Contains(w.Body.String(), "not available") || w.Header().Get("Cache-Control") != cacheNone {
		t.Errorf("closed: %d %v", w.Code, w.Header())
	}
	// its own "not found"
	w = httptest.NewRecorder()
	s.notFound(w, httptest.NewRequest("GET", "/blog/x", nil), f, "de", Options{})
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "Seite nicht gefunden") || strings.Contains(w.Body.String(), `rel="canonical"`) {
		t.Errorf("not found: %d", w.Code)
	}
}

func TestThemeFiles(t *testing.T) {
	s := testService(t, &fakeSource{})
	mux := http.NewServeMux()
	s.Register(mux)
	for path, ctype := range map[string]string{
		"/sf/assets/cinema.css?v=" + s.as.ver:                          "text/css",
		"/sf/assets/sf.js?v=" + s.as.ver:                               "text/javascript",
		"/sf/assets/fonts/inter-latin-wght-normal.woff2?v=" + s.as.ver: "font/woff2",
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), ctype) || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") || w.Body.Len() == 0 {
			t.Errorf("%s: %d %q %q", path, w.Code, w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"))
		}
	}
	for _, path := range []string{"/sf/assets/nope.css", "/sf/assets/base.css", "/sf/assets/fonts/LICENSES.md", "/sf/media/north/0123456789abcdef.png", "/sf/media/north/x.exe"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, w.Code)
		}
	}
	// the stylesheets and the script hold no address outside the panel
	for name, a := range s.as.files {
		if strings.HasSuffix(name, ".css") || strings.HasSuffix(name, ".js") {
			if body := string(a.data); strings.Contains(body, "http://") || strings.Contains(body, "https://") || strings.Contains(body, "@import") {
				t.Errorf("%s refers to another site", name)
			}
		}
	}
	// an uploaded picture is served from the data directory
	dir := t.TempDir()
	s.d.DataDir = dir
	_ = os.MkdirAll(filepath.Join(dir, "storefronts", "north"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "storefronts", "north", "0123456789abcdef.png"), []byte("png"), 0o644)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/sf/media/north/0123456789abcdef.png", nil))
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("media: %d %v", w.Code, w.Header())
	}
}

// The review page in each of its states, in every theme.
func TestReviewPageStates(t *testing.T) {
	for _, theme := range storefront.Themes() {
		s := testService(t, &fakeSource{})
		f := testFront(theme.ID)
		for state, want := range map[string]string{"form": `name="stars" value="5"`, "done": "Vielen Dank!", "closed": "liegt uns bereits vor", "gone": "nicht mehr gültig"} {
			v := s.newView(context.Background(), f, "de", Options{})
			v.Kind, v.Robots, v.Title = "review", "noindex, nofollow", v.T("review_title", "name", f.Name)
			v.Review = &reviewView{State: state, Action: "/api/storefront/review/AbCdEf0123456789", Name: "Jo", Text: "Gut <b>", Error: v.T("review_error")}
			for n := 5; n >= 1; n-- {
				v.Review.Choices = append(v.Review.Choices, starChoice{N: n, Label: v.T("stars_of", "n", strconv.Itoa(n)), Checked: n == 4})
			}
			v.finish("", "")
			out, err := s.exec("doc", v)
			if err != nil {
				t.Fatalf("%s/%s: %v", theme.ID, state, err)
			}
			html := string(out)
			checkHTML(t, theme.ID+"/review/"+state, html)
			if !strings.Contains(html, want) || !strings.Contains(html, "noindex") {
				t.Errorf("%s/%s: %q or noindex is missing", theme.ID, state, want)
			}
			if state == "form" && (!strings.Contains(html, `action="/api/storefront/review/AbCdEf0123456789"`) || !strings.Contains(html, "Gut &lt;b&gt;") || !strings.Contains(html, `value="4" checked`)) {
				t.Errorf("%s: the form is not filled in", theme.ID)
			}
		}
	}
}
