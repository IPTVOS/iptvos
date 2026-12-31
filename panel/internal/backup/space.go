package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

// A backup leaves room for the database, which usually shares its disk and
// stops without room: as much as the database holds, within these limits (as
// the dump before an update, deploy/panel/iptvos).
const (
	reserveMin = 256 << 20
	reserveMax = 1 << 30
	roomEvery  = 16 << 20 // the free space is looked at every so many bytes
)

// ErrNoRoom: the backup stopped before it filled the disk.
var ErrNoRoom = errors.New("no space left for a backup")

// roomWriter writes to w while dir's disk has more than reserve free.
type roomWriter struct {
	w       io.Writer
	dir     string
	reserve int64
	free    func() (int64, bool) // false: not known
	left    int                  // bytes until the next look
}

func (r *roomWriter) Write(b []byte) (int, error) {
	if r.left -= len(b); r.left < 0 {
		if n, ok := r.free(); ok && n < r.reserve {
			return 0, fmt.Errorf("%w in %s: %d MB are free on its disk and %d MB stay free – delete old backups or enlarge the disk", ErrNoRoom, r.dir, n>>20, r.reserve>>20)
		}
		r.left = roomEvery
	}
	return r.w.Write(b)
}

// room is w for a backup: it stops before the disk is full. Without room the
// oldest automatic backups go first.
func (s *Service) room(ctx context.Context, w io.Writer) io.Writer {
	free := func() (int64, bool) { return freeBytes(s.dir) }
	size, dir := s.database(ctx)
	reserve := reserveFor(size, sameDisk(s.dir, dir))
	s.makeRoom(reserve, free)
	return &roomWriter{w: w, dir: s.dir, reserve: reserve, free: free}
}

// database is the database's size and its folder (0 and "": not known).
func (s *Service) database(ctx context.Context) (size int64, dir string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, err := pgx.Connect(ctx, s.src.DatabaseURL)
	if err != nil {
		return 0, ""
	}
	defer c.Close(ctx)
	if c.QueryRow(ctx, `SELECT pg_database_size(current_database()), coalesce((SELECT setting FROM pg_settings WHERE name = 'data_directory'), '')`).Scan(&size, &dir) != nil {
		return 0, ""
	}
	return size, dir
}

// reserveFor is what stays free: size is the database's (0: not known), same
// that it shares the disk.
func reserveFor(size int64, same bool) int64 {
	switch {
	case !same:
		return reserveMin
	case size <= 0:
		return reserveMax
	}
	return min(max(size, reserveMin), reserveMax)
}

// sameDisk tells whether two folders are on one disk (also when it is not known).
func sameDisk(a, b string) bool {
	var x, y syscall.Stat_t
	return syscall.Stat(a, &x) != nil || syscall.Stat(b, &y) != nil || x.Dev == y.Dev
}

// makeRoom deletes the oldest automatic backups until the next one fits (it
// takes about what the newest does) with reserve left. The newest stays, and
// all of them when even that is not enough.
func (s *Service) makeRoom(reserve int64, free func() (int64, bool)) {
	files, err := s.List()
	n, ok := free()
	if err != nil || !ok || len(files) == 0 {
		return
	}
	need := reserve + files[0].Size
	var old []File // newest first, without the newest
	var sum int64
	seen := false
	for _, f := range files {
		if !f.Auto {
			continue
		}
		if seen {
			old = append(old, f)
			sum += f.Size
		}
		seen = true
	}
	if n+sum < need {
		return
	}
	for i := len(old) - 1; i >= 0 && ok && n < need; i-- {
		if os.Remove(filepath.Join(s.dir, old[i].Name)) == nil {
			s.log.Info("log.backup_pruned", "name", old[i].Name)
		}
		n, ok = free()
	}
}

// freeBytes is what is free on dir's disk.
func freeBytes(dir string) (int64, bool) {
	var fs syscall.Statfs_t
	if syscall.Statfs(dir, &fs) != nil || fs.Blocks == 0 {
		return 0, false
	}
	return int64(fs.Bavail) * int64(fs.Bsize), true
}
