package buffer

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// TestEnd: after End a reader gets what is there and then ErrClosed at once,
// not after its idle time; nothing more is taken.
func TestEnd(t *testing.T) {
	b := New(time.Minute, 1<<20)
	p := make([]byte, ts.PacketSize)
	p[0] = ts.SyncByte
	b.Append(p, true)
	b.Append(p, false)
	b.Flush()
	r, _ := b.NewReader()
	late, _ := b.NewReader()
	dst := make([]byte, 64*ts.PacketSize)
	if n, err := r.Read(context.Background(), dst, time.Second); err != nil || n != 2*ts.PacketSize {
		t.Fatal(n, err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := r.Read(context.Background(), dst, 10*time.Second)
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	b.End()
	b.Append(p, false)
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a waiting reader was not told")
	}
	if n, err := late.Read(context.Background(), dst, time.Second); err != nil || n != 2*ts.PacketSize {
		t.Fatalf("a reader behind got %d bytes, %v", n, err)
	}
	if _, err := late.Read(context.Background(), dst, time.Second); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

// TestWake: a single packet reaches a waiting reader now.
func TestWake(t *testing.T) {
	b := New(time.Minute, 1<<20)
	p := make([]byte, ts.PacketSize)
	p[0] = ts.SyncByte
	b.Append(p, true)
	b.Wake()
	r, _ := b.NewReader()
	dst := make([]byte, 64*ts.PacketSize)
	_, _ = r.Read(context.Background(), dst, time.Second)
	got := make(chan error, 1)
	go func() {
		_, err := r.Read(context.Background(), dst, 5*time.Second)
		got <- err
	}()
	time.Sleep(20 * time.Millisecond)
	b.Append(p, false)
	t0 := time.Now()
	b.Wake()
	if err := <-got; err != nil || time.Since(t0) > time.Second {
		t.Fatal(err, time.Since(t0))
	}
}
