package buffer

import (
	"context"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// lagRig is a channel with a packet every 10 ms and a GOP of 2 s.
type lagRig struct {
	t   *testing.T
	c   *clock
	b   *Buffer
	seq int
}

func newLagRig(t *testing.T, lag time.Duration, maxBytes int, spare *Spare) *lagRig {
	g := &lagRig{t: t, c: &clock{t: time.Unix(1000, 0)}, b: New(time.Second, maxBytes)}
	g.b.now = g.c.now
	g.b.Lag(lag, spare)
	return g
}

func (g *lagRig) run(d time.Duration) {
	for range int(d / (10 * time.Millisecond)) {
		g.b.Append(pkt(g.seq), g.seq%200 == 0)
		g.seq++
		g.c.t = g.c.t.Add(10 * time.Millisecond)
	}
	g.b.Flush()
}

func (g *lagRig) reader() *Reader {
	r, ok := g.b.NewReader()
	if !ok {
		g.t.Fatal("no start point")
	}
	return r
}

// drain reads r to the live end and returns the first packet it got.
func (g *lagRig) drain(r *Reader) int {
	first, dst := -1, make([]byte, ts.PacketSize)
	for r.seq < g.b.next {
		if _, err := r.Read(context.Background(), dst, time.Second); err != nil {
			g.t.Fatal(err)
		}
		if first < 0 {
			first = seqOf(dst)
		}
	}
	return first
}

func TestLagKeepsAPausedReadersPlace(t *testing.T) {
	for _, c := range []struct {
		pause time.Duration
		lag   time.Duration
		hold  bool
		skips int
	}{
		{2 * time.Second, 12 * time.Second, true, 0},
		{6 * time.Second, 12 * time.Second, true, 0},
		{9 * time.Second, 12 * time.Second, true, 0},
		{20 * time.Second, 12 * time.Second, true, 1}, // too far behind: the newest picture
		{6 * time.Second, 12 * time.Second, false, 1}, // it does not hold its place
		{6 * time.Second, -1, true, 1},                // switched off
	} {
		g := newLagRig(t, c.lag, 1<<30, nil)
		g.run(5 * time.Second)
		r := g.reader()
		if c.hold {
			defer r.Hold()()
		}
		g.drain(r)
		at := g.seq
		g.run(c.pause)
		first := g.drain(r)
		if r.Skips != c.skips || (first == at) != (c.skips == 0) {
			t.Errorf("%v pause, lag %v, hold %v: goes on at %d, was at %d, %d skips", c.pause, c.lag, c.hold, first, at, r.Skips)
		}
		for range 40 { // it keeps up again
			g.run(100 * time.Millisecond)
			g.drain(r)
		}
		if g.b.Held() != 0 || g.b.next-g.b.first > 300 {
			t.Errorf("%v pause: %d bytes and %d packets still held", c.pause, g.b.Held(), g.b.next-g.b.first)
		}
	}
}

func TestLagCostsNothingWhileAllKeepUp(t *testing.T) {
	spare := NewSpare(1 << 20)
	with, without := newLagRig(t, 12*time.Second, 1<<30, spare), newLagRig(t, -1, 1<<30, nil)
	with.run(3 * time.Second)
	without.run(3 * time.Second)
	a, b := with.reader(), without.reader()
	defer a.Hold()()
	for range 200 {
		with.run(100 * time.Millisecond)
		without.run(100 * time.Millisecond)
		with.drain(a)
		without.drain(b)
		if spare.Used() != 0 || with.b.first != without.b.first {
			t.Fatalf("holds %d, from packet %d, without %d", spare.Used(), with.b.first, without.b.first)
		}
	}
}

func TestLagLimits(t *testing.T) {
	// room for one GOP beside the usual ones, shared by two channels
	spare := NewSpare(250 * ts.PacketSize)
	x, y := newLagRig(t, 12*time.Second, 1<<30, spare), newLagRig(t, 12*time.Second, 1<<30, spare)
	var rel []func()
	for _, g := range []*lagRig{x, y} {
		g.run(4 * time.Second)
		r := g.reader()
		g.drain(r)
		rel = append(rel, r.Hold())
	}
	for range 10 {
		x.run(time.Second)
		y.run(time.Second)
		if spare.Used() > 250*ts.PacketSize || spare.Used() != int64(x.b.Held()+y.b.Held()) {
			t.Fatalf("used %d, held %d and %d", spare.Used(), x.b.Held(), y.b.Held())
		}
	}
	rel[0]() // at once, without another packet
	if x.b.Held() != 0 {
		t.Errorf("a reader that left still holds %d", x.b.Held())
	}
	y.b.Close()
	if spare.Used() != 0 {
		t.Errorf("a closed buffer still uses %d", spare.Used())
	}

	// the byte limit of the channel stays
	g := newLagRig(t, 12*time.Second, 500*ts.PacketSize, nil)
	g.run(4 * time.Second)
	r := g.reader()
	defer r.Hold()()
	for range 10 {
		g.run(time.Second)
		if n := g.b.next - g.b.first; n > 500 {
			t.Fatalf("%d packets held, limit 500", n)
		}
	}
}
