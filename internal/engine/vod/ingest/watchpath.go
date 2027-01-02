package ingest

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// The panel names a directory on this server's disk. The server does not
// trust the panel's own check: a folder of the panel is scanned only when
//
//   - its path is absolute and clean (no "..", no "//", no trailing "/");
//   - with every link on the way resolved, it is one of the allowed roots
//     (Watcher.Roots, the server's own config) or below one; a root that is
//     a link counts as what it points to; names are compared as the file
//     system has them, byte for byte (no folding of case or of Unicode
//     forms);
//   - it is not a system directory and not one of the server's own
//     directories, in one or above one;
//   - it is not another Watch Folder, in one or above one.
//
// Directories are compared by their names and by what they are
// (os.SameFile), so a second spelling of one directory on a file system
// that folds case is the same directory. A path that is not below a root
// as it is written gets the one answer "outside" before the disk is asked
// about it, and so does a path a link leads out of the roots: the panel
// cannot learn from the answers what else is on the server.
//
// It is checked again before every scan, and a scan follows no link below
// the folder. The path of a folder of the config file may be named too:
// the operator of the server wrote it there.

// systemDirs are never a Watch Folder or a root, nor is anything below
// them; exactDirs only themselves.
var (
	systemDirs = []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/libx32", "/proc", "/root", "/run", "/sbin",
		"/sys", "/usr", "/var/log", "/var/run", "/var/spool"}
	exactDirs = []string{"/", "/var", "/var/lib", "/home"}
)

func below(p, dir string) bool {
	return dir == "/" || strings.HasPrefix(p, dir+"/")
}

func system(p string) bool {
	for _, d := range exactDirs {
		if p == d {
			return true
		}
	}
	for _, d := range systemDirs {
		if p == d || below(p, d) {
			return true
		}
	}
	return false
}

// cleanAbs: an absolute path written the one way there is.
func cleanAbs(p string) bool {
	return p != "" && len(p) <= 1024 && filepath.IsAbs(p) && filepath.Clean(p) == p && !strings.ContainsRune(p, 0)
}

// resolved is p with its links resolved (p itself when it cannot be).
func resolved(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// resolvedPart resolves the part of p that exists and keeps the rest.
func resolvedPart(p string) string {
	rest := ""
	for dir := p; dir != "/" && dir != "."; dir = filepath.Dir(dir) {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(r, rest)
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
	return p
}

// roots are the allowed roots that are usable, as the config names them.
func (w *Watcher) roots() []string {
	var out []string
	for _, r := range w.Roots {
		if rr, ok := w.root(r); ok && rr != "" {
			out = append(out, r)
		}
	}
	sort.Strings(out)
	return out
}

// root resolves an allowed root; false: it is none (a system directory, a
// path that is not clean, one of the server's own directories).
func (w *Watcher) root(r string) (string, bool) {
	if !cleanAbs(r) {
		return "", false
	}
	rr, err := filepath.EvalSymlinks(r)
	if err != nil {
		return "", true // not there now (a drive that is not mounted)
	}
	if system(rr) || w.own(rr, false) {
		return "", false
	}
	return rr, true
}

// dirs remembers what the directories of one check are, so that two
// spellings of one directory are found the same without asking the disk
// again for every pair.
type dirs map[string]os.FileInfo

func (d dirs) stat(p string) os.FileInfo {
	if st, ok := d[p]; ok {
		return st
	}
	st, err := os.Stat(p)
	if err != nil {
		st = nil
	}
	d[p] = st
	return st
}

// in: p is dir or below it, by name or by what the directories are.
func (d dirs) in(p, dir string) bool {
	if p == dir || below(p, dir) {
		return true
	}
	ds := d.stat(dir)
	if ds == nil {
		return false
	}
	for q := p; ; q = filepath.Dir(q) {
		if st := d.stat(q); st != nil && os.SameFile(st, ds) {
			return true
		}
		if q == "/" || q == "." || q == filepath.Dir(q) {
			return false
		}
	}
}

// own: p is one of the server's own directories or in one (above: or
// above one).
func (w *Watcher) own(p string, above bool) bool { return w.ownIn(dirs{}, p, above) }

func (w *Watcher) ownIn(d dirs, p string, above bool) bool {
	for _, o := range w.Own {
		if o == "" {
			continue
		}
		o = resolved(o)
		if above && d.in(o, p) {
			return true
		}
		if !d.in(p, o) {
			continue
		}
		free := false
		for _, f := range w.Free {
			// made for Watch Folders, inside this own directory
			if f = resolved(f); f != "" && f != o && d.in(f, o) && d.in(p, f) {
				free = true
			}
		}
		if !free {
			return true
		}
	}
	return false
}

// inRoots: path, as it is written, is one of the allowed roots or below
// one (the root as the config names it, or as it resolves). Only the roots
// are looked at on the disk, never the path.
func (w *Watcher) inRoots(path string) bool {
	for _, r := range w.Roots {
		rr, ok := w.root(r)
		if !ok {
			continue
		}
		if path == r || below(path, r) || rr != "" && (path == rr || below(path, rr)) {
			return true
		}
	}
	return false
}

// rooted: the resolved p is an allowed root or below one.
func (w *Watcher) rooted(d dirs, p string) bool {
	for _, r := range w.Roots {
		if rr, ok := w.root(r); ok && rr != "" && d.in(p, rr) {
			return true
		}
	}
	return false
}

// allowed checks a folder the panel names and returns the directory to
// walk. conf: the config file names this very path. others: the other
// Watch Folders, resolved. A code that is no refusal (missing, denied,
// not_dir) comes without a directory: the folder is kept and not read.
func (w *Watcher) allowed(path string, conf bool, others []string) (dir, code, detail string) {
	return w.allowedIn(dirs{}, path, conf, others)
}

func (w *Watcher) allowedIn(d dirs, path string, conf bool, others []string) (dir, code, detail string) {
	if !cleanAbs(path) {
		return "", uplink.VODWatchErrPath, ""
	}
	if !conf && !w.inRoots(path) {
		return "", uplink.VODWatchErrOutside, "" // the disk is not asked about it
	}
	rp, err := filepath.EvalSymlinks(path)
	p := rp
	if err != nil {
		// not there: the rules hold for what is there of it, resolved, with
		// the rest as it is written; and for all of it once it is there
		rp, p = "", resolvedPart(path)
	}
	if !conf && !w.rooted(d, p) {
		return "", uplink.VODWatchErrOutside, "" // a link leads out: there or not, the same answer
	}
	if system(p) || w.ownIn(d, p, true) {
		return "", uplink.VODWatchErrSystem, ""
	}
	for _, o := range others {
		if d.in(p, o) || d.in(o, p) {
			return "", uplink.VODWatchErrOverlap, o
		}
	}
	if err != nil {
		return "", statCode(err), err.Error()
	}
	st, err := os.Stat(rp)
	switch {
	case err != nil:
		return "", statCode(err), err.Error()
	case !st.IsDir():
		return "", uplink.VODWatchErrNotDir, ""
	}
	return rp, "", ""
}

// maxListDirs bounds a directory listing; maxListRead the entries read for it.
const (
	maxListDirs = 200
	maxListRead = 5000
)

// List is the directories below path for the panel's pick list ("": the
// allowed roots): names only, no files, no hidden ones, no links, bounded.
// path must be an allowed root or below one; anything else is "outside",
// whether it is there or not. Only a directory is opened, and never one
// that makes the open wait (a pipe).
func (w *Watcher) List(path string) uplink.VODWatchListing {
	out := uplink.VODWatchListing{Path: path}
	if path == "" {
		out.Dirs = w.roots()
		return out
	}
	if !cleanAbs(path) {
		out.Error = uplink.VODWatchErrPath
		return out
	}
	if !w.inRoots(path) {
		out.Error = uplink.VODWatchErrOutside
		return out
	}
	d := dirs{}
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		if !w.rooted(d, resolvedPart(path)) {
			out.Error = uplink.VODWatchErrOutside
		} else {
			out.Error = statCode(err)
		}
		return out
	}
	if !w.rooted(d, p) {
		out.Error = uplink.VODWatchErrOutside
		return out
	}
	if system(p) || w.ownIn(d, p, false) {
		out.Error = uplink.VODWatchErrSystem
		return out
	}
	fd, err := unix.Open(p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) {
			out.Error = uplink.VODWatchErrNotDir
		} else {
			out.Error = statCode(err)
		}
		return out
	}
	f := os.NewFile(uintptr(fd), p)
	defer f.Close()
	entries, err := f.ReadDir(maxListRead)
	if err != nil && !errors.Is(err, io.EOF) {
		out.Error = statCode(err)
		return out
	}
	out.More = len(entries) == maxListRead
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && !w.ownIn(d, filepath.Join(p, e.Name()), false) {
			out.Dirs = append(out.Dirs, e.Name())
		}
	}
	sort.Strings(out.Dirs)
	if len(out.Dirs) > maxListDirs {
		out.Dirs, out.More = out.Dirs[:maxListDirs], true
	}
	return out
}
