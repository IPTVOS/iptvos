package buffer

import (
	"context"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// A reader that reads nothing falls behind by the time that passes; one that
// read everything is not behind.
func TestBehind(t *testing.T) {
	g := newLagRig(t, 30*time.Second, 64<<20, NewSpare(64<<20))
	g.run(4 * time.Second)
	r := g.reader() // at the newest start point: 2 s of the 4 s are still to come for it
	defer r.Hold()()
	if d := r.Behind(); d < 1900*time.Millisecond || d > 2100*time.Millisecond {
		t.Fatalf("behind at the newest start point = %v, want about 2 s", d)
	}
	g.run(5 * time.Second) // it reads nothing
	if d := r.Behind(); d < 6900*time.Millisecond || d > 7100*time.Millisecond {
		t.Fatalf("behind after 5 s without a read = %v, want about 7 s", d)
	}
	dst := make([]byte, 64*ts.PacketSize)
	for r.seq < g.b.next {
		if _, err := r.Read(context.Background(), dst, time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if d := r.Behind(); d != 0 {
		t.Fatalf("behind after reading everything = %v, want 0", d)
	}
	g.run(500 * time.Millisecond) // half a second inside a GOP: estimated between the start point and now
	if d := r.Behind(); d < 400*time.Millisecond || d > 600*time.Millisecond {
		t.Fatalf("behind inside a GOP = %v, want about 0.5 s", d)
	}
}
