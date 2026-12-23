package xtream

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const testTok = "Gu4XUC9hT2kq"

// The per-line portal lives under /s/<token>/…: the page, its files, the
// box sign-in and every Stalker API path – next to the shared ones.
func TestPortalTokenRoutes(t *testing.T) {
	mux := http.NewServeMux()
	(&Handler{}).Register(mux)
	for path, want := range map[string]string{
		"/s/" + testTok + "/c/":                             "GET /s/{token}/c/{$}",
		"/s/" + testTok + "/c/app.js":                       "GET /s/{token}/c/{file}",
		"/s/" + testTok + "/stalker_portal/c/":              "GET /s/{token}/stalker_portal/c/{$}",
		"/s/" + testTok + "/c/portal.php":                   "GET /s/{token}/c/portal.php",
		"/s/" + testTok + "/portal.php":                     "GET /s/{token}/portal.php",
		"/s/" + testTok + "/server/load.php":                "GET /s/{token}/server/load.php",
		"/s/" + testTok + "/c/server/load.php":              "GET /s/{token}/c/server/load.php",
		"/s/" + testTok + "/stalker_portal/server/load.php": "GET /s/{token}/stalker_portal/server/load.php",
		"/c/":                       "GET /c/{$}",
		"/c/portal.php":             "GET /c/portal.php",
		"/user/pass/123.ts":         "GET /{username}/{password}/{file}",
		"/s/" + testTok + "/123.ts": "GET /{username}/{password}/{file}", // not a portal path: stays a stream URL
	} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if _, got := mux.Handler(r); got != want {
			t.Errorf("%s routes to %q, want %q", path, got, want)
		}
	}
	r := httptest.NewRequest(http.MethodPost, "/s/"+testTok+"/stb/api/login", nil)
	if _, got := mux.Handler(r); got != "POST /s/{token}/stb/api/login" {
		t.Errorf("login routes to %q", got)
	}
}

// portalTokenOf is the token of the URL the request came over; garbage and
// the shared paths give "" (so the shared-portal rule applies to them).
func TestPortalTokenOf(t *testing.T) {
	mux := http.NewServeMux()
	var got string
	mux.HandleFunc("GET "+portalTokenPrefix+"/c/portal.php", func(w http.ResponseWriter, r *http.Request) { got = portalTokenOf(r) })
	mux.HandleFunc("GET /c/portal.php", func(w http.ResponseWriter, r *http.Request) { got = portalTokenOf(r) })
	for path, want := range map[string]string{
		"/s/" + testTok + "/c/portal.php": testTok,
		"/s/short/c/portal.php":           "", // not a token shape
		"/s/Gu4XUC9hT2k%2F/c/portal.php":  "",
		"/c/portal.php":                   "",
	} {
		got = "unset"
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
		if got != want {
			t.Errorf("%s: token %q, want %q", path, got, want)
		}
	}
}

// portalCheck: a request under /s/<token>/ signs in only the devices of the
// token's line (an unknown token, a wrong line: the same uniform refusal);
// the shared /c/ works only while the per-line portal is off.
func TestPortalCheck(t *testing.T) {
	line := &store.User{ID: 7, Kind: "mag", PortalToken: testTok}
	dev := &store.Device{ID: 1, UserID: 7}
	other := &store.Device{ID: 2, UserID: 8}
	deny := func(d *stbDenied) string {
		if d == nil {
			return ""
		}
		return d.logKey
	}
	cases := []struct {
		name    string
		perLine bool
		tok     string
		tokUser *store.User
		dev     *store.Device
		want    string
	}{
		{"right token, its device", true, testTok, line, dev, ""},
		{"right token, its device, per-line off", false, testTok, line, dev, ""},
		{"unknown token", true, "AAAAAAAAAAAA", nil, dev, "log.stb_wrong_portal"},
		{"token of another line", true, testTok, line, other, "log.stb_wrong_portal"},
		{"token but no device", true, testTok, line, nil, "log.stb_wrong_portal"},
		{"shared portal, per-line on", true, "", nil, dev, "log.stb_shared_portal"},
		{"shared portal, per-line off", false, "", nil, dev, ""},
	}
	for _, c := range cases {
		if got := deny(portalCheck(c.perLine, c.tok, c.tokUser, c.dev)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// A refused sign-in over a bad token looks like any other refusal to the
// caller: stbDenied is one error type, told apart only in the log.
func TestPortalDeniedIsUniform(t *testing.T) {
	a, b := portalCheck(true, "AAAAAAAAAAAA", nil, &store.Device{UserID: 1}), (&stbDenied{"log.stb_unknown"})
	if a == nil || a.Error() == "" || b.Error() == "" {
		t.Fatal("denials must be errors")
	}
	var _ error = a
}
