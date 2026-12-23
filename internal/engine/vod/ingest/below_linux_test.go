package ingest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"golang.org/x/sys/unix"
)

// bothWays runs f with openat2 and with the component walk (a kernel
// without openat2).
func bothWays(t *testing.T, f func(t *testing.T)) {
	for _, o2 := range []bool{true, false} {
		t.Run(fmt.Sprintf("openat2=%v", o2), func(t *testing.T) {
			old := useOpenat2
			useOpenat2 = o2
			defer func() { useOpenat2 = old }()
			f(t)
		})
	}
}

func readBelow(root, name string) (string, error) {
	f, err := OpenBelow(root, name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	return string(b), err
}

// TestOpenBelow (#128): a file below a folder is opened without
// following a link anywhere on the way, and only a regular file with one
// name of the folder owner's or root's passes.
func TestOpenBelow(t *testing.T) {
	bothWays(t, func(t *testing.T) {
		root := t.TempDir()
		out := t.TempDir()
		os.MkdirAll(filepath.Join(root, "a", "b"), 0o755)
		os.WriteFile(filepath.Join(root, "a", "b", "f.mkv"), []byte("legit"), 0o644)
		os.WriteFile(filepath.Join(out, "secret"), []byte("secret"), 0o600)
		os.MkdirAll(filepath.Join(out, "b"), 0o755)
		os.WriteFile(filepath.Join(out, "b", "f.mkv"), []byte("secret"), 0o600)
		if got, err := readBelow(root, "a/b/f.mkv"); err != nil || got != "legit" {
			t.Fatalf("a file below: %q %v", got, err)
		}
		os.Symlink(filepath.Join(out, "secret"), filepath.Join(root, "a", "link.mkv"))
		os.Symlink(filepath.Join(out, "b"), filepath.Join(root, "a", "dirlink"))
		os.Symlink("b/f.mkv", filepath.Join(root, "a", "rel.mkv")) // a link that stays below: refused too
		os.Link(filepath.Join(out, "secret"), filepath.Join(root, "a", "hard.mkv"))
		unix.Mkfifo(filepath.Join(root, "a", "fifo.mkv"), 0o644)
		for name, want := range map[string]error{
			"a/link.mkv":      ErrRefused,
			"a/dirlink/f.mkv": ErrRefused,
			"a/rel.mkv":       ErrRefused,
			"a/hard.mkv":      ErrRefused,
			"a/fifo.mkv":      ErrNotFile, // and does not hang
			"a/b":             ErrNotFile,
			"a/../a/b/f.mkv":  ErrRefused,
			"/etc/passwd":     ErrRefused,
			"a//b/f.mkv":      ErrRefused,
			"a/missing.mkv":   os.ErrNotExist,
		} {
			if got, err := readBelow(root, name); !errors.Is(err, want) {
				t.Errorf("%s: %q %v, want %v", name, got, err, want)
			}
		}
		// the folder itself a link: whoever may write above it could put
		// another folder there
		alias := filepath.Join(t.TempDir(), "alias")
		os.Symlink(root, alias)
		if _, err := readBelow(alias, "a/b/f.mkv"); !errors.Is(err, ErrRefused) {
			t.Fatalf("the folder a link: %v", err)
		}
		// links above the folder's own name are the admin's: followed
		above := filepath.Join(t.TempDir(), "above")
		os.Symlink(filepath.Dir(root), above)
		if got, err := readBelow(filepath.Join(above, filepath.Base(root)), "a/b/f.mkv"); err != nil || got != "legit" {
			t.Fatalf("through a link above the folder: %q %v", got, err)
		}
		// a folder above it others may write to
		open := filepath.Join(t.TempDir(), "open")
		os.MkdirAll(filepath.Join(open, "dl"), 0o755)
		os.Chmod(open, 0o777)
		os.WriteFile(filepath.Join(open, "dl", "f.mkv"), []byte("x"), 0o644)
		if _, err := readBelow(filepath.Join(open, "dl"), "f.mkv"); !errors.Is(err, ErrRefused) {
			t.Fatalf("a folder above it others may write to: %v", err)
		}
	})
}

// TestOpenBelowOwner: a file of another user than the folder's owner (or
// root) is refused, also when it has one name. Needs root (chown).
func TestOpenBelowOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: files of other users")
	}
	const client, other = 65534, 65533
	root := t.TempDir()
	os.Chown(root, client, client)
	for name, uid := range map[string]int{"client.mkv": client, "root.mkv": 0, "other.mkv": other} {
		p := filepath.Join(root, name)
		os.WriteFile(p, []byte(name), 0o644)
		os.Chown(p, uid, uid)
	}
	for name, ok := range map[string]bool{"client.mkv": true, "root.mkv": true, "other.mkv": false} {
		got, err := readBelow(root, name)
		if ok != (err == nil) || (ok && got != name) || (!ok && !errors.Is(err, ErrRefused)) {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}

// TestOpenBelowRace (#128): while another process swaps a folder on the
// way, and the file itself, for links to files elsewhere, the open never
// leads outside the folder.
func TestOpenBelowRace(t *testing.T) {
	bothWays(t, func(t *testing.T) {
		root, out := t.TempDir(), t.TempDir()
		os.MkdirAll(filepath.Join(root, "dl", "movie"), 0o755)
		os.WriteFile(filepath.Join(root, "dl", "movie", "f.mkv"), []byte("legit"), 0o644)
		os.MkdirAll(filepath.Join(out, "movie"), 0o755)
		os.WriteFile(filepath.Join(out, "movie", "f.mkv"), []byte("secret"), 0o600)
		os.WriteFile(filepath.Join(out, "f.mkv"), []byte("secret"), 0o600)
		stop := make(chan struct{})
		done := swapper(t, stop, filepath.Join(root, "dl", "movie"), filepath.Join(out, "movie"),
			filepath.Join(root, "dl", "movie", "f.mkv"), filepath.Join(out, "f.mkv"))
		var legit, refused int
		end := time.Now().Add(time.Second)
		for time.Now().Before(end) {
			got, err := readBelow(root, "dl/movie/f.mkv")
			switch {
			case err == nil && got == "legit":
				legit++
			case err != nil:
				refused++
			default:
				t.Fatalf("read %q", got)
			}
		}
		close(stop)
		<-done
		if legit == 0 || refused == 0 {
			t.Fatalf("the race did not run both ways: %d read, %d refused", legit, refused)
		}
		t.Logf("%d read, %d refused", legit, refused)
	})
}

// swapper swaps dir for a link to outDir and file for a link to outFile,
// over and over, until stop.
func swapper(t *testing.T, stop chan struct{}, dir, outDir, file, outFile string) chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if i%2 == 0 {
				os.Rename(dir, dir+".real")
				os.Symlink(outDir, dir)
				time.Sleep(50 * time.Microsecond)
				os.Remove(dir)
				os.Rename(dir+".real", dir)
			} else {
				os.Rename(file, file+".real")
				os.Symlink(outFile, file)
				time.Sleep(50 * time.Microsecond)
				os.Remove(file)
				os.Rename(file+".real", file)
			}
			time.Sleep(50 * time.Microsecond)
		}
	}()
	return done
}

// TestPinnedImportRace (#128): an import from a pinned folder whose
// owner swaps the folder for a link to the agent's own files meanwhile
// reads no byte outside it: not in the hashes, not in FFprobe (which reads
// the pinned file as descriptor 3, never the path).
func TestPinnedImportRace(t *testing.T) {
	dir := t.TempDir()
	root, out := filepath.Join(dir, "downloads"), filepath.Join(dir, "agent")
	movie := filepath.Join(root, "movie")
	os.MkdirAll(movie, 0o755)
	os.MkdirAll(filepath.Join(out, "movie"), 0o755)
	const n = 40
	for i := range n {
		os.WriteFile(filepath.Join(movie, fmt.Sprintf("f%d.mkv", i)), []byte(fmt.Sprintf("LEGIT%03d", i)), 0o644)
		os.WriteFile(filepath.Join(out, "movie", fmt.Sprintf("f%d.mkv", i)), []byte(fmt.Sprintf("SECRET%03d", i)), 0o600)
	}
	os.WriteFile(filepath.Join(out, "f.mkv"), []byte("SECRET"), 0o600)
	// FFprobe that notes what it read and finds no media (the job ends at
	// the probe)
	log := filepath.Join(dir, "read.log")
	probe := filepath.Join(dir, "ffprobe")
	os.WriteFile(probe, []byte("#!/bin/sh\nfor a; do case $a in file:*) { cat \"${a#file:}\"; echo; } >>"+log+";; esac; done\necho '{}'\n"), 0o755)
	r := ffx.NewRunner(ffx.Config{FFprobe: probe, FFmpeg: "/bin/false", RlimitASMB: -1}, nil)
	pin := func(p string) (*os.File, error) {
		if !strings.HasPrefix(p, root+"/") {
			return nil, nil
		}
		return OpenBelow(root, p[len(root)+1:])
	}
	pipe, err := Open(Config{StateDir: filepath.Join(dir, "state"), LibraryDir: filepath.Join(dir, "lib"), Pin: pin},
		&FFmedia{R: r}, ffx.NewSlots(2, 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	pipe.Start()
	defer pipe.Close()
	secretQ := map[string]bool{}
	for i := range n {
		q, _, _ := QuickHash(filepath.Join(out, "movie", fmt.Sprintf("f%d.mkv", i)))
		secretQ[q] = true
	}
	stop := make(chan struct{})
	done := swapper(t, stop, movie, filepath.Join(out, "movie"), filepath.Join(movie, "f0.mkv"), filepath.Join(out, "f.mkv"))
	var addRefused, hashRefused int
	probed := 0
	for i := range n {
		name := filepath.Join(movie, fmt.Sprintf("f%d.mkv", i))
		var j Job
		for {
			if j, _, err = pipe.Add(name, KindMovie); err == nil {
				break
			}
			addRefused++ // the folder was a link (or away) just then
		}
		for tries := 0; ; tries++ {
			end := time.Now().Add(20 * time.Second)
			for {
				if j, _ = pipe.Job(j.ID); j.Stage.Final() {
					break
				}
				if time.Now().After(end) {
					t.Fatalf("job %s stays %s", j.ID, j.Stage)
				}
				time.Sleep(time.Millisecond)
			}
			if secretQ[j.QuickHash] {
				t.Fatalf("job %s hashed a file outside the folder", j.ID)
			}
			if strings.HasPrefix(j.Error, "probe") || tries == 50 {
				probed++
				break
			}
			hashRefused++
			if err := pipe.Retry(j.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	close(stop)
	<-done
	b, _ := os.ReadFile(log)
	if bytes.Contains(b, []byte("SECRET")) {
		t.Fatalf("FFprobe read outside the folder:\n%s", b)
	}
	if !bytes.Contains(b, []byte("LEGIT")) {
		t.Fatalf("FFprobe read nothing through the pinned file:\n%s", b)
	}
	t.Logf("%d imports, %d refused when added, %d refused in a stage, FFprobe read %d files", probed, addRefused, hashRefused,
		bytes.Count(b, []byte("LEGIT")))
}

// TestPinnedFailsClosed (#128): a job pinned when it was added is never read
// by its path, also when its folder is no longer pinned (taken out of the
// config).
func TestPinnedFailsClosed(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "dl")
	os.MkdirAll(root, 0o755)
	os.WriteFile(filepath.Join(root, "f.mkv"), []byte("legit"), 0o644)
	var on atomic.Bool
	on.Store(true)
	pin := func(p string) (*os.File, error) {
		if !on.Load() || !strings.HasPrefix(p, root+"/") {
			return nil, nil
		}
		return OpenBelow(root, p[len(root)+1:])
	}
	m := &fakeMedia{}
	pipe, err := Open(Config{StateDir: filepath.Join(dir, "state"), LibraryDir: filepath.Join(dir, "lib"), Pin: pin}, m, ffx.NewSlots(1, 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	j, _, err := pipe.Add(filepath.Join(root, "f.mkv"), KindMovie)
	if err != nil || !j.Pinned {
		t.Fatalf("%+v %v", j, err)
	}
	on.Store(false)
	pipe.Start()
	j = waitStage(t, pipe, j.ID, StageFailed)
	if !strings.Contains(j.Error, "not read by its path") || m.probes.Load() != 0 {
		t.Fatalf("%q, %d probes", j.Error, m.probes.Load())
	}
}
