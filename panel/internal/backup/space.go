package backup

import (
	"errors"
	"io"
	"syscall"
)

const (
	diskReserve = 1 << 30  // bytes a backup leaves free: the database is on the same disk and stops without room
	roomEvery   = 16 << 20 // the free space is looked at every so many bytes
)

// ErrNoRoom: the backup stopped before it filled the disk.
var ErrNoRoom = errors.New("the disk has less than 1 GB free: delete old backups or enlarge the disk")

// roomWriter writes to w while its disk has more than diskReserve free.
type roomWriter struct {
	w    io.Writer
	free func() (int64, bool) // false: not known
	left int                  // bytes until the next look
}

func (r *roomWriter) Write(b []byte) (int, error) {
	if r.left -= len(b); r.left < 0 {
		if n, ok := r.free(); ok && n < diskReserve {
			return 0, ErrNoRoom
		}
		r.left = roomEvery
	}
	return r.w.Write(b)
}

// freeBytes is what is free on dir's disk.
func freeBytes(dir string) (int64, bool) {
	var fs syscall.Statfs_t
	if syscall.Statfs(dir, &fs) != nil || fs.Blocks == 0 {
		return 0, false
	}
	return int64(fs.Bavail) * int64(fs.Bsize), true
}
