package streamlink

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// vodServers is the admin list's servers.
func (r *rig) vodList() (servers map[string]VODServerView, maxBytes int64) {
	var out struct {
		Servers  []VODServerView `json:"servers"`
		MaxBytes int64           `json:"max_bytes"`
	}
	if c := r.call("GET", "/api/admin/engine/vod", nil, &out); c != http.StatusOK {
		r.t.Fatalf("vod list: %d", c)
	}
	servers = map[string]VODServerView{}
	for _, s := range out.Servers {
		servers[s.Name] = s
	}
	return servers, out.MaxBytes
}

// upload posts an upload with a stated length (the body is small: the
// checks come before it is read); it returns the status and error code.
func (r *rig) upload(query string, length int64) (int, string) {
	req := httptest.NewRequest("POST", "/api/admin/engine/vod/upload?"+query, bytes.NewReader([]byte("film bytes")))
	req.ContentLength = length
	w := httptest.NewRecorder()
	r.api.ServeHTTP(w, req)
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &e)
	return w.Code, e.Error.Code
}

// TestVODLimits (#71, IPTVOS_TEST_DATABASE_URL): the card says what is
// wrong with a server in words (a cache without a library, VOD that could
// not start, pinned files too big for its cache, with an alarm); the size
// limit is a setting, checked before an upload comes in and sent to the
// home node for downloads; an upload is refused when the home server or the
// panel has no room; an upload cut off by a restart fails and asks to be
// uploaded again; a file deleted on its home can be imported again by path.
func TestVODLimits(t *testing.T) {
	n := &notes{}
	r := newRig(t, func(o *Options) { o.Notify, o.RecordAlarmAfter = n, time.Millisecond })
	pool := r.st.Pool()
	if _, err := pool.Exec(r.ctx, `DELETE FROM engine_vod_files`); err != nil {
		t.Fatal(err)
	}
	var lib int
	// the first remote movie library (sort_order, then id): Watch Folder
	// files go there, whatever another test left behind (#124)
	if err := pool.QueryRow(r.ctx, `INSERT INTO vod_libraries (name, kind, source, sort_order)
		VALUES ($1, 'movie', 'remote', (SELECT coalesce(min(sort_order), 0) - 1 FROM vod_libraries)) RETURNING id`,
		fmt.Sprintf("Engine limits %d", time.Now().UnixNano()%1e9)).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib)
		_, _ = pool.Exec(context.Background(), `DELETE FROM settings WHERE key = $1`, settingVODMaxGB)
	})
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(int64(2<<30))) // says 2 GB, sends nothing
	}))
	t.Cleanup(src.Close)
	gate := make(chan struct{})
	close(gate)
	dir := t.TempDir()
	watch := filepath.Join(dir, "watch")
	os.MkdirAll(watch, 0o750)
	home := r.addVODServer("home", vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"),
		Media: fakeMedia{gate: gate}, WatchFolders: []ingest.Folder{{Path: watch, Kind: ingest.KindMovie}}, WatchInterval: "100ms",
		VariantPrebuild: -1})
	r.addVODServer("small-cache", vod.Config{Cache: &cache.Config{Hot: cache.TierConfig{Dir: t.TempDir(), MaxMB: 1}}})
	r.addVODServer("broken", vod.Config{Library: "relative/lib", StateDir: filepath.Join(dir, "broken")}, true)

	// the servers in words; the default limit
	srv, max := r.vodList()
	if s := srv["small-cache"]; s.State != "no_library" || !s.Cache {
		t.Fatalf("cache only: %+v", s)
	}
	if s := srv["broken"]; s.State != "error" || !strings.Contains(s.Error, "absolute") {
		t.Fatalf("broken: %+v", s)
	}
	if s := srv["home"]; !s.Library || (s.State != "ok" && s.State != "low_space") {
		t.Fatalf("home: %+v", s)
	}
	if max != vodMaxGBDefault<<30 {
		t.Fatalf("default limit %d", max)
	}

	// the limit: a setting; an upload over it is refused before it comes in
	for _, bad := range []int{0, -1, vodMaxGBLimit + 1} {
		if c := r.call("PUT", "/api/admin/engine/vod/settings", map[string]int{"max_gb": bad}, nil); c != http.StatusBadRequest {
			t.Fatalf("max_gb %d: %d", bad, c)
		}
	}
	if c := r.call("PUT", "/api/admin/engine/vod/settings", map[string]int{"max_gb": 1}, nil); c != http.StatusOK {
		t.Fatalf("settings: %d", c)
	}
	if _, max = r.vodList(); max != 1<<30 {
		t.Fatalf("limit %d", max)
	}
	q := fmt.Sprintf("library_id=%d&name=Big.Film.2020.mkv", lib)
	if c, code := r.upload(q, 2<<30); c != http.StatusRequestEntityTooLarge || code != "error.engine_vod_too_big" {
		t.Fatalf("over the limit: %d %s", c, code)
	}
	// a download over it: the home node stops it (too_big)
	var big VODFile
	if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"library_id": lib, "url": src.URL + "/Big.Film.2020.mkv"}, &big); c != http.StatusCreated {
		t.Fatalf("import: %d", c)
	}
	waitUntil(t, "the download refused", 10*time.Second, func() bool {
		f := r.vodFile(big.ID)
		return f.State == vodFailed && strings.HasPrefix(f.Error, uplink.VODErrTooBig+": ")
	})

	// room: on the home server (asked for, or chosen), then on the panel
	if c := r.call("PUT", "/api/admin/engine/vod/settings", map[string]int{"max_gb": vodMaxGBLimit}, nil); c != http.StatusOK {
		t.Fatalf("settings: %d", c)
	}
	oldDisk := vodDiskUsage
	t.Cleanup(func() { vodDiskUsage = oldDisk })
	vodDiskUsage = func(string) (record.Usage, error) { return record.Usage{Total: 1 << 60, Free: 1 << 59}, nil }
	srv, _ = r.vodList()
	tooLarge := srv["home"].Free/2 + 1
	if c, code := r.upload(fmt.Sprintf("%s&server_id=%d", q, home.id), tooLarge); c != http.StatusInsufficientStorage || code != "error.engine_vod_no_space" {
		t.Fatalf("no room on the home server: %d %s", c, code)
	}
	if c, code := r.upload(q, tooLarge); c != http.StatusInsufficientStorage || code != "error.engine_vod_no_space" {
		t.Fatalf("no room on any home server: %d %s", c, code)
	}
	vodDiskUsage = func(string) (record.Usage, error) { return record.Usage{Total: 100 << 30, Free: 1 << 30}, nil }
	if c, code := r.upload(q, 5<<20); c != http.StatusInsufficientStorage || code != "error.engine_vod_panel_space" {
		t.Fatalf("no room on the panel: %d %s", c, code)
	}
	vodDiskUsage = oldDisk
	for _, f := range r.vodFiles() {
		if f.Source == "upload" {
			t.Fatalf("a refused upload left a row: %+v", f)
		}
	}

	// an upload cut off by a restart (no upload coming in for its row): failed, upload it again
	cut, err := r.e.d.addVOD(r.ctx, VODFile{Kind: "movie", LibraryID: &lib, Source: "upload", SourceRef: "Cut.Film.mkv", Name: "Cut.Film.mkv",
		State: vodQueued, Stage: "uploading"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(r.ctx, `UPDATE engine_vod_files SET created_at = now() - interval '1 minute' WHERE id = $1`, cut.ID); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the cut upload failed", 10*time.Second, func() bool {
		f := r.vodFile(cut.ID)
		return f.State == vodFailed && f.Error == vodErrUploadCut
	})
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/admin/engine/vod/%d/retry", cut.ID), nil)
	w := httptest.NewRecorder()
	r.api.ServeHTTP(w, req)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "error.engine_vod_upload_again") {
		t.Fatalf("retry of a cut upload: %d %s", w.Code, w.Body)
	}

	// a Watch Folder file: mirrored on the small cache, too big for it: an alarm, the card says it
	body := filmBytes(23)
	path := filepath.Join(watch, "Pinned Film (2019).mp4")
	os.WriteFile(path, body, 0o640)
	var wf vodFileView
	waitUntil(t, "the Watch Folder file a title", 10*time.Second, func() bool {
		for _, f := range r.vodFiles() {
			if f.Source == "watch" {
				wf = f
			}
		}
		return wf.State == vodReady && wf.ItemID != nil && len(wf.Mirrors) == 1
	})
	waitUntil(t, "the alarm", 10*time.Second, func() bool { return n.count("notify.vod_pins_too_big") >= 1 })
	if s, _ := r.vodList(); s["small-cache"].PinsTooBig != 1 {
		t.Fatalf("small cache: %+v", s["small-cache"])
	}

	// deleted on its home, then imported again by its path
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/engine/vod/%d", wf.ID), nil, nil); c != http.StatusNoContent {
		t.Fatalf("delete: %d", c)
	}
	waitUntil(t, "deleted on the home node", 10*time.Second, func() bool {
		j, ok := home.a.VOD().Pipeline().Job(*wf.FileID)
		return ok && j.Stage == ingest.StageRemoved && r.vodFile(wf.ID).ID == 0
	})
	var again VODFile
	if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"library_id": lib, "path": path}, &again); c != http.StatusCreated {
		t.Fatalf("import by path: %d", c)
	}
	waitUntil(t, "imported again", 10*time.Second, func() bool {
		f := r.vodFile(again.ID)
		return f.State == vodReady && f.FileID != nil && *f.FileID != *wf.FileID
	})
	// unpinned (deleted): the alarm clears
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/engine/vod/%d", again.ID), nil, nil); c != http.StatusNoContent {
		t.Fatalf("delete: %d", c)
	}
	waitUntil(t, "the all-clear", 10*time.Second, func() bool { return n.count("notify.vod_pins_ok") >= 1 })
}

// TestVODState: a server's VOD part in words.
func TestVODState(t *testing.T) {
	const gb = 1 << 30
	for _, c := range []struct {
		st   *uplink.VODStatus
		want string
	}{
		{nil, "no_library"},
		{&uplink.VODStatus{Cache: true}, "no_library"},
		{&uplink.VODStatus{Error: "vod: library and state_dir must be absolute"}, "error"},
		{&uplink.VODStatus{Library: true, NoFFmpeg: true, Capacity: 1000 * gb, Free: 500 * gb}, "no_ffmpeg"},
		{&uplink.VODStatus{Library: true, Capacity: 1000 * gb, Free: 59 * gb}, "low_space"}, // 50 GB headroom
		{&uplink.VODStatus{Library: true, Capacity: 1000 * gb, Free: 61 * gb}, "ok"},
		{&uplink.VODStatus{Library: true, CatchupFirst: true, Capacity: 1000 * gb, Free: 70 * gb}, "catchup_first"},
		{&uplink.VODStatus{Library: true, LibraryGone: true, CatchupFirst: true}, "library_gone"},
		{&uplink.VODStatus{Library: true}, "ok"}, // the disk not measured: not "almost full"
	} {
		if got := vodState(c.st); got != c.want {
			t.Errorf("%+v: %s, want %s", c.st, got, c.want)
		}
	}
}

// TestVODPlaceCatchup: a file goes to a server whose imports do not wait for
// its catch-up, never to one whose library's disk is away.
func TestVODPlaceCatchup(t *testing.T) {
	const gb = 1 << 30
	at := func(free int64, st uplink.VODStatus) vodSrv {
		st.Library, st.Capacity, st.Free = true, 1000*gb, free*gb
		return vodSrv{usable: true, connected: true, st: &st}
	}
	e := &Engine{}
	srv := map[uint32]vodSrv{1: at(300, uplink.VODStatus{CatchupFirst: true}), 2: at(200, uplink.VODStatus{}), 3: at(900, uplink.VODStatus{LibraryGone: true})}
	if home, err := e.vodPlaceHome(srv, gb); err != nil || home != 2 {
		t.Fatalf("%d %v", home, err)
	}
	delete(srv, 2)
	if home, err := e.vodPlaceHome(srv, gb); err != nil || home != 1 {
		t.Fatalf("it waits there: %d %v", home, err)
	}
	delete(srv, 1)
	if home, err := e.vodPlaceHome(srv, gb); err == nil {
		t.Fatalf("placed on %d", home)
	}
}
