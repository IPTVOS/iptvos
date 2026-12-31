package backup

import (
	"bytes"
	"errors"
	"testing"
)

// TestRoomWriter: a backup stops while the disk still has its reserve, and
// one with enough room is written whole.
func TestRoomWriter(t *testing.T) {
	chunk := make([]byte, 1<<20)
	free := int64(diskReserve + 40<<20)
	var got bytes.Buffer
	w := &roomWriter{w: &got, free: func() (int64, bool) { return free, true }}
	var err error
	n := 0
	for ; n < 200 && err == nil; n++ {
		_, err = w.Write(chunk)
		free -= int64(len(chunk))
	}
	if !errors.Is(err, ErrNoRoom) {
		t.Fatalf("after %d MB: %v", n, err)
	}
	if free < diskReserve-roomEvery {
		t.Fatalf("only %d MB were left free", free>>20)
	}
	free = diskReserve - 1
	if _, err := (&roomWriter{w: &got, free: func() (int64, bool) { return free, true }}).Write(chunk); !errors.Is(err, ErrNoRoom) {
		t.Fatalf("no room from the start: %v", err)
	}
	got.Reset()
	w = &roomWriter{w: &got, free: func() (int64, bool) { return 0, false }} // not known: written
	if _, err := w.Write(chunk); err != nil || got.Len() != len(chunk) {
		t.Fatalf("free space not known: %d bytes, %v", got.Len(), err)
	}
	if n, ok := freeBytes(t.TempDir()); !ok || n <= 0 {
		t.Fatalf("freeBytes: %d %v", n, ok)
	}
}
