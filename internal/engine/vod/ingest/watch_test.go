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
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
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
		{"through a root that leads to a system directory", filepath.Join(base, "sysroot", "bin"), false, nil, "", uplink.VODWatchErrSystem},
		{"a system directory", "/usr/bin", false, nil, "", uplink.VODWatchErrSystem},
		{"a system directory that is not there", "/proc/iptvos-none", false, nil, "", uplink.VODWatchErrSystem},
		{"the file system's root", "/", false, nil, "", uplink.VODWatchErrSystem},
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
		filepath.Join(root, "up"): uplink.VODWatchErrOutside, "/usr": uplink.VODWatchErrSystem, own: uplink.VODWatchErrSystem,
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
	take := w.ScanFolder(ctx, uplink.VODWatchScan{Folder: 1})
	if take.New != n || len(take.Files) != maxScanNames || !take.More {
		t.Fatalf("new %d, names %d, more %v", take.New, len(take.Files), take.More)
	}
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
