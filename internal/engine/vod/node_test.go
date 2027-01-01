package vod

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
	"github.com/IPTVOS/iptvos/internal/engine/vod/variant"
)

// fakeMedia: files named *hevc* are HEVC (they need a variant), the rest
// H.264; the derivatives are small text files.
type fakeMedia struct{}

func probeFor(name string) ffx.Probe {
	c := "h264"
	if strings.Contains(name, "hevc") {
		c = "hevc"
	}
	return ffx.Probe{Duration: 10, Streams: []ffx.Stream{
		{Index: 0, Type: "video", Codec: c, PixFmt: "yuv420p", Profile: "Main", Width: 1920, Height: 1080},
		{Index: 1, Type: "audio", Codec: "aac", Channels: 2}}}
}

func (fakeMedia) Probe(_ context.Context, path string) (ffx.Probe, error) { return probeFor(path), nil }

func (fakeMedia) Conform(_ context.Context, src string, _ ffx.Plan, _ ffx.Profile, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o640)
}

func (fakeMedia) Derive(_ context.Context, j ingest.Job, _, dir string, out *ingest.Output) error {
	p := probeFor(j.Source)
	out.Probe = &p
	os.MkdirAll(filepath.Join(dir, "hls", "trick"), 0o750)
	files := map[string]string{
		"hls/master.m3u8":   "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\nindex.m3u8\n#EXT-X-IMAGE-STREAM-INF:BANDWIDTH=10,URI=\"trick/index.m3u8\"\n",
		"hls/index.m3u8":    "#EXTM3U\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:6.0,\nseg00000.ts\n#EXT-X-ENDLIST\n",
		"hls/seg00000.ts":   "segment bytes",
		"trick.vtt":         "WEBVTT\n\n00:00:00.000 --> 00:00:10.000\nhls/trick/sprite001.jpg#xywh=0,0,240,136\n",
		"hls/trick/x.m3u8":  "#EXTM3U\n",
		"poster.jpg":        "jpeg",
		"hls/trick/s01.jpg": "jpeg",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(body), 0o640); err != nil {
			return err
		}
	}
	out.HLS, out.Trickplay, out.Poster = true, true, true
	return nil
}

type fakeEnc struct {
	mu   sync.Mutex
	n    int
	gate chan struct{}
}

func (e *fakeEnc) Make(ctx context.Context, src, dst string, _ ffx.Probe) error {
	if e.gate != nil {
		select {
		case <-e.gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	e.mu.Lock()
	e.n++
	e.mu.Unlock()
	return os.WriteFile(dst, []byte("h264 variant"), 0o640)
}

// home is a node with a library and one imported file.
func home(t *testing.T, name string, body []byte, enc *fakeEnc) (*Node, ingest.Job) {
	t.Helper()
	dir := t.TempDir()
	n, err := newNode(Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state")}, nil, nil, fakeMedia{}, enc)
	if err != nil {
		t.Fatal(err)
	}
	n.Start()
	t.Cleanup(n.Close)
	src := filepath.Join(dir, name)
	os.WriteFile(src, body, 0o640)
	j, _, err := n.Pipeline().Add(src, ingest.KindMovie)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if j, _ = n.Pipeline().Job(j.ID); j.Stage == ingest.StageReady {
			return n, j
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s %s", j.Stage, j.Error)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func lb(t *testing.T) *Node {
	t.Helper()
	n, err := New(Config{Cache: &cache.Config{Hot: cache.TierConfig{Dir: t.TempDir(), MaxMB: 10}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	n.Start()
	t.Cleanup(n.Close)
	return n
}

func serve(t *testing.T, n *Node, f File, name string, line uint64, query, rng string) (*http.Response, []byte) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/vod/x", nil)
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	rec := httptest.NewRecorder()
	n.Serve(rec, req, f, name, line, query)
	resp := rec.Result()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func film() []byte {
	b := make([]byte, 64_000)
	for i := range b {
		b[i] = byte(i * 13)
	}
	return b
}

// TestHomeAndLB: the home node serves its file; an LB pulls it through
// its cache from the home node (a dead mirror before it is skipped) and
// serves it with the home node's ETag.
func TestHomeAndLB(t *testing.T) {
	body := film()
	h, j := home(t, "movie.mkv", body, nil)
	f, ok := h.Lookup(j.ID)
	if !ok || f.ETag != j.Output.ETag {
		t.Fatalf("%+v", f)
	}
	resp, b := serve(t, h, f, "", 0, "", "bytes=100-199")
	if resp.StatusCode != 206 || !bytes.Equal(b, body[100:200]) || resp.Header.Get("ETag") != j.Output.ETag {
		t.Fatalf("home: %d %v", resp.StatusCode, resp.Header)
	}

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeOrigin(w, r, strings.TrimPrefix(r.URL.Path, "/o/"))
	}))
	defer origin.Close()
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	l := lb(t)
	l.SetCatalog([]File{{ID: j.ID, Num: 7, Size: j.Output.Size, ETag: j.Output.ETag, HLS: true,
		Origins: []cache.Origin{{Name: "home", URL: origin.URL + "/o/"}, {Name: "dead", URL: dead.URL + "/o/"}}}}, nil, true)
	lf, ok := l.Lookup("7")
	if !ok {
		t.Fatal("not in the catalog")
	}
	resp, b = serve(t, l, lf, "", 0, "", "bytes=60000-")
	if resp.StatusCode != 206 || !bytes.Equal(b, body[60000:]) || resp.Header.Get("ETag") != j.Output.ETag {
		t.Fatalf("lb: %d %v", resp.StatusCode, resp.Header)
	}
	l.pull.Load().Wait()
	if m, ok := l.store().Has(j.ID); !ok || m.ETag != j.Output.ETag {
		t.Fatal("not cached")
	}
	resp, b = serve(t, l, lf, "hls/index.m3u8", 0, "s=abc", "")
	if resp.StatusCode != 200 || !strings.Contains(string(b), "seg00000.ts?s=abc") {
		t.Fatalf("playlist via lb: %d %s", resp.StatusCode, b)
	}
	resp, b = serve(t, l, lf, "hls/seg00000.ts", 0, "s=abc", "")
	if resp.StatusCode != 200 || string(b) != "segment bytes" {
		t.Fatalf("segment via lb: %d %s", resp.StatusCode, b)
	}
	l.pull.Load().Wait()
	origin.Close() // from now on only the cache
	if resp, b = serve(t, l, lf, "hls/index.m3u8", 0, "s=other", ""); resp.StatusCode != 200 || !strings.Contains(string(b), "seg00000.ts?s=other") {
		t.Fatalf("cached playlist: %d %s", resp.StatusCode, b)
	}
	resp, b = serve(t, l, lf, "", 0, "", "")
	if resp.StatusCode != 200 || !bytes.Equal(b, body) {
		t.Fatalf("cached: %d", resp.StatusCode)
	}

	// HLS through the LB: playlists carry the session, segments come through
	resp, b = serve(t, l, lf, "hls/master.m3u8", 0, "s=abc", "")
	if resp.StatusCode != 503 { // the origin is gone and the playlist was never fetched
		t.Fatalf("%d", resp.StatusCode)
	}
	if v := l.View(); v.Alarms != 1 || len(l.TakeAlarms()) != 1 {
		t.Fatalf("alarms %+v", v)
	}
}

func TestRewrite(t *testing.T) {
	master := "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\nindex.m3u8\n#EXT-X-IMAGE-STREAM-INF:BANDWIDTH=10,URI=\"trick/index.m3u8\"\n#EXT-X-MAP:URI=\"init.mp4?x=1\"\nhttps://other/abs.ts\n"
	got := string(rewrite("hls/master.m3u8", []byte(master), "s=abc"))
	for _, want := range []string{"\nindex.m3u8?s=abc\n", `URI="trick/index.m3u8?s=abc"`, `URI="init.mp4?x=1&s=abc"`, "\nhttps://other/abs.ts\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q lacks %q", got, want)
		}
	}
	vtt := "WEBVTT\n\n00:00:00.000 --> 00:00:10.000\nhls/trick/sprite001.jpg#xywh=0,0,240,136\n"
	if got := string(rewrite("trick.vtt", []byte(vtt), "s=abc")); !strings.Contains(got, "sprite001.jpg?s=abc#xywh=0,0,240,136") || !strings.Contains(got, "00:00:00.000 --> 00:00:10.000\n") {
		t.Fatal(got)
	}
}

// TestHomeHLS: derivatives from the library, playlists rewritten.
func TestHomeHLS(t *testing.T) {
	h, j := home(t, "movie.mkv", film(), nil)
	f, _ := h.Lookup(j.ID)
	resp, b := serve(t, h, f, "hls/master.m3u8", 0, "s=q1", "")
	if resp.StatusCode != 200 || !strings.Contains(string(b), "index.m3u8?s=q1") || resp.Header.Get("Content-Type") != "application/vnd.apple.mpegurl" ||
		resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("ETag") != "" {
		t.Fatalf("%d %v %s", resp.StatusCode, resp.Header, b)
	}
	resp, b = serve(t, h, f, "hls/seg00000.ts", 0, "s=q1", "")
	if resp.StatusCode != 200 || string(b) != "segment bytes" || resp.Header.Get("Content-Type") != "video/mp2t" || resp.Header.Get("ETag") == "" {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
	for _, bad := range []string{"../meta.json", "meta.json", "hls/../vod.mp4", "subs/../../x.vtt", ".vod.mp4.part"} {
		if ValidName(bad) {
			t.Fatalf("%s accepted", bad)
		}
		if resp, _ := serve(t, h, f, bad, 0, "", ""); resp.StatusCode != 404 {
			t.Fatalf("%s: %d", bad, resp.StatusCode)
		}
	}
}

// TestVariantLines: a line on "direct" gets the original; a line on
// "variant" gets the original when it already plays on old devices,
// "preparing" while the variant is made, then the variant; an LB passes
// "preparing" on and then caches the variant.
func TestVariantLines(t *testing.T) {
	enc := &fakeEnc{gate: make(chan struct{})}
	h, j := home(t, "movie-hevc.mkv", film(), enc)
	if !j.Output.NeedsVariant {
		t.Fatal("HEVC must need a variant")
	}
	h.SetLines(map[uint64]variant.Mode{42: variant.Variant}, true)
	f, _ := h.Lookup(j.ID)
	if resp, b := serve(t, h, f, "", 1, "", ""); resp.StatusCode != 200 || !bytes.Equal(b, film()) {
		t.Fatalf("direct line: %d", resp.StatusCode)
	}
	resp, _ := serve(t, h, f, "", 42, "", "")
	if resp.StatusCode != 503 || resp.Header.Get(cache.StateHeader) != cache.Preparing || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("variant line: %d %v", resp.StatusCode, resp.Header)
	}

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeOrigin(w, r, strings.TrimPrefix(r.URL.Path, "/o/"))
	}))
	defer origin.Close()
	l := lb(t)
	l.SetCatalog([]File{{ID: j.ID, Num: 9, Size: j.Output.Size, ETag: j.Output.ETag, NeedsVariant: true,
		Origins: []cache.Origin{{Name: "home", URL: origin.URL + "/o/"}}}}, nil, true)
	l.SetLines(map[uint64]variant.Mode{42: variant.Variant}, true)
	lf, _ := l.Lookup("9")
	if resp, _ := serve(t, l, lf, "", 42, "", ""); resp.StatusCode != 503 || resp.Header.Get(cache.StateHeader) != cache.Preparing {
		t.Fatalf("lb variant line: %d", resp.StatusCode)
	}
	if l.View().Alarms != 0 {
		t.Fatal("preparing raised an alarm")
	}
	close(enc.gate)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s, _ := h.variants.Status(j.ID); s == variant.Ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("variant not made")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if resp, b := serve(t, l, lf, "", 42, "", ""); resp.StatusCode != 200 || string(b) != "h264 variant" {
		t.Fatalf("variant via lb: %d %q", resp.StatusCode, b)
	}
	if resp, b := serve(t, h, f, "", 42, "", ""); resp.StatusCode != 200 || string(b) != "h264 variant" {
		t.Fatalf("variant at home: %d %q", resp.StatusCode, b)
	}
	if enc.n != 1 {
		t.Fatalf("made %d times", enc.n)
	}

	// an H.264 file plays as it is: no variant for it
	h2, j2 := home(t, "movie.mkv", film(), &fakeEnc{})
	h2.SetLines(map[uint64]variant.Mode{42: variant.Variant}, true)
	f2, _ := h2.Lookup(j2.ID)
	if resp, b := serve(t, h2, f2, "", 42, "", ""); resp.StatusCode != 200 || !bytes.Equal(b, film()) {
		t.Fatalf("direct first: %d", resp.StatusCode)
	}
}

// TestPopularAndUnlisted: popular titles get variants in advance; ready
// files are reported until Main lists them.
func TestPopularAndUnlisted(t *testing.T) {
	enc := &fakeEnc{}
	h, j := home(t, "a-hevc.mkv", film(), enc)
	if u := h.Unlisted(10); len(u) != 1 || u[0].ID != j.ID || u[0].Name != "a-hevc.mkv" || !u[0].NeedsVariant {
		t.Fatalf("%+v", u)
	}
	h.SetPopular([]string{j.ID})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s, _ := h.variants.Status(j.ID); s == variant.Ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not made in advance")
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.SetCatalog([]File{{ID: j.ID, Num: 1}}, nil, true)
	if m := h.WantedMedia(10); len(m) != 0 {
		t.Fatalf("media nobody asked for %+v", m)
	}
	h.SetCatalog([]File{{ID: j.ID, Num: 1, WantMedia: true}}, nil, false)
	if m := h.WantedMedia(10); len(m) != 1 || m[0].ID != j.ID || m[0].Probe == nil {
		t.Fatalf("media %+v", m)
	}
	if u := h.Unlisted(10); len(u) != 0 {
		t.Fatalf("still unlisted: %+v", u)
	}
}

func TestConfigValidate(t *testing.T) {
	bad := []Config{
		{Library: "/lib"},
		{Library: "lib", StateDir: "state"},
		{WatchFolders: []ingest.Folder{{Path: "/x", Kind: "movie"}}},
		{Library: "/lib", StateDir: "/s", WatchFolders: []ingest.Folder{{Path: "/x", Kind: "films"}}},
		{WatchInterval: "often"},
	}
	for i, c := range bad {
		if c.Validate() == nil {
			t.Fatalf("case %d accepted", i)
		}
	}
	ok := Config{Library: "/lib", StateDir: "/s", WatchFolders: []ingest.Folder{{Path: "/m", Kind: "movie"}, {Path: "/s", Kind: "series"}}, WatchInterval: "2m"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
}
