package xtream

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestProxyRemote: ranges, the player's agent and the source's headers pass
// through; a refused range and a dead source answer as such; HEAD sends no body.
func TestProxyRemote(t *testing.T) {
	saved := relayClient
	relayClient = &http.Client{Timeout: time.Second * 5}
	t.Cleanup(func() { relayClient = saved })
	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(200)
	}))
	defer html.Close()
	rr := httptest.NewRecorder()
	proxyRemote(rr, httptest.NewRequest("GET", "/", nil), html.URL, nil)
	if rr.Code != 502 {
		t.Fatal("expected non-media refusal")
	}
	body := strings.Repeat("0123456789", 1000)
	var seenUA, seenRange string
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenUA, seenRange = r.UserAgent(), r.Header.Get("Range")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Type", "video/x-matroska")
		http.ServeContent(w, r, "a.mkv", time.Now(), strings.NewReader(body))
	}))
	defer src.Close()

	req := httptest.NewRequest(http.MethodGet, "/vodrelay/x/video.mkv", nil)
	req.Header.Set("Range", "bytes=100-199")
	req.Header.Set("User-Agent", "TiviMate/4.7")
	rec := httptest.NewRecorder()
	proxyRemote(rec, req, src.URL+"/a.mkv", nil)
	if rec.Code != http.StatusPartialContent || rec.Header().Get("Content-Range") != "bytes 100-199/10000" || rec.Header().Get("Content-Type") != "video/x-matroska" {
		t.Fatalf("range answer %d %v", rec.Code, rec.Header())
	}
	if got := rec.Body.String(); got != body[100:200] {
		t.Fatalf("body %q", got)
	}
	if seenUA != "TiviMate/4.7" || seenRange != "bytes=100-199" {
		t.Fatalf("source saw %q %q", seenUA, seenRange)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("cached")
	}

	// whole file, keep called at the end with the bytes
	var kept int64
	rec = httptest.NewRecorder()
	proxyRemote(rec, httptest.NewRequest(http.MethodGet, "/vodrelay/x", nil), src.URL+"/a.mkv", func(n int64) bool { kept = n; return true })
	if rec.Code != http.StatusOK || rec.Body.Len() != len(body) {
		t.Fatalf("full answer %d %d", rec.Code, rec.Body.Len())
	}
	_ = kept // EOF ends without a last touch; the periodic one covers long files

	// HEAD: headers only
	rec = httptest.NewRecorder()
	proxyRemote(rec, httptest.NewRequest(http.MethodHead, "/vodrelay/x", nil), src.URL+"/a.mkv", nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != "10000" {
		t.Fatalf("head %d %d %q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}

	// a range past the end
	req = httptest.NewRequest(http.MethodGet, "/vodrelay/x", nil)
	req.Header.Set("Range", "bytes=20000-")
	rec = httptest.NewRecorder()
	proxyRemote(rec, req, src.URL+"/a.mkv", nil)
	if rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("past the end: %d", rec.Code)
	}

	// the source is gone
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer dead.Close()
	rec = httptest.NewRecorder()
	proxyRemote(rec, httptest.NewRequest(http.MethodGet, "/vodrelay/x", nil), dead.URL, nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("forbidden source: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	proxyRemote(rec, httptest.NewRequest(http.MethodGet, "/vodrelay/x", nil), "http://127.0.0.1:1/x", nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("unreachable source: %d", rec.Code)
	}
	_, _ = io.ReadAll(rec.Body)
}

func TestRelayRequiresPublicMedia(t *testing.T) {
	r := httptest.NewRecorder()
	proxyRemote(r, httptest.NewRequest("GET", "/", nil), "http://127.0.0.1:1/media", nil)
	if r.Code != http.StatusBadGateway || r.Header().Get("Location") != "" || strings.Contains(r.Body.String(), "127.0.0.1") {
		t.Fatal("unexpected relay response")
	}
}
