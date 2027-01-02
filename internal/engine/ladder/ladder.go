// Package ladder makes the lower qualities of a channel beside the channel as
// it comes, so that a player on a weak line can go down to a smaller picture
// (docs/stream-engine.md, "Several qualities of one channel").
//
// It follows the channel's HLS output: the packets of every segment as they
// are written. The picture goes to one FFmpeg per quality; each picture comes
// back with its timestamp and each keyframe at its place, so a segment of a
// quality is the channel's own segment with the pictures exchanged. The sound
// and everything else stay the same packets.
package ladder

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/hls"
	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

const (
	// lateAfter: a segment of a quality that is not there this long after the
	// channel's own one is replaced by a stand-in.
	lateAfter = 3 * time.Second
	// lateSlate is the same of a slate's segment nothing stands in for: an
	// encoder holds some pictures back, and a slate has two a second. What the
	// player shows stands still anyway.
	lateSlate = 8 * time.Second
	// startAfter: the first FFmpeg of a quality starts so long after it was
	// asked for. That is when the channel's first viewer gets his first
	// picture, and nothing is to compete with it. What it reads is kept.
	startAfter = time.Second
	// slowAfter and slowTimes: so many segments in a row that come later than
	// this show that the server does not keep up with the quality.
	slowAfter = 6 * time.Second
	slowTimes = 5
	// maxBacklog is how many bytes may wait for one FFmpeg.
	maxBacklog = 64 << 20
	// stallAfter: FFmpeg gets packets and sends nothing for so long.
	stallAfter = 20 * time.Second
	// DefaultRetry: a quality that could not run is tried again after this.
	DefaultRetry = 2 * time.Minute
	// baseAhead: FFmpeg gets timestamps that begin here, freshAfter how long
	// they go on before another FFmpeg takes over. It never sees them wrap.
	baseAhead  = 10 * ts.ClockHz
	freshAfter = 20 * 3600 * ts.ClockHz
	// jumpAfter: a gap in the timestamps that another FFmpeg goes on after.
	jumpAfter = 10 * ts.ClockHz

	// rateSpan: the channel's own bit rate is that of its newest segments of so
	// long; less than rateLeast says nothing yet. The highest one of rateKeep
	// counts: a still picture or a quiet scene changes nothing.
	rateSpan  = 12 * ts.ClockHz
	rateLeast = 5 * ts.ClockHz
	rateKeep  = 5 * time.Minute
	// DefaultTune: a quality gets another limit no more often than this.
	DefaultTune = 30 * time.Second
	// maxMissed: see rung.miss.
	maxMissed = 6
)

// Notes: why a quality is not offered, beside ffsrc's own (limit, failed).
const (
	NoteSlow       = "slow"        // the server converts it more slowly than it plays
	NoteNotSmaller = "not_smaller" // the channel's picture is not larger than it
	NoteNoPicture  = "no_picture"  // the channel has no picture
	NoteKeyframes  = "keyframes"   // no picture of it can begin where the channel's segments do
	NoteSpace      = "space"       // the segments' directory has no room beside the channel's own ones
)

// Quality is one lower quality a channel is set to have.
type Quality struct {
	Key     string // the profile's: part of the addresses
	Profile ffsrc.Profile
}

// Options of a ladder.
type Options struct {
	Out     *hls.Output
	Runner  *ffsrc.Runner
	Channel string
	Log     *slog.Logger
	Retry   time.Duration // 0: DefaultRetry
	Tune    time.Duration // 0: DefaultTune
	// Free is the room of the file system the segments are in; nil, or false:
	// it is not known and never a reason.
	Free func() (free, total int64, ok bool)
}

// Source is the channel's own picture and sound.
type Source struct {
	Video *probe.Video // nil: none
	Audio []probe.Audio
}

// State is a quality as it is now.
type State struct {
	Key           string
	On            bool // it runs or is about to
	Listed        bool // a player that opens the channel now gets it offered
	Width, Height int
	FPS           float64
	Tag           string // the codec in a playlist's CODECS
	Peak, Mean    int64  // bit/s, the sound included
	Measured      bool   // Peak and Mean are of its segments, not expected
	Encoder       string
	Note, Detail  string
	CPU           float64 // percent of the processor
}

// Ladder is the running lower qualities of one channel.
type Ladder struct {
	o      Options
	ctx    context.Context
	cancel context.CancelFunc
	pieces chan hls.Piece
	wg     sync.WaitGroup

	mu     sync.Mutex
	rungs  []*rung // the tallest first
	src    Source
	kbps   int       // the channel's own bit rate (measure)
	rates  []rateAt  // what it was measured as, the last ones
	joint  uint64    // the segment the playing source began with
	other  int64     // bit/s of what is not the picture
	ownAt  time.Time // a quality last had a segment of its own
	lost   bool      // the follower's queue ran over
	closed bool
}

// rateAt is the channel's bit rate at a time.
type rateAt struct {
	at   time.Time
	kbps int
}

// Start starts the ladder of a channel whose output has a segment.
func Start(o Options, qs []Quality) *Ladder {
	if o.Retry <= 0 {
		o.Retry = DefaultRetry
	}
	if o.Tune <= 0 {
		o.Tune = DefaultTune
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &Ladder{o: o, ctx: ctx, cancel: cancel, pieces: make(chan hls.Piece, 1024), ownAt: time.Now()}
	l.learn()
	bps, _, joint := o.Out.Rate(rateSpan)
	l.kbps, l.joint = int(bps/1000), joint
	l.Set(qs)
	l.wg.Add(1)
	go l.run()
	o.Out.Follow(func(p hls.Piece) {
		select {
		case l.pieces <- p:
		default:
			l.mu.Lock()
			l.lost = true
			l.mu.Unlock()
		}
	})
	return l
}

// Close ends the qualities and removes their files.
func (l *Ladder) Close() {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	l.closed = true
	rungs := l.rungs
	l.rungs = nil
	l.mu.Unlock()
	l.o.Out.Follow(nil)
	l.cancel()
	for _, g := range rungs {
		g.end()
	}
	l.wg.Wait()
	for _, g := range rungs {
		g.v.Remove()
	}
}

// learn reads what the channel's newest segment holds.
func (l *Ladder) learn() {
	seg, _, ok := l.o.Out.Newest()
	if !ok {
		return
	}
	b, ok := l.o.Out.Head(seg.Seq, 4<<20/ts.PacketSize*ts.PacketSize) // a viewer may wait for the answer
	if !ok || len(b) == 0 {
		return
	}
	r := probe.Probe(b)
	if r.Video == nil && len(r.Audio) == 0 {
		return
	}
	// what is not the picture goes into every quality
	var other int64
	vid, known := videoPID(b)
	for p := b; len(p) >= ts.PacketSize; p = p[ts.PacketSize:] {
		if !known || ts.PID(p) != vid {
			other += ts.PacketSize
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.src = Source{Video: r.Video, Audio: r.Audio}
	if seg.Duration > 0 {
		l.other = int64(float64(other) / float64(len(b)) * float64(seg.Size) * 8 * ts.ClockHz / float64(seg.Duration))
	}
}

func videoPID(b []byte) (uint16, bool) {
	var t tables
	for p := b; len(p) >= ts.PacketSize; p = p[ts.PacketSize:] {
		if t.read(p); t.vid != 0 {
			return t.vid, true
		}
	}
	return 0, false
}

// Set sets the qualities; those that stay as they are go on.
func (l *Ladder) Set(qs []Quality) {
	qs = slices.Clone(qs)
	for i := range qs {
		qs[i].Profile.Logo = nil
	}
	slices.SortStableFunc(qs, func(a, b Quality) int { return b.Profile.Height - a.Profile.Height })
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	old := l.rungs
	l.rungs = nil
	for _, q := range qs {
		if i := slices.IndexFunc(old, func(g *rung) bool { return g.q == q }); i >= 0 {
			l.rungs = append(l.rungs, old[i])
			old = slices.Delete(slices.Clone(old), i, i+1)
			continue
		}
		l.rungs = append(l.rungs, l.newRung(q))
	}
	started := l.tryLocked(time.Now(), true)
	for _, g := range old { // beside this: nobody waits for an FFmpeg that hangs
		l.wg.Add(1)
		go func() {
			defer l.wg.Done()
			g.end()
			g.v.Remove()
		}()
	}
	l.mu.Unlock()
	for i := len(started) - 1; i >= 0; i-- { // the smallest first: it helps the weakest line and costs least
		started[i].admit()
	}
}

// tryLocked starts the qualities that do not run and may: all that never ran
// (now), and those whose rest is over. It returns them; the caller admits them
// without l.mu. l.mu is held.
func (l *Ladder) tryLocked(now time.Time, first bool) []*rung {
	var out []*rung
	kbps := l.kbps
	for _, g := range l.rungs {
		note := ""
		switch {
		case l.src.Video == nil:
			note = NoteNoPicture
		case g.q.Profile.Height == 0 || l.src.Video.Height > 0 && g.q.Profile.Height >= l.src.Video.Height:
			note = NoteNotSmaller
		}
		g.mu.Lock()
		switch {
		case note != "":
			if g.state != stateOut || g.note != note {
				g.outLocked(note, "")
			}
		case g.state == stateOut && (first && g.at.IsZero() || g.note == NoteNotSmaller || g.note == NoteNoPicture || now.Sub(g.at) >= l.o.Retry):
			g.p, g.tunedAt = g.q.Profile, time.Time{}
			g.p.MaxKbps = g.limit(kbps)
			g.state, g.note, g.detail, g.at = stateStarting, "", "", now
			out = append(out, g)
		}
		if g.state != stateOut {
			kbps = g.p.MaxKbps
		}
		g.mu.Unlock()
	}
	// the smallest gets the room in the segments' directory first
	need := int64(0)
	for i := len(out) - 1; i >= 0; i-- {
		g := out[i]
		g.mu.Lock()
		size := (int64(g.p.MaxKbps)*1030 + l.other) / 8 * (l.o.Out.Keeps() / ts.ClockHz)
		if l.room(need + size) {
			need += size
		} else {
			g.outLocked(NoteSpace, "")
			out = slices.Delete(out, i, i+1)
		}
		g.mu.Unlock()
	}
	return out
}

// room tells whether the segments' directory has n bytes to spare beside what
// the channel itself may still need and a twentieth of it for other channels.
func (l *Ladder) room(n int64) bool {
	if l.o.Free == nil {
		return true
	}
	free, total, ok := l.o.Free()
	return !ok || free-n >= l.o.Out.Needs()+total/20
}

// shed gives the room of every quality back: the channel itself goes first.
func (l *Ladder) shed() {
	l.mu.Lock()
	rungs := slices.Clone(l.rungs)
	l.mu.Unlock()
	for _, g := range rungs {
		g.mu.Lock()
		if g.state != stateOut {
			g.outLocked(NoteSpace, "")
		}
		g.mu.Unlock()
		g.v.Clear()
	}
}

// measure follows the channel's own bit rate, which limits the qualities', and
// gives a running quality another limit when it has changed clearly.
func (l *Ladder) measure(now time.Time) {
	bps, dur, joint := l.o.Out.Rate(rateSpan)
	if dur < rateLeast {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if joint != l.joint { // another source
		l.joint, l.rates = joint, nil
	}
	l.rates = append(l.rates, rateAt{now, int(bps / 1000)})
	for now.Sub(l.rates[0].at) > rateKeep {
		l.rates = l.rates[1:]
	}
	l.kbps = 0
	for _, r := range l.rates {
		l.kbps = max(l.kbps, r.kbps)
	}
	kbps := l.kbps
	for _, g := range l.rungs {
		g.mu.Lock()
		if g.state != stateOut {
			if want, have := g.limit(kbps), g.p.MaxKbps; (want*10 >= have*13 || want*10 <= have*7) && now.Sub(g.tunedAt) >= l.o.Tune {
				g.p.MaxKbps, g.tunedAt = want, now
				if g.job != nil {
					g.job.tune(want)
				}
			}
			kbps = g.p.MaxKbps
		}
		g.mu.Unlock()
	}
}

// run reads what the output writes and hands the picture to the qualities.
func (l *Ladder) run() {
	defer l.wg.Done()
	s := splitter{l: l}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-l.o.Out.Done():
			go l.Close()
			return
		case p := <-l.pieces:
			l.mu.Lock()
			lost := l.lost
			l.lost = false
			l.mu.Unlock()
			if lost {
				s.reset()
			}
			s.piece(p)
		case now := <-tick.C:
			l.mu.Lock()
			rungs := slices.Clone(l.rungs)
			started := l.tryLocked(now, false)
			l.mu.Unlock()
			for _, g := range rungs {
				g.watch(now)
				g.v.Prune()
			}
			if !l.room(0) {
				l.shed()
			}
			l.measure(now)
			for i := len(started) - 1; i >= 0; i-- {
				started[i].admit()
			}
		}
	}
}

// give hands f to every quality that runs.
func (l *Ladder) give(f feed) {
	l.mu.Lock()
	rungs := slices.Clone(l.rungs)
	l.mu.Unlock()
	for _, g := range rungs {
		g.give(f)
	}
}

// changed: from the segment that begins now on the channel's picture is src
// (nil: it has none).
func (l *Ladder) changed(src *probe.Video) {
	l.mu.Lock()
	if src != nil && l.src.Video != nil {
		src.FPS = l.src.Video.FPS
	}
	l.src.Video = src
	started := l.tryLocked(time.Now(), false)
	l.mu.Unlock()
	for i := len(started) - 1; i >= 0; i-- {
		started[i].admit()
	}
}

func (l *Ladder) find(key string) *rung {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, g := range l.rungs {
		if g.q.Key == key {
			return g
		}
	}
	return nil
}

// Variant is the playlist of quality key; nil: the channel does not have it.
func (l *Ladder) Variant(key string) *hls.Variant {
	if g := l.find(key); g != nil {
		return g.v
	}
	return nil
}

// stand finds what goes in the place of a segment g has not got: the best
// quality not above g, else the next one above, else the channel itself if
// its codec is the same.
func (l *Ladder) stand(g *rung, s hls.Segment) string {
	l.mu.Lock()
	at := slices.Index(l.rungs, g)
	var order []*rung
	if at >= 0 {
		order = append(order, l.rungs[at+1:]...)
		for i := at - 1; i >= 0; i-- {
			order = append(order, l.rungs[i])
		}
	}
	l.mu.Unlock()
	for _, o := range order {
		if path := o.v.Own(s.Seq); path != "" {
			return path
		}
	}
	if s.StandsIn() {
		return s.Path()
	}
	return ""
}

// Source is what the channel itself is now.
func (l *Ladder) Source() Source {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.src
}

// States lists the qualities, the tallest first.
func (l *Ladder) States() []State {
	l.mu.Lock()
	rungs, src, other := slices.Clone(l.rungs), l.src, l.other
	l.mu.Unlock()
	out := make([]State, 0, len(rungs))
	for _, g := range rungs {
		s, sure := g.show(src, other)
		s.Listed = sure && g.v.Covers()
		out = append(out, s)
	}
	return out
}

// Silent is how long no quality has made a segment of its own.
func (l *Ladder) Silent(now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return now.Sub(l.ownAt)
}
