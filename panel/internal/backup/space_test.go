package backup

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRoomWriter: a backup stops while the disk still has its reserve, and
// one with enough room is written whole.
func TestRoomWriter(t *testing.T) {
	const reserve = int64(300 << 20)
	chunk := make([]byte, 1<<20)
	free := reserve + 40<<20
	var got bytes.Buffer
	w := &roomWriter{w: &got, reserve: reserve, dir: "/data/backups", free: func() (int64, bool) { return free, true }}
	var err error
	n := 0
	for ; n < 200 && err == nil; n++ {
		_, err = w.Write(chunk)
		free -= int64(len(chunk))
	}
	if !errors.Is(err, ErrNoRoom) || !strings.Contains(err.Error(), "/data/backups") || !strings.Contains(err.Error(), "300 MB") {
		t.Fatalf("after %d MB: %v", n, err)
	}
	if free < reserve-roomEvery {
		t.Fatalf("only %d MB were left free", free>>20)
	}
	free = reserve - 1
	if _, err := (&roomWriter{w: &got, reserve: reserve, free: func() (int64, bool) { return free, true }}).Write(chunk); !errors.Is(err, ErrNoRoom) {
		t.Fatalf("no room from the start: %v", err)
	}
	got.Reset()
	w = &roomWriter{w: &got, reserve: reserve, free: func() (int64, bool) { return 0, false }} // not known: written
	if _, err := w.Write(chunk); err != nil || got.Len() != len(chunk) {
		t.Fatalf("free space not known: %d bytes, %v", got.Len(), err)
	}
	if n, ok := freeBytes(t.TempDir()); !ok || n <= 0 {
		t.Fatalf("freeBytes: %d %v", n, ok)
	}
}

// TestReserve: what stays free goes by the size of the database, within
// limits, and is the least when the backups have a disk of their own.
func TestReserve(t *testing.T) {
	for _, c := range []struct {
		db   int64
		same bool
		want int64
	}{{10 << 20, true, reserveMin}, {600 << 20, true, 600 << 20}, {50 << 30, true, reserveMax}, {0, true, reserveMax}, {50 << 30, false, reserveMin}} {
		if got := reserveFor(c.db, c.same); got != c.want {
			t.Errorf("reserveFor(%d MB, %v) = %d MB, want %d MB", c.db>>20, c.same, got>>20, c.want>>20)
		}
	}
	d := t.TempDir()
	if !sameDisk(d, filepath.Dir(d)) || !sameDisk(d, filepath.Join(d, "missing")) || !sameDisk(d, "") {
		t.Error("the same disk, or one that is not known, is not taken for the same")
	}
}

// TestMakeRoom: without room the oldest automatic backups go, as few as are
// needed, never the newest and never one made by hand; none goes when even
// that is not enough.
func TestMakeRoom(t *testing.T) {
	const mb = 1 << 20
	for _, c := range []struct {
		name  string
		total int64 // MB free without any backup
		want  string
	}{
		{"enough room", 256 + 5, "1 2 3 m"},
		{"one goes", 256 + 4, "2 3 m"}, // the 4 files are 1 MB each, 256 + the next one's are needed
		{"two go", 256 + 3, "3 m"},
		{"not enough whatever goes", 256 + 2, "1 2 3 m"},
	} {
		s, _ := newTestService(t)
		names := map[string]string{"1": "iptvos-20260101-030000-auto", "2": "iptvos-20260102-030000-auto", "3": "iptvos-20260103-030000-auto", "m": "iptvos-20260101-010000-manual"}
		for _, n := range names {
			if err := os.WriteFile(filepath.Join(s.dir, n+ext), make([]byte, mb), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		s.makeRoom(reserveMin, func() (int64, bool) {
			files, _ := s.List()
			return (c.total - int64(len(files))) * mb, true
		})
		var left []string
		for _, k := range []string{"1", "2", "3", "m"} {
			if _, err := os.Stat(filepath.Join(s.dir, names[k]+ext)); err == nil {
				left = append(left, k)
			}
		}
		if got := strings.Join(left, " "); got != c.want {
			t.Errorf("%s: %q stay, want %q", c.name, got, c.want)
		}
	}
}
