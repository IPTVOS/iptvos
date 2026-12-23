package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// safeMkdir makes the directory dir (absolute) as root runs storage-setup:
// missing parents get 0755 and stay root's, a missing dir itself gets 0750
// and goes to uid:gid (when uid >= 0); a dir that is there is left as it is.
//
// The service user owns some of the directories on the way (the state
// directory, a storage root): a link planted there must not lead root
// elsewhere. The walk goes from / one directory handle at a time, so no
// name is looked up twice; a link is followed only in a directory that root
// owns and nobody else may write to (one an operator set up, e.g. /srv to a
// data disk), anywhere else it is refused. The new dir is given away by its
// handle (no chown by name).
func safeMkdir(dir string, uid, gid int) error {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" {
		return fmt.Errorf("%s: not a clean absolute path", dir)
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	parts := strings.Split(dir[1:], "/")
	for i, name := range parts {
		last := i == len(parts)-1
		next, err := openDir(fd, name)
		if errors.Is(err, unix.ENOENT) {
			mode := uint32(0o755)
			if last {
				mode = 0o750
			}
			merr := unix.Mkdirat(fd, name, mode)
			if merr != nil && !errors.Is(merr, unix.EEXIST) {
				unix.Close(fd)
				return fmt.Errorf("%s: %w", dir, merr)
			}
			if merr == nil && last && uid >= 0 {
				// made here: given away by its handle, never by name
				err := giveAway(fd, name, uid, gid)
				unix.Close(fd)
				if err != nil {
					return fmt.Errorf("%s: %w", dir, err)
				}
				return nil
			}
			next, err = openDir(fd, name)
		}
		unix.Close(fd)
		if err != nil {
			if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, errUntrustedLink) {
				return fmt.Errorf("%s is a link or not a directory: refused", filepath.Join(append([]string{"/"}, parts[:i+1]...)...))
			}
			return fmt.Errorf("%s: %w", dir, err)
		}
		fd = next
	}
	unix.Close(fd)
	return nil
}

func giveAway(parent int, name string, uid, gid int) error {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return unix.Fchown(fd, uid, gid)
}

var errUntrustedLink = errors.New("a link in a directory others may write to")

// openDir opens the directory name in the directory parent: a link is
// followed only when parent is root's and nobody else may write to it.
func openDir(parent int, name string) (int, error) {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err == nil || !(errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR)) {
		return fd, err
	}
	var st unix.Stat_t
	if err := unix.Fstatat(parent, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return -1, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFLNK {
		return -1, unix.ENOTDIR
	}
	var pst unix.Stat_t
	if err := unix.Fstat(parent, &pst); err != nil {
		return -1, err
	}
	if pst.Uid != 0 || pst.Mode&0o022 != 0 {
		return -1, errUntrustedLink
	}
	return unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
}
