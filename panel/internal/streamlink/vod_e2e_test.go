package streamlink

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// fakeMedia stands in for FFmpeg: every file is H.264/AAC (a remux), the
// "conform" copies it and waits for gate first (a source named *slow*
// waits for slow as well).
type fakeMedia struct{ gate, slow chan struct{} }

func (fakeMedia) Probe(context.Context, string) (ffx.Probe, error) {
	return ffx.Probe{Duration: 5400, Streams: []ffx.Stream{
		{Index: 0, Type: "video", Codec: "h264", PixFmt: "yuv420p", Profile: "High", Width: 1920, Height: 1080},
		{Index: 1, Type: "audio", Codec: "aac", Channels: 2}}}, nil
}

func (m fakeMedia) Conform(ctx context.Context, src string, _ ffx.Plan, _ ffx.Profile, dst string) error {
	select {
	case <-m.gate:
	case <-ctx.Done():
		return ctx.Err()
	}
	src, read := pinnedSource(ctx, src)
	if strings.Contains(src, "slow") {
		select {
		case <-m.slow:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	b, err := read()
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o640)
}

// pinnedSource is the source a fake media run reads: a file in a download
// folder comes opened (ffx.InputFD, #128), its name is the file's.
func pinnedSource(ctx context.Context, src string) (string, func() ([]byte, error)) {
	if f := ffx.InputFile(ctx); f != nil && src == ffx.InputFD {
		return f.Name(), func() ([]byte, error) { return io.ReadAll(io.NewSectionReader(f, 0, 1<<30)) }
	}
	return src, func() ([]byte, error) { return os.ReadFile(src) }
}

// Derive: a source named "Subtitled…" has one subtitle (as if extracted);
// the subtitles that came with a copy (Job.Subs) are taken as they are.
func (m fakeMedia) Derive(ctx context.Context, j ingest.Job, _, dir string, out *ingest.Output) error {
	p, _ := m.Probe(ctx, "")
	if strings.Contains(filepath.Base(j.Source), "Nopicture") {
		p.Streams = p.Streams[1:] // the library check finds no video in it
	}
	out.Probe = &p
	subs := map[string][]byte{}
	if strings.Contains(filepath.Base(j.Source), "Subtitled") && len(j.Subs) == 0 {
		subs["subs/0-eng.vtt"] = []byte(fakeVTT)
	}
	for i, s := range j.Subs {
		b, err := os.ReadFile(s.File)
		if err != nil {
			return err
		}
		subs[fmt.Sprintf("subs/%d-%s.vtt", i, s.Language)] = b
	}
	for name, b := range subs {
		if err := os.MkdirAll(filepath.Join(dir, "subs"), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o640); err != nil {
			return err
		}
		out.Subtitles = append(out.Subtitles, ingest.Subtitle{File: name, Language: "eng", Codec: "subrip"})
	}
	return nil
}

const fakeVTT = "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nA made-up line\n"

// addVODServer is addServer for a server with VOD (cfg); with broken, VOD
// may fail to start (the server reports why).
func (r *rig) addVODServer(name string, cfg vod.Config, broken ...bool) *testLB {
	t := r.t
	t.Helper()
	ln4, ln6, lnR := listen(t, "127.0.0.1:0"), listen(t, "[::1]:0"), listen(t, "127.0.0.1:0")
	var out struct {
		Server Server `json:"server"`
		Code   string `json:"code"`
	}
	if c := r.call("POST", "/api/admin/engine/servers", map[string]any{"name": name, "play_url": "http://" + ln4.Addr().String(),
		"relay_addr": lnR.Addr().String()}, &out); c != http.StatusCreated {
		t.Fatalf("create server: %d", c)
	}
	state := t.TempDir()
	id, err := uplink.Enroll(r.ctx, r.e.LinkURL()+"/lb/v1/enroll", out.Code, state)
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	if testing.Verbose() {
		quiet = slog.Default()
	}
	a := agent.New(agent.Config{BufferBudgetMB: 64, HLS: agent.HLSConfig{Dir: t.TempDir()}}, channel.Timing{}, quiet)
	if err := a.EnableVOD(cfg); err != nil && len(broken) == 0 {
		t.Fatal(err)
	}
	a.SetRelayIdentity(id.LB, id.TLS, id.CAs)
	lb, err := a.EnableLB(agent.LBOptions{RequirePeerPins: true, Identity: id, CertDir: state + "/play", ReportEvery: 100 * time.Millisecond,
		Silence: linkSilence, Tick: 20 * time.Millisecond, Version: "test-agent",
		Policy: uplink.Policy{Unreachable: time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(r.ctx)
	srv := &http.Server{Handler: a.Handler()}
	go srv.Serve(ln4)
	go srv.Serve(ln6)
	relay := lb.PlayServer("")
	relay.TLSConfig = a.RelayTLSConfig(nil) // dedicated mTLS listener, including wrong-name checks
	go relay.Serve(tls.NewListener(lnR, relay.TLSConfig))
	l := &testLB{r: r, id: id.LB, a: a, v4: ln4.Addr().String(), v6: ln6.Addr().String(), relay: lnR.Addr().String(), state: state, vod: &cfg}
	l.stop = sync.OnceFunc(func() { cancel(); srv.Close(); relay.Close(); a.Close() })
	t.Cleanup(l.stop)
	go lb.Run(ctx)
	r.lbs[l.id] = l
	r.byHost[l.v4] = l
	waitUntil(t, name+" reports its VOD part", 10*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		lv := r.e.live[l.id]
		return lv != nil && lv.connected && lv.rep.VOD != nil
	})
	return l
}

// vodFiles is the admin list.
func (r *rig) vodFiles() []vodFileView {
	var out struct {
		Files []vodFileView `json:"files"`
	}
	if c := r.call("GET", "/api/admin/engine/vod", nil, &out); c != http.StatusOK {
		r.t.Fatalf("vod list: %d", c)
	}
	return out.Files
}

func (r *rig) vodFile(id int64) vodFileView {
	for _, f := range r.vodFiles() {
		if f.ID == id {
			return f
		}
	}
	return vodFileView{}
}

// panelVOD asks the panel for a movie as a player at ip would.
func (r *rig) panelVOD(user, pass string, streamID int64, ip string) (int, string) {
	r.t.Helper()
	req := httptest.NewRequest("GET", fmt.Sprintf("/movie/%s/%s/%d.mp4", user, pass, streamID), nil)
	req.RemoteAddr = net.JoinHostPort(ip, "40000")
	w := httptest.NewRecorder()
	r.xc.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		r.t.Logf("panel %s from %s: %d %s", req.URL.Path, ip, w.Code, strings.TrimSpace(w.Body.String()))
	}
	return w.Code, w.Header().Get("Location")
}

// rangeGet opens u (a server's token or line-login URL), follows the
// server's redirect to its session and reads bytes 1000–1999 with a Range
// request; it returns the server.
func (r *rig) rangeGet(u string, want []byte) *testLB {
	t := r.t
	t.Helper()
	var lb *testLB
	for host, l := range r.byHost {
		if strings.Contains(u, "//"+host+"/") {
			lb = l
		}
	}
	if lb == nil {
		t.Fatalf("not a stream server's URL: %s", u)
	}
	resp, err := noRedirect.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || !strings.Contains(resp.Header.Get("Location"), ".mp4?s=") {
		t.Fatalf("%s: %d %v", u, resp.StatusCode, resp.Header)
	}
	sess := "http://" + lb.v4 + resp.Header.Get("Location")
	var body []byte
	waitUntil(t, fmt.Sprintf("the file from server %d", lb.id), 10*time.Second, func() bool {
		req, _ := http.NewRequest("GET", sess, nil)
		req.Header.Set("Range", "bytes=1000-1999")
		resp, err := noRedirect.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusServiceUnavailable {
			return false // the origins are not known yet (catalog on its way)
		}
		if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("ETag") == "" {
			t.Fatalf("range on server %d: %d %s", lb.id, resp.StatusCode, body)
		}
		return true
	})
	if !bytes.Equal(body, want[1000:2000]) {
		t.Fatalf("server %d sent other bytes", lb.id)
	}
	return lb
}

func filmBytes(seed int) []byte {
	b := make([]byte, 6<<20)
	for i := range b {
		b[i] = byte(i*seed + i/253)
	}
	return b
}

// TestVODPanelAsMain: VOD on the stream servers with the panel as Main
// (IPTVOS_TEST_DATABASE_URL): a home node with a library and a Watch
// Folder, two servers with a cache. A movie imported from a URL is queued,
// importing, and a title only once it is ready; the movie URL redirects
// with a VOD token to each server in turn and serves Range requests (the
// home from its library, the others pull it through); the limit counts
// (a second address is refused, the viewer's own reconnect is not); a
// mirror gets the file pinned and fetched ahead; an upload goes through
// the link port; a Watch Folder file becomes a title and is deleted again;
// a URL that fails is failed and retried; with the home node gone a new
// server pulls the file from the mirror; with the panel away nobody logs in
// on a server (K-251).
func TestVODPanelAsMain(t *testing.T) {
	r := newRig(t)
	pool := r.st.Pool()
	if _, err := pool.Exec(r.ctx, `DELETE FROM engine_vod_files`); err != nil {
		t.Fatal(err)
	}
	var lib int
	// the first remote movie library (sort_order, then id): Watch Folder
	// files go there, whatever another test left behind (#124)
	if err := pool.QueryRow(r.ctx, `INSERT INTO vod_libraries (name, kind, source, sort_order)
		VALUES ($1, 'movie', 'remote', (SELECT coalesce(min(sort_order), 0) - 1 FROM vod_libraries)) RETURNING id`,
		fmt.Sprintf("Engine films %d", time.Now().UnixNano()%1e9)).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib)
	})
	film, upload, watched := filmBytes(7), filmBytes(11), filmBytes(13)
	var flakyOK atomic.Bool
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.URL.Path == "/films/Test.Film.2020.1080p.mkv":
			http.ServeContent(w, req, "", time.Unix(1_700_000_000, 0), bytes.NewReader(film))
		case req.URL.Path == "/films/Flaky.Film.2018.mkv" && flakyOK.Load():
			http.ServeContent(w, req, "", time.Unix(1_700_000_000, 0), bytes.NewReader(filmBytes(17)))
		case req.URL.Path == "/films/slow.Film.2017.mkv":
			http.ServeContent(w, req, "", time.Unix(1_700_000_000, 0), bytes.NewReader(filmBytes(19)))
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(src.Close)

	gate, slow := make(chan struct{}), make(chan struct{})
	defer close(slow)
	dir := t.TempDir()
	watch := filepath.Join(dir, "watch")
	os.MkdirAll(watch, 0o750)
	home := r.addVODServer("home", vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"),
		Media: fakeMedia{gate: gate, slow: slow}, WatchFolders: []ingest.Folder{{Path: watch, Kind: ingest.KindMovie}}, WatchInterval: "100ms",
		VariantPrebuild: -1})
	cacheCfg := func() vod.Config {
		return vod.Config{Cache: &cache.Config{Hot: cache.TierConfig{Dir: t.TempDir(), MaxMB: 256}}}
	}
	mirror := r.addVODServer("mirror", cacheCfg())
	edge := r.addVODServer("edge", cacheCfg())
	if c := r.call("PUT", "/api/admin/engine/settings", map[string]string{"distribution": "strict_rr"}, nil); c != http.StatusOK {
		t.Fatalf("settings: %d", c)
	}

	// a URL: queued, importing (the conform waits), not a title yet
	var made VODFile
	if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"library_id": lib, "url": src.URL + "/films/Test.Film.2020.1080p.mkv"}, &made); c != http.StatusCreated {
		t.Fatalf("import: %d", c)
	}
	if made.Home == nil || *made.Home != home.id || made.State != vodQueued {
		t.Fatalf("import placed: %+v", made)
	}
	waitUntil(t, "importing", 10*time.Second, func() bool { f := r.vodFile(made.ID); return f.State == vodImporting && f.Stage == "conform" })
	if items, err := r.st.CatalogItems(r.ctx, lib); err != nil || len(items) != 0 {
		t.Fatalf("listed before it is ready: %v %v", items, err)
	}
	close(gate)
	var ready vodFileView
	waitUntil(t, "ready, a title", 10*time.Second, func() bool { ready = r.vodFile(made.ID); return ready.State == vodReady && ready.ItemID != nil })
	items, err := r.st.CatalogItems(r.ctx, lib)
	if err != nil || len(items) != 1 || items[0].Title != "Test Film" || items[0].Container != "mp4" {
		t.Fatalf("the title: %+v %v", items, err)
	}
	if len(ready.Mirrors) != 1 || ready.Mirrors[0] != mirror.id || ready.Size != int64(len(film)) {
		t.Fatalf("ready file: %+v", ready)
	}
	sid := int64(vodMovieOffset) + *ready.ItemID

	// what is in it: the home node says so when the catalog asks, once
	waitUntil(t, "size, picture and tracks of the title's file", 10*time.Second, func() bool {
		files, err := r.st.ItemFiles(r.ctx, *ready.ItemID)
		if err != nil || len(files) != 1 {
			return false
		}
		f, err := r.st.PlayingFile(r.ctx, *ready.ItemID, 0)
		return err == nil && files[0].Size == int64(len(film)) && files[0].Resolution == 1080 && files[0].Codec == "h264" &&
			strings.Contains(string(f.Media), `"aac"`) && f.DurationMS == 5400_000
	})
	waitUntil(t, "no longer asked", 10*time.Second, func() bool { return len(home.a.VOD().WantedMedia(10)) == 0 })

	// the mirror pins it and fetches it ahead
	waitUntil(t, "the mirror holds the file", 10*time.Second, func() bool {
		f, ok := mirror.a.VOD().Lookup(fmt.Sprint(sid))
		v := mirror.a.VOD().View()
		return ok && f.Pinned && v.Cache != nil && v.Cache.Tiers[0].Used >= int64(len(film))
	})
	if f, ok := edge.a.VOD().Lookup(fmt.Sprint(sid)); !ok || f.Pinned || len(f.Origins) != 2 {
		t.Fatalf("edge catalog: %+v %v", f, ok)
	}

	// the movie URL: each server in turn (strict_rr) serves Range requests
	u := r.line("vodline", "secret-vod", 1)
	seen := map[uint32]bool{}
	for i := 0; i < 6 && len(seen) < 3; i++ {
		code, loc := r.panelVOD(u.Username, "secret-vod", sid, "127.0.0.1")
		if code != http.StatusFound || !strings.Contains(loc, fmt.Sprintf("/vod/%d.mp4?t=", sid)) {
			t.Fatalf("panel: %d %q", code, loc)
		}
		seen[r.rangeGet(loc, film).id] = true
	}
	if len(seen) != 3 {
		t.Fatalf("servers used: %v", seen)
	}
	// the limit (1): another address is refused, the viewer's own reconnect is not
	waitUntil(t, "the session in a report", 5*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		for _, l := range r.e.live {
			for _, s := range l.rep.Sessions {
				if s.Line == uint64(u.ID) && s.Channel == uplink.VODChannel(uint64(sid)) {
					return true
				}
			}
		}
		return false
	})
	if code, _ := r.panelVOD(u.Username, "secret-vod", sid, "192.0.2.9"); code != http.StatusForbidden {
		t.Fatalf("a second address: %d", code)
	}
	waitUntil(t, "a reconnect", 10*time.Second, func() bool { // the last report may still show the three requests before as running
		code, _ := r.panelVOD(u.Username, "secret-vod", sid, "127.0.0.1")
		return code == http.StatusFound
	})

	// an upload: the home node fetches it from the link port
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/admin/engine/vod/upload?library_id=%d&name=Upload.Film.2021.mp4", lib), bytes.NewReader(upload))
	w := httptest.NewRecorder()
	r.api.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	var up vodFileView
	waitUntil(t, "the upload ready", 10*time.Second, func() bool {
		for _, f := range r.vodFiles() {
			if f.Source == "upload" {
				up = f
			}
		}
		return up.State == vodReady && up.ItemID != nil
	})
	if _, err := os.Stat(r.e.vodUploadPath(up.ID)); !os.IsNotExist(err) {
		t.Fatalf("the panel keeps the uploaded copy: %v", err)
	}

	// a Watch Folder file: a title of the library; deleted again
	os.WriteFile(filepath.Join(watch, "Watched Film (2019).mp4"), watched, 0o640)
	var wf vodFileView
	watchTitled := func() bool {
		for _, f := range r.vodFiles() {
			if f.Source == "watch" {
				wf = f
			}
		}
		return wf.State == vodReady && wf.ItemID != nil && wf.LibraryID != nil && *wf.LibraryID == lib
	}
	for deadline := time.Now().Add(10 * time.Second); !watchTitled(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			var libs []string
			if rows, err := pool.Query(r.ctx, `SELECT id::text || ':' || name || ':' || kind || ':' || source FROM vod_libraries ORDER BY id`); err == nil {
				for rows.Next() {
					var x string
					_ = rows.Scan(&x)
					libs = append(libs, x)
				}
				rows.Close()
			}
			t.Fatalf("timed out: the Watch Folder file a title in library %d: %+v; libraries %v", lib, wf, libs)
		}
	}
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/engine/vod/%d", wf.ID), nil, nil); c != http.StatusNoContent {
		t.Fatalf("delete: %d", c)
	}
	waitUntil(t, "deleted on the home node", 10*time.Second, func() bool {
		j, ok := home.a.VOD().Pipeline().Job(*wf.FileID)
		return ok && j.Stage == ingest.StageRemoved && r.vodFile(wf.ID).ID == 0
	})
	if items, _ := r.st.CatalogItems(r.ctx, lib); len(items) != 2 {
		t.Fatalf("titles after the delete: %d", len(items))
	}

	// a title deleted in the library (not here) is not made again
	if err := r.st.DeleteRemoteTitle(r.ctx, *up.ItemID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond) // several ticks
	if f := r.vodFile(up.ID); f.ItemID != nil || f.State != vodReady {
		t.Fatalf("the deleted title came back: %+v", f)
	}

	// a file deleted while it is still importing: the home node drops it,
	// it never comes back as a Watch Folder file
	var mid VODFile
	if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"library_id": lib, "url": src.URL + "/films/slow.Film.2017.mkv"}, &mid); c != http.StatusCreated {
		t.Fatalf("import: %d", c)
	}
	waitUntil(t, "importing", 10*time.Second, func() bool { return r.vodFile(mid.ID).State == vodImporting })
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/engine/vod/%d", mid.ID), nil, nil); c != http.StatusNoContent {
		t.Fatalf("delete: %d", c)
	}
	waitUntil(t, "a tombstone", 10*time.Second, func() bool {
		var st string
		_ = pool.QueryRow(r.ctx, `SELECT state FROM engine_vod_files WHERE id = $1`, mid.ID).Scan(&st)
		return st == vodDeleted && r.vodFile(mid.ID).ID == 0
	})
	for _, j := range home.a.VOD().Pipeline().Queue().Jobs {
		if strings.Contains(j.Name, "slow") && j.Stage != ingest.StageRemoved {
			t.Fatalf("the deleted import goes on: %+v", j)
		}
	}
	time.Sleep(500 * time.Millisecond)
	for _, f := range r.vodFiles() {
		if strings.Contains(f.Name, "slow") {
			t.Fatalf("the deleted file came back: %+v", f)
		}
	}

	// a URL that fails: failed; once it works, a retry imports it
	var bad VODFile
	if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"library_id": lib, "url": src.URL + "/films/Flaky.Film.2018.mkv"}, &bad); c != http.StatusCreated {
		t.Fatalf("import: %d", c)
	}
	waitUntil(t, "failed", 10*time.Second, func() bool { f := r.vodFile(bad.ID); return f.State == vodFailed && strings.Contains(f.Error, "404") })
	flakyOK.Store(true)
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/vod/%d/retry", bad.ID), nil, nil); c != http.StatusNoContent {
		t.Fatalf("retry: %d", c)
	}
	waitUntil(t, "ready after the retry", 10*time.Second, func() bool { return r.vodFile(bad.ID).State == vodReady })

	// the home node gone: a new server pulls the file from the mirror
	free := r.line("vodfree", "secret-free", 0)
	home.kill()
	delete(r.lbs, home.id)
	late := r.addVODServer("late", cacheCfg())
	got := false
	for i := 0; i < 6 && !got; i++ {
		code, loc := r.panelVOD(free.Username, "secret-free", sid, "127.0.0.1")
		if code != http.StatusFound {
			t.Fatalf("panel without the home node: %d", code)
		}
		got = r.rangeGet(loc, film) == late
	}
	if !got {
		t.Fatal("the late server got no viewer")
	}

	// the panel away: a line login on a server is refused (K-251)
	r.down.Store(true)
	for _, l := range r.lbs {
		r.e.hub.Drop(l.id)
	}
	waitUntil(t, "the mirror notices the panel is away", 10*time.Second, func() bool {
		st := mirror.a.Status().Link
		return st != nil && st.State == "away"
	})
	resp, err := noRedirect.Get(fmt.Sprintf("http://%s/movie/%s/%s/%d.mp4", mirror.v4, free.Username, "secret-free", sid))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("a line login while the panel is away: %d", resp.StatusCode)
	}
	r.down.Store(false)
}
