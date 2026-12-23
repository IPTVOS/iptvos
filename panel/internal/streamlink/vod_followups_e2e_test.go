package streamlink

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	vodcache "github.com/IPTVOS/iptvos/internal/engine/vod/cache"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// originGet asks a server's VOD origin for key as another server would
// (the certificate check is the agent's, before this).
func originGet(l *testLB, key string) (int, []byte) {
	w := httptest.NewRecorder()
	l.a.VOD().ServeOrigin(w, httptest.NewRequest("GET", "/vod-origin/v1/"+key, nil), key)
	return w.Code, w.Body.Bytes()
}

// importsOf are a server's import requests in its last report.
func (r *rig) importsOf(lb uint32) []uplink.VODImportState {
	s := r.e.vodServers(time.Now())[lb]
	if s.st == nil {
		return nil
	}
	return s.st.Imports
}

// moveState is a file's persisted move state.
func (r *rig) moveState(id int64) (stopped, auto bool) {
	r.t.Helper()
	if err := r.st.Pool().QueryRow(r.ctx, `SELECT move_stopped, move_auto FROM engine_vod_files WHERE id = $1`, id).Scan(&stopped, &auto); err != nil {
		r.t.Fatal(err)
	}
	return stopped, auto
}

// away makes a killed server look away for two days (the setting is one
// day): its last report, and the panel's start, that far back.
func (r *rig) away(lb uint32) {
	r.t.Helper()
	at := time.Now().Add(-48 * time.Hour)
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE engine_servers SET last_report_at = $2 WHERE id = $1`, int32(lb), at); err != nil {
		r.t.Fatal(err)
	}
	r.e.vod.mu.Lock()
	r.e.vod.init()
	r.e.vod.started = time.Now().Add(-72 * time.Hour)
	r.e.vod.mu.Unlock()
	r.e.mu.Lock()
	if s, ok := r.e.servers[lb]; ok {
		s.LastReportAt = &at
		r.e.servers[lb] = s
	}
	if l := r.e.live[lb]; l != nil {
		// its last report is saved already: else persist writes it later
		// (at most every 5 s) and the next refresh has the server back (#124)
		l.saved = l.repAt
	}
	r.e.mu.Unlock()
}

// TestVODMoveFollowUps (#94): a file still importing when its home is
// lost imports again on another server from its source, and its request
// and job on the old home are dropped once that is back; a moved file
// keeps its subtitles (from the home, and from a mirror's cache when the
// home is away); a copy from a server with the wrong certificate is
// refused; a file moves back to its former home; "Stop moving" is on the
// file's row (the row alone decides).
func TestVODMoveFollowUps(t *testing.T) {
	r := newRig(t)
	pool := r.st.Pool()
	if _, err := pool.Exec(r.ctx, `DELETE FROM engine_vod_files`); err != nil {
		t.Fatal(err)
	}
	var films int
	if err := pool.QueryRow(r.ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`,
		fmt.Sprintf("Follow-up films %d", time.Now().UnixNano()%1e9)).Scan(&films); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, films)
		_, _ = pool.Exec(context.Background(), `DELETE FROM settings WHERE key = $1`, settingVODMoveDays)
	})
	sources := map[string][]byte{
		"/Restart.Film.2020.mkv":       filmBytes(41),
		"/Subtitled.Film.2021.mkv":     filmBytes(31),
		"/Stopping.slow.Film.2019.mkv": filmBytes(37),
	}
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, ok := sources[req.URL.Path]
		if !ok {
			http.NotFound(w, req)
			return
		}
		http.ServeContent(w, req, "", time.Unix(1_700_000_000, 0), bytes.NewReader(b))
	}))
	t.Cleanup(src.Close)
	open := make(chan struct{})
	close(open)
	library := func(m fakeMedia) vod.Config {
		dir := t.TempDir()
		return vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"), Media: m, VariantPrebuild: -1}
	}
	never := make(chan struct{})     // far's imports never finish
	spareSlow := make(chan struct{}) // a "slow" copy on the spare waits
	t.Cleanup(func() { close(never); close(spareSlow) })
	home := r.addVODServer("home", library(fakeMedia{gate: open, slow: open}))
	mirror := r.addVODServer("mirror", vod.Config{Cache: &vodcache.Config{Hot: vodcache.TierConfig{Dir: t.TempDir(), MaxMB: 256}}})
	spare := r.addVODServer("spare", library(fakeMedia{gate: open, slow: spareSlow}))
	far := r.addVODServer("far", library(fakeMedia{gate: never}))
	if c := r.call("PUT", "/api/admin/engine/settings", map[string]string{"distribution": "strict_rr"}, nil); c != http.StatusOK {
		t.Fatalf("settings: %d", c)
	}
	if c := r.call("PUT", "/api/admin/engine/vod/settings", map[string]any{"max_gb": 50, "move_days": 1}, nil); c != http.StatusOK {
		t.Fatalf("vod settings: %d", c)
	}
	add := func(path string, on uint32) int64 {
		t.Helper()
		var made VODFile
		if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"library_id": films, "server_id": on, "url": src.URL + path}, &made); c != http.StatusCreated {
			t.Fatalf("import %s: %d", path, c)
		}
		return made.ID
	}
	readyOn := func(id int64, what string) vodFileView {
		t.Helper()
		var f vodFileView
		waitUntil(t, what, 15*time.Second, func() bool {
			f = r.vodFile(id)
			return f.State == vodReady && f.ItemID != nil && len(f.Mirrors) == 1 && f.MoveTo == nil
		})
		return f
	}
	viewer := r.line("followviewer", "secret-follow", 0)
	plays := func(f vodFileView, want []byte) {
		t.Helper()
		code, loc := r.panelVOD(viewer.Username, "secret-follow", int64(vodMovieOffset)+*f.ItemID, "127.0.0.1")
		if code != http.StatusFound {
			t.Fatalf("panel: %d", code)
		}
		r.rangeGet(loc, want)
	}

	// 1. a file still importing on far when far is lost (away for the
	// setting's days): its import starts again on another server, from the
	// source; once far is back its request there is forgotten and its job
	// deleted, and nothing there is taken in as a Watch Folder file
	rid := add("/Restart.Film.2020.mkv", far.id)
	var farJob string
	waitUntil(t, "the import running on far", 10*time.Second, func() bool {
		f := r.vodFile(rid)
		if f.FileID != nil {
			farJob = *f.FileID
		}
		return f.State == vodImporting && f.FileID != nil
	})
	far.kill()
	waitUntil(t, "far away", 10*time.Second, func() bool {
		r.away(far.id)
		f := r.vodFile(rid)
		return f.Home != nil && *f.Home != far.id
	})
	rf := readyOn(rid, "the file ready on its new home")
	if *rf.Home != home.id && *rf.Home != spare.id {
		t.Fatalf("the new home: %+v", rf)
	}
	plays(rf, sources["/Restart.Film.2020.mkv"])
	far.restart()
	waitUntil(t, "far's request and job dropped", 15*time.Second, func() bool {
		j, ok := far.a.VOD().Pipeline().Job(farJob)
		var left []string
		_ = pool.QueryRow(r.ctx, `SELECT left_copies FROM engine_vod_files WHERE id = $1`, rid).Scan(&left)
		return len(r.importsOf(far.id)) == 0 && ok && j.Stage == ingest.StageRemoved && len(left) == 0
	})
	for _, f := range r.vodFiles() {
		if f.ID != rid {
			t.Fatalf("a file taken in from far: %+v", f)
		}
	}
	far.kill()
	delete(r.lbs, far.id)
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/engine/servers/%d", far.id), nil, nil); c != http.StatusNoContent {
		t.Fatalf("delete far: %d", c)
	}

	// 2. a file with a subtitle: the mirror caches the subtitle with it
	sid := add("/Subtitled.Film.2021.mkv", home.id)
	sf := readyOn(sid, "the subtitled file ready")
	oldFID := *sf.FileID
	waitUntil(t, "the mirror holds the file and its subtitle", 15*time.Second, func() bool {
		c1, _ := originGet(mirror, oldFID)
		c2, list := originGet(mirror, oldFID+"/"+vod.SubsList)
		c3, vtt := originGet(mirror, oldFID+"/subs/0-eng.vtt")
		return c1 == http.StatusOK && c2 == http.StatusOK && strings.Contains(string(list), "subs/0-eng.vtt") && c3 == http.StatusOK &&
			string(vtt) == fakeVTT
	})

	// 3. a copy from a server with the wrong certificate is refused: the
	// home's origin named as the mirror's, a server outside the link CA
	// named as the home's
	var stranger atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		stranger.Add(1)
		_, _ = w.Write(sources["/Subtitled.Film.2021.mkv"])
	}))
	t.Cleanup(other.Close)
	bad := []uplink.VODImport{
		{Ref: "wrong-cert-1", Kind: "movie", Name: "a.mkv", Origin: mirror.id, URL: "https://" + home.relay + "/vod-origin/v1/" + oldFID},
		{Ref: "wrong-cert-2", Kind: "movie", Name: "b.mkv", Origin: home.id, URL: other.URL + "/vod-origin/v1/" + oldFID},
	}
	if !r.e.hub.Send(spare.id, uplink.Message{Type: uplink.MsgVODImport, VODImports: bad}) {
		t.Fatal("not sent")
	}
	waitUntil(t, "both copies refused", 10*time.Second, func() bool {
		failed := 0
		for _, imp := range r.importsOf(spare.id) {
			if strings.HasPrefix(imp.Ref, "wrong-cert-") && imp.State == "failed" && imp.Job == "" {
				failed++
			}
		}
		return failed == 2
	})
	for _, imp := range r.importsOf(spare.id) {
		if imp.Ref == "wrong-cert-1" && !strings.Contains(imp.Error, fmt.Sprintf("reached lb-%d instead of lb-%d", home.id, mirror.id)) {
			t.Fatalf("the home named as the mirror: %+v", imp)
		}
		if imp.Ref == "wrong-cert-2" && !strings.Contains(imp.Error, "certificate") {
			t.Fatalf("a server outside the link CA: %+v", imp)
		}
	}
	if n := stranger.Load(); n != 0 {
		t.Fatalf("the stranger served %d requests", n)
	}
	r.e.hub.Send(spare.id, uplink.Message{Type: uplink.MsgVODImport, VODImports: []uplink.VODImport{
		{Ref: "wrong-cert-1", Forget: true}, {Ref: "wrong-cert-2", Forget: true}}})

	// 4. the home away: the admin moves the file to the spare, copied from
	// the mirror's cache with its subtitle
	home.kill()
	// the panel sees the home away first: else the move's first copy may go
	// to the home's origin, closed now, and only the next try reaches the
	// mirror (#124)
	waitUntil(t, "the home away", 10*time.Second, func() bool { return !r.e.vodServers(time.Now())[home.id].connected })
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/vod/%d/move", sid), map[string]any{"server_id": spare.id}, nil); c != http.StatusAccepted {
		t.Fatalf("move: %d", c)
	}
	var moved vodFileView
	waitUntil(t, "the spare the file's home", 15*time.Second, func() bool {
		moved = r.vodFile(sid)
		return moved.Home != nil && *moved.Home == spare.id && moved.MoveTo == nil
	})
	hasSub := func(l *testLB, fid string) {
		t.Helper()
		j, ok := l.a.VOD().Pipeline().Job(fid)
		if !ok || j.Stage != ingest.StageReady || len(j.Output.Subtitles) != 1 || len(j.Subs) != 1 { // came with the copy
			t.Fatalf("server %d's copy: %+v %v", l.id, j.Output, ok)
		}
		if c, vtt := originGet(l, fid+"/"+j.Output.Subtitles[0].File); c != http.StatusOK || string(vtt) != fakeVTT {
			t.Fatalf("server %d's subtitle: %d %q", l.id, c, vtt)
		}
	}
	hasSub(spare, *moved.FileID)

	// 5. moved back to its former home (asked for while it is away, so
	// its old copy there is not deleted yet): copied from the spare with
	// the subtitle; the copies it no longer needs are deleted
	r.e.vod.mu.Lock()
	r.e.vod.moves[sid] = vodMoveReq{to: home.id} // the API takes connected servers only
	r.e.vod.mu.Unlock()
	waitUntil(t, "the move back waits for the home", 5*time.Second, func() bool {
		f := r.vodFile(sid)
		return f.MoveTo != nil && *f.MoveTo == home.id
	})
	home.restart()
	var back vodFileView
	waitUntil(t, "home the file's home again", 15*time.Second, func() bool {
		back = r.vodFile(sid)
		return back.Home != nil && *back.Home == home.id && back.MoveTo == nil
	})
	if *back.FileID == oldFID {
		t.Fatal("the move back took the old copy: its subtitle did not come with a copy")
	}
	hasSub(home, *back.FileID)
	waitUntil(t, "the copies it no longer needs deleted", 15*time.Second, func() bool {
		var left []string
		_ = pool.QueryRow(r.ctx, `SELECT left_copies FROM engine_vod_files WHERE id = $1`, sid).Scan(&left)
		j, _ := spare.a.VOD().Pipeline().Job(*moved.FileID)
		old, _ := home.a.VOD().Pipeline().Job(oldFID)
		return len(left) == 0 && j.Stage == ingest.StageRemoved && old.Stage == ingest.StageRemoved
	})
	readyOn(sid, "the file listed again")
	plays(back, sources["/Subtitled.Film.2021.mkv"])

	// 6. "Stop moving" while the home is lost: kept on the row, which
	// alone decides (as after a panel restart)
	tid := add("/Stopping.slow.Film.2019.mkv", home.id)
	tf := readyOn(tid, "the file to stop ready")
	waitUntil(t, "the mirror holds it", 15*time.Second, func() bool {
		c, _ := originGet(mirror, *tf.FileID)
		return c == http.StatusOK
	})
	home.kill()
	waitUntil(t, "the file moves by itself", 15*time.Second, func() bool {
		r.away(home.id)
		f := r.vodFile(tid)
		_, auto := r.moveState(tid)
		return f.MoveTo != nil && *f.MoveTo == spare.id && auto
	})
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/engine/vod/%d/move", tid), nil, nil); c != http.StatusAccepted {
		t.Fatalf("stop: %d", c)
	}
	waitUntil(t, "the move stopped, on the row", 10*time.Second, func() bool {
		r.away(home.id) // still away
		f := r.vodFile(tid)
		stopped, auto := r.moveState(tid)
		return f.MoveTo == nil && f.MoveStopped && stopped && !auto
	})
	waitUntil(t, "the copy on the spare dropped", 10*time.Second, func() bool {
		for _, imp := range r.importsOf(spare.id) {
			if imp.Ref == fmt.Sprintf("%s%d", vodMovePrefix, tid) {
				return false
			}
		}
		return true
	})
	time.Sleep(500 * time.Millisecond) // ticks: it does not start again
	if f := r.vodFile(tid); f.MoveTo != nil || *f.Home != home.id {
		t.Fatalf("a stopped move started again: %+v", f)
	}
	if _, err := pool.Exec(r.ctx, `UPDATE engine_vod_files SET move_stopped = false WHERE id = $1`, tid); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the move starts again without the row's stop", 10*time.Second, func() bool {
		r.away(home.id) // still away
		f := r.vodFile(tid)
		return f.MoveTo != nil && *f.MoveTo == spare.id
	})
}

// TestVODMoveSubtitlesFFmpeg (FFmpeg): a file with a text subtitle,
// imported with FFmpeg, moves to another server with its subtitle: the
// new home has it as its own and as an HLS rendition (#94).
func TestVODMoveSubtitlesFFmpeg(t *testing.T) {
	ff := ffxtest.Runner(t)
	r := newRig(t)
	pool := r.st.Pool()
	if _, err := pool.Exec(r.ctx, `DELETE FROM engine_vod_files`); err != nil {
		t.Fatal(err)
	}
	var films int
	if err := pool.QueryRow(r.ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`,
		fmt.Sprintf("FFmpeg films %d", time.Now().UnixNano()%1e9)).Scan(&films); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, films)
	})
	dir := t.TempDir()
	srt := filepath.Join(dir, "sub.srt")
	if err := os.WriteFile(srt, []byte("1\n00:00:00,500 --> 00:00:02,000\nA made-up line\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	film := filepath.Join(dir, "Subtitled.Film.2021.mkv")
	if err := ff.FFmpegRun(r.ctx, "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=3",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=3", "-i", ffx.FileArg(srt),
		"-map", "0:v", "-map", "1:a", "-map", "2:s", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "50",
		"-c:a", "aac", "-c:s", "srt", "-metadata:s:s:0", "language=eng", ffx.FileArg(film)); err != nil {
		t.Fatal(err)
	}
	src := httptest.NewServer(http.FileServer(http.Dir(dir)))
	t.Cleanup(src.Close)
	library := func() vod.Config {
		d := t.TempDir()
		return vod.Config{Library: filepath.Join(d, "lib"), StateDir: filepath.Join(d, "state"), VariantPrebuild: -1,
			FFmpeg: ffx.Config{FFmpeg: ff.FFmpeg, FFprobe: ff.FFprobe, RlimitASMB: -1}, Derivatives: ingest.Derivatives{HLS: true, Subtitles: true}}
	}
	home := r.addVODServer("home", library())
	spare := r.addVODServer("spare", library())
	var made VODFile
	if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"library_id": films, "server_id": home.id,
		"url": src.URL + "/Subtitled.Film.2021.mkv"}, &made); c != http.StatusCreated {
		t.Fatalf("import: %d", c)
	}
	var f vodFileView
	waitUntil(t, "imported with FFmpeg", 3*time.Minute, func() bool {
		f = r.vodFile(made.ID)
		if f.State == vodFailed {
			t.Fatalf("import failed: %s", f.Error)
		}
		return f.State == vodReady && f.FileID != nil
	})
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/vod/%d/move", f.ID), map[string]any{"server_id": spare.id}, nil); c != http.StatusAccepted {
		t.Fatalf("move: %d", c)
	}
	waitUntil(t, "moved with FFmpeg", 3*time.Minute, func() bool {
		f = r.vodFile(made.ID)
		return f.Home != nil && *f.Home == spare.id && f.MoveTo == nil
	})
	j, ok := spare.a.VOD().Pipeline().Job(*f.FileID)
	if !ok || j.Output == nil || len(j.Output.Subtitles) != 1 || j.Output.Subtitles[0].Language != "eng" || !j.Output.HLS {
		t.Fatalf("the new home's copy: %+v", j.Output)
	}
	if c, vtt := originGet(spare, *f.FileID+"/"+j.Output.Subtitles[0].File); c != http.StatusOK || !strings.Contains(string(vtt), "A made-up line") {
		t.Fatalf("the subtitle: %d %q", c, vtt)
	}
	c, master := originGet(spare, *f.FileID+"/hls/master.m3u8")
	if c != http.StatusOK || !strings.Contains(string(master), `TYPE=SUBTITLES`) || !strings.Contains(string(master), `LANGUAGE="eng"`) {
		t.Fatalf("the new home's master: %d\n%s", c, master)
	}
	if c, vtt := originGet(spare, *f.FileID+"/hls/sub0.vtt"); c != http.StatusOK || !strings.Contains(string(vtt), "X-TIMESTAMP-MAP=MPEGTS:") {
		t.Fatalf("the rendition: %d %q", c, vtt)
	}
}
