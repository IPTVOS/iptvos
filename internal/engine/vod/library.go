package vod

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"log/slog"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// A library often has a disk of its own. When that disk is not mounted its
// mount point is an ordinary empty directory (or none, or one that answers
// every question with an error): nothing may be imported to it or deleted
// then, and its files are not broken. So that the node can tell, the library
// carries a marker, a small file with a random id, and the agent keeps the
// same id in its own state directory, which is on another disk.
//
//   - marker and id agree: the library is there, whatever its files say;
//   - the marker is missing or cannot be read: it is away;
//   - a marker written again gets a new id, and the old one counts no more:
//     it may lie on the mount point, written while the disk was away;
//   - a library from before the marker has none: it goes by its files, and
//     gets the marker once more than half of them are there;
//   - a library that was moved (another path) or copied without the marker
//     is taken as it is, when its files are there;
//   - an empty marker made by hand says: this is the library now, also when
//     it is empty.

// MarkerName is the marker's file name in the library's directory.
const MarkerName = ".iptvos-library"

// keptName is the agent's own record of its library (Config.KeepDir).
const keptName = "vod-library.json"

type kept struct {
	Library string `json:"library"`
	ID      string `json:"id"`
	// Old: ids a newer marker took the place of (library.look)
	Old []string `json:"old,omitempty"`
}

// readKept is the id the agent knows its library by, "" when it knows none
// at that path.
func readKept(keepDir, library string) string { return readRecord(keepDir, library).ID }

func readRecord(keepDir, library string) (k kept) {
	b, err := os.ReadFile(filepath.Join(keepDir, keptName))
	if err != nil || json.Unmarshal(b, &k) != nil || filepath.Clean(k.Library) != filepath.Clean(library) {
		return kept{}
	}
	return k
}

// LibraryAway reports whether the config's library was there before and its
// disk is not now: its directories must not be made anew (storage-setup).
func LibraryAway(cfg Config, keepDir string) bool {
	if cfg.Library == "" || readKept(keepDir, cfg.Library) == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(cfg.Library, MarkerName))
	return err != nil
}

// errAway: the library's disk is not there.
type errAway struct{ why string }

func (e *errAway) Error() string { return "the library's disk is away: " + e.why }

// library tells whether the library's disk is there.
type library struct {
	dir, keep string
	log       *slog.Logger

	mu     sync.Mutex
	id     string
	old    []string // as kept.Old
	warned bool     // the marker could not be written: said once
}

func newLibrary(cfg Config, log *slog.Logger) *library {
	l := &library{dir: cfg.Library, keep: cfg.KeepDir, log: log}
	if l.keep == "" {
		l.keep = cfg.StateDir
	}
	k := readRecord(l.keep, l.dir)
	l.id, l.old = k.ID, k.Old
	return l
}

// look says why the library is away (nil: it is there). ready are the files
// it should have.
func (l *library) look(ready []ingest.Job) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, err := os.ReadFile(filepath.Join(l.dir, MarkerName))
	id := strings.TrimSpace(string(b))
	switch {
	case err == nil && id == "":
		l.mark(newMark())
		return nil
	case err == nil && id == l.id:
		return nil
	case err == nil && slices.Contains(l.old, id):
		return &errAway{"not mounted"}
	case err == nil:
		if l.id != "" && len(ready) > 0 && l.have(ready) == 0 {
			return &errAway{"another library is at its place"}
		}
		l.remember(id) // moved here, or restored
		return nil
	case !errors.Is(err, fs.ErrNotExist):
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return &errAway{err.Error()}
	}
	have := l.have(ready)
	most := have*2 > len(ready)
	if l.id != "" {
		if !most { // one file may be an import that ended on the empty mount point
			return &errAway{"not mounted"}
		}
		old := l.old
		l.old = append(slices.Clone(old), l.id)
		if !l.mark(newMark()) {
			l.old = old
		}
		return nil
	}
	switch {
	case len(ready) == 0: // new, or nothing to miss
	case most:
		l.mark(newMark())
	case have == 0 && (len(ready) > 1 || l.empty()):
		return &errAway{"not mounted"}
	}
	return nil
}

// have counts the files whose directory is there.
func (l *library) have(ready []ingest.Job) (n int) {
	for _, j := range ready {
		if _, err := os.Stat(filepath.Join(l.dir, j.ID)); err == nil {
			n++
		}
	}
	return n
}

func (l *library) empty() bool {
	ents, err := os.ReadDir(l.dir)
	return err != nil || len(ents) == 0
}

func newMark() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// mark writes the marker into the library and remembers it (l.mu held).
func (l *library) mark(id string) bool {
	if err := replaceFile(filepath.Join(l.dir, MarkerName), []byte(id+"\n")); err != nil {
		if !l.warned {
			l.warned = true
			l.log.Warn("vod: the library's marker not written", "library", l.dir, "err", err)
		}
		return false
	}
	l.remember(id)
	return true
}

func (l *library) remember(id string) {
	l.id = id
	b, _ := json.Marshal(kept{Library: l.dir, ID: id, Old: l.old})
	if err := replaceFile(filepath.Join(l.keep, keptName), b); err != nil {
		l.log.Warn("vod: the library's id not kept", "err", err)
	}
}

func replaceFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return nil
}

// present says why nothing may be written to the library or deleted from it
// now (nil: it is there); the checker notices a change at once.
func (n *Node) present() error {
	if n.pipe == nil {
		return nil
	}
	err := error(nil)
	if !n.pipe.Loaded() {
		err = &errAway{"not mounted"}
	} else if e := n.lib.look(n.pipe.Ready()); e != nil {
		err = e
	} else if e := n.check.deadErr(); e != nil {
		err = &errAway{e.Error()}
	}
	if err != nil && !n.check.isGone() {
		n.check.poke()
	}
	return err
}

// LibraryGone says why the library's disk is away (nil: it is there).
func (n *Node) LibraryGone() error { return n.present() }

// load takes in the library: its directories, jobs and checks, and the cache
// beside it. At the start, or once the disk of a library known before is back.
func (n *Node) load() error {
	if err := n.pipe.Load(); err != nil {
		return err
	}
	n.check.load()
	if err := n.openCache(); err != nil {
		n.log.Error("vod: the cache could not start", "err", err)
	}
	if n.onLoad != nil {
		n.onLoad()
	}
	return nil
}

// Loaded: the library was there since the start, or is back.
func (n *Node) Loaded() bool { return n.pipe != nil && n.pipe.Loaded() }

// OnLoad has f called when a library that was away at the start is back. Set
// it before Start.
func (n *Node) OnLoad(f func()) { n.onLoad = f }
