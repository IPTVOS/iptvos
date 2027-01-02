package ingest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
)

// tempDir is a temporary directory by its real path (on macOS the system's
// own is behind a link).
func tempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	if err := os.MkdirAll(p, 0o750); err != nil {
		t.Fatal(err)
	}
	return p
}

func link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

// TestWatchPathRules: what the server accepts as a folder named by the
// panel, whatever the panel checked itself.
func TestWatchPathRules(t *testing.T) {
	base := tempDir(t)
	media := mkdir(t, base, "media")
	movies := mkdir(t, media, "movies")
	uni := mkdir(t, media, "Фильмы ü")
	other := mkdir(t, base, "other")
	lib := mkdir(t, media, "own", "library")
	link(t, other, filepath.Join(media, "out"))        // a link out of the root
	link(t, movies, filepath.Join(media, "in"))        // a link that stays in it
	link(t, media, filepath.Join(base, "rootlink"))    // a root that is a link
	link(t, "/usr", filepath.Join(base, "sysroot"))    // a root that leads to a system directory
	nfc := mkdir(t, base, "M\u00e9dia")                // é as one code point
	nfd := filepath.Join(base, "Me\u0301dia", "films") // the same letters as e + accent
	mkdir(t, nfc, "films")
	if err := os.WriteFile(filepath.Join(media, "file.mkv"), []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	w := &Watcher{Roots: []string{media, filepath.Join(base, "rootlink"), filepath.Join(base, "sysroot"), nfc, "/", "/usr", "relative"},
		Own: []string{lib}}
	if got, want := w.roots(), []string{nfc, media, filepath.Join(base, "rootlink")}; !reflect.DeepEqual(got, sorted(want)) {
		t.Fatalf("roots %q, want %q: a system directory or a link to one is no root", got, sorted(want))
	}
	for _, c := range []struct {
		name, path string
		conf       bool
		others     []string
		dir, code  string
	}{
		{"below a root", movies, false, nil, movies, ""},
		{"the root itself", nfc, false, nil, nfc, ""},
		{"unicode name", uni, false, nil, uni, ""},
		{"dot dot", media + "/../other", false, nil, "", uplink.VODWatchErrPath},
		{"dot dot that comes back", media + "/movies/../movies", false, nil, "", uplink.VODWatchErrPath},
		{"trailing slash", movies + "/", false, nil, "", uplink.VODWatchErrPath},
		{"double slash", media + "//movies", false, nil, "", uplink.VODWatchErrPath},
		{"relative", "media/movies", false, nil, "", uplink.VODWatchErrPath},
		{"empty", "", false, nil, "", uplink.VODWatchErrPath},
		{"a NUL in it", movies + "\x00/x", false, nil, "", uplink.VODWatchErrPath},
		{"outside the roots", other, false, nil, "", uplink.VODWatchErrOutside},
		{"a link out of the root", filepath.Join(media, "out"), false, nil, "", uplink.VODWatchErrOutside},
		{"below a link out of the root", filepath.Join(media, "out", "x"), false, nil, "", uplink.VODWatchErrOutside},
		{"a link that stays in the root", filepath.Join(media, "in"), false, nil, movies, ""},
		{"another case than the root", filepath.Join(base, "MEDIA", "movies"), false, nil, "", uplink.VODWatchErrOutside},
		{"another unicode form than the root", nfd, false, nil, "", uplink.VODWatchErrOutside},
		{"through a root that is a link", filepath.Join(base, "rootlink", "movies"), false, nil, movies, ""},
		{"through a root that leads to a system directory", filepath.Join(base, "sysroot", "bin"), false, nil, "", uplink.VODWatchErrOutside},
		// outside the roots the answer is the same, whatever is there
		{"a system directory", "/usr/bin", false, nil, "", uplink.VODWatchErrOutside},
		{"a system directory that is not there", "/proc/iptvos-none", false, nil, "", uplink.VODWatchErrOutside},
		{"the file system's root", "/", false, nil, "", uplink.VODWatchErrOutside},
		{"a system directory the config names", "/usr/bin", true, nil, "", uplink.VODWatchErrSystem},
		{"the server's own directory", lib, false, nil, "", uplink.VODWatchErrSystem},
		{"in the server's own directory", filepath.Join(lib, "x"), false, nil, "", uplink.VODWatchErrSystem},
		{"above the server's own directory", media, false, nil, "", uplink.VODWatchErrSystem},
		{"another Watch Folder", movies, false, []string{movies}, "", uplink.VODWatchErrOverlap},
		{"in another Watch Folder", movies, false, []string{media}, "", uplink.VODWatchErrOverlap},
		{"above another Watch Folder", nfc, false, []string{filepath.Join(nfc, "films")}, "", uplink.VODWatchErrOverlap},
		{"the same through a link", filepath.Join(media, "in"), false, []string{movies}, "", uplink.VODWatchErrOverlap},
		{"not there", filepath.Join(media, "gone"), false, nil, "", uplink.VODWatchErrMissing},
		{"a file", filepath.Join(media, "file.mkv"), false, nil, "", uplink.VODWatchErrNotDir},
		{"a folder of the config outside the roots", other, true, nil, other, ""},
		{"a folder of the config in a system directory", "/usr/bin", true, nil, "", uplink.VODWatchErrSystem},
	} {
		dir, code, _ := w.allowed(c.path, c.conf, c.others)
		if dir != c.dir || code != c.code {
			t.Errorf("%s (%q): dir %q code %q, want %q %q", c.name, c.path, dir, code, c.dir, c.code)
		}
	}
	// no root at all: the panel can name nothing
	if _, code, _ := (&Watcher{}).allowed(movies, false, nil); code != uplink.VODWatchErrOutside {
		t.Errorf("without a root: %q", code)
	}
}

func sorted(s []string) []string { sort.Strings(s); return s }

// rig is a Watcher with a fake import.
type rig struct {
	*Watcher
	mu     sync.Mutex
	added  []string
	folder map[string]int64
	stage  map[string]Stage
}

func newRig(roots ...string) *rig {
	r := &rig{folder: map[string]int64{}, stage: map[string]Stage{}}
	r.Watcher = &Watcher{Roots: roots,
		Index: func() func(string, int64, time.Time) (Stage, bool) {
			r.mu.Lock()
			defer r.mu.Unlock()
			m := map[string]Stage{}
			for k, v := range r.stage {
				m[k] = v
			}
			return func(p string, _ int64, _ time.Time) (Stage, bool) { s, ok := m[p]; return s, ok }
		},
		Add: func(p, _ string, folder int64) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.added, r.folder[p], r.stage[p] = append(r.added, p), folder, StageHash
			return nil
		}}
	return r
}

func (r *rig) taken() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.added...)
}

func names(res *uplink.VODWatchResult, reason string) []string {
	var out []string
	for _, f := range res.Files {
		if f.Reason == reason {
			out = append(out, f.Name)
		}
	}
	return out
}

// TestWatchPanelFolders: the panel's folders beside the config's, a folder
// taken over, a refused one, one switched off, and a folder swapped for a
// link between two scans.
func TestWatchPanelFolders(t *testing.T) {
	base := tempDir(t)
	root := mkdir(t, base, "media")
	conf := mkdir(t, base, "conf", "movies") // the config's folder, outside the roots
	kids := mkdir(t, root, "kids")
	write(t, filepath.Join(conf, "a.mkv"), []byte("a"))
	write(t, filepath.Join(kids, "k.mkv"), []byte("k"))
	write(t, filepath.Join(base, "secret", "s.mkv"), []byte("s"))
	r := newRig(root)
	r.Folders = []Folder{{Path: conf, Kind: KindMovie}}
	r.File = filepath.Join(base, "watch-folders.json")
	ctx := context.Background()

	r.Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{
		{ID: 7, Path: kids, Kind: KindSeries},
		{ID: 8, Path: filepath.Join(base, "secret"), Kind: KindMovie},
		{ID: 9, Path: filepath.Join(kids, "sub"), Kind: KindMovie},
	}})
	st := r.State()
	if len(st.Folders) != 4 || st.Folders[0].ID != -1 || st.Folders[1].ID != 7 || st.Folders[1].Refused != "" ||
		st.Folders[2].Refused != uplink.VODWatchErrOutside || st.Folders[3].Refused != uplink.VODWatchErrOverlap {
		t.Fatalf("%+v", st.Folders)
	}
	if !reflect.DeepEqual(st.Roots, []string{root}) || st.Every != 300 {
		t.Fatalf("roots %v every %d", st.Roots, st.Every)
	}
	r.Scan(ctx)
	if n := r.Scan(ctx); n != 2 {
		t.Fatalf("queued %d: %v", n, r.taken())
	}
	if r.folder[filepath.Join(conf, "a.mkv")] != 0 || r.folder[filepath.Join(kids, "k.mkv")] != 7 {
		t.Fatalf("the folder a file came from: %v", r.folder)
	}
	if got := r.ImportFolders(); !reflect.DeepEqual(got, []string{conf, kids}) {
		t.Fatalf("import folders %v", got)
	}
	for _, f := range r.State().Folders {
		if f.Refused != "" && f.Last != nil {
			t.Fatalf("a refused folder was scanned: %+v", f)
		}
	}

	// kept over a restart; Main's next list replaces it
	r2 := newRig(root)
	r2.Folders, r2.File = r.Folders, r.File
	r2.Load()
	if st := r2.State(); len(st.Folders) != 4 || st.Folders[1].Path != kids {
		t.Fatalf("after a restart: %+v", st.Folders)
	}

	// taken over: the panel's folder with the config's path takes its place
	// (allowed although it is outside the roots); switched off, neither scans
	r.Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{{ID: 11, Path: conf, Kind: KindMovie, Off: true}}})
	if st := r.State(); len(st.Folders) != 1 || st.Folders[0].ID != 11 || !st.Folders[0].Off || st.Folders[0].Refused != "" {
		t.Fatalf("taken over: %+v", st.Folders)
	}
	write(t, filepath.Join(conf, "b.mkv"), []byte("b"))
	r.Scan(ctx)
	if n := r.Scan(ctx); n != 0 || len(r.ImportFolders()) != 0 {
		t.Fatalf("a folder that is off was scanned: %d", n)
	}
	// removed in the panel: the config's folder scans again, nothing was deleted
	r.Order(uplink.VODWatchOrder{Set: true})
	r.Scan(ctx)
	if n := r.Scan(ctx); n != 1 || r.folder[filepath.Join(conf, "b.mkv")] != 0 {
		t.Fatalf("the config's folder after the panel's was removed: %d %v", n, r.folder)
	}
	for _, p := range []string{filepath.Join(conf, "a.mkv"), filepath.Join(conf, "b.mkv"), filepath.Join(kids, "k.mkv")} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("a file is gone: %v", err)
		}
	}

	// a folder swapped for a link out of the root after it was accepted
	r.Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{{ID: 12, Path: kids, Kind: KindMovie}}})
	if err := os.Rename(kids, kids+".real"); err != nil {
		t.Fatal(err)
	}
	link(t, filepath.Join(base, "secret"), kids)
	before := len(r.taken())
	r.Scan(ctx)
	r.Scan(ctx)
	if len(r.taken()) != before {
		t.Fatalf("a file behind a link out of the root was taken: %v", r.taken()[before:])
	}
	if st := r.State(); st.Folders[1].Refused != uplink.VODWatchErrOutside {
		t.Fatalf("%+v", st.Folders)
	}
}

// TestWatchSkipped: why a scan leaves a file out, and that links below a
// folder are not followed.
func TestWatchSkipped(t *testing.T) {
	base := tempDir(t)
	dir := mkdir(t, base, "in")
	for _, n := range []string{"new.mkv", "known.mkv", "deleted.mkv", "dup.mkv", "failed.mkv", "download.mkv.part", "disc.iso", "new.srt", "poster.jpg", ".hidden.mkv"} {
		write(t, filepath.Join(dir, n), []byte(n))
	}
	write(t, filepath.Join(dir, "empty.mkv"), nil)
	write(t, filepath.Join(base, "elsewhere", "far.mkv"), []byte("far"))
	link(t, filepath.Join(base, "elsewhere", "far.mkv"), filepath.Join(dir, "linked.mkv"))
	link(t, filepath.Join(base, "elsewhere"), filepath.Join(dir, "linked dir"))
	locked := mkdir(t, dir, "locked")
	write(t, filepath.Join(locked, "x.mkv"), []byte("x"))
	r := newRig(base)
	r.stage[filepath.Join(dir, "known.mkv")] = StageReady
	r.stage[filepath.Join(dir, "deleted.mkv")] = StageRemoved
	r.stage[filepath.Join(dir, "dup.mkv")] = StageDuplicate
	r.stage[filepath.Join(dir, "failed.mkv")] = StageFailed
	r.Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{{ID: 1, Path: dir, Kind: KindMovie}}})
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o750) })
	ctx := context.Background()
	first := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1}) // the periodic scan: a new file waits for the next look
	if first.New != 0 || first.Skipped[uplink.VODWatchSkipWriting] != 3 {
		t.Fatalf("first look: %+v", first)
	}
	write(t, filepath.Join(dir, "growing.mkv"), []byte("gr"))
	res := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1})
	want := map[string]int{uplink.VODWatchSkipWriting: 3, uplink.VODWatchSkipUnknown: 1, uplink.VODWatchSkipDeleted: 1,
		uplink.VODWatchSkipDuplicate: 1, uplink.VODWatchSkipFailed: 1, uplink.VODWatchSkipLink: 2, uplink.VODWatchSkipUnread: 1}
	if os.Geteuid() == 0 { // root reads every directory
		delete(want, uplink.VODWatchSkipUnread)
		res.Found--
	}
	if !reflect.DeepEqual(res.Skipped, want) || res.New != 1 || res.Known != 1 || res.Found != 7 || res.Error != "" || res.More {
		t.Fatalf("%+v, want skipped %v", res, want)
	}
	if got := names(res, ""); !reflect.DeepEqual(got, []string{"new.mkv"}) {
		t.Fatalf("new %v", got)
	}
	if got := names(res, uplink.VODWatchSkipWriting); !reflect.DeepEqual(got, []string{"download.mkv.part", "empty.mkv", "growing.mkv"}) {
		t.Fatalf("still being written: %v", got)
	}
	if got := names(res, uplink.VODWatchSkipLink); !reflect.DeepEqual(got, []string{"linked dir", "linked.mkv"}) {
		t.Fatalf("links: %v", got)
	}
	if got := r.taken(); !reflect.DeepEqual(got, []string{filepath.Join(dir, "new.mkv")}) {
		t.Fatalf("taken %v", got)
	}
}

// TestWatchDryRun: a dry run takes nothing, and names exactly the files the
// scan after it takes.
func TestWatchDryRun(t *testing.T) {
	base := tempDir(t)
	dir := mkdir(t, base, "in")
	for i := range 12 {
		write(t, filepath.Join(dir, "Show", fmt.Sprintf("Show S01E%02d.mkv", i+1)), []byte{byte(i)})
	}
	write(t, filepath.Join(dir, "known.mkv"), []byte("k"))
	write(t, filepath.Join(dir, "notes.pdf"), []byte("n"))
	r := newRig(base)
	r.stage[filepath.Join(dir, "known.mkv")] = StageReady
	r.Settle = 20 * time.Millisecond
	changed := 0
	r.Changed = func() { changed++ }
	r.Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{{ID: 3, Path: dir, Kind: KindSeries}}})
	ctx := context.Background()
	// asked for: new files are looked at twice within the run itself
	dry := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 3, Dry: true, Ref: "d1"})
	if dry.New != 12 || dry.Known != 1 || dry.Ref != "d1" || len(r.taken()) != 0 || changed != 1 {
		t.Fatalf("dry run: %+v, taken %v, told %d", dry, r.taken(), changed)
	}
	st := r.State().Folders[0]
	if st.Dry == nil || st.Dry.Ref != "d1" || st.Last != nil {
		t.Fatalf("the dry run is not the last scan: %+v", st)
	}
	run := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 3, Ref: "s1"})
	if !reflect.DeepEqual(names(dry, ""), names(run, "")) || !reflect.DeepEqual(dry.Skipped, run.Skipped) || run.New != 12 {
		t.Fatalf("the dry run said %v %v, the scan took %v %v", names(dry, ""), dry.Skipped, names(run, ""), run.Skipped)
	}
	var took []string
	for _, p := range r.taken() {
		rel, _ := filepath.Rel(dir, p)
		took = append(took, filepath.ToSlash(rel))
	}
	if !reflect.DeepEqual(took, names(dry, "")) {
		t.Fatalf("taken %v, the dry run said %v", took, names(dry, ""))
	}
	// a second dry run: nothing new any more
	if again := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 3, Dry: true, Ref: "d2"}); again.New != 0 || again.Known != 13 {
		t.Fatalf("%+v", again)
	}
	// a file that changes while a scan that was asked for looks twice is left
	grow := filepath.Join(dir, "grow.mkv")
	write(t, grow, []byte("1"))
	r.Settle = 300 * time.Millisecond
	done := make(chan *uplink.VODWatchResult)
	go func() { done <- r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 3, Ref: "s2"}) }()
	time.Sleep(100 * time.Millisecond)
	write(t, grow, []byte("1234"))
	if res := <-done; res.New != 0 || !reflect.DeepEqual(names(res, uplink.VODWatchSkipWriting), []string{"grow.mkv"}) {
		t.Fatalf("a file that grew was taken: %+v", res)
	}
}

// TestWatchDriveNotMounted: a folder that is gone, or suddenly empty, finds
// nothing and says so; nothing is taken, nothing is removed, and the files
// are known again when the drive is back.
func TestWatchDriveNotMounted(t *testing.T) {
	base := tempDir(t)
	dir := mkdir(t, base, "nas")
	for i := range 5 {
		write(t, filepath.Join(dir, strconv.Itoa(i)+".mkv"), []byte{byte(i)})
	}
	r := newRig(base)
	r.Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{{ID: 1, Path: dir, Kind: KindMovie}}})
	ctx := context.Background()
	r.Scan(ctx)
	if n := r.Scan(ctx); n != 5 {
		t.Fatalf("queued %d", n)
	}
	stages := func() map[string]Stage {
		r.mu.Lock()
		defer r.mu.Unlock()
		m := map[string]Stage{}
		for k, v := range r.stage {
			m[k] = v
		}
		return m
	}
	before := stages()

	// the drive is not mounted: its mount point is an empty directory
	if err := os.Rename(dir, dir+".away"); err != nil {
		t.Fatal(err)
	}
	mkdir(t, dir)
	res := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1})
	if res.Error != "" || !res.Emptied || res.Found != 0 || res.New != 0 {
		t.Fatalf("an empty mount point: %+v", res)
	}
	if res := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1}); !res.Emptied { // said by every scan while it is so
		t.Fatalf("still empty: %+v", res)
	}
	if res := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1, Dry: true}); !res.Emptied {
		t.Fatalf("a dry run of it: %+v", res)
	}
	// or not there at all
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	res = r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1})
	if res.Error != uplink.VODWatchErrMissing || res.New != 0 {
		t.Fatalf("a folder that is gone: %+v", res)
	}
	if st := r.State().Folders[0]; st.Refused != "" || st.Last == nil || st.Last.Error != uplink.VODWatchErrMissing {
		t.Fatalf("the folder stays, with the error: %+v", st)
	}
	// the mount point again, still without its drive: the error in between changes nothing
	mkdir(t, dir)
	if res := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1}); res.Error != "" || !res.Emptied {
		t.Fatalf("the empty mount point after the error: %+v", res)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stages(), before) || len(r.taken()) != 5 {
		t.Fatalf("the import changed while the drive was away: %v", stages())
	}
	// back: every file is known, none is taken again
	if err := os.Rename(dir+".away", dir); err != nil {
		t.Fatal(err)
	}
	r.Scan(ctx)
	res = r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1})
	if res.Error != "" || res.Emptied || res.Known != 5 || res.New != 0 || len(r.taken()) != 5 {
		t.Fatalf("the drive is back: %+v, taken %v", res, r.taken())
	}

	// the library's own disk away: nothing is taken in, the scan says why
	write(t, filepath.Join(dir, "later.mkv"), []byte("l"))
	r.Away = func() error { return errors.New("not mounted") }
	r.Scan(ctx)
	if res := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1}); res.Error != uplink.VODWatchErrLibrary || len(r.taken()) != 5 {
		t.Fatalf("%+v", res)
	}
}

// TestWatchList: the pick list names directories only, below the roots only.
func TestWatchList(t *testing.T) {
	base := tempDir(t)
	root := mkdir(t, base, "media")
	mkdir(t, root, "b")
	mkdir(t, root, "a", "deep")
	mkdir(t, root, ".hidden")
	own := mkdir(t, root, "library")
	write(t, filepath.Join(root, "file.mkv"), []byte("x"))
	link(t, base, filepath.Join(root, "up"))
	w := &Watcher{Roots: []string{root}, Own: []string{own}}
	if l := w.List(""); !reflect.DeepEqual(l.Dirs, []string{root}) || l.Error != "" {
		t.Fatalf("%+v", l)
	}
	if l := w.List(root); !reflect.DeepEqual(l.Dirs, []string{"a", "b"}) || l.Error != "" || l.More {
		t.Fatalf("%+v: files, hidden directories, links and the server's own directories are not listed", l)
	}
	for path, code := range map[string]string{base: uplink.VODWatchErrOutside, root + "/../..": uplink.VODWatchErrPath,
		filepath.Join(root, "up"): uplink.VODWatchErrOutside, "/usr": uplink.VODWatchErrOutside, own: uplink.VODWatchErrSystem,
		filepath.Join(root, "none"): uplink.VODWatchErrMissing, filepath.Join(root, "file.mkv"): uplink.VODWatchErrNotDir} {
		if l := w.List(path); l.Error != code || len(l.Dirs) != 0 {
			t.Errorf("%s: %+v, want %s", path, l, code)
		}
	}
	many := mkdir(t, root, "many")
	for i := range maxListDirs + 20 {
		mkdir(t, many, fmt.Sprintf("d%04d", i))
	}
	if l := w.List(many); len(l.Dirs) != maxListDirs || !l.More || l.Dirs[0] != "d0000" {
		t.Fatalf("%d dirs, more %v", len(l.Dirs), l.More)
	}
}

// TestWatchLargeFolder: a folder with many files is scanned without a look
// into a file, and the names in a result stay bounded. IPTVOS_WATCH_FILES
// sets how many (default 5000).
func TestWatchLargeFolder(t *testing.T) {
	n := 5000
	if v, err := strconv.Atoi(os.Getenv("IPTVOS_WATCH_FILES")); err == nil && v > 0 {
		n = v
	}
	base := tempDir(t)
	dir := mkdir(t, base, "big")
	for i := range n {
		sub := mkdir(t, dir, fmt.Sprintf("Show %03d", i/100))
		if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("Show %03d S01E%03d.mkv", i/100, i%100)), []byte("v"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	w := newRig(base)
	w.Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{{ID: 1, Path: dir, Kind: KindSeries}}})
	ctx := context.Background()
	first := w.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1})
	if first.Found != n || first.New != 0 {
		t.Fatalf("%+v", first)
	}
	// a pass takes maxTake files; the rest is named as left for later and
	// the next passes take it without another walk
	take := w.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1})
	if take.New != min(n, maxTake) || take.Skipped[uplink.VODWatchSkipLater] != n-take.New || len(take.Files) != maxScanNames || !take.More {
		t.Fatalf("new %d, later %d, names %d, more %v", take.New, take.Skipped[uplink.VODWatchSkipLater], len(take.Files), take.More)
	}
	passes, t0 := 1, time.Now()
	for w.waiting() {
		w.takeMore(ctx)
		passes++
	}
	if got := len(w.taken()); got != n {
		t.Fatalf("%d of %d taken after %d passes", got, n, passes)
	}
	for _, f := range w.State().Folders {
		if f.ID == 1 && (f.Last.New != n || f.Last.Skipped[uplink.VODWatchSkipLater] != 0) {
			t.Fatalf("the result after the passes: new %d, %v", f.Last.New, f.Last.Skipped)
		}
	}
	t.Logf("%d passes of at most %d files, the later ones in %d ms", passes, maxTake, time.Since(t0).Milliseconds())
	known := w.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1})
	if known.Known != n || known.New != 0 {
		t.Fatalf("%+v", known)
	}
	t.Logf("%d files: first look %d ms, taking them %d ms (without the import's job files), all known %d ms", n, first.Ms, take.Ms, known.Ms)
}

// TestWatchReport: the report never reads the disk itself. It goes by the
// last look at the folders, asks for a new one in the background when the
// panel's list changed, and keeps the file names of the newest results when
// all of them together are too many for one report.
func TestWatchReport(t *testing.T) {
	base := tempDir(t)
	media := mkdir(t, base, "media")
	r := newRig(base)
	r.Roots = []string{media}
	told := make(chan struct{}, 8)
	r.Changed = func() { told <- struct{}{} }
	var list []uplink.VODWatchFolder
	for i := range 12 {
		dir := mkdir(t, media, strconv.Itoa(i))
		for j := range 190 {
			write(t, filepath.Join(dir, strconv.Itoa(j)+".dat"), []byte("x"))
		}
		list = append(list, uplink.VODWatchFolder{ID: int64(i + 1), Path: dir, Kind: KindMovie})
	}
	if st := r.Report(); len(st.Folders) != 0 || len(st.Roots) != 0 || st.Every == 0 {
		t.Fatalf("before the first look: %+v", st)
	}
	wait := func(what string) {
		t.Helper()
		select {
		case <-told:
		case <-time.After(5 * time.Second):
			t.Fatalf("not told: %s", what)
		}
	}
	wait("the first look")
	if st := r.Report(); len(st.Roots) != 1 || len(st.Folders) != 0 {
		t.Fatalf("after the first look: %+v", st)
	}
	r.Order(uplink.VODWatchOrder{Set: true, Folders: list})
	if st := r.Report(); len(st.Folders) != 0 {
		t.Fatalf("the report looked at the disk itself: %d folders", len(st.Folders))
	}
	wait("the panel's list")
	if st := r.Report(); len(st.Folders) != 12 || st.Folders[0].Refused != "" {
		t.Fatalf("after the look: %+v", st.Folders)
	}
	ctx := context.Background()
	for i := range 12 {
		if res := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: int64(i + 1)}); len(res.Files) != 190 {
			t.Fatalf("folder %d: %d names", i+1, len(res.Files))
		}
	}
	names, cut := 0, 0
	st := r.Report()
	for _, f := range st.Folders {
		names += len(f.Last.Files)
		if len(f.Last.Files) == 0 {
			cut++
			if !f.Last.More || f.Last.Skipped[uplink.VODWatchSkipUnknown] != 190 || f.ID > 2 {
				t.Fatalf("a result without its names: folder %d %+v", f.ID, f.Last)
			}
		}
	}
	if names > maxReportNames || cut != 2 {
		t.Fatalf("%d names in the report, %d results cut", names, cut)
	}
	if res := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1, Dry: true}); len(res.Files) != 190 {
		t.Fatalf("the kept result was changed: %d", len(res.Files))
	}

	// names are bounded by their size too
	long := mkdir(t, media, "long")
	for j := range 190 {
		write(t, filepath.Join(long, strings.Repeat("n", 200), strings.Repeat("m", 200), strings.Repeat("o", 200), strconv.Itoa(j)+".dat"), []byte("x"))
	}
	wide := []uplink.VODWatchFolder{{ID: 50, Path: long, Kind: KindMovie}}
	for i := range 8 {
		dir := mkdir(t, media, "w"+strconv.Itoa(i))
		for j := range 190 {
			write(t, filepath.Join(dir, strings.Repeat("n", 200), strings.Repeat("m", 200), strings.Repeat("o", 200), strconv.Itoa(j)+".dat"), []byte("x"))
		}
		wide = append(wide, uplink.VODWatchFolder{ID: int64(51 + i), Path: dir, Kind: KindMovie})
	}
	r.Order(uplink.VODWatchOrder{Set: true, Folders: wide})
	for _, f := range wide {
		if res := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: f.ID}); len(res.Files) != 190 {
			t.Fatalf("folder %d: %+v", f.ID, res)
		}
	}
	size, with := 0, 0
	for _, f := range r.State().Folders {
		for _, x := range f.Last.Files {
			size += len(x.Name)
		}
		if len(f.Last.Files) > 0 {
			with++
		} else if !f.Last.More || f.Last.Held {
			t.Fatalf("cut for its size: %+v", f.Last)
		}
	}
	if size > maxReportBytes || with == 0 || with == len(wide) {
		t.Fatalf("%d bytes of names in the report, %d of %d results with names", size, with, len(wide))
	}

	// a while after the scan the names are held back, until Main asks
	was := namesFor
	namesFor = 300 * time.Millisecond
	defer func() { namesFor = was }()
	time.Sleep(350 * time.Millisecond)
	for _, f := range r.Report().Folders {
		if len(f.Last.Files) != 0 || !f.Last.Held || f.Last.Skipped[uplink.VODWatchSkipUnknown] != 190 {
			t.Fatalf("names sent again though nothing changed: folder %d %+v", f.ID, f.Last)
		}
	}
	r.Order(uplink.VODWatchOrder{Names: true})
	with = 0
	for _, f := range r.Report().Folders {
		if len(f.Last.Files) > 0 {
			with++
		}
	}
	if with == 0 {
		t.Fatal("asked for the names: none came")
	}

	// more folders than a server takes: the rest is left out
	var many []uplink.VODWatchFolder
	for i := range maxPanelFolders + 5 {
		many = append(many, uplink.VODWatchFolder{ID: int64(i + 1), Path: filepath.Join(media, "m"+strconv.Itoa(i)), Kind: KindMovie})
	}
	r.Order(uplink.VODWatchOrder{Set: true, Folders: many})
	if st := r.State(); len(st.Folders) != maxPanelFolders {
		t.Fatalf("%d folders", len(st.Folders))
	}
}

// TestWatchOutsideSame: outside the allowed roots the pick list and the
// check of a folder give one answer, whatever is there: a directory, a
// file, nothing, something that cannot be read; also where a link in a
// root leads out.
func TestWatchOutsideSame(t *testing.T) {
	base := tempDir(t)
	root := mkdir(t, base, "media")
	mkdir(t, base, "home", "one", "private")
	write(t, filepath.Join(base, "home", "one", "private", "file"), []byte("k"))
	locked := mkdir(t, base, "home", "locked")
	mkdir(t, locked, "in")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o750) })
	link(t, filepath.Join(base, "home"), filepath.Join(root, "l"))
	r := newRig(root)
	for _, p := range []string{"home", "home/one/private", "home/one/private/file", "home/none", "home/one/private/none", "home/locked", "home/locked/in",
		"media/l", "media/l/one", "media/l/none", "media/l/locked/in", "media/l/one/private/file"} {
		path := filepath.Join(base, p)
		if l := r.List(path); l.Error != uplink.VODWatchErrOutside || len(l.Dirs) != 0 {
			t.Errorf("List(%s): %+v", p, l)
		}
		if dir, code, detail := r.allowed(path, false, nil); dir != "" || code != uplink.VODWatchErrOutside || detail != "" {
			t.Errorf("allowed(%s): %q %q %q", p, dir, code, detail)
		}
	}
	// inside a root the answers still tell them apart
	if l := r.List(filepath.Join(root, "none")); l.Error != uplink.VODWatchErrMissing {
		t.Errorf("in the root, not there: %+v", l)
	}
}

// TestWatchListPipe: the pick list opens directories only. A pipe named as
// the path makes no listing wait, and several requests each keep their own
// answer.
func TestWatchListPipe(t *testing.T) {
	base := tempDir(t)
	root := mkdir(t, base, "media")
	mkdir(t, root, "a")
	fifo := filepath.Join(root, "pipe")
	if err := unix.Mkfifo(fifo, 0o640); err != nil {
		t.Skip(err)
	}
	r := newRig(root)
	done := make(chan uplink.VODWatchListing, 1)
	go func() { done <- r.List(fifo) }()
	select {
	case l := <-done:
		if l.Error != uplink.VODWatchErrNotDir {
			t.Fatalf("%+v", l)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the listing waits for the pipe")
	}
	told := make(chan struct{}, 16)
	r.Changed = func() { told <- struct{}{} }
	r.Order(uplink.VODWatchOrder{List: &uplink.VODWatchList{Ref: "one", Path: root}})
	r.Order(uplink.VODWatchOrder{List: &uplink.VODWatchList{Ref: "two", Path: fifo}})
	r.Order(uplink.VODWatchOrder{List: &uplink.VODWatchList{Ref: "three", Path: ""}})
	got := map[string]uplink.VODWatchListing{}
	for deadline := time.Now().Add(5 * time.Second); len(got) < 3 && time.Now().Before(deadline); {
		select {
		case <-told:
		case <-time.After(50 * time.Millisecond):
		}
		for _, l := range r.Report().Listings {
			got[l.Ref] = l
		}
	}
	if len(got) != 3 || !reflect.DeepEqual(got["one"].Dirs, []string{"a"}) || got["two"].Error != uplink.VODWatchErrNotDir ||
		!reflect.DeepEqual(got["three"].Dirs, []string{root}) {
		t.Fatalf("%+v", got)
	}
}

// TestWatchNewFolderScanned: a folder the panel names is scanned at once,
// not at the next interval, and a file nobody wrote to for as long as two
// looks are apart comes in with the first look.
func TestWatchNewFolderScanned(t *testing.T) {
	base := tempDir(t)
	root := mkdir(t, base, "media")
	kids := mkdir(t, root, "kids")
	write(t, filepath.Join(kids, "new.mkv"), []byte("k"))
	old := filepath.Join(kids, "old.mkv")
	write(t, old, []byte("k"))
	then := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, then, then); err != nil {
		t.Fatal(err)
	}
	r := newRig(root)
	r.Interval, r.Settle = time.Hour, 300*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.Run(ctx)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		r.Watcher.mu.Lock()
		running := r.reqs != nil
		r.Watcher.mu.Unlock()
		if running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not running")
		}
	}
	r.Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{{ID: 7, Path: kids, Kind: KindMovie, Key: "k7"}}})
	for deadline := time.Now().Add(5 * time.Second); len(r.taken()) < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("taken %v: the next scan is in an hour", r.taken())
		}
	}

	// a plain scan (the interval's) takes the complete file at its first look too
	plain := mkdir(t, root, "plain")
	older := filepath.Join(plain, "older.mkv")
	write(t, older, []byte("k"))
	if err := os.Chtimes(older, then, then); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(plain, "fresh.mkv"), []byte("k"))
	q := newRig(root)
	q.Settle = time.Minute
	q.Folders = []Folder{{Path: plain, Kind: KindMovie}}
	q.Scan(context.Background())
	if got := q.taken(); !reflect.DeepEqual(got, []string{older}) {
		t.Fatalf("first look took %v", got)
	}
}

// TestWatchTakeOverLink: a folder of the config whose path goes through a
// link, taken over by the panel, is walked as the config wrote it: no file
// is queued a second time and none that was deleted comes back.
func TestWatchTakeOverLink(t *testing.T) {
	base := tempDir(t)
	disk := mkdir(t, base, "mnt", "disk", "movies")
	link(t, filepath.Join(base, "mnt", "disk"), filepath.Join(base, "media"))
	conf := filepath.Join(base, "media", "movies") // as the config names it
	write(t, filepath.Join(disk, "a.mkv"), []byte("a"))
	write(t, filepath.Join(disk, "gone.mkv"), []byte("g"))
	r := newRig(filepath.Join(base, "media"))
	r.Folders = []Folder{{Path: conf, Kind: KindMovie}}
	ctx := context.Background()
	r.Scan(ctx)
	r.Scan(ctx)
	if len(r.taken()) != 2 {
		t.Fatalf("the config's folder took %v", r.taken())
	}
	r.mu.Lock()
	r.stage[filepath.Join(conf, "gone.mkv")] = StageRemoved // deleted in the panel
	r.mu.Unlock()
	r.Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{{ID: 3, Path: conf, Kind: KindMovie, Key: "k3"}}})
	r.Scan(ctx)
	res := r.ScanFolder(ctx, uplink.VODWatchScan{Folder: 3})
	if len(r.taken()) != 2 || res == nil || res.Known != 1 || res.Skipped[uplink.VODWatchSkipDeleted] != 1 {
		t.Fatalf("after the takeover: taken %v, %+v", r.taken(), res)
	}
	if !r.Covers(3, "k3", filepath.Join(conf, "a.mkv")) {
		t.Error("the folder does not cover its file as the config's path names it")
	}
}

// TestWatchFolderKey: a folder is its number and its key. A number that
// comes with another key is another folder: what was seen under the old
// one is forgotten, and a file found by the old one is not the new one's.
func TestWatchFolderKey(t *testing.T) {
	base := tempDir(t)
	root := mkdir(t, base, "media")
	kids, docs := mkdir(t, root, "kids"), mkdir(t, root, "docs")
	write(t, filepath.Join(kids, "k.mkv"), []byte("k"))
	r := newRig(root)
	file := filepath.Join(base, "state.json")
	r.File = file
	ctx := context.Background()
	r.Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{{ID: 1, Path: kids, Kind: KindMovie, Key: "first"}}})
	r.Scan(ctx)
	r.Scan(ctx)
	if len(r.taken()) != 1 || r.KeyOf(1) != "first" || !r.Covers(1, "first", filepath.Join(kids, "k.mkv")) {
		t.Fatalf("taken %v, key %q", r.taken(), r.KeyOf(1))
	}
	// where in the folder a file lies: the panel plays a folder's part by it
	for p, want := range map[string]string{"k.mkv": "", "xmas/k.mkv": "xmas", "xmas/old/k.mkv": "xmas/old"} {
		if dir, ok := r.Inside(1, "first", filepath.Join(kids, filepath.FromSlash(p))); !ok || dir != want {
			t.Errorf("inside %s: %q %v, want %q", p, dir, ok, want)
		}
	}
	for _, c := range []struct {
		id        int64
		key, path string
	}{{1, "other", filepath.Join(kids, "k.mkv")}, {1, "", filepath.Join(kids, "k.mkv")}, {1, "first", filepath.Join(docs, "k.mkv")},
		{1, "first", kids + "2/k.mkv"}, {2, "first", filepath.Join(kids, "k.mkv")}, {0, "", filepath.Join(kids, "k.mkv")}} {
		if r.Covers(c.id, c.key, c.path) {
			t.Errorf("covers %d %q %s", c.id, c.key, c.path)
		}
	}
	// the panel was restored: number 1 is another folder now
	r.Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{{ID: 1, Path: docs, Kind: KindMovie, Key: "second"}}})
	r.folders()
	if r.Covers(1, "first", filepath.Join(kids, "k.mkv")) || r.Covers(1, "second", filepath.Join(kids, "k.mkv")) {
		t.Error("the old folder's file is the new folder's")
	}
	if st := r.State(); len(st.Folders) != 1 || st.Folders[0].Key != "second" || st.Folders[0].Last != nil {
		t.Fatalf("the new folder has the old one's result: %+v", st.Folders)
	}
	// the key is kept over a restart
	again := newRig(root)
	again.File = file
	again.Load()
	if again.KeyOf(1) != "second" {
		t.Fatalf("key after a restart %q", again.KeyOf(1))
	}
	// the same path under a new key (removed and added again): looked at anew
	r.Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{{ID: 1, Path: docs, Kind: KindMovie, Key: "third"}}})
	r.Watcher.mu.Lock()
	seen := len(r.seen[1])
	r.Watcher.mu.Unlock()
	if seen != 0 {
		t.Error("what the old folder saw is kept")
	}
}

// TestWatchSameDirectory: two spellings of one directory are one directory
// (a file system that folds case): the second folder overlaps the first,
// and the server's own directory is its own under any spelling.
func TestWatchSameDirectory(t *testing.T) {
	base := tempDir(t)
	root := mkdir(t, base, "media")
	kids := mkdir(t, root, "kids")
	if _, err := os.Stat(filepath.Join(root, "KIDS")); err != nil {
		t.Skip("this file system tells upper and lower case apart")
	}
	lib := mkdir(t, root, "library")
	r := newRig(root)
	r.Own = []string{lib}
	r.Order(uplink.VODWatchOrder{Set: true, Folders: []uplink.VODWatchFolder{{ID: 1, Path: kids, Kind: KindMovie},
		{ID: 2, Path: filepath.Join(root, "KIDS"), Kind: KindMovie}, {ID: 3, Path: filepath.Join(root, "LIBRARY", "x"), Kind: KindMovie},
		{ID: 4, Path: filepath.Join(root, "Kids", "sub"), Kind: KindMovie}}})
	want := map[int64]string{1: "", 2: uplink.VODWatchErrOverlap, 3: uplink.VODWatchErrSystem, 4: uplink.VODWatchErrOverlap}
	mkdir(t, kids, "sub")
	mkdir(t, lib, "x")
	for _, f := range r.State().Folders {
		if f.Refused != want[f.ID] {
			t.Errorf("folder %d %s: refused %q, want %q", f.ID, f.Path, f.Refused, want[f.ID])
		}
	}
	if l := r.List(filepath.Join(root, "LIBRARY")); l.Error != uplink.VODWatchErrSystem {
		t.Errorf("the library under another spelling is listed: %+v", l)
	}
}

// TestWatchSwappedFile: whoever writes in a Watch Folder puts a link, or a
// pipe, where a file was between the scan and the import: the import takes
// neither, for a folder of the config too.
func TestWatchSwappedFile(t *testing.T) {
	base := tempDir(t)
	root := mkdir(t, base, "media")
	kids := mkdir(t, root, "kids")
	secret := filepath.Join(base, "secret.mkv")
	write(t, secret, []byte("secret"))
	p, err := Open(Config{StateDir: mkdir(t, base, "state"), LibraryDir: mkdir(t, base, "lib")}, &fakeMedia{}, ffx.NewSlots(2, 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for name, swap := range map[string]func(path string) error{
		"link.mkv": func(path string) error { return os.Symlink(secret, path) },
		"pipe.mkv": func(path string) error { return unix.Mkfifo(path, 0o640) },
	} {
		path := filepath.Join(kids, name)
		write(t, path, []byte("k"))
		os.Remove(path)
		if err := swap(path); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { _, _, err := p.AddFound(path, KindMovie, 0); done <- err }()
		select {
		case err := <-done:
			if !errors.Is(err, ErrNotFile) {
				t.Errorf("%s: %v, want not a regular file", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the import waits for it", name)
		}
	}
	// swapped after it was queued: the hash does not follow the link either
	path := filepath.Join(kids, "late.mkv")
	write(t, path, []byte("late"))
	j, _, err := p.AddFound(path, KindMovie, 4, "k4")
	if err != nil || !j.Found || j.Folder != 4 || j.FolderKey != "k4" {
		t.Fatalf("%+v %v", j, err)
	}
	os.Remove(path)
	if err := os.Symlink(secret, path); err != nil {
		t.Fatal(err)
	}
	p.Start()
	if got := waitStage(t, p, j.ID, StageFailed); !strings.Contains(got.Error, "not a regular file") {
		t.Fatalf("%+v", got)
	}
	// an import by its path (an admin named the file) follows a link as before
	byPath := filepath.Join(kids, "named.mkv")
	if err := os.Symlink(secret, byPath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Add(byPath, KindMovie); err != nil {
		t.Fatalf("import by path: %v", err)
	}
}

// TestWatchDeletedRenamed: a file whose title was deleted in the panel and
// that gets another name in its Watch Folder is known by its content and
// not imported again; an import by its path brings it back.
func TestWatchDeletedRenamed(t *testing.T) {
	base := tempDir(t)
	dir := mkdir(t, base, "in")
	a, b, c := filepath.Join(dir, "a.mkv"), filepath.Join(dir, "b.mkv"), filepath.Join(dir, "c.mkv")
	write(t, a, []byte("the movie that is deleted"))
	p := open(t, filepath.Join(base, "state"), filepath.Join(base, "lib"), &fakeMedia{})
	defer p.Close()
	ja, _, err := p.AddFound(a, KindMovie, 0)
	if err != nil {
		t.Fatal(err)
	}
	waitStage(t, p, ja.ID, StageReady)
	if err := p.Remove(ja.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(a, b); err != nil {
		t.Fatal(err)
	}
	jb, _, err := p.AddFound(b, KindMovie, 0)
	if err != nil {
		t.Fatal(err)
	}
	waitStage(t, p, jb.ID, StageRemoved)
	info, _ := os.Stat(b)
	if stage, ok := p.Index()(b, info.Size(), info.ModTime()); !ok || stage != StageRemoved {
		t.Fatalf("a scan sees it as %q %v, want removed", stage, ok)
	}
	// other content under the old name comes in
	write(t, a, []byte("another movie, same name"))
	jn, _, err := p.AddFound(a, KindMovie, 0)
	if err != nil {
		t.Fatal(err)
	}
	waitStage(t, p, jn.ID, StageReady)
	// named by an admin: imported again
	if err := copyFile(b, c); err != nil {
		t.Fatal(err)
	}
	jc, _, err := p.Add(c, KindMovie)
	if err != nil {
		t.Fatal(err)
	}
	waitStage(t, p, jc.ID, StageReady)
}

// TestAddManyJobs: queuing a file looks its path up and does not pass over
// every job there is.
func TestAddManyJobs(t *testing.T) {
	base := tempDir(t)
	dir := mkdir(t, base, "in")
	p, err := Open(Config{StateDir: mkdir(t, base, "state"), LibraryDir: mkdir(t, base, "lib")}, &fakeMedia{}, ffx.NewSlots(2, 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	n := 2000
	if v, err := strconv.Atoi(os.Getenv("IPTVOS_WATCH_FILES")); err == nil && v > 0 {
		n = v
	}
	paths := make([]string, n)
	for i := range n {
		paths[i] = filepath.Join(dir, fmt.Sprintf("f%06d.mkv", i))
		write(t, paths[i], []byte(strconv.Itoa(i)))
	}
	var first, last time.Duration
	t0 := time.Now()
	for i, path := range paths {
		t1 := time.Now()
		if _, fresh, err := p.AddFound(path, KindMovie, 0); err != nil || !fresh {
			t.Fatal(fresh, err)
		}
		if i < n/10 {
			first += time.Since(t1)
		} else if i >= n-n/10 {
			last += time.Since(t1)
		}
	}
	total := time.Since(t0)
	for _, path := range paths[:10] {
		if _, fresh, err := p.AddFound(path, KindMovie, 0); err != nil || fresh {
			t.Fatalf("queued twice: %v %v", fresh, err)
		}
	}
	t.Logf("%d files queued in %d ms: %.2f ms a file (the first tenth %.2f ms, the last tenth %.2f ms a file)", n, total.Milliseconds(),
		float64(total.Microseconds())/1000/float64(n), float64(first.Microseconds())/1000/float64(n/10), float64(last.Microseconds())/1000/float64(n/10))
	if last > 5*first+time.Second {
		t.Errorf("queuing gets slower with the jobs there are: first tenth %v, last tenth %v", first, last)
	}
}
