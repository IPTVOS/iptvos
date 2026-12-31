package agent

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// newVODRig enrolls a VOD node (no channels, a cache) as LB lbID with m,
// with its link identity for origin requests, and serves its viewer
// routes in plain HTTP and its origin route over the LBs' mutual TLS.
func newVODRig(t *testing.T, m *testMain, lbID uint32) (*lbRig, *httptest.Server) {
	t.Helper()
	state := t.TempDir()
	id, err := uplink.Enroll(context.Background(), m.enrollS.URL, m.enroll.NewCode(lbID), state)
	if err != nil {
		t.Fatal(err)
	}
	a := New(Config{}, channel.Timing{}, nil)
	if err := a.EnableVOD(vod.Config{Node: true, Cache: &cache.Config{Hot: cache.TierConfig{Dir: t.TempDir(), MaxMB: 64}}}); err != nil {
		t.Fatal(err)
	}
	a.SetRelayIdentity(id.LB, id.TLS, id.CAs)
	lb, err := a.EnableLB(LBOptions{Identity: id, CertDir: state + "/play", Policy: uplink.Policy{},
		ReportEvery: 100 * time.Millisecond, Tick: 20 * time.Millisecond, Version: "test-1"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(a.Handler())
	origin := httptest.NewUnstartedServer(a.Handler())
	origin.TLS = a.RelayTLSConfig(nil)
	origin.StartTLS()
	t.Cleanup(func() { cancel(); srv.Close(); origin.Close(); a.Close() })
	go lb.Run(ctx)
	r := &lbRig{m: m, a: a, lb: lb, srv: srv, id: lbID}
	waitUntil(t, "connected", 5*time.Second, connected(r))
	return r, origin
}

func movie() []byte {
	b := make([]byte, 24<<20) // larger than the socket buffers: a download that is not read stays open
	for i := range b {
		b[i] = byte(i*7 + i/251)
	}
	return b
}

// TestVODNodeHasNoChannels: a VOD node never has a live source.
func TestVODNodeHasNoChannels(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "agent.json")
	os.WriteFile(p, []byte(`{"vod":{"node":true},"channels":[{"id":"one","sources":[{"url":"http://127.0.0.1:1/x.ts"}]}]}`), 0o600)
	if _, err := LoadConfig(p); err == nil || !strings.Contains(err.Error(), "VOD node") {
		t.Fatalf("err %v", err)
	}
	os.WriteFile(p, []byte(`{"vod":{"node":true,"cache":{"hot":{"dir":"/tmp/x","max_mb":10}},"ffmpeg":{"ffmpeg":"/opt/ff/ffmpeg"}}}`), 0o600)
	c, err := LoadConfig(p)
	if err != nil || c.VOD == nil || !c.VOD.Node || c.VOD.FFmpeg.FFmpeg != "/opt/ff/ffmpeg" {
		t.Fatalf("%+v %v", c.VOD, err)
	}
}

// TestVODLBMode: a VOD token opens a session (302); Range requests,
// seeks and resumes go on the session; a live token does not open a file
// and a VOD token does not open a channel; the session counts like a live
// one; a revoke ends a running download; a second LB pulls the file from
// the first over the LBs' mutual TLS (origin), the first from the home
// node; all origins gone: 503 with Retry-After and an alarm in the report.
func TestVODLBMode(t *testing.T) {
	data := movie()
	const etag = `"film-etag-1"`
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/o/f1" {
			http.NotFound(w, r)
			return
		}
		cache.Serve(w, r, bytes.NewReader(data), cache.Meta{ETag: etag, ContentType: "video/mp4", ModTime: time.Unix(1_700_000_000, 0)})
	}))
	defer home.Close()
	m := newTestMain(t)
	r, originA := newVODRig(t, m, 21)
	base := r.srv.URL
	r.a.VOD().SetCatalog([]vod.File{{ID: "f1", Num: 5, Size: int64(len(data)), ETag: etag,
		Origins: []cache.Origin{{Name: "home", URL: home.URL + "/o/"}}}}, nil, true)
	ch := uplink.VODChannel(5)

	if c := status(t, base+"/vod/5.mp4"); c != http.StatusForbidden {
		t.Fatalf("no token: %d", c)
	}
	if c := status(t, base+"/vod/5.mp4?t="+m.token(21, 3, 5, "127.0.0.1")); c != http.StatusForbidden {
		t.Fatalf("a live channel's token opened a file: %d", c)
	}
	if c := status(t, base+"/live/5.ts?t="+m.token(21, 3, ch, "127.0.0.1")); c != http.StatusNotFound {
		t.Fatalf("a VOD node served live: %d", c)
	}
	if c := status(t, base+"/vod/f1.mp4?t="+m.token(21, 3, ch, "127.0.0.1")); c != http.StatusNotFound {
		t.Fatalf("by file id in LB mode: %d", c)
	}
	resp, _ := get(t, noRedirect, base+"/vod/5.mp4?t="+m.token(21, 3, ch, "127.0.0.1"))
	if resp.StatusCode != http.StatusFound || !strings.Contains(resp.Header.Get("Location"), "5.mp4?s=") {
		t.Fatalf("token: %d %v", resp.StatusCode, resp.Header)
	}
	sid := strings.SplitN(resp.Header.Get("Location"), "?s=", 2)[1]
	u := base + "/vod/5.mp4?s=" + sid
	resp, b := get(t, noRedirect, u, "Range", "bytes=1000-1999")
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(b, data[1000:2000]) || resp.Header.Get("ETag") != etag {
		t.Fatalf("range: %d %v", resp.StatusCode, resp.Header)
	}
	waitUntil(t, "cache filled", 10*time.Second, func() bool {
		c := r.a.VOD().View().Cache
		return c != nil && c.Tiers[0].Files == 1
	})
	resp, b = get(t, noRedirect, u, "Range", "bytes=15000000-", "If-Range", etag) // resume, from the cache now
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(b, data[15000000:]) || resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("resume: %d", resp.StatusCode)
	}
	if c := status(t, base+"/vod/5.mp4?s="+sid+"x"); c != http.StatusForbidden {
		t.Fatalf("unknown session: %d", c)
	}
	waitUntil(t, "report with the VOD session", 3*time.Second, func() bool {
		rep, ok := m.lastReport(21)
		return ok && len(rep.Sessions) == 1 && rep.Sessions[0].Channel == ch && rep.Sessions[0].Line == 3
	})
	if n := r.lb.sess.Count()[3]; n != 1 {
		t.Fatalf("line 3 has %d sessions", n)
	}

	// a download from the cache that is being read ends when the line is
	// revoked, before the end of the file
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dl, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	dresp, err := http.DefaultClient.Do(dl)
	if err != nil || dresp.StatusCode != 200 {
		t.Fatalf("download: %v", err)
	}
	buf := make([]byte, 64<<10)
	got := 0
	for got < 1<<20 {
		n, err := dresp.Body.Read(buf)
		got += n
		if err != nil {
			t.Fatal(err)
		}
	}
	m.hub.Send(21, uplink.Message{Type: uplink.MsgRevoke, Revoke: map[uint64]time.Time{3: time.Now()}})
	time.Sleep(300 * time.Millisecond) // the revoke lands while the viewer reads on
	var rest int64
	for {
		n, err := dresp.Body.Read(buf)
		rest += int64(n)
		if err != nil {
			break
		}
	}
	dresp.Body.Close()
	if int64(got)+rest >= int64(len(data)) {
		t.Fatalf("the whole file came after the revoke (%d bytes)", int64(got)+rest)
	}
	r.a.vodConns.mu.Lock()
	open := len(r.a.vodConns.conns[sid])
	r.a.vodConns.mu.Unlock()
	if open != 0 {
		t.Fatal("download still held")
	}
	if c := status(t, u); c != http.StatusForbidden {
		t.Fatalf("revoked session: %d", c)
	}

	// a second LB: Main lists the file with LB 21 as its origin
	r2, _ := newVODRig(t, m, 22)
	addr := strings.TrimPrefix(originA.URL, "https://")
	m.hub.Send(22, uplink.Message{Type: uplink.MsgVOD, VOD: &uplink.VOD{Full: true, Files: []uplink.VODFile{
		{ID: "f1", Num: 5, Size: int64(len(data)), ETag: etag, Origins: []uplink.VODOrigin{{LB: 22, Addr: "127.0.0.1:1"}, {LB: 21, Addr: addr}}},
		{ID: "gone", Num: 6, Size: 10, ETag: `"g"`, Origins: []uplink.VODOrigin{{LB: 21, Addr: addr}}}}}})
	waitUntil(t, "catalog", 3*time.Second, func() bool { _, ok := r2.a.VOD().Lookup("5"); return ok })
	if f, _ := r2.a.VOD().Lookup("5"); len(f.Origins) != 1 || f.Origins[0].Name != "lb-21" {
		t.Fatalf("origins %+v (the LB itself must be left out)", f.Origins)
	}
	resp, _ = get(t, noRedirect, r2.srv.URL+"/vod/5.mp4?t="+m.token(22, 4, ch, "127.0.0.1"))
	sid2 := strings.SplitN(resp.Header.Get("Location"), "?s=", 2)[1]
	resp, b = get(t, noRedirect, r2.srv.URL+"/vod/5.mp4?s="+sid2, "Range", "bytes=0-99")
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(b, data[:100]) || resp.Header.Get("ETag") != etag {
		t.Fatalf("via LB 21: %d %v %q", resp.StatusCode, resp.Header, b)
	}

	// no origin has file 6: 503, Retry-After and an alarm in the report
	resp, _ = get(t, noRedirect, r2.srv.URL+"/vod/6.mp4?t="+m.token(22, 4, uplink.VODChannel(6), "127.0.0.1"))
	sid3 := strings.SplitN(resp.Header.Get("Location"), "?s=", 2)[1]
	resp, _ = get(t, noRedirect, r2.srv.URL+"/vod/6.mp4?s="+sid3)
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("all origins without it: %d %v", resp.StatusCode, resp.Header)
	}
	waitUntil(t, "alarm reported", 3*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, rep := range m.reports {
			if rep.LB == 22 && len(rep.VODAlarms) > 0 && rep.VODAlarms[0].Key == "gone" {
				return true
			}
		}
		return false
	})

	// the origin route refuses a request without an LB's certificate
	plain := httptest.NewServer(r.a.Handler())
	defer plain.Close()
	if c := status(t, plain.URL+"/vod-origin/v1/f1"); c != http.StatusForbidden {
		t.Fatalf("origin without TLS: %d", c)
	}
	if !strings.Contains(metricsOf(t, r.srv.URL), "iptv_vod_cache_hits_total") {
		t.Fatal("no VOD metrics")
	}
}

func metricsOf(t *testing.T, base string) string {
	_, b := get(t, noRedirect, base+"/metrics")
	return string(b)
}

// TestVODStandaloneImport: a file dropped into a Watch Folder is imported
// with FFmpeg and served by its id (standalone: no Main).
func TestVODStandaloneImport(t *testing.T) {
	ff := ffxtest.Runner(t)
	dir := t.TempDir()
	movies := filepath.Join(dir, "movies")
	os.MkdirAll(movies, 0o750)
	ffxtest.Source(t, ff, filepath.Join(dir, "a.mkv"), 3, 320, 180, "libx264", "aac")
	a := New(Config{}, channel.Timing{}, nil)
	err := a.EnableVOD(vod.Config{Node: true, Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"),
		FFmpeg:       ffx.Config{FFmpeg: ff.FFmpeg, FFprobe: ff.FFprobe, RlimitASMB: -1},
		Derivatives:  ingest.Derivatives{HLS: true, Poster: true},
		WatchFolders: []ingest.Folder{{Path: movies, Kind: ingest.KindMovie}}, WatchInterval: "50ms"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(func() { srv.Close(); a.Close() })
	if err := os.Rename(filepath.Join(dir, "a.mkv"), filepath.Join(movies, "a.mkv")); err != nil {
		t.Fatal(err)
	}
	var id string
	waitUntil(t, "imported", 2*time.Minute, func() bool {
		ready := a.VOD().Pipeline().Ready()
		if len(ready) == 1 {
			id = ready[0].ID
		}
		return id != ""
	})
	resp, b := get(t, noRedirect, srv.URL+"/vod/"+id+".mp4", "Range", "bytes=0-7")
	if resp.StatusCode != http.StatusPartialContent || string(b[4:8]) != "ftyp" || resp.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("%d %v %q", resp.StatusCode, resp.Header, b)
	}
	resp, b = get(t, noRedirect, srv.URL+"/vod/"+id+"/hls/index.m3u8")
	if resp.StatusCode != 200 || !strings.Contains(string(b), "#EXT-X-PLAYLIST-TYPE:VOD") {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
	resp, b = get(t, noRedirect, srv.URL+"/vod/queue.json")
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"ready":1`) {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
}
