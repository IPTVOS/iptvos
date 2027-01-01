package ingest

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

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

// own: p is one of the server's own directories or in one (above: or
// above one).
func (w *Watcher) own(p string, above bool) bool {
	for _, o := range w.Own {
		if o == "" {
			continue
		}
		o = resolved(o)
		if p == o || below(p, o) || above && below(o, p) {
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
	if !cleanAbs(path) {
		return "", uplink.VODWatchErrPath, ""
	}
	rp, err := filepath.EvalSymlinks(path)
	p := rp
	if err != nil {
		// not there: the rules hold for what is there of it, resolved, with
		// the rest as it is written; and for all of it once it is there
		rp, p = "", resolvedPart(path)
	}
	if system(p) || w.own(p, true) {
		return "", uplink.VODWatchErrSystem, ""
	}
	in := conf
	for _, r := range w.Roots {
		if rr, ok := w.root(r); ok && rr != "" && (p == rr || below(p, rr)) {
			in = true
		}
	}
	if !in {
		return "", uplink.VODWatchErrOutside, ""
	}
	for _, o := range others {
		if p == o || below(p, o) || below(o, p) {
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
// path must be an allowed root or below one.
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
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		out.Error = statCode(err)
		return out
	}
	if system(p) || w.own(p, false) {
		out.Error = uplink.VODWatchErrSystem
		return out
	}
	in := false
	for _, r := range w.Roots {
		if rr, ok := w.root(r); ok && rr != "" && (p == rr || below(p, rr)) {
			in = true
		}
	}
	if !in {
		out.Error = uplink.VODWatchErrOutside
		return out
	}
	f, err := os.Open(p)
	if err != nil {
		out.Error = statCode(err)
		return out
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.IsDir() {
		out.Error = uplink.VODWatchErrNotDir
		return out
	}
	entries, err := f.ReadDir(maxListRead)
	if err != nil && !errors.Is(err, io.EOF) {
		out.Error = statCode(err)
		return out
	}
	out.More = len(entries) == maxListRead
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && !w.own(filepath.Join(p, e.Name()), false) {
			out.Dirs = append(out.Dirs, e.Name())
		}
	}
	sort.Strings(out.Dirs)
	if len(out.Dirs) > maxListDirs {
		out.Dirs, out.More = out.Dirs[:maxListDirs], true
	}
	return out
}
