package agent

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The viewer routes may be read by a page on another origin (the panel's
// web player and preview); the others not.
func TestViewerCORS(t *testing.T) {
	h := viewerCORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/live/1.ts?s=x", http.StatusFound)
	}))
	for path, want := range map[string]string{
		"/live/1.m3u8":             "*",
		"/live/1/index.m3u8":       "*",
		"/live/u/p/1.m3u8":         "*",
		"/vod/7.mp4":               "*",
		"/movie/u/p/7.mp4":         "*",
		"/timeshift/u/p/60/x/1.ts": "*",
		"/streaming/timeshift.php": "*",
		"/relay/v1/1.ts":           "",
		"/vod-origin/v1/7":         "",
		"/vod/queue.json":          "",
		"/status":                  "",
		"/metrics":                 "",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != want {
			t.Errorf("%s: Access-Control-Allow-Origin %q, want %q", path, got, want)
		}
	}
}
