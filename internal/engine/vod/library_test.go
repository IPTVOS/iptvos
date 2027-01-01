package vod

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// unmount puts an empty directory in dir's place, as an unmounted disk
// leaves it; the function it returns mounts it again.
func unmount(t *testing.T, dir string) func() {
	t.Helper()
	away := dir + ".away"
	if err := os.Rename(dir, away); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(away, dir); err != nil {
			t.Fatal(err)
		}
	}
}

func gone(n *Node) bool { _, _, g := n.check.faults(10); return g }

// A library of one title whose disk is not mounted: the disk, not the file.
func TestLibraryOfOneAway(t *testing.T) {
	n, j := home(t, "film.mkv", film(), nil)
	n.check.look()
	mount := unmount(t, n.cfg.Library)
	n.check.look()
	n.check.one(context.Background(), j.ID, false)
	if !gone(n) || len(n.Status(10).Faults) != 0 {
		t.Fatalf("unmounted: %+v", n.Status(10))
	}
	// nothing is deleted or taken in meanwhile
	if err := n.Pipeline().Remove(j.ID); err == nil {
		t.Fatal("deleted without its disk")
	}
	src := filepath.Join(t.TempDir(), "new.mkv")
	os.WriteFile(src, []byte("another"), 0o640)
	if _, _, err := n.Pipeline().Add(src, ingest.KindMovie); err == nil {
		t.Fatal("taken in without the disk")
	}
	mount()
	n.check.look()
	wantFault(t, n, j.ID, "")
	if err := n.Pipeline().Remove(j.ID); err != nil {
		t.Fatal(err)
	}
}

// An import that ends on the empty mount point does not make the others
// missing, and runs again once the disk is back.
func TestImportOnMountPoint(t *testing.T) {
	n, j := home(t, "film.mkv", film(), nil)
	n.check.look()
	lib := n.cfg.Library
	other := "0123456789abcdef"
	mount := unmount(t, lib)
	os.MkdirAll(filepath.Join(lib, other), 0o750)
	os.WriteFile(filepath.Join(lib, other, "vod.mp4"), film(), 0o640)
	n.check.look()
	if !gone(n) {
		t.Fatal("not noticed")
	}
	mount()
	n.check.look()
	wantFault(t, n, j.ID, "")
}

// A disk that answers with errors is away too; every file with a fault is
// checked at once when it is back.
func TestLibraryUnreadable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	n, j := home(t, "film.mkv", film(), nil)
	other := add(t, n, "other.mkv", append([]byte("x"), film()...))
	c := n.check
	c.look()
	for _, id := range []string{j.ID, other.ID} {
		c.set(ingest.Job{ID: id}, checkState{}, uplink.VODFaultUnreadable, "input/output error")
	}
	os.Chmod(n.cfg.Library, 0)
	defer os.Chmod(n.cfg.Library, 0o750)
	c.look()
	if !gone(n) {
		t.Fatal("not noticed")
	}
	os.Chmod(n.cfg.Library, 0o750)
	c.look()
	for range 2 {
		id, s, ok := c.next()
		if !ok {
			t.Fatal("not checked again at once")
		}
		c.one(context.Background(), id, s)
	}
	wantFault(t, n, j.ID, "")
	wantFault(t, n, other.ID, "")
}

// layout is a default layout's config on a "disk" of its own, and the
// agent's directory beside it.
func layout(t *testing.T) (cfg Config, disk string) {
	dir := t.TempDir()
	disk = filepath.Join(dir, "disk")
	root := filepath.Join(disk, "iptvos-vod")
	keep := filepath.Join(dir, "agent")
	os.MkdirAll(root, 0o750)
	os.MkdirAll(keep, 0o750)
	return Config{Library: filepath.Join(root, "library"), StateDir: filepath.Join(root, "state"), KeepDir: keep,
		Cache: &cache.Config{Hot: cache.TierConfig{Dir: filepath.Join(root, "cache"), MaxMB: 64}}}, disk
}

func open(t *testing.T, cfg Config) *Node {
	t.Helper()
	n, err := newNode(cfg, nil, nil, fakeMedia{}, &fakeEnc{})
	if err != nil {
		t.Fatal(err)
	}
	n.Start()
	t.Cleanup(n.Close)
	return n
}

// Restarted while its disk is not mounted, with library and state both on
// it: nothing is made on the mount point, and the node says so until the
// disk is back. Then it goes on without another restart.
func TestRestartUnmounted(t *testing.T) {
	cfg, disk := layout(t)
	n := open(t, cfg)
	j := add(t, n, "film.mkv", film())
	n.Close()
	n.check.look() // writes the marker (the round does, every minute)
	mount := unmount(t, disk)

	n, err := newNode(cfg, nil, nil, fakeMedia{}, &fakeEnc{})
	if err != nil {
		t.Fatal(err)
	}
	if st := n.Status(10); !st.LibraryGone || !st.Library || st.Cache {
		t.Fatalf("after the restart: %+v", st)
	}
	if ents, _ := os.ReadDir(disk); len(ents) != 0 {
		t.Fatalf("made on the mount point: %v", ents)
	}
	if !LibraryAway(cfg, cfg.KeepDir) {
		t.Fatal("storage-setup would make it anew")
	}
	loaded := false
	n.OnLoad(func() { loaded = true })
	mount()
	n.check.look()
	if st := n.Status(10); st.LibraryGone || !st.Cache || !loaded || LibraryAway(cfg, cfg.KeepDir) {
		t.Fatalf("back: %+v", st)
	}
	if _, ok := n.LocalFile(j.ID); !ok {
		t.Fatal("its file is not known")
	}
	wantFault(t, n, j.ID, "")
	n.Start()
	n.Close()
}

// What an operator may do with a library: none of it locks them out.
func TestLibraryMoved(t *testing.T) {
	cfg, disk := layout(t)
	n := open(t, cfg)
	add(t, n, "film.mkv", film())
	n.Close()
	n.check.look()
	marker := filepath.Join(cfg.Library, MarkerName)
	there := func(what string, cfg Config) {
		t.Helper()
		n, err := newNode(cfg, nil, nil, fakeMedia{}, &fakeEnc{})
		if err != nil {
			t.Fatal(err)
		}
		if gone(n) {
			t.Fatalf("%s: locked out", what)
		}
	}
	// restored without its marker, or from a copy of another install
	os.Remove(marker)
	there("no marker", cfg)
	if b, _ := os.ReadFile(marker); len(b) == 0 {
		t.Fatal("no new marker")
	}
	os.WriteFile(marker, []byte("another\n"), 0o640)
	there("another marker", cfg)
	// the agent's directory lost
	os.Remove(filepath.Join(cfg.KeepDir, keptName))
	there("not known", cfg)
	// moved to another path
	moved := disk + "2"
	os.Rename(disk, moved)
	at := cfg
	at.Library, at.StateDir = filepath.Join(moved, "iptvos-vod/library"), filepath.Join(moved, "iptvos-vod/state")
	there("moved", at)
	// a new empty disk at the same place: away, until an empty marker says it is meant
	os.RemoveAll(moved)
	n, err := newNode(at, nil, nil, fakeMedia{}, &fakeEnc{})
	if err != nil || !gone(n) {
		t.Fatalf("an empty disk: %v", err)
	}
	os.MkdirAll(at.Library, 0o750)
	os.WriteFile(filepath.Join(at.Library, MarkerName), nil, 0o640)
	n.check.look()
	if gone(n) {
		t.Fatal("the empty marker is not taken")
	}
	there("started anew", at)
}

// A library from before the marker gets one only once its files are there.
func TestLibraryBeforeMarker(t *testing.T) {
	cfg, disk := layout(t)
	cfg.StateDir = filepath.Join(filepath.Dir(disk), "state") // on the system disk: its jobs are known
	n := open(t, cfg)
	add(t, n, "film.mkv", film())
	n.Close()
	os.Remove(filepath.Join(cfg.Library, MarkerName))
	os.Remove(filepath.Join(cfg.KeepDir, keptName))
	mount := unmount(t, disk)
	n, err := newNode(cfg, nil, nil, fakeMedia{}, &fakeEnc{})
	if err != nil || !gone(n) {
		t.Fatalf("unmounted: %v", err)
	}
	if ents, _ := os.ReadDir(disk); len(ents) != 0 {
		t.Fatalf("made on the mount point: %v", ents)
	}
	mount()
	n.check.look()
	if _, err := os.Stat(filepath.Join(cfg.Library, MarkerName)); err != nil || gone(n) {
		t.Fatalf("back: %v", err)
	}
}

// The disk goes while a file is imported: the import waits and runs again.
func TestUnmountedWhileImporting(t *testing.T) {
	n, _ := home(t, "film.mkv", film(), nil)
	n.check.look()
	gate, in := make(chan struct{}), make(chan struct{})
	p, err := ingest.Open(ingest.Config{StateDir: t.TempDir(), LibraryDir: n.cfg.Library, Away: n.present}, gated{in: in, gate: gate}, nil, n.log)
	if err != nil {
		t.Fatal(err)
	}
	p.Start()
	defer p.Close()
	src := filepath.Join(t.TempDir(), "other.mkv")
	os.WriteFile(src, []byte("other film"), 0o640)
	j, _, err := p.Add(src, ingest.KindMovie)
	if err != nil {
		t.Fatal(err)
	}
	<-in
	mount := unmount(t, n.cfg.Library)
	gate <- struct{}{}
	time.Sleep(100 * time.Millisecond)
	if got, _ := p.Job(j.ID); got.Stage != ingest.StageConform || got.Error != "" {
		t.Fatalf("while away: %s %s", got.Stage, got.Error)
	}
	if ents, _ := os.ReadDir(n.cfg.Library); len(ents) != 0 {
		t.Fatalf("left on the mount point: %v", ents)
	}
	mount()
	<-in
	gate <- struct{}{}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if got, _ := p.Job(j.ID); got.Stage == ingest.StageReady {
			break
		} else if time.Now().After(end) {
			t.Fatalf("back: %s %s", got.Stage, got.Error)
		}
	}
	if _, err := os.Stat(filepath.Join(n.cfg.Library, j.ID, "vod.mp4")); err != nil {
		t.Fatal(err)
	}
}

type gated struct {
	fakeMedia
	in, gate chan struct{}
}

func (g gated) Conform(ctx context.Context, src string, pl ffx.Plan, pr ffx.Profile, dst string) error {
	g.in <- struct{}{}
	<-g.gate
	os.MkdirAll(filepath.Dir(dst), 0o750)
	return g.fakeMedia.Conform(ctx, src, pl, pr, dst)
}

// A marker that came onto the mount point while the disk was away does not
// pass for the library later: the disk's own gets another id.
func TestMarkerOnMountPoint(t *testing.T) {
	cfg, disk := layout(t)
	n := open(t, cfg)
	j := add(t, n, "film.mkv", film())
	n.Close()
	os.Remove(filepath.Join(cfg.Library, MarkerName)) // from before the marker
	os.Remove(filepath.Join(cfg.KeepDir, keptName))
	mount := unmount(t, disk)

	os.MkdirAll(cfg.Library, 0o750)
	m := open(t, cfg) // the first start with the marker, unmounted
	add(t, m, "other.mkv", []byte("something else"))
	m.Close()
	m.check.look()
	id := readKept(cfg.KeepDir, cfg.Library)
	if id == "" {
		t.Fatal("no marker")
	}
	point := disk + ".point"
	if err := os.Rename(disk, point); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(disk, 0o750)
	mount()

	n = open(t, cfg)
	n.check.look()
	if _, ok := n.LocalFile(j.ID); gone(n) || !ok {
		t.Fatal("mounted: not there")
	}
	if now := readKept(cfg.KeepDir, cfg.Library); now == "" || now == id {
		t.Fatalf("the id %q stays", now)
	}
	n.Close()
	if err := os.Rename(disk, disk+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(point, disk); err != nil {
		t.Fatal(err)
	}
	if n = open(t, cfg); n.LibraryGone() == nil {
		t.Fatal("the mount point passes for the library")
	}
	n.Close()
}

// All files gone from a disk that gave errors before: the files are
// missing, the disk is there.
func TestDeadDiskAnswersAgain(t *testing.T) {
	n, j := home(t, "film.mkv", film(), nil)
	n.check.look()
	n.check.mu.Lock()
	n.check.dead = errors.New("input/output error")
	n.check.mu.Unlock()
	os.RemoveAll(filepath.Join(n.cfg.Library, j.ID))
	if n.check.see() {
		t.Fatal("still away")
	}
}
