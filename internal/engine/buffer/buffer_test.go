package buffer

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

func pkt(seq int) []byte {
	p := make([]byte, ts.PacketSize)
	p[0] = ts.SyncByte
	p[4], p[5], p[6], p[7] = byte(seq>>24), byte(seq>>16), byte(seq>>8), byte(seq)
	return p
}

func seqOf(p []byte) int { return int(p[4])<<24 | int(p[5])<<16 | int(p[6])<<8 | int(p[7]) }

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestReaderStartsAtNewestStart(t *testing.T) {
	b := New(time.Second, 1<<30)
	if _, ok := b.NewReader(); ok {
		t.Fatal("reader before any start point")
	}
	for i := 0; i < 1000; i++ {
		b.Append(pkt(i), i%300 == 0)
	}
	b.Flush()
	r, ok := b.NewReader()
	if !ok {
		t.Fatal("no reader")
	}
	dst := make([]byte, 50*ts.PacketSize)
	n, err := r.Read(context.Background(), dst, time.Second)
	if err != nil || n != len(dst) {
		t.Fatalf("read %d %v", n, err)
	}
	if got := seqOf(dst); got != 900 {
		t.Fatalf("first packet %d, want 900 (the newest start)", got)
	}
	for i := 1; i < n/ts.PacketSize; i++ {
		if seqOf(dst[i*ts.PacketSize:]) != 900+i {
			t.Fatalf("packet %d out of order", i)
		}
	}
}

func TestMemoryStaysBoundedAndSlowReaderSkips(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	b := New(time.Second, 1<<30)
	b.now = c.now
	r := (*Reader)(nil)
	for i := 0; i < 100_000; i++ {
		if i%250 == 0 {
			c.t = c.t.Add(time.Second + time.Millisecond) // a 2 s GOP: the one before leaves after 1 s
		}
		b.Append(pkt(i), i%500 == 0)
		if i == 600 {
			r, _ = b.NewReader()
		}
	}
	if max := 4 * pageBytes; b.Bytes() > max {
		t.Fatalf("buffer holds %d bytes, want at most %d", b.Bytes(), max)
	}
	dst := make([]byte, 10*ts.PacketSize)
	if _, err := r.Read(context.Background(), dst, time.Second); err != nil {
		t.Fatal(err)
	}
	if r.Skips != 1 || seqOf(dst) != 99_500 {
		t.Fatalf("skips %d first %d: the slow reader must jump to the newest start", r.Skips, seqOf(dst))
	}
}

func TestPreviousGOPKeptForTheWindow(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	b := New(time.Second, 1<<30)
	b.now = c.now
	for i := 0; i < 600; i++ {
		b.Append(pkt(i), i == 0 || i == 400)
	}
	r := &Reader{b: b, seq: 100} // a reader still in the previous GOP
	dst := make([]byte, ts.PacketSize)
	if _, err := r.Read(context.Background(), dst, time.Second); err != nil || seqOf(dst) != 100 || r.Skips != 0 {
		t.Fatalf("within the window: seq %d skips %d err %v", seqOf(dst), r.Skips, err)
	}
	c.t = c.t.Add(2 * time.Second)
	b.Append(pkt(600), false)
	if _, err := r.Read(context.Background(), dst, time.Second); err != nil || r.Skips != 1 || seqOf(dst) != 400 {
		t.Fatalf("after the window: seq %d skips %d err %v", seqOf(dst), r.Skips, err)
	}
}

func TestReadWaitsIdleAndClose(t *testing.T) {
	b := New(time.Second, 1<<30)
	b.Append(pkt(0), true)
	b.Flush()
	r, _ := b.NewReader()
	dst := make([]byte, 4*ts.PacketSize)
	if n, _ := r.Read(context.Background(), dst, time.Second); n != ts.PacketSize {
		t.Fatalf("n=%d", n)
	}
	if _, err := r.Read(context.Background(), dst, 50*time.Millisecond); !errors.Is(err, ErrIdle) {
		t.Fatalf("err %v, want ErrIdle", err)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		b.Append(pkt(1), false)
		b.Flush()
	}()
	if n, err := r.Read(context.Background(), dst, time.Second); err != nil || seqOf(dst[:n]) != 1 {
		t.Fatalf("woken read: %d %v", n, err)
	}
	go func() { time.Sleep(20 * time.Millisecond); b.Close() }()
	if _, err := r.Read(context.Background(), dst, time.Second); !errors.Is(err, ErrClosed) {
		t.Fatalf("err %v, want ErrClosed", err)
	}
}

func TestHardCapWithoutNewKeyframes(t *testing.T) {
	b := New(time.Second, 1<<20)
	b.Append(pkt(0), true)
	for i := 1; i < 100_000; i++ { // one GOP that never ends: 18 MB
		b.Append(pkt(i), false)
	}
	if b.Bytes() > 1<<20+2*pageBytes {
		t.Fatalf("buffer holds %d bytes past its 1 MB cap", b.Bytes())
	}
	if b.HasStart() {
		t.Fatal("the dropped start point is still offered")
	}
	b.Append(pkt(100_000), true)
	if r, ok := b.NewReader(); !ok || r.seq != 100_000 {
		t.Fatal("a new start point is not readable")
	}
}

func TestReadMarkedStopsAtStartPoints(t *testing.T) {
	b := New(time.Minute, 1<<30)
	b.Append(pkt(0), true)
	for i := 1; i < 10; i++ {
		b.Append(pkt(i), false)
	}
	b.MarkJoint()
	b.Append(pkt(10), true)
	for i := 11; i < 15; i++ {
		b.Append(pkt(i), false)
	}
	b.Flush()
	r := &Reader{b: b, seq: 0}
	dst := make([]byte, 100*ts.PacketSize)
	check := func(first, want int, mark Mark) {
		t.Helper()
		n, m, err := r.ReadMarked(context.Background(), dst, time.Second)
		if m.Start == m.At.IsZero() {
			t.Fatalf("mark %+v", m)
		}
		m.At = time.Time{}
		if err != nil || n/ts.PacketSize != want || seqOf(dst) != first || m != mark {
			t.Fatalf("read from %d: %d packets, first %d, mark %+v, err %v", first, n/ts.PacketSize, seqOf(dst), m, err)
		}
	}
	check(0, 10, Mark{Start: true})
	check(10, 5, Mark{Start: true, Joint: true})
	b.Append(pkt(15), true)
	b.Append(pkt(16), false)
	b.Flush()
	check(15, 2, Mark{Start: true})
	b.Append(pkt(17), false)
	b.Flush()
	check(17, 1, Mark{})
}

// TestStartAt: a start point marked after its packet was appended (Direct
// Source); refused when the packet is gone or not after the newest start
// point; a pending joint goes with it. Without HoldUntilStart only a page
// is held before the first start point.
func TestStartAt(t *testing.T) {
	b := New(time.Second, 32<<20)
	b.HoldUntilStart()
	for i := 0; i < 1000; i++ {
		b.Append(pkt(i), false)
	}
	if b.StartAt(1000) || b.StartAt(-1) {
		t.Fatal("a packet not appended yet became a start point")
	}
	b.MarkJoint()
	if !b.StartAt(10) {
		t.Fatal("a held packet was refused")
	}
	if b.StartAt(10) || b.StartAt(5) {
		t.Fatal("a start point not after the newest one was taken")
	}
	r, ok := b.NewReader()
	if !ok {
		t.Fatal("no reader")
	}
	dst := make([]byte, ts.PacketSize)
	n, mark, err := r.ReadMarked(context.Background(), dst, time.Second)
	if err != nil || n != ts.PacketSize || seqOf(dst) != 10 || !mark.Start || !mark.Joint {
		t.Fatalf("read %d %+v %v seq %d", n, mark, err, seqOf(dst))
	}

	plain := New(time.Second, 1<<20)
	for i := 0; i < 1000; i++ {
		plain.Append(pkt(i), false)
	}
	if plain.StartAt(10) || !plain.StartAt(999) {
		t.Fatal("without HoldUntilStart only the last page is held")
	}
}

// TestEarlyReader: a player that starts gets the GOP before a start point
// that is younger than the window, and has the time to read it; not before a
// joint, and not once the newest GOP alone is long enough.
func TestEarlyReader(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	b := New(time.Second, 1<<30)
	b.now = c.now
	seq := 0
	gop := func(n int) { // n packets, 10 ms each
		for i := 0; i < n; i++ {
			b.Append(pkt(seq), i == 0)
			seq++
			c.t = c.t.Add(10 * time.Millisecond)
		}
	}
	if _, ok := b.NewEarlyReader(); ok {
		t.Fatal("reader before any start point")
	}
	gop(200)
	gop(50) // the newest start point (200) is 0.5 s old
	r, ok := b.NewEarlyReader()
	if !ok || r.seq != 0 {
		t.Fatalf("starts at %d, want 0", r.seq)
	}
	if n, _ := b.NewReader(); n.seq != 200 {
		t.Fatalf("an ordinary reader starts at %d, want 200", n.seq)
	}
	for i := 0; i < 300; i++ { // 3 s: the window is over, the reader's GOP is still there
		b.Append(pkt(seq), false)
		seq++
		c.t = c.t.Add(10 * time.Millisecond)
	}
	if late, _ := b.NewEarlyReader(); late.seq != 200 {
		t.Fatalf("3.5 s of the newest GOP are enough, got %d", late.seq)
	}
	dst := make([]byte, ts.PacketSize)
	if _, err := r.Read(context.Background(), dst, time.Second); err != nil || seqOf(dst) != 0 || r.Skips != 0 {
		t.Fatalf("the early reader lost its GOP: first %d, skips %d, %v", seqOf(dst), r.Skips, err)
	}
	c.t = c.t.Add(earlyCatch)
	gop(1)
	gop(150)
	if b.first < 200 {
		t.Fatalf("the GOP is kept for good: first %d", b.first)
	}
	b.MarkJoint()
	gop(10)
	if j, _ := b.NewEarlyReader(); j.seq != b.starts[len(b.starts)-1].seq {
		t.Fatalf("starts before a joint")
	}
}

// A client a little faster than the channel catches up without a skip, and the
// buffer then shrinks to what it held before.
func TestEarlyReaderSlowClient(t *testing.T) {
	for _, speed := range []float64{1.15, 1.3, 2} {
		c := &clock{t: time.Unix(1000, 0)}
		b := New(time.Second, 1<<30)
		b.now = c.now
		seq := 0
		tick := func() { // a packet every 10 ms, a GOP of 4 s
			b.Append(pkt(seq), seq%400 == 0)
			seq++
			c.t = c.t.Add(10 * time.Millisecond)
		}
		for seq < 1280 {
			tick()
		}
		r, ok := b.NewEarlyReader()
		if !ok || r.seq != 800 {
			t.Fatalf("starts at %d, want 800", r.seq)
		}
		dst, due := make([]byte, ts.PacketSize), 0.0
		for range 4500 {
			tick()
			for due += speed; due >= 1 && r.seq < b.next; due-- {
				if _, err := r.Read(context.Background(), dst, time.Second); err != nil {
					t.Fatal(err)
				}
			}
		}
		if r.Skips != 0 {
			t.Errorf("at %.2fx: %d skips", speed, r.Skips)
		}
		if held := b.next - b.first; held > 500 {
			t.Errorf("at %.2fx: %d packets are still held", speed, held)
		}
	}
}

// woken tells whether the readers waiting on w have been woken.
func woken(w <-chan struct{}) bool {
	select {
	case <-w:
		return true
	default:
		return false
	}
}

// Readers are woken for 64 KB or every 20 ms, not for every batch; the first
// start point wakes at once, and what a Flush left is not forgotten.
func TestFlushWakesInPieces(t *testing.T) {
	b := New(time.Second, 1<<30)
	w := b.Wait()
	b.Append(pkt(0), true)
	b.Flush()
	if !woken(w) {
		t.Fatal("the first start point did not wake those who wait for it")
	}
	r, _ := b.NewReader()
	dst := make([]byte, 1024*ts.PacketSize)
	if n, err := r.Read(context.Background(), dst, time.Second); err != nil || n != ts.PacketSize {
		t.Fatalf("a new reader read %d bytes: %v", n, err)
	}

	// small batches right after a wake: one wake later for all of them
	w = b.Wait()
	for i := 1; i <= 10; i++ {
		b.Append(pkt(i), false)
		b.Flush()
	}
	if woken(w) {
		t.Fatal("ten small batches within a millisecond woke the readers")
	}
	start := time.Now()
	n, err := r.Read(context.Background(), dst, time.Second)
	if err != nil || n != 10*ts.PacketSize {
		t.Fatalf("read %d bytes, want the ten packets at once: %v", n, err)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("what a Flush left came after %v", d)
	}

	// 64 KB are not held back
	w = b.Wait()
	for i := 0; i < wakeBytes/ts.PacketSize+1; i++ {
		b.Append(pkt(100+i), false)
	}
	b.Flush()
	if !woken(w) {
		t.Fatal("64 KB of new output did not wake the readers at once")
	}

	// after the time every Flush wakes, also without new output
	time.Sleep(wakeEvery + 5*time.Millisecond)
	w = b.Wait()
	b.Flush()
	if !woken(w) {
		t.Fatal("a Flush 25 ms after the last wake did not wake")
	}
	b.Close()
	b.Flush() // nothing to wake, nothing breaks
}

// A reader that waits several times uses one timer, and the idle time is
// that of each call.
func TestReadIdleEveryCall(t *testing.T) {
	b := New(time.Second, 1<<30)
	b.Append(pkt(0), true)
	r, _ := b.NewReader()
	dst := make([]byte, ts.PacketSize)
	if _, err := r.Read(context.Background(), dst, time.Second); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		start := time.Now()
		if _, err := r.Read(context.Background(), dst, 30*time.Millisecond); !errors.Is(err, ErrIdle) || time.Since(start) < 30*time.Millisecond {
			t.Fatalf("%v after %v, want idle after 30 ms", err, time.Since(start))
		}
	}
	b.Append(pkt(1), false)
	b.Flush()
	if n, err := r.Read(context.Background(), dst, time.Second); err != nil || n != ts.PacketSize || seqOf(dst) != 1 {
		t.Fatalf("after the idle reads: %d bytes, %v", n, err)
	}
}

// TestFirstReader: what was kept from the first packet on can be read from
// there, for its time and within its part of the limit.
func TestFirstReader(t *testing.T) {
	now := time.Now()
	fill := func(n int, d time.Duration) *Buffer {
		b := New(time.Second, 80*PagePackets*ts.PacketSize) // an eighth: 10 pages
		b.now = func() time.Time { return now }
		if d > 0 {
			b.KeepFirst(d)
		}
		if _, ok := b.NewFirstReader(); ok {
			t.Fatal("a reader without output")
		}
		for i := range n {
			b.Append(pkt(i), i%1000 == 500)
		}
		return b
	}
	first := func(b *Buffer) int64 {
		r, ok := b.NewFirstReader()
		if !ok {
			t.Fatal("no reader")
		}
		return r.seq
	}
	if got := first(fill(300, time.Second)); got != 0 { // no start point yet
		t.Fatalf("begins at %d", got)
	}
	if got := first(fill(2400, time.Second)); got != 0 {
		t.Fatalf("begins at %d", got)
	}
	if got := first(fill(5400, time.Second)); got == 0 { // beyond its part
		t.Fatal("the limit does not hold")
	}
	if got := first(fill(2400, 0)); got != 1500 {
		t.Fatalf("without KeepFirst it begins at %d", got)
	}
	b := fill(2400, time.Second)
	now = now.Add(2 * time.Second)
	b.Append(pkt(0), false)
	if got := first(b); got != 1500 {
		t.Fatalf("after its time it begins at %d", got)
	}
}

// Output whose wake is still to come (Flush) when a reader's time is over
// is read, not taken for silence: an upgrade reads a halted channel to its
// end this way, and the next process goes on after its last packet.
func TestReadIdleLooksOnceMore(t *testing.T) {
	b := New(time.Minute, 1<<20)
	defer b.Close()
	b.Append(pkt(0), true)
	rd, _ := b.NewReader()
	dst := make([]byte, 10*188)
	if n, err := rd.Read(context.Background(), dst, time.Second); n != 188 || err != nil {
		t.Fatal(n, err)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		b.Append(pkt(1), false) // and nobody is woken
	}()
	if n, err := rd.Read(context.Background(), dst, 100*time.Millisecond); n != 188 || err != nil {
		t.Errorf("%d bytes, %v; want the packet that is there", n, err)
	}
	if n, err := rd.Read(context.Background(), dst, 20*time.Millisecond); n != 0 || err != ErrIdle {
		t.Errorf("%d bytes, %v; want ErrIdle", n, err)
	}
}
