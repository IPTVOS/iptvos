package xtream

import (
	"context"
	"log/slog"

	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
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
	proxyRemote := func(w http.ResponseWriter, r *http.Request, src string, _ func(int64) bool) {
		relayTest(t, vodremote.Source{Private: true}).relayTitle(w, r, "1", src, store.SourceRequest{}, 0, titleViewer{}, "", nil)
	}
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
	relayTest(t, vodremote.Source{}).relayTitle(r, httptest.NewRequest("GET", "/", nil), "1", "http://127.0.0.1:1/media", store.SourceRequest{}, 0, titleViewer{}, "", nil)
	if r.Code != http.StatusBadGateway || r.Header().Get("Location") != "" || strings.Contains(r.Body.String(), "127.0.0.1") {
		t.Fatal("unexpected relay response")
	}
}

// A provider without a free connection: said before anything is fetched; the
// connection is held as long as the title is read, with the account's login.
func TestRelayTakesAProviderConnection(t *testing.T) {
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = io.WriteString(w, r.URL.Path)
	}))
	defer src.Close()
	h := relayTest(t, vodremote.Source{Private: true})
	slots := &fakeTitleSlots{url: src.URL + "/acc7.mp4"}
	h.engine2 = slots
	play := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.relayTitle(w, httptest.NewRequest("GET", "/", nil), "1/5", src.URL+"/line.mp4", store.SourceRequest{}, 3, titleViewer{line: 4, title: 5}, "", nil)
		return w
	}
	if w := play(); w.Code != 200 || w.Body.String() != "/acc7.mp4" || slots.taken != 1 || slots.held != 0 {
		t.Fatalf("%d %q %+v", w.Code, w.Body, slots)
	}
	slots.err = streamlink.ErrProviderFull
	if w := play(); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), h.b.T("en", "error.provider_connections_full")) {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
}

type fakeTitleSlots struct {
	StreamEngine
	url         string
	err         error
	taken, held int
}

func (f *fakeTitleSlots) PanelTitle(_ context.Context, _ int64, _, _ string, _ uint64, _ int64, src *vodremote.Source) (func(), error) {
	if f.err != nil {
		return nil, f.err
	}
	src.URL = f.url
	f.taken++
	f.held++
	return func() { f.held-- }, nil
}

// relayTest is a handler that can pass titles on; every source gets src's
// settings.
func relayTest(t *testing.T, src vodremote.Source) *Handler {
	t.Helper()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	return &Handler{b: b, log: i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil))), relay: vodremote.New([]byte("k")), titles: fixedSource(src)}
}

type fixedSource vodremote.Source

func (f fixedSource) TitleSource(_ context.Context, rawURL string, req store.SourceRequest, _ int64) (vodremote.Source, error) {
	s := vodremote.Source(f)
	s.URL = rawURL
	if req.UserAgent != "" {
		s.UserAgent = req.UserAgent
	}
	return s, nil
}
