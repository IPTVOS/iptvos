package buffer

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// preRig is a channel with a packet every 10 ms and a keyframe every gop.
type preRig struct {
	t   *testing.T
	c   *clock
	b   *Buffer
	gop int // packets
	seq int
}

func newPreRig(t *testing.T, pre, gop time.Duration, maxBytes int) *preRig {
	g := &preRig{t: t, c: &clock{t: time.Unix(1000, 0)}, b: New(time.Second, maxBytes), gop: int(gop / (10 * time.Millisecond))}
	g.b.now = g.c.now
	g.b.Prebuffer(pre)
	return g
}

func (g *preRig) run(d time.Duration) {
	for range int(d / (10 * time.Millisecond)) {
		g.b.Append(pkt(g.seq), g.seq%g.gop == 0)
		g.seq++
		g.c.t = g.c.t.Add(10 * time.Millisecond)
	}
}

// behind is how far behind live a new reader begins, in packets (10 ms each).
func (g *preRig) behind(d time.Duration) int {
	r, ok := g.b.NewReaderBehind(d)
	if !ok {
		g.t.Fatal("no start point")
	}
	if r.seq < g.b.first {
		g.t.Fatalf("begins at %d, the buffer holds from %d", r.seq, g.b.first)
	}
	return g.seq - int(r.seq)
}

// A new viewer of a running channel begins at the newest keyframe that is at
// least the start buffer old, whenever it comes; the buffer holds no more
// than that.
func TestReaderBehind(t *testing.T) {
	g := newPreRig(t, 3*time.Second, 2*time.Second, 1<<30)
	g.run(20 * time.Second)
	for range 400 { // every phase of two GOPs
		g.run(10 * time.Millisecond)
		if n := g.behind(3 * time.Second); n < 300 || n >= 500 {
			t.Fatalf("begins %d packets behind, want 3 s to under 5 s", n)
		}
		if held := g.b.next - g.b.first; held > 500+PagePackets {
			t.Fatalf("holds %d packets for a start buffer of 3 s and a GOP of 2 s", held)
		}
	}
	if n, _ := g.b.NewReader(); g.seq-int(n.seq) > 200 {
		t.Fatal("an ordinary reader (a relay, a recorder) begins behind the newest start point")
	}
}

// A channel that started just now gives what it has: the first keyframe.
func TestReaderBehindNeverWaits(t *testing.T) {
	g := newPreRig(t, 3*time.Second, 2*time.Second, 1<<30)
	g.run(10 * time.Millisecond)
	if n := g.behind(3 * time.Second); n != 1 {
		t.Fatalf("the first viewer of a cold channel begins %d packets back, want its first keyframe", n)
	}
	g.run(2500 * time.Millisecond)
	if n := g.behind(3 * time.Second); n != 251 {
		t.Fatalf("2.5 s after the start a viewer begins %d packets back, want all there is (251)", n)
	}
}

// Without Prebuffer nothing more is kept than before, and a reader that
// asks gets what is there.
func TestReaderBehindWithoutPrebuffer(t *testing.T) {
	with, without := newPreRig(t, 0, 2*time.Second, 1<<30), New(time.Second, 1<<30)
	without.now = with.c.now
	for i := range 2000 {
		without.Append(pkt(i), i%200 == 0)
		with.run(10 * time.Millisecond)
		if with.b.first != without.first {
			t.Fatalf("holds from %d, a buffer without the setting from %d", with.b.first, without.first)
		}
	}
	if n := with.behind(3 * time.Second); n > 300 {
		t.Fatalf("begins %d packets behind although nothing is kept for it", n)
	}
}

// The channel's byte limit stays: what does not fit is less, never a skip.
func TestReaderBehindWithinTheLimit(t *testing.T) {
	g := newPreRig(t, 8*time.Second, 2*time.Second, 500*ts.PacketSize)
	g.run(30 * time.Second)
	for range 400 {
		g.run(10 * time.Millisecond)
		if held := g.b.next - g.b.first; held > 500 {
			t.Fatalf("%d packets held, limit 500", held)
		}
		if n := g.behind(8 * time.Second); n > 500 {
			t.Fatalf("begins %d packets behind, the limit is 500", n)
		}
	}
}

// Keyframes that are far apart: the viewer is not put further behind than
// twice the start buffer (5 s at least); it then begins at the newest one.
func TestReaderBehindRareKeyframes(t *testing.T) {
	g := newPreRig(t, 3*time.Second, 10*time.Second, 1<<30)
	g.run(40 * time.Second)
	for range 1000 {
		g.run(10 * time.Millisecond)
		if n := g.behind(3 * time.Second); n > 1000 {
			t.Fatalf("begins %d packets behind with a keyframe every 10 s", n)
		}
	}
	g = newPreRig(t, 2*time.Second, 4500*time.Millisecond, 1<<30)
	g.run(9*time.Second + 500*time.Millisecond) // keyframes 5 s and 0.5 s old
	if n := g.behind(2 * time.Second); n != 500 {
		t.Fatalf("begins %d packets behind, want the keyframe 5 s back as without the setting", n)
	}
}

// Never before a joint: what was before it is another source's picture.
func TestReaderBehindStopsAtAJoint(t *testing.T) {
	g := newPreRig(t, 3*time.Second, 2*time.Second, 1<<30)
	g.run(10 * time.Second)
	g.b.MarkJoint()
	g.run(2500 * time.Millisecond) // the joint's start point is 2.5 s old, one more 0.5 s
	if n := g.behind(3 * time.Second); n != 250 {
		t.Fatalf("begins %d packets behind, want the joint (250)", n)
	}
}

// A player that connects twice (a probe first, then the play) is as far
// behind live the second time as the first: the delay does not add up.
func TestReaderBehindTwice(t *testing.T) {
	g := newPreRig(t, 3*time.Second, 2*time.Second, 1<<30)
	g.run(20 * time.Second)
	for range 50 {
		first, _ := g.b.NewReaderBehind(3 * time.Second)
		g.run(700 * time.Millisecond)
		second, _ := g.b.NewReaderBehind(3 * time.Second)
		if second.seq < first.seq {
			t.Fatalf("the second start is at %d, before the first at %d", second.seq, first.seq)
		}
		if n := g.seq - int(second.seq); n >= 500 {
			t.Fatalf("the second start is %d packets behind", n)
		}
		if held := g.b.next - g.b.first; held > 500+PagePackets {
			t.Fatalf("%d packets held after repeated starts", held)
		}
	}
}

// A viewer that takes its start buffer slowly keeps its place like any
// viewer that is behind (Lag), and costs nothing once it caught up.
func TestReaderBehindSlowClient(t *testing.T) {
	spare := NewSpare(1 << 30)
	g := newPreRig(t, 3*time.Second, 2*time.Second, 1<<30)
	g.b.Lag(12*time.Second, spare)
	g.run(20 * time.Second)
	r, _ := g.b.NewReaderBehind(3 * time.Second)
	defer r.Hold()()
	from := r.seq
	g.run(6 * time.Second) // it read nothing yet
	if r.seq != from || g.b.first > from {
		t.Fatalf("its place is gone: the buffer holds from %d, it is at %d", g.b.first, from)
	}
	lr := &lagRig{t: t, c: g.c, b: g.b}
	if first := lr.drain(r); first != int(from) || r.Skips != 0 {
		t.Fatalf("first packet %d, want %d; skips %d", first, from, r.Skips)
	}
	g.run(3 * time.Second)
	lr.drain(r)
	g.run(100 * time.Millisecond)
	if spare.Used() != 0 {
		t.Fatalf("a viewer that caught up still holds %d bytes", spare.Used())
	}
}

// The setting follows while the channel runs: off gives the memory back.
func TestPrebufferChanges(t *testing.T) {
	g := newPreRig(t, 5*time.Second, 2*time.Second, 1<<30)
	g.run(20 * time.Second)
	if held := g.b.next - g.b.first; held < 500 {
		t.Fatalf("%d packets held with a start buffer of 5 s", held)
	}
	g.b.Prebuffer(0)
	g.run(10 * time.Millisecond)
	if held := g.b.next - g.b.first; held > 400 {
		t.Fatalf("%d packets still held after it was switched off", held)
	}
}

// A viewer that begins some seconds behind live has the whole Lag on top of
// them: on a line half as fast again as the channel it keeps its place.
func TestReaderBehindOnASlowLine(t *testing.T) {
	const d, gop = 8 * time.Second, 4 * time.Second
	for phase := range 20 {
		g := newPreRig(t, d, gop, 1<<30)
		g.b.Lag(12*time.Second, NewSpare(1<<30))
		g.run(40*time.Second + time.Duration(phase)*gop/20)
		r, _ := g.b.NewReaderBehind(d)
		done := r.Hold()
		dst := make([]byte, ts.PacketSize)
		for i := range 2000 { // 20 s; three packets in the time the channel gives two
			g.run(10 * time.Millisecond)
			for range 1 + i%2 {
				if _, err := r.Read(context.Background(), dst, time.Microsecond); err != nil && !errors.Is(err, ErrIdle) {
					t.Fatal(err)
				}
			}
		}
		if r.Skips > 0 {
			t.Fatalf("phase %d: jumped to live", phase)
		}
		done()
	}
}
