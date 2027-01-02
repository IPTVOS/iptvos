package card

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// ErrLost: the merger fell out of the channel's buffer (the variant came far
// too late); the card ends.
var ErrLost = errors.New("card: the variant fell behind the channel")

// Merger builds the carded stream of one channel: what the channel sends,
// with the variant's picture in place of the channel's own. It reads the
// channel a moment behind its newest packets, at the variant's pace, so the
// sound and the clock lie beside the pictures they belong to, as they do in
// the channel. A keyframe of the variant that is a start point of the channel
// is a start point of the carded stream, and Carded and Channel tell which
// positions of the two belong together.
//
// Start is called by the goroutine that feeds the channel to FFmpeg, Variant
// by the one that reads FFmpeg's output; the rest by anyone.
type Merger struct {
	// Tee, when set, gets every packet of the carded stream as well (the HLS
	// output's files): start marks a start point, at the channel's position at.
	Tee func(p []byte, start bool, at int64)
	// Seconds is how long the card shows (set before Variant; 0: until the
	// variant ends). They are seconds of the channel, not of a clock: they
	// begin at the keyframe where the variant has caught up with the channel
	// and end at the first keyframe after them (End). So everybody sees the card
	// over the same pictures, whether his player is at the newest packets or
	// some seconds behind them (the start buffer), and nobody needs more of the
	// variant than that.
	Seconds int

	ch   *buffer.Reader
	out  *buffer.Buffer
	vpid uint16

	mu     sync.Mutex
	starts []point // the channel's start points the variant has not reached yet
	pairs  []Pair  // the newest last
	first  int64   // the first pair's position in the channel
	passed int64   // every start point of the channel before this one is decided
	notify chan struct{}
	timed  bool  // until is set
	until  int64 // the PTS the card's seconds end at
	end    int64 // End
	done   chan struct{}

	// the Variant goroutine's
	buf     []byte
	pend    []byte // read from the channel, not passed on yet
	pendAt  int64  // the position of pend's first packet
	skips   int
	n       int   // pairs so far
	on      bool  // a start point was matched: the carded stream runs
	next    bool  // the next packet begins a start point
	at      int64 // the channel's position of the running start point
	cc      uint8 // of the carded stream's picture
	vdts    int64 // the variant's newest DTS
	varPID  uint16
	havePID bool
	pat     ts.Section
	pmt     ts.Section
	pmtPID  uint16
}

type point struct {
	seq int64
	pts int64
}

// Pair is a start point of the channel and the carded stream's start point
// with the same keyframe, and that keyframe's PTS.
type Pair struct{ Channel, Carded, PTS int64 }

const (
	// pairsKept is how many pairs are remembered: more than a buffer holds.
	pairsKept = 256
	// catchUp: a variant that has not caught up with the channel after this
	// many keyframes will not; the card's seconds begin then.
	catchUp = 5
	// leastSight: nobody enters for less than this.
	leastSight = 3 * ts.ClockHz
)

// NewMerger returns a merger that reads the channel from ch (a reader of its
// own, at a start point Start is told first), whose picture is on PID vpid,
// and appends the carded stream to out.
func NewMerger(ch *buffer.Reader, vpid uint16, out *buffer.Buffer) *Merger {
	return &Merger{ch: ch, out: out, vpid: vpid, notify: make(chan struct{}), done: make(chan struct{}), end: -1, buf: make([]byte, 348*ts.PacketSize), skips: ch.Skips}
}

// Start notes a start point of the channel (position seq, keyframe pts)
// before FFmpeg gets it.
func (m *Merger) Start(seq, pts int64) {
	m.mu.Lock()
	m.starts = append(m.starts, point{seq, pts})
	m.mu.Unlock()
}

// Carded states.
const (
	Have  = iota // the carded stream has the start point
	Soon         // the variant has not come that far
	Never        // the variant made no keyframe there, or the card is (nearly) over
	Early        // it lies before the first one of the carded stream
)

// Carded returns the carded stream's position of the channel's start point
// seq.
func (m *Merger) Carded(seq int64) (int64, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.carded(seq)
}

func (m *Merger) carded(seq int64) (int64, int) {
	for i := len(m.pairs) - 1; i >= 0; i-- {
		if p := m.pairs[i]; p.Channel == seq {
			if m.timed && ts.Diff(m.until, p.PTS) < leastSight {
				return 0, Never
			}
			return p.Carded, Have
		}
	}
	if len(m.pairs) == 0 || seq < m.first {
		return 0, Early
	}
	if seq < m.passed || m.end >= 0 {
		return 0, Never
	}
	return 0, Soon
}

// Wait is Carded that waits up to d while the answer is Soon.
func (m *Merger) Wait(ctx context.Context, seq int64, d time.Duration) (int64, int) {
	t := time.NewTimer(d)
	defer t.Stop()
	for {
		m.mu.Lock()
		c, st := m.carded(seq)
		wait := m.notify
		m.mu.Unlock()
		if st != Soon {
			return c, st
		}
		select {
		case <-wait:
		case <-t.C:
			return 0, Soon
		case <-ctx.Done():
			return 0, Never
		}
	}
}

// Channel returns the channel's position of the carded stream's start point
// c.
func (m *Merger) Channel(c int64) (int64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.pairs) - 1; i >= 0; i-- {
		if m.pairs[i].Carded == c {
			return m.pairs[i].Channel, true
		}
	}
	return 0, false
}

// Newest returns the newest pair; false: none yet.
func (m *Merger) Newest() (Pair, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.pairs) == 0 {
		return Pair{}, false
	}
	return m.pairs[len(m.pairs)-1], true
}

// End is the channel's start point the card ends at: the carded stream is
// read up to it, and the channel from it on. false: not reached yet.
func (m *Merger) End() (seq int64, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.end, m.end >= 0
}

// Done is closed when the carded stream has reached End: the variant is not
// needed any more.
func (m *Merger) Done() <-chan struct{} { return m.done }

// wake tells the waiters that a start point was decided (m.mu held).
func (m *Merger) wake() {
	close(m.notify)
	m.notify = make(chan struct{})
}

// Variant takes whole packets of FFmpeg's output and moves the carded stream
// on. It returns ErrLost when the channel's buffer no longer holds what the
// variant is at.
func (m *Merger) Variant(ctx context.Context, b []byte) error {
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		p := b[:ts.PacketSize]
		if p[0] != ts.SyncByte {
			continue
		}
		pid := ts.PID(p)
		if !m.havePID {
			m.tables(pid, p)
			continue
		}
		if pid != m.varPID {
			continue
		}
		if ts.PUSI(p) {
			pts, dts, ok := ts.PESTimes(p)
			if ok {
				if err := m.frame(ctx, pts, dts, ts.RAI(p)); err != nil {
					return err
				}
			}
		}
		if m.on {
			m.picture(p)
		}
	}
	m.out.Flush()
	return nil
}

// tables finds the variant's video PID in FFmpeg's PAT and PMT.
func (m *Merger) tables(pid uint16, p []byte) {
	switch {
	case pid == 0:
		if sec, ok := m.pat.Write(p); ok {
			if _, pmt, ok := ts.ParsePAT(sec); ok {
				m.pmtPID = pmt
			}
		}
	case m.pmtPID != 0 && pid == m.pmtPID:
		if sec, ok := m.pmt.Write(p); ok {
			if t, ok := ts.ParsePMT(sec); ok {
				for _, s := range t.Streams {
					if ts.IsVideo(s.Type) {
						m.varPID, m.havePID = s.PID, true
						return
					}
				}
			}
		}
	}
}

// same: two timestamps name the same picture (FFmpeg may round by a tick).
func same(a, b int64) bool {
	d := ts.Diff(a, b)
	return d >= -2 && d <= 2
}

// frame is called when a picture of the variant begins: the channel is
// passed on up to the picture before it, and a keyframe that is a start
// point of the channel begins one of the carded stream.
func (m *Merger) frame(ctx context.Context, pts, dts int64, key bool) error {
	m.mu.Lock()
	var at point
	matched := false
	for len(m.starts) > 0 {
		s := m.starts[0]
		d := ts.Diff(s.pts, pts)
		if d > 2 { // the variant has not come that far
			break
		}
		m.starts = m.starts[1:]
		if matched = d >= -2 && key; matched {
			at, m.passed = s, s.seq
		} else { // the variant made no keyframe there: no start point of the carded stream
			m.passed = s.seq + 1
		}
		m.wake()
		if matched {
			break
		}
	}
	limit := int64(-1) // the channel is not passed on beyond its next start point that waits
	if len(m.starts) > 0 {
		limit = m.starts[0].seq
	}
	m.mu.Unlock()
	switch {
	case matched:
		if m.on {
			if err := m.pass(ctx, at.seq, false, 0, false); err != nil { // the rest of the part before
				return err
			}
		} else if err := m.seek(ctx, at.seq); err != nil {
			return err
		}
		m.on, m.next, m.at = true, true, at.seq
		c := m.out.Seq()
		m.mu.Lock()
		switch {
		case m.Seconds == 0 || m.end >= 0:
		case !m.timed && m.n > 0 && (len(m.starts) == 0 || m.n >= catchUp): // viewers at the newest packets enter here
			m.timed, m.until = true, ts.Add(at.pts, int64(m.Seconds)*ts.ClockHz)
		case m.timed && ts.Diff(at.pts, m.until) >= 0:
			m.end = at.seq
		}
		over := m.end == at.seq
		m.mu.Unlock()
		if err := m.pass(ctx, -1, false, 0, true); err != nil { // the tables before the keyframe
			return err
		}
		m.mu.Lock()
		if m.n++; m.n == 1 {
			m.first = at.seq
		}
		m.pairs = append(m.pairs, Pair{at.seq, c, at.pts})
		if len(m.pairs) > pairsKept {
			m.pairs = m.pairs[len(m.pairs)-pairsKept:]
		}
		m.wake()
		m.mu.Unlock()
		if over {
			close(m.done)
		}
	case m.on:
		if err := m.pass(ctx, limit, true, m.vdts, false); err != nil {
			return err
		}
	}
	m.vdts = dts
	return nil
}

// have is how long the merger waits for packets of the channel that must be
// there already: the variant is made from them.
const have = 500 * time.Millisecond

// seek puts the channel's reader at the start point the carded stream begins
// with.
func (m *Merger) seek(ctx context.Context, seq int64) error {
	for m.pendAt+int64(len(m.pend)/ts.PacketSize) <= seq {
		m.pend = nil
		if err := m.fill(ctx, have); err != nil {
			return err
		}
		if len(m.pend) == 0 {
			return ErrLost
		}
	}
	if m.pendAt > seq {
		return ErrLost
	}
	m.pend = m.pend[(seq-m.pendAt)*ts.PacketSize:]
	m.pendAt = seq
	return nil
}

// fill reads more of the channel into pend when it is empty, waiting up to
// idle.
func (m *Merger) fill(ctx context.Context, idle time.Duration) error {
	if len(m.pend) > 0 {
		return nil
	}
	n, _, err := m.ch.ReadMarked(ctx, m.buf, idle)
	if errors.Is(err, buffer.ErrIdle) {
		return nil
	}
	if err != nil {
		return err
	}
	if m.ch.Skips != m.skips {
		return ErrLost
	}
	m.pend = m.buf[:n]
	m.pendAt = m.ch.Seq() - int64(n/ts.PacketSize)
	return nil
}

// pass passes the channel's packets on, the channel's own picture left out
// (its clock stays): up to position limit (-1: no such bound); with gate, not
// past the start of a picture the channel decodes after dts; with toVideo,
// up to the next packet of the picture. Without a gate the packets are there
// already and pass waits for them; with one it takes what is there.
func (m *Merger) pass(ctx context.Context, limit int64, gate bool, dts int64, toVideo bool) error {
	for {
		if limit >= 0 && m.pendAt >= limit {
			return nil
		}
		if len(m.pend) == 0 {
			wait := have
			if gate {
				wait = time.Millisecond
			}
			if err := m.fill(ctx, wait); err != nil {
				return err
			}
			if len(m.pend) == 0 {
				return nil
			}
		}
		p := m.pend[:ts.PacketSize]
		if ts.PID(p) == m.vpid {
			if toVideo {
				return nil
			}
			if gate && ts.PUSI(p) {
				if _, d, ok := ts.PESTimes(p); ok && ts.Diff(d, dts) > 0 {
					return nil
				}
			}
			if _, ok := ts.PCR(p); ok {
				var q [ts.PacketSize]byte
				copy(q[:], p)
				PCROnly(q[:])
				ts.SetCC(q[:], m.cc)
				m.emit(q[:])
			}
		} else {
			m.emit(p)
		}
		m.pend = m.pend[ts.PacketSize:]
		m.pendAt++
	}
}

// picture passes a packet of the variant's picture on, as the channel's.
func (m *Merger) picture(p []byte) {
	var q [ts.PacketSize]byte
	copy(q[:], p)
	ts.SetPID(q[:], m.vpid)
	dropPCR(q[:])
	if ts.HasPayload(q[:]) {
		m.cc = (m.cc + 1) & 0x0F
	}
	ts.SetCC(q[:], m.cc)
	m.emit(q[:])
}

func (m *Merger) emit(p []byte) {
	start := m.next
	m.next = false
	m.out.Append(p, start)
	if m.Tee != nil {
		m.Tee(p, start, m.at)
	}
}

// PCROnly turns a packet with a PCR into one that carries nothing else.
func PCROnly(p []byte) {
	end := 5 + len(ts.AdaptationField(p))
	for i := end; i < ts.PacketSize; i++ {
		p[i] = 0xFF
	}
	p[3] = p[3]&0xCF | 0x20 // adaptation field only
	p[4] = ts.PacketSize - 5
	p[1] &^= 0x40 // no payload unit starts here
	p[5] &^= 0x40 // nor a random access point
}

// dropPCR takes the PCR out of a packet of the variant: the carded stream
// keeps the channel's clock. The six bytes become stuffing; a packet with
// further optional fields behind its PCR keeps it (FFmpeg writes none).
func dropPCR(p []byte) {
	af := ts.AdaptationField(p)
	if len(af) < 7 || af[0]&0x10 == 0 || af[0]&0x0F != 0 {
		return
	}
	af[0] &^= 0x10
	for i := 1; i < 7; i++ {
		af[i] = 0xFF
	}
}
