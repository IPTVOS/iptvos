package ladder

import (
	"bytes"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/hls"
	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

type rungState int

const (
	stateOut      rungState = iota // not offered
	stateStarting                  // it has room, or is about to hear whether
	stateRuns                      // a segment of its own is there
)

// rung is one lower quality.
type rung struct {
	l *Ladder
	q Quality
	v *hls.Variant
	x *hls.Remuxer

	mu     sync.Mutex
	state  rungState
	note   string
	detail string
	at     time.Time     // the state's (stateOut: since when)
	again  bool          // it was out before: offered only once it runs
	p      ffsrc.Profile // the quality's, its rate kept below the one above
	// tunedAt: p's rate was changed for the channel's (Ladder.measure)
	tunedAt time.Time
	job     *job
	size    probe.Video // what FFmpeg makes, once seen
	late    int         // segments in a row that came late
	missed  int         // see miss

	writing sync.Mutex // one segment at a time: a job that ends and the next one
}

// job is a quality's conversion from its start to its end.
type job struct {
	g       *rung
	room    *ffsrc.Rung
	queue   chan feed
	backlog atomic.Int64
	renew   atomic.Bool // another FFmpeg from the next segment on
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once

	mu     sync.Mutex
	ff     *ffsrc.Filter
	first  uint64 // the first segment it was given
	given  bool
	bounds []bound   // the segments FFmpeg has and has not sent yet
	fedAt  time.Time // it got the oldest packet it sent nothing after
}

type bound struct {
	seq uint64
	key int64
}

func (l *Ladder) newRung(q Quality) *rung {
	g := &rung{l: l, q: q, v: l.o.Out.NewVariant(q.Key), x: hls.NewRemuxer()}
	g.v.Stand = func(s hls.Segment) string { return l.stand(g, s) }
	g.v.Wait = g.waits
	return g
}

// waits tells whether the quality's own segment s is still to come.
func (g *rung) waits(s hls.Segment) bool {
	g.mu.Lock()
	j := g.job
	g.mu.Unlock()
	limit := lateAfter
	if s.Slate && !s.StandsIn() {
		limit = lateSlate
	}
	if j == nil || s.Age() >= limit {
		return false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return !j.given || s.Seq >= j.first
}

// outLocked takes the quality out of the offer; g.mu is held.
func (g *rung) outLocked(note, detail string) {
	j := g.job
	g.job, g.state, g.note, g.detail, g.at, g.again, g.late, g.missed = nil, stateOut, note, detail, time.Now(), true, 0, 0
	if j != nil {
		go j.end()
	}
}

// out is outLocked for job j's sake: nothing happens when another one runs.
func (g *rung) out(j *job, note, detail string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.job == j {
		g.outLocked(note, detail)
	}
}

// limit is the highest bit rate of the quality below one of kbps (0: not
// known): a quality that needs as much of the line as the one above it helps
// nobody.
func (g *rung) limit(kbps int) int {
	if kbps <= 0 {
		return g.q.Profile.MaxKbps
	}
	return max(ffsrc.MinKbps, min(g.q.Profile.MaxKbps, kbps*3/4))
}

// miss: FFmpeg began no picture where the channel's next segment begins, so
// two segments have no own one. Too many of them, two segments that are right
// making up for one, and the quality is left out.
func (g *rung) miss(j *job) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.job != j {
		return
	}
	if g.missed += 2; g.missed >= maxMissed {
		g.outLocked(NoteKeyframes, "")
	}
}

// admit asks for room and starts the conversion with the next segment.
func (g *rung) admit() {
	g.mu.Lock()
	p := g.p
	g.mu.Unlock()
	room := g.l.o.Runner.Rung(g.l.o.Channel+"#"+g.q.Key, p)
	if st := room.State(); st.Encoder == "" {
		room.Leave()
		g.mu.Lock()
		g.outLocked(st.Note, st.Detail)
		g.mu.Unlock()
		return
	}
	j := &job{g: g, room: room, queue: make(chan feed, 4096), stop: make(chan struct{}), done: make(chan struct{})}
	g.mu.Lock()
	if g.state != stateStarting || g.l.ctx.Err() != nil {
		g.mu.Unlock()
		room.Leave()
		return
	}
	g.job = j
	g.mu.Unlock()
	go j.run()
}

// end stops the quality for good and waits.
func (g *rung) end() {
	g.mu.Lock()
	j := g.job
	g.job, g.state, g.at = nil, stateOut, time.Now()
	g.mu.Unlock()
	if j != nil {
		j.end()
	}
}

func (g *rung) give(f feed) {
	g.mu.Lock()
	j := g.job
	g.mu.Unlock()
	if j == nil {
		return
	}
	if j.backlog.Add(int64(len(f.data))) > maxBacklog {
		g.out(j, NoteSlow, "")
		return
	}
	select {
	case j.queue <- f:
	default:
		g.out(j, NoteSlow, "")
	}
}

// watch ends a conversion that hangs.
func (g *rung) watch(now time.Time) {
	g.mu.Lock()
	j := g.job
	g.mu.Unlock()
	if j == nil {
		return
	}
	j.mu.Lock()
	ff, since := j.ff, j.fedAt
	j.mu.Unlock()
	if ff != nil && !since.IsZero() && now.Sub(since) > stallAfter {
		g.out(j, ffsrc.NoteFailed, "nothing came out of it")
	}
}

func (j *job) end() {
	j.once.Do(func() { close(j.stop) })
	j.mu.Lock()
	ff := j.ff
	j.mu.Unlock()
	if ff != nil {
		ff.Stop() // frees a write that waits for it
	}
	<-j.done
}

// tune gives the quality another highest bit rate. FFmpeg takes none while it
// runs: another one goes on with the next segment.
func (j *job) tune(kbps int) {
	j.room.Limit(kbps)
	j.g.v.Again()
	j.renew.Store(true)
}

func (j *job) stopped() bool {
	select {
	case <-j.stop:
		return true
	default:
		return false
	}
}

// run feeds one FFmpeg after the other.
func (j *job) run() {
	defer close(j.done)
	defer j.room.Leave()
	var (
		ff    *ffsrc.Filter
		read  chan struct{} // closed when its output is read to the end
		began time.Time
	)
	// finish ends the running FFmpeg; drain: it may send what it still has
	finish := func(drain bool) {
		if ff == nil {
			return
		}
		ff.In().Close()
		if drain {
			select {
			case <-read:
			case <-time.After(5 * time.Second):
			case <-j.stop:
			}
		}
		ff.Stop()
		<-read
		j.mu.Lock()
		j.ff, j.fedAt = nil, time.Time{}
		j.mu.Unlock()
		ff = nil
	}
	defer finish(false)
	select {
	case <-j.stop:
		return
	case <-time.After(startAfter):
	}
	for {
		var f feed
		select {
		case <-j.stop:
			return
		case f = <-j.queue:
		}
		j.backlog.Add(-int64(len(f.data)))
		if f.begin && (ff == nil || f.fresh || j.renew.Load()) {
			if ff != nil {
				finish(true)
				j.room.Ended()
			}
			j.renew.Store(false)
			var err error
			if ff, err = j.room.Start(); err != nil {
				ff = nil
				if j.stopped() {
					return
				}
				j.failed(err.Error(), 0)
				if j.stopped() {
					return
				}
				continue
			}
			began, read = time.Now(), make(chan struct{})
			j.mu.Lock()
			j.ff, j.bounds = ff, nil
			if !j.given {
				j.given, j.first = true, f.seq
			}
			j.mu.Unlock()
			go j.read(ff, f.base, read)
		}
		if ff == nil {
			continue // after a failure: the next segment
		}
		j.mu.Lock()
		if f.begin {
			j.bounds = append(j.bounds, bound{f.seq, f.key})
		}
		if j.fedAt.IsZero() {
			j.fedAt = time.Now()
		}
		j.mu.Unlock()
		if _, err := ff.In().Write(f.data); err != nil {
			if j.stopped() {
				return
			}
			ff.Wait(time.Second)
			why := ff.Err()
			finish(false)
			j.failed(why, time.Since(began))
			if j.stopped() {
				return
			}
		}
	}
}

// failed takes the conversion a step down, or out of the offer.
func (j *job) failed(why string, ran time.Duration) {
	j.room.Failed(why, ran)
	if st := j.room.State(); st.Encoder == "" {
		j.once.Do(func() { close(j.stop) })
		j.g.out(j, st.Note, st.Detail)
	}
}

// read takes FFmpeg's pictures and makes the segments of them.
func (j *job) read(ff *ffsrc.Filter, base int64, done chan struct{}) {
	defer close(done)
	var (
		buf  = make([]byte, 64*ts.PacketSize)
		have = 0
		au   hls.Picture
		open bool // au is being collected
		cur  *bound
		pics []hls.Picture
	)
	picture := func() {
		if !open {
			return
		}
		open = false
		_, au.Key = ts.KeyStart(0x1B, au.Data)
		b, missed := j.cut(au.PTS, au.Key)
		if missed { // the segment before goes on over its end, and the next one has no beginning
			cur, pics = nil, nil
			j.g.miss(j)
		}
		if b != nil {
			j.segment(cur, pics)
			cur, pics = b, nil
		}
		if cur != nil {
			pics = append(pics, au)
		}
		au = hls.Picture{}
	}
	for {
		n, err := ff.Out().Read(buf[have:])
		have += n
		if n > 0 {
			j.mu.Lock()
			j.fedAt = time.Time{}
			j.mu.Unlock()
		}
		b := buf[:have]
		for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
			p := b[:ts.PacketSize]
			if p[0] != ts.SyncByte || ts.PID(p) != ffPID {
				continue
			}
			if ts.PUSI(p) {
				picture()
				if pts, dts, ok := ts.PESTimes(p); ok {
					au, open = hls.Picture{PTS: ts.Add(pts, -base), DTS: ts.Add(dts, -base), Data: bytes.Clone(ts.PESData(p))}, true
				}
			} else if open {
				au.Data = append(au.Data, ts.Payload(p)...)
			}
		}
		have = copy(buf, b)
		if err != nil {
			if err == io.EOF && !j.stopped() && ff.Wait(time.Second) && ff.Failed() == nil {
				picture()
				j.segment(cur, pics)
			}
			return
		}
	}
}

// ffPID is the first stream of a transport stream FFmpeg writes.
const ffPID = 0x100

// cut finds the segment that begins with the picture at pts, a keyframe if key
// says so; nil: none does. missed: the picture is shown after a segment began,
// and that one began with no keyframe. In decoding order no such picture comes
// before the keyframe, so it will not come any more.
func (j *job) cut(pts int64, key bool) (b *bound, missed bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for len(j.bounds) > 0 {
		next := j.bounds[0]
		d := ts.Diff(pts, next.key)
		if d < 0 {
			return nil, missed
		}
		j.bounds = j.bounds[1:]
		if d == 0 && key {
			return &next, missed
		}
		missed = true
	}
	return nil, missed
}

// segment adds the quality's own segment.
func (j *job) segment(b *bound, pics []hls.Picture) {
	if b == nil || len(pics) == 0 {
		return
	}
	g := j.g
	g.writing.Lock()
	defer g.writing.Unlock()
	orig, ok := g.l.o.Out.Read(b.seq)
	if !ok {
		return
	}
	var out bytes.Buffer
	if err := g.x.Segment(&out, orig, pics); err != nil {
		g.l.o.Log.Warn("a segment of a lower quality could not be written", "quality", g.q.Key, "err", err)
		return
	}
	if !g.l.room(int64(out.Len())) {
		g.l.shed()
		return
	}
	seg, ok := g.v.Put(b.seq, out.Bytes())
	if !ok {
		return
	}
	g.l.mu.Lock()
	g.l.ownAt = time.Now()
	g.l.mu.Unlock()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.job != j {
		return
	}
	g.missed = max(0, g.missed-1)
	if g.state == stateStarting {
		g.state, g.at = stateRuns, time.Now()
		if r := probe.Probe(out.Bytes()).Video; r != nil {
			g.size = *r
		}
	}
	if seg.Slate { // two pictures a second: an encoder holds back more of them than it may be late
		return
	}
	if g.late++; seg.Age() < slowAfter {
		g.late = 0
	}
	if g.late >= slowTimes {
		g.outLocked(NoteSlow, "")
	}
}

// show is the quality's state; src and other are the channel's. sure: nothing
// speaks against offering it.
func (g *rung) show(src Source, other int64) (s State, sure bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	s = State{Key: g.q.Key, On: g.state != stateOut, Note: g.note, Detail: g.detail}
	if g.job != nil {
		st := g.job.room.State()
		s.Encoder, s.CPU = st.Encoder, st.CPU
		if s.Note == "" {
			s.Note, s.Detail = st.Note, st.Detail
		}
	}
	if src.Video != nil {
		s.FPS = src.Video.FPS
		s.Width, s.Height = scaled(src.Video.Width, src.Video.Height, g.q.Profile.Height)
		s.Tag = expectedTag(s.Height, s.FPS)
	}
	if g.size.Width > 0 {
		s.Width, s.Height, s.Tag = g.size.Width, g.size.Height, g.size.Tag
	}
	if s.Peak, s.Mean = g.v.Rates(); s.Peak > 0 {
		s.Measured = true
	} else {
		kbps := g.p.MaxKbps
		if kbps == 0 {
			kbps = g.q.Profile.MaxKbps
		}
		// packets and tables cost about three percent
		s.Peak = int64(kbps)*1030 + other
		s.Mean = int64(kbps)*800 + other
	}
	return s, g.state == stateRuns || g.state == stateStarting && !g.again
}

// scaled is the size FFmpeg's scale filter makes (Profile.rungArgs).
func scaled(w, h, to int) (int, int) {
	if w <= 0 || h <= 0 || to <= 0 {
		return 0, 0
	}
	to = min(to, h) &^ 1
	return (w*to/h + 1) &^ 1, to
}

// expectedTag is the H.264 a quality will be, before its first segment tells.
func expectedTag(h int, fps float64) string {
	fast := fps > 30
	switch {
	case h <= 576 && !fast:
		return "avc1.64001E"
	case h <= 720 && !fast || h <= 576:
		return "avc1.64001F"
	case h <= 720:
		return "avc1.640020"
	case h <= 1088 && !fast:
		return "avc1.640028"
	case h <= 1088:
		return "avc1.64002A"
	case !fast:
		return "avc1.640033"
	}
	return "avc1.640034"
}
