package ingest

import (
	"errors"

	"golang.org/x/sys/unix"
)

// useOpenat2: tests turn it off to try the walk.
var useOpenat2 = true

// openBelow resolves name below dfd in the kernel (openat2): no link, no
// "..", no mount point; a kernel without openat2 (before 5.6, or a seccomp
// filter that refuses it) walks the components itself.
func openBelow(dfd int, name string) (int, error) {
	if !useOpenat2 {
		return walkBelow(dfd, name)
	}
	how := &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV}
	for range 8 {
		fd, err := unix.Openat2(dfd, name, how)
		switch {
		case errors.Is(err, unix.EAGAIN): // a rename meanwhile: the kernel asks to try again
			continue
		case errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EPERM):
			return walkBelow(dfd, name)
		}
		return fd, err
	}
	return -1, unix.EAGAIN
}
