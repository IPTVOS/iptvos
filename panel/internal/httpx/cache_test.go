package httpx

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// TestNoSharedCacheByDefault: an answer that says nothing about caching is
// kept out of every cache (a CDN told to cache everything would hand it to
// the next visitor), however the handler writes it; one that names its own
// caching keeps it.
func TestNoSharedCacheByDefault(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.DiscardHandler))
	for name, c := range map[string]struct {
		h    http.HandlerFunc
		want string
	}{
		"JSON":            {func(w http.ResponseWriter, _ *http.Request) { JSON(w, 200, map[string]string{"password": "x"}) }, "no-store"},
		"written at once": {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("#EXTM3U")) }, "no-store"},
		"a redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/live/1.ts?t=token", http.StatusFound)
		}, "no-store"},
		"an error":        {func(w http.ResponseWriter, r *http.Request) { Text(w, r, b, 403, "error.internal") }, "no-store"},
		"only flushed":    {func(w http.ResponseWriter, _ *http.Request) { w.(http.Flusher).Flush() }, "no-store"},
		"nothing written": {func(http.ResponseWriter, *http.Request) {}, "no-store"},
		"its own caching": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Cache-Control", "public, max-age=3600")
			_, _ = w.Write([]byte("css"))
		}, "public, max-age=3600"},
		"its own, private": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Cache-Control", "private, no-cache")
			w.WriteHeader(http.StatusNotModified)
		}, "private, no-cache"},
	} {
		rec := httptest.NewRecorder()
		Middleware(b, log, c.h).ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
		if got := rec.Header().Get("Cache-Control"); got != c.want {
			t.Errorf("%s: Cache-Control %q, want %q", name, got, c.want)
		}
	}
}
