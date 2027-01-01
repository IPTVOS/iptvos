//go:build unix

package ingest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// ErrRefused is a source in a folder another user controls that the import
// does not read (OpenBelow).
var ErrRefused = errors.New("ingest: refused")

// OpenBelow opens the regular file name (relative, slash-separated) below
// the directory root without following a link on the way or at the end, on
// root's file system only, so a folder another user controls (#128) cannot
// lead the import to a file elsewhere, also not by swapping a folder for a link while it is opened. The file must have one
// name and belong to root's owner or to root: a hard link to a file of
// someone else's does not pass. root itself must not be a link, and the
// folder above it must be writable by root or this process's user only
// (openRoot).
func OpenBelow(root, name string) (*os.File, error) {
	if name == "" || strings.HasPrefix(name, "/") {
		return nil, fmt.Errorf("%w: %q is not a path below %s", ErrRefused, name, root)
	}
	for _, c := range strings.Split(name, "/") {
		if c == "" || c == "." || c == ".." {
			return nil, fmt.Errorf("%w: %q is not a clean path below %s", ErrRefused, name, root)
		}
	}
	rfd, err := openRoot(root)
	if err != nil {
		return nil, err
	}
	defer unix.Close(rfd)
	var rst unix.Stat_t
	if err := unix.Fstat(rfd, &rst); err != nil {
		return nil, err
	}
	path := filepath.Join(root, filepath.FromSlash(name))
	fd, err := openBelow(rfd, name)
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.EXDEV) {
			return nil, fmt.Errorf("%w: %s: a link or another file system on the way", ErrRefused, path)
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var st unix.Stat_t
	err = unix.Fstat(fd, &st)
	switch {
	case err != nil:
	case st.Mode&unix.S_IFMT != unix.S_IFREG:
		err = ErrNotFile
	case st.Dev != rst.Dev:
		err = fmt.Errorf("%w: %s is on another file system", ErrRefused, path)
	case st.Nlink != 1:
		err = fmt.Errorf("%w: %s has more than one name", ErrRefused, path)
	case st.Uid != rst.Uid && st.Uid != 0:
		err = fmt.Errorf("%w: %s belongs to another user than its folder", ErrRefused, path)
	default:
		err = unix.SetNonblock(fd, false)
	}
	if err != nil {
		unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

// openRoot opens the folder root: the directory above it (reached as the
// config names it) must be root's or this process's user's and writable by
// nobody else, and root itself is not a link, so whoever owns the folder
// cannot put another folder (the agent's own) in its place.
func openRoot(root string) (int, error) {
	root = filepath.Clean(root)
	parent, base := filepath.Dir(root), filepath.Base(root)
	if !filepath.IsAbs(root) || parent == root {
		return -1, fmt.Errorf("%w: %s is not a folder below another", ErrRefused, root)
	}
	pfd, err := unix.Open(parent, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, &os.PathError{Op: "open", Path: parent, Err: err}
	}
	defer unix.Close(pfd)
	var pst unix.Stat_t
	if err := unix.Fstat(pfd, &pst); err != nil {
		return -1, err
	}
	if (pst.Uid != 0 && int(pst.Uid) != os.Geteuid()) || pst.Mode&0o022 != 0 {
		return -1, fmt.Errorf("%w: %s: the folder above it may be changed by another user (uid %d, mode %o)", ErrRefused, root, pst.Uid, pst.Mode&0o7777)
	}
	rfd, err := unix.Openat(pfd, base, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
		return -1, fmt.Errorf("%w: %s is a link or not a folder", ErrRefused, root)
	}
	if err != nil {
		return -1, &os.PathError{Op: "open", Path: root, Err: err}
	}
	return rfd, nil
}

// walkBelow opens name below the directory dfd one component at a time,
// none of them followed when it is a link.
func walkBelow(dfd int, name string) (int, error) {
	parts := strings.Split(name, "/")
	dir, err := unix.Dup(dfd)
	if err != nil {
		return -1, err
	}
	for _, c := range parts[:len(parts)-1] {
		next, err := unix.Openat(dir, c, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(dir)
		if err != nil {
			return -1, err
		}
		dir = next
	}
	defer unix.Close(dir)
	// non-blocking: a FIFO in its place does not hold the import
	return unix.Openat(dir, parts[len(parts)-1], unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
}

// openSidecar opens a file next to a source as the source is opened; one read
// by its path is not followed when it is a link, and a FIFO does not hold the
// import.
func (p *Pipeline) openSidecar(path string, pinned bool) (*os.File, error) {
	if f, err := p.pin(path, pinned); err != nil || f != nil {
		return f, err
	}
	return os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}
