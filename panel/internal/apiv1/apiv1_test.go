package apiv1

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// TestNotFound: a /api/v1/ path without a v1 route gets a v1 not_found, even
// where the Xtream short URL GET /{username}/{password}/{file} would match;
// v1 routes and every other path go to the mux.
func TestNotFound(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	a := New(nil, nil, b, i18n.NewLogger(b, "en", slog.New(slog.DiscardHandler)), "")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{username}/{password}/{file}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(299) })
	mux.HandleFunc("GET /api/v1/ping", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	h := a.NotFound(mux, mux)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/api/v1/ping", http.StatusOK},
		{"GET", "/api/v1/file", http.StatusNotFound},
		{"GET", "/api/v1/lines/3", http.StatusNotFound},
		{"POST", "/api/v1/ping", http.StatusNotFound},
		{"GET", "/user/pass/1.ts", 299},
		{"GET", "/api/v1", http.StatusNotFound}, // not under /api/v1/: the mux's own 404
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.want {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.path, rec.Code, tc.want)
		}
		if tc.want == http.StatusNotFound && strings.HasPrefix(tc.path, "/api/v1/") && !strings.Contains(rec.Body.String(), `"not_found"`) {
			t.Errorf("%s %s: body %s, want the v1 code not_found", tc.method, tc.path, rec.Body.String())
		}
	}
}
