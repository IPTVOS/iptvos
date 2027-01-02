package card

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// What ends a card early.
var (
	// ErrLost: a reader of the channel fell out of its buffer.
	ErrLost = errors.New("card: the variant fell behind the channel")
	// ErrSlow: the variant is (or is about to come) further behind the channel
	// than a viewer may notice, or stands still.
	ErrSlow = errors.New(Slow)
	// ErrRare: the channel's keyframes are further apart than keyEvery.
	ErrRare = errors.New(UnfitKeys)
)

// Merger builds the carded stream of one channel: what the channel sends,
// with the variant's picture in place of the channel's own. The variant comes
// a fraction of a second after the channel. Only the picture waits for it:
// everything else (sound, subtitles, tables, the clock; the others, for short)
// goes out the moment the channel has it, so whatever happens to the variant
// never touches the sound, and a viewer misses at most the picture's delay. A
// keyframe of the variant that is a start point of the channel is a start
// point of the carded stream, and a Pair tells how the two belong together.
//
// HLS cuts files out of the stream, each with the sound that belongs to its
// pictures, so tee gets the same packets with the others held back beside
// the pictures the channel has them with.
//
// Pass runs in one goroutine, Variant in another; the rest is called by
// anyone.
type Merger struct {
	// tee, when set (Beside), gets every packet of the carded stream for HLS:
	// start marks a start point, at the channel's position at.
	tee    func(p []byte, start bool, at int64)
	beside *buffer.Reader // the channel, read at the variant's pace for tee

	// Seconds is how long the card shows (set before Pass; 0: until the
	// variant ends). They are seconds of the channel, not of a clock: they
	// begin at the first keyframe after the variant has caught up with the
	// channel and end at the first keyframe after them (End). So everybody sees
	// the card over the same pictures, whether his player is at the newest
	// packets or some seconds behind them, and nobody needs more of the variant
	// than that.
	Seconds int

	// Delay is the channel's Shape.Delay (set before Pass).
	Delay int64

	out  *buffer.Buffer
	vpid uint16

	mu      sync.Mutex
	starts  []point // the channel's start points the variant has not reached yet
	known   []point // the channel's newest start points
	pairs   []Pair  // the newest last
	n       int     // pairs so far
	passed  int64   // every start point of the channel before this one is decided
	began   int64   // the channel's start point the card's seconds begin at (-1: they do not run yet)
	said    int64   // the newest start point somebody was told Soon for (-1: none)
	until   int64   // the PTS they end at
	end     int64   // End
	done    chan struct{}
	pace    pace
	stopped bool

	omu    sync.Mutex // out has two writers
	sent   int64      // others in out so far
	cc     uint8      // of the carded stream's picture
	closed bool

	// the Variant goroutine's
	buf     []byte
	pend    []byte // read from beside, not passed on yet
	pendAt  int64  // the position of pend's first packet
	skips   int
	on      bool  // a start point was matched: the carded stream runs
	next    *Pair // the next packet begins this start point
	teeNext bool  // the same for tee
	at      int64 // the channel's position of the running start point
	vdts    int64 // the variant's newest DTS
	varPID  uint16
	havePID bool
	pat     ts.Section
	pmt     ts.Section
	pmtPID  uint16
}

// point is a start point of the channel: its position, its keyframe's PTS,
// how many others the channel has before it, and when it was there.
type point struct {
	seq, pts, dts, before int64
	at                    time.Time
}

// Pair is a start point of the channel and the carded stream's start point
// with the same keyframe, and that keyframe's PTS. Before is how many others
// the channel has before the first, Sent how many the carded stream has before
// the second: as the picture comes late, more.
type Pair struct{ Channel, Carded, PTS, Before, Sent int64 }

const (
	// pairsKept is how many pairs are remembered: more than a buffer holds.
	pairsKept = 256
	// leastSight: nobody enters for less than this.
	leastSight = 3 * ts.ClockHz
	// keyEvery: a viewer who loses the variant goes on with the channel from the
	// keyframe before and sees nothing new until that is through: on a line that
	// carries a third more than the channel needs, three quarters of this time. Two
	// seconds, as most channels have it, and a little for odd picture rates.
	keyEvery = 21 * ts.ClockHz / 10
)

// NewMerger returns a merger for a channel whose picture is on PID vpid; it
// appends the carded stream to out.
func NewMerger(vpid uint16, out *buffer.Buffer) *Merger {
	return &Merger{out: out, vpid: vpid, done: make(chan struct{}), began: -1, said: -1, end: -1}
}

// Beside has tee get the carded stream for HLS; rd is a reader of the channel
// of the merger's own, at the start point Pass begins with. Call it before
// Pass.
func (m *Merger) Beside(rd *buffer.Reader, tee func(p []byte, start bool, at int64)) {
	m.beside, m.tee, m.skips, m.buf = rd, tee, rd.Skips, make([]byte, 348*ts.PacketSize)
}

// IsOther tells whether packet p of a stream whose picture is on vpid counts
// as one of the others: every packet of another PID, and every clock. The
// carded stream has the channel's others in the channel's order, none left
// out, so a number says which ones somebody has.
func IsOther(p []byte, vpid uint16) bool {
	if ts.PID(p) != vpid {
		return true
	}
	_, clock := ts.PCR(p)
	return clock
}

// Pass passes the others on as the channel sends them, and notes the
// channel's pictures for the variant to be measured by. It ends with nil
// where the channel's source changes (the pictures after a joint may be of
// another format: the card ends there), else with the reason.
func (m *Merger) Pass(ctx context.Context, rd *buffer.Reader) error {
	b := make([]byte, 348*ts.PacketSize)
	skips, n0, last := rd.Skips, int64(0), int64(-1)
	var seen []int64
	live := false // the packets that were there already say nothing of the channel's pace
	for first := true; ; first = false {
		n, mark, err := rd.ReadMarked(ctx, b, time.Second)
		if errors.Is(err, buffer.ErrIdle) {
			continue
		}
		if err != nil {
			return err
		}
		if rd.Skips != skips {
			return ErrLost
		}
		now := time.Now()
		if mark.Start {
			if pts, dts, ok := KeyTimes(b[:n], m.vpid); ok {
				if last >= 0 && !mark.Joint && ts.Diff(pts, last) > keyEvery {
					return ErrRare
				}
				last = pts
				m.start(point{rd.Seq() - int64(n/ts.PacketSize), pts, dts, n0, now})
			}
			if mark.Joint && !first {
				return nil
			}
		}
		m.omu.Lock()
		for p := b[:n]; len(p) > 0; p = p[ts.PacketSize:] {
			q := p[:ts.PacketSize]
			if ts.PID(q) == m.vpid && ts.PUSI(q) {
				if _, dts, ok := ts.PESTimes(q); ok && live {
					seen = append(seen, dts)
				}
			}
			if !IsOther(q, m.vpid) {
				continue
			}
			n0++
			if m.closed {
				continue
			}
			if ts.PID(q) == m.vpid {
				PCROnly(q)
				ts.SetCC(q, m.cc)
			}
			m.out.Append(q, false)
			m.sent++
		}
		m.omu.Unlock()
		m.out.Flush()
		m.mu.Lock()
		for _, dts := range seen {
			m.pace.channel(dts, now)
		}
		m.mu.Unlock()
		seen = seen[:0]
		live = live || rd.Pending() == 0
	}
}

// start notes a start point of the channel.
func (m *Merger) start(s point) {
	m.mu.Lock()
	m.starts = append(m.starts, s)
	if m.known = append(m.known, s); len(m.known) > pairsKept {
		m.known = m.known[len(m.known)-pairsKept:]
	}
	m.mu.Unlock()
}

// KeyTimes are the PTS and DTS of the first picture that begins in b (a start
// point's packets: its keyframe).
func KeyTimes(b []byte, vpid uint16) (pts, dts int64, ok bool) {
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		if p := b[:ts.PacketSize]; ts.PID(p) == vpid && ts.PUSI(p) {
			return ts.PESTimes(p)
		}
	}
	return 0, 0, false
}

// States of a start point (Ask).
const (
	Have  = iota // the carded stream has it: a viewer may enter there
	Soon         // the variant will be there in a moment: he may wait
	Never        // no entering there: the variant made no keyframe, is too late, or the card is (nearly) over
	Early        // it lies before the card's seconds
)

// Ask tells whether a viewer may enter at the channel's start point seq. Soon
// is said only while the variant is close behind the channel, so nobody begins
// to wait for one that is not; who waits already (waits) does so until the
// keyframe is PaceLeave late.
func (m *Merger) Ask(seq int64, waits bool, now time.Time) (Pair, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return Pair{}, Never
	}
	for i := len(m.pairs) - 1; i >= 0; i-- {
		if p := m.pairs[i]; p.Channel == seq {
			switch {
			case m.Seconds > 0 && (m.began < 0 || seq < m.began):
				return p, Early
			case m.Seconds > 0 && ts.Diff(m.until, p.PTS) < leastSight:
				return p, Never
			}
			return p, Have
		}
	}
	switch {
	case len(m.pairs) == 0 || seq < m.pairs[0].Channel || seq < m.began:
		return Pair{}, Early
	case seq < m.passed || m.end >= 0:
		return Pair{}, Never
	case !waits && m.pace.ready(now):
		m.said = max(m.said, seq)
		return Pair{}, Soon
	case waits && m.lateFor(seq, now) < PaceLeave:
		return Pair{}, Soon
	}
	return Pair{}, Never
}

// lateFor is how late the keyframe of the channel's start point seq is (m.mu
// held).
func (m *Merger) lateFor(seq int64, now time.Time) time.Duration {
	for _, s := range m.starts {
		if s.seq == seq {
			return m.pace.late(s.dts, now)
		}
	}
	return 0 // Pass is not there yet
}

// Pair returns the pair of the carded stream's start point c.
func (m *Merger) Pair(c int64) (Pair, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.pairs) - 1; i >= 0; i-- {
		if m.pairs[i].Carded == c {
			return m.pairs[i], true
		}
	}
	return Pair{}, false
}

// After returns the channel's first start point behind position seq whose
// keyframe is shown no more than most after the picture with PTS pts. false:
// it has none yet.
func (m *Merger) After(seq, pts, most int64) (at int64, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.known {
		if d := ts.Diff(s.pts, pts); s.seq > seq && d > 0 {
			return s.seq, d <= most
		}
	}
	return 0, false
}

// Any tells whether the variant made a start point yet.
func (m *Merger) Any() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.n > 0
}

// Begun is the channel's start point the card's seconds begin at; false: the
// variant has not caught up yet.
func (m *Merger) Begun() (seq int64, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.began, m.began >= 0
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

// Late tells whether viewers of the variant miss its next picture already: it
// is further behind the channel than they may notice, or stands still.
func (m *Merger) Late(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pace.behind(now) > PaceLeave || m.pace.still(now)
}

// Gone tells whether the channel has had no picture for d.
func (m *Merger) Gone(now time.Time, d time.Duration) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pace.gone(now, d)
}

// Behind is how far the variant was behind the channel at most while viewers
// could see it (pace).
func (m *Merger) Behind() time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pace.most
}

// Stop ends the carded stream where it is: its viewers read what is there and
// leave.
func (m *Merger) Stop() {
	m.mu.Lock()
	m.stopped = true
	m.mu.Unlock()
	m.omu.Lock()
	m.closed = true
	m.omu.Unlock()
	m.out.End()
}

// Variant takes whole packets of FFmpeg's output and moves the carded stream
// on. An error ends the card.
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
			pts, _, ok := ts.PESTimes(p)
			if ok {
				if err := m.frame(ctx, pts, ts.Add(pts, -m.Delay), ts.RAI(p)); err != nil {
					return err
				}
			}
		}
		if m.on {
			m.picture(p)
		}
	}
	m.out.Wake()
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

// frame is called when a picture of the variant begins: a keyframe that is a
// start point of the channel begins one of the carded stream, and tee gets the
// channel up to the picture before it.
func (m *Merger) frame(ctx context.Context, pts, dts int64, key bool) error {
	now := time.Now()
	m.mu.Lock()
	m.pace.variant(dts, now, m.began >= 0)
	var at point
	matched := false
	for len(m.starts) > 0 {
		s := m.starts[0]
		d := ts.Diff(s.pts, pts)
		if d > 2 { // the variant has not come that far (FFmpeg may round by a tick)
			break
		}
		m.starts = m.starts[1:]
		if matched = d >= -2 && key; matched {
			at, m.passed = s, s.seq
			break
		}
		m.passed = s.seq + 1 // the variant made no keyframe there: no start point of the carded stream
	}
	limit := int64(-1) // the channel is not passed on beyond its next start point that waits
	if len(m.starts) > 0 {
		limit = m.starts[0].seq
	}
	if matched {
		m.n++
		switch {
		case m.Seconds == 0 || m.end >= 0:
		case m.began < 0 && (at.seq == m.said || m.pace.ready(at.at)): // viewers at the newest packets enter here, and maybe one waits already
			m.began, m.until = at.seq, ts.Add(at.pts, int64(m.Seconds)*ts.ClockHz)
		case m.began >= 0 && ts.Diff(at.pts, m.until) >= 0:
			m.end = at.seq
		}
	}
	m.mu.Unlock()
	if matched {
		if m.tee != nil {
			if m.on {
				if err := m.pass(ctx, at.seq, false, 0, false); err != nil { // the rest of the part before
					return err
				}
			} else if err := m.seek(ctx, at.seq); err != nil {
				return err
			}
			m.teeNext, m.at = true, at.seq
			if err := m.pass(ctx, -1, false, 0, true); err != nil { // the tables before the keyframe
				return err
			}
		}
		m.on, m.next = true, &Pair{Channel: at.seq, PTS: at.pts, Before: at.before}
	} else if m.on && m.tee != nil {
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
	n, _, err := m.beside.ReadMarked(ctx, m.buf, idle)
	if errors.Is(err, buffer.ErrIdle) {
		return nil
	}
	if err != nil {
		return err
	}
	if m.beside.Skips != m.skips {
		return ErrLost
	}
	m.pend = m.buf[:n]
	m.pendAt = m.beside.Seq() - int64(n/ts.PacketSize)
	return nil
}

// pass passes the channel's packets on to tee, the channel's own picture left
// out (its clock stays): up to position limit (-1: no such bound); with gate, not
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
		}
		if IsOther(p, m.vpid) {
			if ts.PID(p) == m.vpid {
				PCROnly(p)
				ts.SetCC(p, m.cc)
			}
			m.toTee(p)
		}
		m.pend = m.pend[ts.PacketSize:]
		m.pendAt++
	}
}

func (m *Merger) toTee(p []byte) {
	m.tee(p, m.teeNext, m.at)
	m.teeNext = false
}

// picture passes a packet of the variant's picture on, as the channel's.
func (m *Merger) picture(p []byte) {
	var q [ts.PacketSize]byte
	copy(q[:], p)
	ts.SetPID(q[:], m.vpid)
	DropPCR(q[:])
	var more []byte
	if m.Delay > 0 && ts.PUSI(q[:]) {
		if pts, _, ok := ts.PESTimes(q[:]); ok {
			more = ts.AddDTS(q[:], ts.Add(pts, -m.Delay))
		}
	}
	m.carded(q[:])
	if more != nil {
		m.carded(more)
	}
}

// carded appends a packet of the picture to the carded stream.
func (m *Merger) carded(q []byte) {
	m.mu.Lock() // a viewer who finds the start point finds its pair
	m.omu.Lock()
	if ts.HasPayload(q) {
		m.cc = (m.cc + 1) & 0x0F
	}
	ts.SetCC(q, m.cc)
	pair := m.next
	m.next = nil
	if pair != nil {
		pair.Carded, pair.Sent = m.out.Seq(), m.sent
		if m.pairs = append(m.pairs, *pair); len(m.pairs) > pairsKept {
			m.pairs = m.pairs[len(m.pairs)-pairsKept:]
		}
	}
	if !m.closed {
		m.out.Append(q, pair != nil)
	}
	over := pair != nil && m.end == pair.Channel
	m.omu.Unlock()
	m.mu.Unlock()
	if m.tee != nil {
		m.toTee(q)
	}
	if over {
		close(m.done)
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

// DropPCR takes the PCR out of a packet of the variant: the carded stream
// keeps the channel's clock. The six bytes become stuffing; a packet with
// further optional fields behind its PCR keeps it (FFmpeg writes none).
func DropPCR(p []byte) {
	af := ts.AdaptationField(p)
	if len(af) < 7 || af[0]&0x10 == 0 || af[0]&0x0F != 0 {
		return
	}
	af[0] &^= 0x10
	for i := 1; i < 7; i++ {
		af[i] = 0xFF
	}
}
