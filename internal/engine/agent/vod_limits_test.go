package agent

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// TestVODDownloadLimits (#71): a download larger than Main's limit (by its
// length, or while it comes without one), one the disk has no room for (at
// the start, or once it filled up meanwhile) stops with an error Main
// words itself; one within both is downloaded.
func TestVODDownloadLimits(t *testing.T) {
	const size = 300_000
	body := strings.Repeat("x", size)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("chunked") == "" {
			w.Header().Set("Content-Length", strconv.Itoa(size))
		}
		for i := 0; i < size; i += 1000 {
			_, _ = w.Write([]byte(body[i : i+1000]))
			if f, ok := w.(http.Flusher); ok && r.URL.Query().Get("chunked") != "" {
				f.Flush()
			}
		}
	}))
	defer srv.Close()
	oldDisk, oldCheck := diskUsage, downloadCheck
	defer func() { diskUsage, downloadCheck = oldDisk, oldCheck }()
	var free, later atomic.Int64 // later: the free space from the second check on (0: free)
	var calls atomic.Int32
	diskUsage = func(string) (record.Usage, error) {
		if calls.Add(1) > 1 && later.Load() > 0 {
			return record.Usage{Total: 1 << 30, Free: uint64(later.Load())}, nil
		}
		return record.Usage{Total: 1 << 30, Free: uint64(free.Load())}, nil
	}
	headroom := int64((1 << 30) / 20) // place.Headroom
	dir := t.TempDir()
	v := &vodImporter{a: &Agent{}, dir: dir}
	fetch := func(max int64, query string) error {
		return v.fetch(context.Background(), &vodImp{Ref: "1", Max: max}, srv.URL+"/f.mkv"+query, filepath.Join(dir, "f"))
	}
	free.Store(headroom + 10*size)
	for _, c := range []struct {
		name  string
		max   int64
		query string
		want  string
	}{
		{"larger than the limit by its length", size - 1, "", uplink.VODErrTooBig + ": "},
		{"larger than the limit while it comes", size - 1, "?chunked=1", uplink.VODErrTooBig + ": "},
		{"within the limit", size, "", ""},
		{"no limit from Main: the node's own", 0, "?chunked=1", ""},
	} {
		err := fetch(c.max, c.query)
		if (c.want == "") != (err == nil) || (err != nil && !strings.HasPrefix(err.Error(), c.want)) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "f")); len(b) != size {
		t.Fatalf("downloaded %d bytes", len(b))
	}
	// not twice the file and the headroom free: refused before a byte comes
	free.Store(headroom + 2*size - 1)
	if err := fetch(0, ""); err == nil || !strings.HasPrefix(err.Error(), uplink.VODErrNoSpace+": ") {
		t.Fatalf("no room: %v", err)
	}
	// without a length the disk is checked while it comes
	downloadCheck = 50_000
	calls.Store(0)
	free.Store(headroom + 10*size)
	later.Store(headroom - 1)
	if err := fetch(0, "?chunked=1"); err == nil || !strings.HasPrefix(err.Error(), uplink.VODErrNoSpace+": ") || calls.Load() < 2 {
		t.Fatalf("filled meanwhile: %v (%d checks)", err, calls.Load())
	}
	// a disk that cannot be checked here: the download goes on (the write says it)
	diskUsage = func(string) (record.Usage, error) { return record.Usage{}, errors.New("not supported") }
	if err := fetch(0, ""); err != nil {
		t.Fatal(err)
	}
}

// TestVODOffReported (#71): VOD that cannot start leaves the agent running
// and the report says why; a library whose FFmpeg is missing says so.
func TestVODOffReported(t *testing.T) {
	dir := t.TempDir()
	a := New(Config{}, channel.Timing{}, nil)
	defer a.Close()
	if err := a.EnableVOD(vod.Config{Library: "relative/lib", StateDir: filepath.Join(dir, "state")}); err == nil {
		t.Fatal("a relative library accepted")
	}
	var rep uplink.Report
	a.vodReport(&rep)
	if rep.VOD == nil || rep.VOD.Library || !strings.Contains(rep.VOD.Error, "absolute") {
		t.Fatalf("report %+v", rep.VOD)
	}
	err := a.EnableVOD(vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"),
		FFmpeg: ffx.Config{FFmpeg: filepath.Join(dir, "no-ffmpeg"), FFprobe: filepath.Join(dir, "no-ffprobe")}})
	if err != nil {
		t.Fatal(err)
	}
	rep = uplink.Report{}
	a.vodReport(&rep)
	if rep.VOD == nil || !rep.VOD.Library || rep.VOD.Error != "" || !rep.VOD.NoFFmpeg {
		t.Fatalf("report %+v", rep.VOD)
	}
}

// A server restarted while its library's disk is not mounted: VOD is on, the
// report says the library is gone, an import is refused in words Main knows,
// and neither the disk's directories nor its free space are made up.
func TestVODLibraryGone(t *testing.T) {
	dir := t.TempDir()
	keep, root := filepath.Join(dir, "agent"), filepath.Join(dir, "disk", "iptvos-vod")
	os.MkdirAll(keep, 0o750)
	os.WriteFile(filepath.Join(keep, "vod-library.json"), []byte(`{"library": "`+root+`/library", "id": "ab"}`), 0o640)
	a := New(Config{}, channel.Timing{}, nil)
	defer a.Close()
	if err := a.EnableVOD(vod.Config{Library: root + "/library", StateDir: root + "/state", KeepDir: keep}); err != nil {
		t.Fatal(err)
	}
	a.vod.imp.handle([]uplink.VODImport{{Ref: "1", Kind: ingest.KindMovie, URL: "http://127.0.0.1:9/f.mkv"}, {Ref: "0011", Delete: true}})
	st := a.vodStatus()
	if !st.Library || !st.LibraryGone || st.Capacity != 0 || len(st.Imports) != 1 ||
		st.Imports[0].State != impFailed || !strings.HasPrefix(st.Imports[0].Error, uplink.VODErrGone+": ") {
		t.Fatalf("report %+v", st)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("made on the mount point: %v", err)
	}
}

// A download waits while recordings on the same disk are deleted for space,
// and can be given up meanwhile.
func TestVODDownloadWaitsForCatchup(t *testing.T) {
	old := catchupWait
	catchupWait = 5 * time.Millisecond
	defer func() { catchupWait = old }()
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { asked.Add(1); w.Write([]byte("film")) }))
	defer srv.Close()
	dir := t.TempDir()
	a := New(Config{}, channel.Timing{}, nil)
	defer a.Close()
	var first atomic.Bool
	first.Store(true)
	if err := a.EnableVOD(vod.Config{Library: dir + "/lib", StateDir: dir + "/state", CatchupFirst: first.Load}); err != nil {
		t.Fatal(err)
	}
	a.vod.imp.handle([]uplink.VODImport{{Ref: "1", Kind: ingest.KindMovie, URL: srv.URL + "/a.mkv"}, {Ref: "2", Kind: ingest.KindMovie, URL: srv.URL + "/b.mkv"}})
	time.Sleep(50 * time.Millisecond)
	if st := a.vodStatus(); asked.Load() != 0 || !st.CatchupFirst || len(st.Imports) != 2 {
		t.Fatalf("%d downloads, %+v", asked.Load(), st)
	}
	a.vod.imp.handle([]uplink.VODImport{{Ref: "2", Forget: true}})
	first.Store(false)
	waitUntil(t, "the download", 5*time.Second, func() bool { return asked.Load() == 1 && a.vodStatus().Imports[0].State != impDownloading })
}

// While the library's disk is away a request that has an import job is not
// forgotten: the job could not be deleted with it.
func TestVODForgetWhileAway(t *testing.T) {
	dir := t.TempDir()
	keep, root := filepath.Join(dir, "agent"), filepath.Join(dir, "disk")
	os.MkdirAll(keep, 0o750)
	a := New(Config{}, channel.Timing{}, nil)
	defer a.Close()
	if err := a.EnableVOD(vod.Config{Library: root + "/library", StateDir: root + "/state", KeepDir: keep}); err != nil {
		t.Fatal(err)
	}
	imp := a.vod.imp
	imp.mu.Lock()
	imp.m["move-1"] = &vodImp{Ref: "move-1", Kind: ingest.KindMovie, State: impQueued, Job: "0011"}
	imp.mu.Unlock()
	forget := []uplink.VODImport{{Ref: "move-1", Forget: true}}
	left := func() int { imp.mu.Lock(); defer imp.mu.Unlock(); return len(imp.m) }
	os.WriteFile(filepath.Join(keep, "vod-library.json"), []byte(`{"library": "`+root+`/library", "id": "ab"}`), 0o640)
	lib := filepath.Join(root, "library")
	os.Rename(lib, lib+".away")
	os.WriteFile(lib, nil, 0o640) // its marker gives an error
	imp.handle(forget)
	if left() != 1 {
		t.Fatal("forgotten while its job stays")
	}
	os.Remove(lib)
	os.Rename(lib+".away", lib)
	imp.handle(forget)
	if left() != 0 {
		t.Fatal("not forgotten")
	}
}
