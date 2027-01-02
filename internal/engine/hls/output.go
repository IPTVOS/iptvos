// Package hls is the stream agent's classic HLS output (RFC 8216, MPEG-TS
// segments): a segmenter that cuts a channel's output at its start points
// into segment files, a live playlist over the newest segments, and a slate
// that keeps the playlist moving through a source gap.
//
// Rules:
//   - a segment starts at a start point (PAT, PMT, keyframe) of the channel
//     output: one GOP, or several whole GOPs while they are shorter than
//     MinSegment; a joint always starts a new segment
//   - EXT-X-TARGETDURATION is the longest segment so far, rounded up; it
//     never goes down while the output runs
//   - the playlist holds Window segments; segment files live in Dir (meant
//     to be on tmpfs), stay Linger segments longer after they leave the
//     playlist, and are deleted then; Dir is removed when the output ends
//   - a joint, a jump of the segmenter's reader, and both ends of a slate
//     get EXT-X-DISCONTINUITY; media and discontinuity sequence only go up
//   - no data for SlateAfter: slate segments follow in real time until the
//     channel has a start point again
package hls

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Options of an output.
type Options struct {
	Dir          string        // segment files; created, and removed when the output ends
	Window       int           // segments in the playlist; at least 6 (default 6)
	Linger       int           // segments kept as files after they left the playlist (default Window)
	MinSegment   time.Duration // shorter GOPs are joined into one segment (default 2 s)
	MaxSegment   time.Duration // a GOP longer than this is cut off; the next segment starts at the next start point (default 30 s)
	SlateAfter   time.Duration // no data this long starts the slate (default 2 s)
	SlatePicture time.Duration // picture interval of the slate (default 500 ms, rounded to the channel's frame duration)
	FirstSeq     uint64        // media sequence of the first segment (continuing an earlier output)
	FirstDisc    uint64        // discontinuity sequence at the start
	Carry        *Window       // the window of the same channel's output before an agent upgrade (carry.go)
	Log          *slog.Logger
}

func (o Options) withDefaults() Options {
	if o.Window < 6 {
		o.Window = 6
	}
	if o.Linger <= 0 {
		o.Linger = o.Window
	}
	d := func(v *time.Duration, def time.Duration) {
		if *v <= 0 {
			*v = def
		}
	}
	d(&o.MinSegment, 2*time.Second)
	d(&o.MaxSegment, 30*time.Second)
	d(&o.SlateAfter, 2*time.Second)
	d(&o.SlatePicture, 500*time.Millisecond)
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return o
}

// ticks: multiplied first – a second is no whole number of nanoseconds per
// tick, and 2 s as 180001 ticks made every segment wait for one more GOP.
func ticks(d time.Duration) int64 {
	return int64(d) * (ts.ClockHz / 10_000) / int64(time.Second/10_000)
}

// Segment is one segment of the output.
type Segment struct {
	Seq      uint64
	Duration int64 // 90 kHz
	Disc     bool  // EXT-X-DISCONTINUITY before it
	Slate    bool
	Size     int64
	// At and End: the positions in the channel's buffer of its first packet
	// and of the start point it ended at, when its bytes are the channel's own
	// between two start points (End > At); else both 0.
	At, End int64
	Picture uint8 // the stream type of its picture (0: it has none, or it is not known)
	path    string
	at      time.Time // published (zero: taken over from before an upgrade)
}

// Status is a snapshot of an output.
type Status struct {
	Ready                 bool
	Slate                 bool    // slate segments are being written
	Segments              int     // in the playlist
	MediaSequence         uint64  // of the first segment in the playlist
	DiscontinuitySequence uint64  // of the first segment in the playlist
	TargetDuration        int     // seconds
	SegmentSeconds        float64 // mean duration of the source segments in the playlist (not slate, not cut short by a gap)
	LastSegmentSeconds    float64
	SlateSegments         uint64 // written since the start
	Discontinuities       uint64 // since the start
	Bandwidth             int64  // highest bit rate of a segment in the playlist (bit/s)
	DiskBytes             int64  // segment files, lingering ones included
}

// Output is one channel's HLS output.
type Output struct {
	opt Options

	mu        sync.Mutex
	segs      []Segment // oldest first; the newest Window ones are in the playlist
	nextSeq   uint64
	discSeq   uint64
	discs     uint64
	maxDur    int64
	slate     bool
	slateSegs uint64
	joint     uint64          // the newest segment after a discontinuity that is no slate (Rate)
	full      map[uint64]bool // segments that ended at a start point
	endDisc   uint64          // Resume's discontinuity sequence once the output ended
	ended     bool
	shift     int64   // the segmenter's timestamp shift (segmenter.shift)
	keep      bool    // KeepFiles: the files outlive the output (an agent upgrade)
	kept      *Window // the window when the output ended with keep
	open      *OpenSegment
	goOn      func(*segmenter)   // writes the old output's open segment on
	end       context.CancelFunc // End
	ready     chan struct{}
	live      bool // caughtUp
	done      chan struct{}

	follow atomic.Pointer[follower] // the lower qualities' copy of what is written (follow.go)
}

// Start runs an output: open returns the reader of the channel's output
// (it may wait for the first start point). The output ends when the reader
// is closed (the channel stopped) or ctx ends; then its files are removed.
func Start(ctx context.Context, opt Options, open func(context.Context) (*buffer.Reader, error)) *Output {
	opt = opt.withDefaults()
	ctx, end := context.WithCancel(ctx)
	o := &Output{opt: opt, nextSeq: opt.FirstSeq, discSeq: opt.FirstDisc, full: map[uint64]bool{}, end: end,
		ready: make(chan struct{}), done: make(chan struct{})}
	if opt.Carry != nil {
		o.adopt(*opt.Carry)
		opt.FirstSeq = o.nextSeq // the next segment is a discontinuity
	}
	go func() {
		defer close(o.done)
		defer end()
		defer o.cleanup()
		if err := os.MkdirAll(opt.Dir, 0o750); err != nil {
			opt.Log.Error("hls: segment directory", "err", err)
			return
		}
		s := newSegmenter(o, opt)
		if o.goOn != nil {
			o.goOn(s)
		}
		rd, err := open(ctx)
		if err != nil {
			s.leave()
			return
		}
		s.run(ctx, rd)
	}()
	return o
}

func newSegmenter(o *Output, opt Options) *segmenter {
	return &segmenter{o: o, opt: opt, discNext: opt.FirstSeq > 0, frameDur: 3600, audio: map[uint16]*audioStream{},
		live: map[uint16]*pesTimes{}, shift: o.shift}
}

// Ready is closed when the first segment is in the playlist.
func (o *Output) Ready() <-chan struct{} { return o.ready }

// Done is closed when the output has ended and its files are gone.
func (o *Output) Done() <-chan struct{} { return o.done }

// Resume returns the media and discontinuity sequence a following output of
// the same channel starts with (its first segment is a discontinuity).
func (o *Output) Resume() (seq, disc uint64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ended {
		return o.nextSeq, o.endDisc
	}
	disc = o.discSeq
	for _, s := range o.playlist() {
		if s.Disc {
			disc++
		}
	}
	return o.nextSeq, disc
}

func (o *Output) cleanup() {
	_, disc := o.Resume()
	o.mu.Lock()
	o.endDisc, o.ended = disc, true
	keep := o.keep
	if keep {
		o.kept = o.windowLocked()
	}
	o.segs = nil
	o.mu.Unlock()
	if keep {
		return
	}
	if err := os.RemoveAll(o.opt.Dir); err != nil {
		o.opt.Log.Warn("hls: removing segments", "err", err)
	}
}

// playlist returns the segments in the playlist; o.mu is held.
func (o *Output) playlist() []Segment {
	if len(o.segs) > o.opt.Window {
		return o.segs[len(o.segs)-o.opt.Window:]
	}
	return o.segs
}

// publish adds a finished segment (its file named tmp) to the playlist.
func (o *Output) publish(tmp string, s Segment, full bool) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	s.Seq, s.at = o.nextSeq, time.Now()
	s.path = filepath.Join(o.opt.Dir, strconv.FormatUint(s.Seq, 10)+".ts")
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	o.nextSeq++
	o.segs = append(o.segs, s)
	if full && !s.Slate {
		o.full[s.Seq] = true
	}
	if s.Disc {
		o.discs++
		if !s.Slate {
			o.joint = s.Seq
		}
	}
	if n := len(o.segs); n > o.opt.Window && o.segs[n-o.opt.Window-1].Disc {
		o.discSeq++ // a segment with a discontinuity left the playlist
	}
	for len(o.segs) > o.opt.Window+o.opt.Linger {
		_ = os.Remove(o.segs[0].path)
		delete(o.full, o.segs[0].Seq)
		o.segs = o.segs[1:]
	}
	o.maxDur = max(o.maxDur, s.Duration)
	o.slate = s.Slate
	if s.Slate {
		o.slateSegs++
	}
	o.readyLocked()
	return nil
}

// readyLocked tells the waiting playlist requests that there is a segment,
// once the segmenter has read what the channel held at its start: the first
// playlist then lists all of it and not only its first segment. o.mu is held.
func (o *Output) readyLocked() {
	if !o.live || len(o.segs) == 0 {
		return
	}
	select {
	case <-o.ready:
	default:
		close(o.ready)
	}
}

// caughtUp: the segmenter has read the channel's buffer to its end.
func (o *Output) caughtUp() {
	o.mu.Lock()
	o.live = true
	o.readyLocked()
	o.mu.Unlock()
}

func (o *Output) setShift(v int64) {
	o.mu.Lock()
	o.shift = v
	o.mu.Unlock()
}

// targetLocked is EXT-X-TARGETDURATION; o.mu is held.
func (o *Output) targetLocked() int {
	return max(1, int((o.maxDur+ts.ClockHz-1)/ts.ClockHz))
}

// Playlist renders the live media playlist; query is appended to every
// segment URI (the session parameter, "" for none).
func (o *Output) Playlist(query string) []byte {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.render(o.playlist(), o.discSeq, "", query)
}

// PlaylistAs is Playlist with the segment names of the variant name, for a
// player that goes on with a variant that is gone: a segment it knows keeps
// its address. nil: the channel's picture is in another codec than a variant's.
func (o *Output) PlaylistAs(name, query string) []byte {
	o.mu.Lock()
	defer o.mu.Unlock()
	pl := o.playlist()
	first := len(pl)
	for first > 0 && pl[first-1].StandsIn() {
		first--
	}
	if first == len(pl) {
		return nil
	}
	return o.render(pl[first:], discsBefore(pl[:first], o.discSeq), name+"-", query)
}

// render writes the live media playlist of pl, whose first segment has the
// discontinuity sequence disc; prefix goes before every segment's number.
// o.mu is held.
func (o *Output) render(pl []Segment, disc uint64, prefix, query string) []byte {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n")
	fmt.Fprintf(&b, "#EXT-X-TARGETDURATION:%d\n", o.targetLocked())
	var first uint64
	if len(pl) > 0 {
		first = pl[0].Seq
	} else {
		first = o.nextSeq
	}
	fmt.Fprintf(&b, "#EXT-X-MEDIA-SEQUENCE:%d\n#EXT-X-DISCONTINUITY-SEQUENCE:%d\n#EXT-X-INDEPENDENT-SEGMENTS\n", first, disc)
	for _, s := range pl {
		if s.Disc {
			b.WriteString("#EXT-X-DISCONTINUITY\n")
		}
		fmt.Fprintf(&b, "#EXTINF:%.3f,\n%s%d.ts%s\n", float64(s.Duration)/ts.ClockHz, prefix, s.Seq, query)
	}
	return []byte(b.String())
}

// Span returns where segment seq lies in the channel's buffer (Segment.At,
// End); false: it is not the channel's own bytes between two start points
// (a slate, a cut, shifted timestamps), or it is gone.
func (o *Output) Span(seq uint64) (at, end int64, ok bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.segs) == 0 || seq < o.segs[0].Seq || seq >= o.nextSeq {
		return 0, 0, false
	}
	s := o.segs[seq-o.segs[0].Seq]
	return s.At, s.End, s.End > s.At
}

// Lookup results.
const (
	Found  = iota
	Gone   // left the window (or the output ended): the client should rejoin
	NotYet // not written yet
)

// Lookup finds segment seq's file.
func (o *Output) Lookup(seq uint64) (path string, state int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if seq >= o.nextSeq {
		select {
		case <-o.done:
			return "", Gone
		default:
		}
		return "", NotYet
	}
	if len(o.segs) == 0 || seq < o.segs[0].Seq {
		return "", Gone
	}
	return o.segs[seq-o.segs[0].Seq].path, Found
}

// Status returns a snapshot.
func (o *Output) Status() Status {
	o.mu.Lock()
	defer o.mu.Unlock()
	pl := o.playlist()
	st := Status{Slate: o.slate, Segments: len(pl), DiscontinuitySequence: o.discSeq, TargetDuration: o.targetLocked(),
		SlateSegments: o.slateSegs, Discontinuities: o.discs, MediaSequence: o.nextSeq}
	select {
	case <-o.ready:
		st.Ready = true
	default:
	}
	if len(pl) > 0 {
		st.MediaSequence = pl[0].Seq
		st.LastSegmentSeconds = float64(pl[len(pl)-1].Duration) / ts.ClockHz
	}
	var sum int64
	var n int
	for _, s := range pl {
		if o.full[s.Seq] {
			sum += s.Duration
			n++
		}
		if s.Duration > 0 {
			st.Bandwidth = max(st.Bandwidth, s.Size*8*ts.ClockHz/s.Duration)
		}
	}
	if n > 0 {
		st.SegmentSeconds = float64(sum) / float64(n) / ts.ClockHz
	}
	for _, s := range o.segs {
		st.DiskBytes += s.Size
	}
	return st
}

// openFile is a segment being written.
type openFile struct {
	f         *os.File
	w         *bufio.Writer
	tmp       string
	size      int64
	disc      bool
	at        int64 // the channel's position of its first packet
	own       bool  // the channel's bytes as they are (no shift)
	first     int64 // first DTS of the key stream
	haveFirst bool
	last      int64 // last DTS of the key stream

	tee  bool   // somebody follows: what is written goes into copy too
	copy []byte // not passed on yet (segmenter.pass)
}

func (s *segmenter) create(disc bool) (*openFile, error) {
	tmp := filepath.Join(s.opt.Dir, "w"+strconv.Itoa(s.tmpN)+".tmp")
	s.tmpN++
	f, err := os.Create(tmp)
	if err != nil {
		return nil, err
	}
	o := &openFile{f: f, w: bufio.NewWriterSize(f, 64<<10), tmp: tmp, disc: disc}
	if s.fw != nil {
		o.tee = true
		s.fw.f(Piece{Begin: true, Seq: s.o.next(), Disc: disc})
	}
	return o, nil
}

func (f *openFile) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	f.size += int64(n)
	if f.tee {
		f.copy = append(f.copy, p[:n]...)
	}
	return n, err
}

func (f *openFile) close() error {
	err := f.w.Flush()
	if cerr := f.f.Close(); err == nil {
		err = cerr
	}
	return err
}

func (f *openFile) discard() {
	_ = f.f.Close()
	_ = os.Remove(f.tmp)
}
