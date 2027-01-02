// Package buffer is a channel's output buffer: the packets from the last
// start point (the PAT before a keyframe) to now, plus the GOP before it for
// one window after each new start point, and longer while a reader that holds
// its place is behind (Reader.Hold). Packets live in fixed pages that are reused, so
// a running channel does not allocate per packet. With Prebuffer it also keeps
// the seconds a new viewer gets at once. One writer, many readers.
package buffer

import (
	"context"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// PagePackets is the number of packets per page.
const PagePackets = 256

const pageBytes = PagePackets * ts.PacketSize

var pagePool = sync.Pool{New: func() any { b := make([]byte, pageBytes); return &b }}

// Errors of Read.
var (
	ErrClosed = errors.New("buffer: closed")
	ErrIdle   = errors.New("buffer: no data")
)

type start struct {
	seq   int64
	at    time.Time
	joint bool      // the start point is a joint (a new source session)
	until time.Time // an early reader began here: kept until then
}

// Buffer holds a channel's recent output.
type Buffer struct {
	mu       sync.Mutex
	pages    []*[]byte
	basePage int64 // page number of pages[0]
	first    int64 // oldest readable packet
	next     int64 // sequence number of the next packet
	starts   []start
	joint    bool // the next start point is a joint
	notify   chan struct{}
	closed   bool
	ended    bool // End: no more packets
	window   time.Duration
	maxBytes int
	holdMore bool          // HoldUntilStart
	firstTo  time.Time     // KeepFirst
	base     int64         // the very first packet appended (past.go)
	awaits   bool          // what was before it is on its way (AwaitPast)
	pinned   int64         // pages before this one belong to a History too (0: none)
	prebuf   time.Duration // Prebuffer

	woken   int64       // next at the last wake
	wokenAt time.Time   // when that was
	urgent  bool        // the first start point came: those who wait for it are woken at once
	late    *time.Timer // wakes for what a Flush left for later
	pending bool        // late is set

	earlyLag   time.Duration // how far behind early readers began
	earlyUntil time.Time     // until then a reader that far behind is not cut off
	now        func() time.Time

	lag      time.Duration // Lag: how far a holding reader may be behind
	spare    *Spare
	holding  map[*Reader]struct{}
	behind   int64     // the farthest position of a holding reader, as of behindAt (nobody: math.MaxInt64)
	behindAt time.Time // zero: read it again
	held     int64     // bytes kept only for readers that are behind, counted in spare
}

// Spare is the memory all buffers of a server may use together for readers
// that fell behind. Nobody waits for it: when it is used up, a reader that
// fell behind jumps to the newest start point as it would without Lag.
type Spare struct {
	max  int64
	used atomic.Int64
}

// NewSpare returns a Spare of max bytes.
func NewSpare(max int64) *Spare { return &Spare{max: max} }

// Used is what the buffers hold of it now.
func (s *Spare) Used() int64 { return s.used.Load() }

// behindEvery is how often the positions of the holding readers are looked
// at. They only move on, so an older look keeps more, never too little.
const behindEvery = 100 * time.Millisecond

// Lag has the buffer keep what a reader that holds its place (Reader.Hold)
// has still to read, up to d behind and within the byte limit and spare
// (nil: no limit of its own). It costs nothing while every reader keeps up.
// Where readers begin behind live (Prebuffer) that comes on top: a player on a
// slow line has the whole of d left.
// Call it before the first Append.
func (b *Buffer) Lag(d time.Duration, spare *Spare) {
	b.mu.Lock()
	b.lag, b.spare = d, spare
	b.mu.Unlock()
}

// Held is the memory kept only for readers that are behind (part of Bytes).
func (b *Buffer) Held() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return int(b.held)
}

// setHeld books n bytes kept for readers that are behind; false: spare has
// no room for more.
func (b *Buffer) setHeld(n int64) bool {
	d := n - b.held
	if d == 0 {
		return true
	}
	if b.spare != nil {
		if b.spare.used.Add(d) > b.spare.max && d > 0 {
			b.spare.used.Add(-d)
			return false
		}
	}
	b.held = n
	return true
}

// keepBehind moves keep, the oldest start point to keep, back to the one
// the farthest holding reader still needs.
func (b *Buffer) keepBehind(keep int) int {
	if len(b.holding) == 0 || b.lag <= 0 {
		b.setHeld(0)
		return keep
	}
	now := b.now()
	if b.behindAt.IsZero() || now.Sub(b.behindAt) >= behindEvery {
		b.behind, b.behindAt = math.MaxInt64, now
		for r := range b.holding {
			if r.seq >= b.first { // else it lost its place already
				b.behind = min(b.behind, r.seq)
			}
		}
	}
	base := b.starts[keep].seq
	old := keep
	for old > 0 && b.starts[old].seq > b.behind && now.Sub(b.starts[old-1].at) <= b.lag+b.prebuf &&
		int(b.next-b.starts[old-1].seq)*ts.PacketSize <= b.maxBytes {
		old--
	}
	for ; old < keep; old++ { // what spare has room for
		if b.setHeld((base - b.starts[old].seq) * ts.PacketSize) {
			return old
		}
	}
	b.setHeld(0)
	return keep
}

// Prebuffer has the buffer keep d of output behind the newest packet for the
// viewers that begin there (NewReaderBehind), within the byte limit: what
// does not fit is less. 0: nothing is kept for them. It may be changed while
// the buffer runs.
func (b *Buffer) Prebuffer(d time.Duration) {
	b.mu.Lock()
	b.prebuf = d
	b.mu.Unlock()
}

// back is the start point for a reader that wants d of output at once: from
// start point i back to the first one that is at least d old. Never before a
// joint, and never to one older than twice d (5 s at least): where keyframes
// are that rare the viewer would stay that far behind for good.
func (b *Buffer) back(i int, d time.Duration, now time.Time) int {
	for i > 0 && !b.starts[i].joint && now.Sub(b.starts[i].at) < d && now.Sub(b.starts[i-1].at) <= max(2*d, earlyBehind) {
		i--
	}
	return i
}

// New returns a buffer that keeps the newest GOP, the GOP before it for
// window after a new start point, and never more than maxBytes (plus one
// page): a GOP larger than that loses its start point.
func New(window time.Duration, maxBytes int) *Buffer {
	return &Buffer{window: window, maxBytes: maxBytes, notify: make(chan struct{}), now: time.Now}
}

// Append adds one packet; start marks a start point. Only one goroutine may
// append. Readers are woken by Flush.
func (b *Buffer) Append(pkt []byte, isStart bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.ended {
		return
	}
	page := b.next / PagePackets
	idx := int(page - b.basePage)
	for idx >= len(b.pages) {
		b.pages = append(b.pages, pagePool.Get().(*[]byte))
	}
	off := int(b.next%PagePackets) * ts.PacketSize
	copy((*b.pages[idx])[off:off+ts.PacketSize], pkt)
	if isStart {
		b.urgent = b.urgent || len(b.starts) == 0
		b.starts = append(b.starts, start{seq: b.next, at: b.now(), joint: b.joint})
		b.joint = false
	}
	b.next++
	b.evict()
}

// Seq is the sequence number the next appended packet gets.
func (b *Buffer) Seq() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.next
}

// StartAt marks the packet seq, appended already, as a start point: for a
// writer that learns only later where a viewer may start (a channel that
// passes its source unchanged finds the keyframe after the PAT it starts
// at). A packet no longer held, or not after the newest start point, is
// left as it is (false).
func (b *Buffer) StartAt(seq int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || seq < b.first || seq >= b.next || (len(b.starts) > 0 && seq <= b.starts[len(b.starts)-1].seq) {
		return false
	}
	b.urgent = b.urgent || len(b.starts) == 0
	b.starts = append(b.starts, start{seq: seq, at: b.now(), joint: b.joint})
	b.joint = false
	b.evict()
	return true
}

// KeepFirst keeps the output from its very first packet for d, within an
// eighth of the byte limit: for readers that go on where the buffer begins
// (NewFirstReader). Call it before the first Append.
func (b *Buffer) KeepFirst(d time.Duration) {
	b.mu.Lock()
	b.firstTo = b.now().Add(d)
	b.mu.Unlock()
}

// NewFirstReader is a reader at the very first packet, also when that is no
// start point. When it is gone, or nothing was kept, it is NewReader with one
// skip counted; ok is false while there is no output.
func (b *Buffer) NewFirstReader() (*Reader, bool) {
	b.mu.Lock()
	first := !b.closed && !b.firstTo.IsZero() && b.first <= b.base
	waits := first && b.next == b.base
	b.mu.Unlock()
	switch {
	case waits:
		return nil, false
	case first:
		return &Reader{b: b, seq: b.base}, true
	}
	r, ok := b.NewReader()
	if ok {
		r.Skips = 1
	}
	return r, ok
}

// evict drops what is older than the window and the byte limit.
func (b *Buffer) evict() {
	if !b.firstTo.IsZero() && b.first <= b.base && int(b.next-b.base)*ts.PacketSize <= b.maxBytes/8 && b.now().Before(b.firstTo) {
		return
	}
	if len(b.starts) == 0 {
		// no start point: keep one page before the newest packet (with
		// HoldUntilStart more, so a start point found late is still held)
		b.trim(b.next - b.noStartKeep())
		return
	}
	// the newest GOP, and the one before it while the newest is younger than
	// the window: a reader up to that far behind is not cut off at a keyframe
	keep := len(b.starts) - 1
	now := b.now()
	if keep > 0 && now.Sub(b.starts[keep].at) <= b.window {
		keep--
	}
	if b.prebuf > 0 { // where the next viewer begins
		keep = min(keep, b.back(len(b.starts)-1, b.prebuf, now))
	}
	if now.Before(b.earlyUntil) { // early readers that have not caught up yet
		for keep > 0 && now.Sub(b.starts[keep].at) < b.earlyLag {
			keep--
		}
		for i := range b.starts[:keep] { // one that began there may still be connecting
			if now.Before(b.starts[i].until) {
				keep = i
				break
			}
		}
	}
	for keep < len(b.starts)-1 && int(b.next-b.starts[keep].seq)*ts.PacketSize > b.maxBytes {
		keep++
	}
	if keep > 0 || b.held > 0 {
		keep = b.keepBehind(keep)
	}
	if keep > 0 {
		b.starts = append(b.starts[:0], b.starts[keep:]...)
	}
	from := b.starts[0].seq
	// hard cap: a GOP that never ends (no further keyframe found) must not
	// grow the buffer without bound; start points that fall out are dropped
	if limit := b.next - int64(b.maxBytes/ts.PacketSize); from < limit {
		from = limit
		i := 0
		for i < len(b.starts) && b.starts[i].seq < limit {
			i++
		}
		b.starts = append(b.starts[:0], b.starts[i:]...)
	}
	b.trim(from)
	if len(b.starts) == 0 {
		b.trim(b.next - b.noStartKeep())
	}
}

// noStartKeep is how many packets are kept without a start point.
func (b *Buffer) noStartKeep() int64 {
	if !b.holdMore {
		return PagePackets
	}
	return max(PagePackets, int64(b.maxBytes/8/ts.PacketSize))
}

// HoldUntilStart keeps an eighth of the byte limit (not one page) while
// there is no start point: for a writer that marks start points later
// (StartAt). Call it before the first Append.
func (b *Buffer) HoldUntilStart() {
	b.mu.Lock()
	b.holdMore = true
	b.mu.Unlock()
}

// trim releases the pages that end before seq.
func (b *Buffer) trim(seq int64) {
	if seq <= b.first {
		return
	}
	b.first = seq
	for len(b.pages) > 1 && (b.basePage+1)*PagePackets <= seq {
		b.release(b.pages[0], b.basePage)
		b.pages[0] = nil
		b.pages = b.pages[1:]
		b.basePage++
	}
}

// MarkJoint flags the next start point as a joint: the output after it may
// differ from what came before (another source, new streams), although its
// timestamps continue. HLS puts a discontinuity there.
func (b *Buffer) MarkJoint() {
	b.mu.Lock()
	b.joint = true
	b.mu.Unlock()
}

// Readers are woken for wakeBytes of new output or every wakeEvery, not for
// every batch a source sends: a viewer then takes and writes a few larger
// pieces instead of many small ones, which is most of what a viewer costs.
const (
	wakeBytes = 64 << 10
	wakeEvery = 20 * time.Millisecond
)

// Flush tells the readers that there is new output. They are woken at once
// when the last wake is wakeEvery ago, wakeBytes are new or the first start
// point came (a viewer waits for it); else when wakeEvery is over. A reader
// that is not waiting loses nothing: it reads what is there.
func (b *Buffer) Flush() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	since := time.Since(b.wokenAt)
	if b.urgent || since >= wakeEvery || int(b.next-b.woken)*ts.PacketSize >= wakeBytes {
		b.wake()
		return
	}
	if !b.pending {
		b.pending = true
		if b.late == nil {
			b.late = time.AfterFunc(wakeEvery-since, b.wakeLate)
		} else {
			b.late.Reset(wakeEvery - since)
		}
	}
}

func (b *Buffer) wakeLate() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending && !b.closed {
		b.wake()
	}
}

// wake wakes the readers; b.mu is held.
func (b *Buffer) wake() {
	close(b.notify)
	b.notify = make(chan struct{})
	b.woken, b.wokenAt, b.urgent, b.pending = b.next, time.Now(), false, false
}

// Wake wakes the readers now, whatever Flush would wait for: a viewer waits
// for a single picture.
func (b *Buffer) Wake() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.closed {
		b.wake()
	}
}

// End tells the readers that nothing more will come: each of them reads what
// is there and gets ErrClosed then. Close still has to be called.
func (b *Buffer) End() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.closed {
		b.ended = true
		b.wake()
	}
}

// Close ends every reader and releases the pages.
func (b *Buffer) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	if b.late != nil {
		b.late.Stop()
	}
	close(b.notify)
	for i, p := range b.pages {
		b.release(p, b.basePage+int64(i))
	}
	b.pages = nil
	b.setHeld(0)
}

// Bytes is the memory the buffer holds.
func (b *Buffer) Bytes() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.pages) * pageBytes
}

// HasStart reports whether a reader can start.
func (b *Buffer) HasStart() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.starts) > 0 && !b.awaits
}

// Wait returns a channel closed on the next Flush or Close.
func (b *Buffer) Wait() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.notify
}

// Reader reads a buffer from a start point on.
type Reader struct {
	b     *Buffer
	seq   int64
	idle  *time.Timer // of read, kept from one call to the next
	Skips int         // times the reader fell behind and jumped to the newest start
}

// Hold has the buffer keep what r has not read yet while r is behind
// (Buffer.Lag): a player whose connection pauses for a few seconds goes on
// where it was. Call it right after the reader was made, and release when
// nobody reads it any more.
func (r *Reader) Hold() (release func()) {
	b := r.b
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lag <= 0 || b.closed {
		return func() {}
	}
	if b.holding == nil {
		b.holding = map[*Reader]struct{}{}
	}
	b.holding[r] = struct{}{}
	b.behindAt = time.Time{}
	return func() {
		b.mu.Lock()
		delete(b.holding, r)
		b.letGo()
		b.mu.Unlock()
	}
}

// letGo gives back what was kept for a reader that left or caught up, now
// and not with the next packet: a source may be silent for long.
func (b *Buffer) letGo() {
	b.behindAt = time.Time{}
	if b.held > 0 && !b.closed {
		b.evict()
	}
}

// NewReader returns a reader at the newest start point; ok is false when
// there is none yet.
func (b *Buffer) NewReader() (*Reader, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.starts) == 0 || b.closed || b.awaits {
		return nil, false
	}
	return &Reader{b: b, seq: b.starts[len(b.starts)-1].seq}, true
}

// NewReaderSince is NewReader for an output that holds everything up to t
// already: it returns a reader at the oldest start point that came after
// that, or else at the newest one.
func (b *Buffer) NewReaderSince(t time.Time) (*Reader, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.starts) == 0 || b.closed || b.awaits {
		return nil, false
	}
	for _, s := range b.starts {
		if !s.at.Before(t) {
			return &Reader{b: b, seq: s.seq}, true
		}
	}
	return &Reader{b: b, seq: b.starts[len(b.starts)-1].seq}, true
}

// Seq is the position of the next packet r reads.
func (r *Reader) Seq() int64 {
	r.b.mu.Lock()
	defer r.b.mu.Unlock()
	return r.seq
}

// MoveTo sets r to position seq; false: the buffer no longer holds it, and r
// stays where it is.
func (r *Reader) MoveTo(seq int64) bool {
	r.b.mu.Lock()
	defer r.b.mu.Unlock()
	if r.b.closed || seq < r.b.first || seq > r.b.next {
		return false
	}
	r.seq = seq
	return true
}

// NewReaderAt returns a reader at the start point with sequence number seq;
// ok is false when the buffer no longer holds it.
func (b *Buffer) NewReaderAt(seq int64) (*Reader, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || seq < b.first {
		return nil, false
	}
	for _, s := range b.starts {
		if s.seq == seq {
			return &Reader{b: b, seq: seq}, true
		}
	}
	return nil, false
}

// NewReaderBack returns a reader back start points before the newest one;
// ok is false when the buffer does not hold that many. It is for a look at
// the output that holds nothing (a picture of the channel): Skips tells when
// what it read was dropped meanwhile.
func (b *Buffer) NewReaderBack(back int) (*Reader, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if back < 0 || back >= len(b.starts) || b.closed {
		return nil, false
	}
	return &Reader{b: b, seq: b.starts[len(b.starts)-1-back].seq}, true
}

// Limits of NewEarlyReader.
const (
	earlyBehind = 5 * time.Second  // never starts further behind than this
	earlyCatch  = 30 * time.Second // how long it may take to catch up
)

// NewEarlyReader is NewReader for a player that starts: while the newest
// start point is younger than the window, the reader begins at the one
// before it. The player gets that GOP at once and can show a picture, where
// it would wait for its own buffer to fill at the speed of the channel. What
// it reads is kept until it had the time to catch up: for a while the buffer
// reaches back as far as the reader began, within the byte limit. It never begins before
// a joint, nor more than earlyBehind behind.
func (b *Buffer) NewEarlyReader() (*Reader, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(b.starts)
	if n == 0 || b.closed || b.awaits {
		return nil, false
	}
	at, now := b.starts[n-1], b.now()
	if n > 1 && !at.joint && now.Sub(at.at) < b.window {
		if prev := &b.starts[n-2]; now.Sub(prev.at) <= earlyBehind {
			if lag := now.Sub(prev.at); lag > b.earlyLag || !now.Before(b.earlyUntil) {
				b.earlyLag = lag
			}
			b.earlyUntil = now.Add(earlyCatch)
			prev.until = now.Add(earlyBehind)
			at = *prev
		}
	}
	return &Reader{b: b, seq: at.seq}, true
}

// NewReaderBehind is NewReader for a player that starts and wants d of
// output in hand before it plays: the reader begins at the newest start point
// that is at least d old (back), so the player gets that much at once and
// plays without waiting for its own buffer to fill at the speed of the
// channel. It stays that far behind live. What the buffer does not hold
// (Prebuffer, a channel that started just now) is less: it never waits.
// Where a reader begins depends only on the buffer's content, so a player
// that connects twice begins the second time where it would have been.
func (b *Buffer) NewReaderBehind(d time.Duration) (*Reader, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(b.starts)
	if n == 0 || b.closed || b.awaits {
		return nil, false
	}
	return &Reader{b: b, seq: b.starts[b.back(n-1, d, b.now())].seq}, true
}

// Pending is how many packets the buffer holds that r has not read.
func (r *Reader) Pending() int64 {
	r.b.mu.Lock()
	defer r.b.mu.Unlock()
	return r.b.next - r.seq
}

// Read copies whole packets into dst (at least one packet must fit). It
// waits for data at most idle; then it returns ErrIdle. A reader whose
// position was dropped jumps to the newest start point.
func (r *Reader) Read(ctx context.Context, dst []byte, idle time.Duration) (int, error) {
	n, _, err := r.read(ctx, dst, idle, false)
	return n, err
}

// Mark describes the first packet of a ReadMarked result.
type Mark struct {
	Start bool      // it is a start point
	Joint bool      // the start point is a joint (see MarkJoint)
	At    time.Time // when the start point came
}

// ReadMarked is Read that never reads past a start point: the packets
// returned begin at most one start point (the first packet), so a caller can
// cut the output at start points.
func (r *Reader) ReadMarked(ctx context.Context, dst []byte, idle time.Duration) (int, Mark, error) {
	return r.read(ctx, dst, idle, true)
}

func (r *Reader) read(ctx context.Context, dst []byte, idle time.Duration, marked bool) (int, Mark, error) {
	waits, over := false, false
	for {
		r.b.mu.Lock()
		if r.b.closed {
			r.b.mu.Unlock()
			return 0, Mark{}, ErrClosed
		}
		if r.seq < r.b.first {
			if len(r.b.starts) > 0 {
				r.seq = r.b.starts[len(r.b.starts)-1].seq
			} else {
				r.seq = r.b.next
			}
			r.Skips++
		}
		n := 0
		limit := r.b.next
		var mark Mark
		if marked {
			// every start point at or after a readable position is still
			// in starts (eviction only drops those before first)
			for _, s := range r.b.starts {
				switch {
				case s.seq == r.seq:
					mark = Mark{Start: true, Joint: s.joint, At: s.at}
				case s.seq > r.seq && s.seq < limit:
					limit = s.seq
				}
			}
		}
		for r.seq < limit && n+ts.PacketSize <= len(dst) {
			idx := int(r.seq/PagePackets - r.b.basePage)
			off := int(r.seq%PagePackets) * ts.PacketSize
			// copy a run within one page
			run := int(min(limit-r.seq, PagePackets-r.seq%PagePackets))
			if room := (len(dst) - n) / ts.PacketSize; run > room {
				run = room
			}
			copy(dst[n:], (*r.b.pages[idx])[off:off+run*ts.PacketSize])
			n += run * ts.PacketSize
			r.seq += int64(run)
		}
		if r.b.held > 0 && r.seq == r.b.next {
			r.b.letGo()
		}
		wait, ended := r.b.notify, r.b.ended
		r.b.mu.Unlock()
		if n > 0 {
			return n, mark, nil
		}
		if ended {
			return 0, Mark{}, ErrClosed
		}
		if over {
			return 0, Mark{}, ErrIdle
		}
		if !waits { // one timer per reader, set only when it has to wait
			waits = true
			if r.idle == nil {
				r.idle = time.NewTimer(idle)
			} else {
				r.idle.Reset(idle)
			}
		}
		select {
		case <-ctx.Done():
			return 0, Mark{}, ctx.Err()
		case <-r.idle.C:
			over = true // one more look: what came last may not have woken anybody yet (Flush)
		case <-wait:
		}
	}
}
