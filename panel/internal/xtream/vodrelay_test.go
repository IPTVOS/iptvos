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

// A title the panel passes on goes out on the viewer's budget when the
// engine's setting says so and its length was read from the file itself; a
// title with a runtime somebody said and a restream line's never. What goes
// out is counted with the size its source said and the parts of the file it
// is from, a restream line's not at all.
func TestRelayPacesAndCounts(t *testing.T) {
	body := strings.Repeat("0123456789", 1000)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "a.mp4", time.Now(), strings.NewReader(body))
	}))
	defer src.Close()
	h := relayTest(t, vodremote.Source{Private: true})
	pacer := &fakePacer{}
	h.engine2 = pacer
	var count fakeFetches
	h.SetFetches(&count)
	measured := &store.PlayFile{ItemID: 5, DurationMS: 60_000, Media: []byte(`{"duration_ms":50}`)} // 1.6 Mbit/s
	playFile := func(u *store.User, f *store.PlayFile, rng string) *httptest.ResponseRecorder {
		w, r := httptest.NewRecorder(), httptest.NewRequest("GET", "/vodrelay/x/video.mp4", nil)
		r.RemoteAddr = "[2001:db8:1:2::7]:4000"
		if rng != "" {
			r.Header.Set("Range", rng)
			r.RemoteAddr = "[2001:db8:1:2:ffff::9]:4000" // another address of the same home
		}
		out, done := h.film(r, w, u, f, 5, 0, "tag")
		h.relayTitle(out, r, "1/5", src.URL+"/a.mp4", store.SourceRequest{}, 0, titleViewer{line: u.ID, title: 5}, "", nil)
		done()
		return w
	}
	play := func(u *store.User, rng string) *httptest.ResponseRecorder { return playFile(u, measured, rng) }
	viewer, reseller := &store.User{ID: 4}, &store.User{ID: 6, Kind: "restream"}
	if w := play(viewer, ""); w.Code != 200 || w.Body.String() != body || h.pace.Len() != 0 {
		t.Fatalf("without a pace: %d, %d bytes, %d budgets", w.Code, w.Body.Len(), h.pace.Len())
	}
	if count != (fakeFetches{line: 4, item: 5, n: 10000, size: 10000, parts: ^uint64(0)}) {
		t.Fatalf("counted %+v", count)
	}
	pacer.n = 4
	// a runtime the provider said (a minute for a file that would then have 1.3 kbit/s) is not the file's
	if w := playFile(viewer, &store.PlayFile{ItemID: 5, DurationMS: 60_000}, ""); w.Body.String() != body || h.pace.Len() != 0 {
		t.Fatalf("a title of unmeasured length is paced: %d budgets", h.pace.Len())
	}
	count = fakeFetches{}
	if w := play(viewer, "bytes=2000-2999"); w.Code != http.StatusPartialContent || w.Body.String() != body[2000:3000] || h.pace.Len() != 1 {
		t.Fatalf("paced: %d, %d bytes, %d budgets", w.Code, w.Body.Len(), h.pace.Len())
	}
	play(viewer, "bytes=0-99") // the same viewer and title: the same budget
	// 1000 bytes from 2000 on are parts 12 to 19 of 64, the first 100 bytes part 0
	if count.n != 1100 || count.size != 10000 || count.parts != 0xff<<12|1 || h.pace.Len() != 1 {
		t.Fatalf("counted %+v on %d budgets", count, h.pace.Len())
	}
	if w := play(reseller, ""); w.Body.String() != body || h.pace.Len() != 1 || count.n != 1100 {
		t.Fatalf("a restream line is paced or counted: %d budgets, %+v", h.pace.Len(), count)
	}
}

type fakePacer struct {
	StreamEngine
	n int
}

func (f *fakePacer) VODPace() int { return f.n }

type fakeFetches struct {
	line, item, episode, n, size int64
	parts                        uint64
}

func (f *fakeFetches) Add(line, item, episode, n, size int64, parts uint64) {
	f.line, f.item, f.episode, f.size = line, item, episode, size
	f.n += n
	f.parts |= parts
}
