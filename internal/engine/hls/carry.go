package hls

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Window is an output's segments as an agent upgrade hands them to the new
// process: the files stay where they are until the new output takes them
// into its own directory, so a playlist a player holds keeps working.
type Window struct {
	Dir      string          `json:"dir"` // the old output's directory
	Segments []WindowSegment `json:"segments"`
	NextSeq  uint64          `json:"next_seq"`
	DiscSeq  uint64          `json:"disc_seq"` // of the first segment in the playlist
	MaxDur   int64           `json:"max_dur"`  // 90 kHz: EXT-X-TARGETDURATION never goes down
	Discs    uint64          `json:"discs"`
	Slates   uint64          `json:"slates"`
	Shift    int64           `json:"shift,omitempty"` // 90 kHz: the timestamp shift after slates (segmenter.shift)
	Open     *OpenSegment    `json:"open,omitempty"`  // the segment that was being written
}

// OpenSegment is a segment that is not complete: the next output goes on
// writing it, when the channel's output goes on with the next packet.
type OpenSegment struct {
	File     string `json:"file"`
	Size     int64  `json:"size"`
	Disc     bool   `json:"disc,omitempty"`
	First    int64  `json:"first"` // 90 kHz: the key stream's first and last DTS
	Last     int64  `json:"last"`
	FrameDur int64  `json:"frame_dur"`
	PAT      []byte `json:"pat"` // the packets of the tables in force
	PMT      []byte `json:"pmt"`
}

// WindowSegment is one segment of a Window.
type WindowSegment struct {
	Seq      uint64 `json:"seq"`
	Duration int64  `json:"duration"`
	Disc     bool   `json:"disc,omitempty"`
	Slate    bool   `json:"slate,omitempty"`
	Full     bool   `json:"full,omitempty"`
	Size     int64  `json:"size"`
	Picture  uint8  `json:"picture,omitempty"`
}

// KeepFiles makes the output leave its segment files when it ends; Kept
// then returns them.
func (o *Output) KeepFiles() {
	o.mu.Lock()
	o.keep = true
	o.mu.Unlock()
}

// End ends the output as soon as it has written what the channel has sent.
func (o *Output) End() { o.end() }

// Kept returns the window of an output that ended after KeepFiles.
func (o *Output) Kept() (Window, bool) {
	select {
	case <-o.done:
	default:
		return Window{}, false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.kept == nil {
		return Window{}, false
	}
	return *o.kept, true
}

// windowLocked; o.mu is held.
func (o *Output) windowLocked() *Window {
	w := &Window{Open: o.open, Dir: o.opt.Dir, NextSeq: o.nextSeq, DiscSeq: o.discSeq, MaxDur: o.maxDur, Discs: o.discs, Slates: o.slateSegs, Shift: o.shift}
	for _, s := range o.segs {
		w.Segments = append(w.Segments, WindowSegment{Seq: s.Seq, Duration: s.Duration, Disc: s.Disc, Slate: s.Slate, Full: o.full[s.Seq], Size: s.Size, Picture: s.Picture})
	}
	return w
}

// adopt takes a handed window: its files move into this output's directory
// (same file system) and its segments open the playlist. A segment whose
// file is missing ends the adopted part there (the playlist must not have
// a hole), so in the worst case the output starts empty.
func (o *Output) adopt(w Window) {
	if w.Dir == "" || filepath.Clean(w.Dir) == filepath.Clean(o.opt.Dir) {
		return
	}
	if err := os.MkdirAll(o.opt.Dir, 0o750); err != nil {
		return
	}
	defer os.RemoveAll(w.Dir) // what is left of the old output
	o.adoptOpen(w)
	var segs []Segment
	full := map[uint64]bool{}
	for i, s := range w.Segments {
		if i > 0 && s.Seq != w.Segments[i-1].Seq+1 {
			segs = segs[:0] // not contiguous: keep only what follows
		}
		name := strconv.FormatUint(s.Seq, 10) + ".ts"
		dst := filepath.Join(o.opt.Dir, name)
		if err := os.Rename(filepath.Join(w.Dir, name), dst); err != nil {
			segs = segs[:0] // keep only a contiguous run that ends at the newest
			continue
		}
		segs = append(segs, Segment{Seq: s.Seq, Duration: s.Duration, Disc: s.Disc, Slate: s.Slate, Size: s.Size, Picture: s.Picture, path: dst})
		if s.Full {
			full[s.Seq] = true
		}
	}
	if len(segs) > 0 && segs[len(segs)-1].Seq+1 != w.NextSeq {
		segs = nil
	}
	o.nextSeq = max(o.nextSeq, w.NextSeq)
	o.discs, o.slateSegs = w.Discs, w.Slates
	o.shift = w.Shift & ts.TimeMask
	if len(segs) == 0 {
		o.discSeq = max(o.discSeq, w.DiscSeq)
		return
	}
	o.segs, o.full, o.maxDur = segs, full, w.MaxDur
	// the discontinuity sequence belongs to the first segment in the
	// playlist; it is the same window, so it is the old value
	o.discSeq = w.DiscSeq
	oldPL := w.Segments[len(w.Segments)-min(o.opt.Window, len(w.Segments)):]
	if lost := len(oldPL) - len(segs); lost > 0 {
		// files of the playlist's oldest segments were missing: it now starts
		// later, so the discontinuities that left it count
		for _, s := range oldPL[:lost] {
			if s.Disc {
				o.discSeq++
			}
		}
	}
	o.slate = segs[len(segs)-1].Slate
	close(o.ready)
}

// leave ends the segment that is being written: its file stays for the next
// output when the output's files do and the segment can be gone on with.
func (s *segmenter) leave() {
	f := s.cur
	if f == nil {
		return
	}
	s.o.mu.Lock()
	keep := s.o.keep
	s.o.mu.Unlock()
	if !keep || s.slating || s.discNext || !f.haveFirst || s.pat == nil || s.pmt == nil || f.close() != nil {
		f.discard()
		return
	}
	s.o.mu.Lock()
	s.o.open = &OpenSegment{File: filepath.Base(f.tmp), Size: f.size, Disc: f.disc, First: f.first, Last: f.last, FrameDur: s.frameDur,
		PAT: s.pat, PMT: s.pmt}
	s.o.mu.Unlock()
}

// adoptOpen takes the file of the segment the old output was writing.
func (o *Output) adoptOpen(w Window) {
	p := w.Open
	if p == nil || p.File != filepath.Base(p.File) || len(p.PAT) != ts.PacketSize || len(p.PMT) != ts.PacketSize || p.FrameDur <= 0 {
		return
	}
	tmp := filepath.Join(o.opt.Dir, "open.tmp")
	if os.Rename(filepath.Join(w.Dir, p.File), tmp) != nil {
		return
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		_ = os.Remove(tmp)
		return
	}
	o.goOn = func(s *segmenter) {
		s.cur = &openFile{f: f, w: bufio.NewWriterSize(f, 64<<10), tmp: tmp, size: p.Size, disc: p.Disc, first: p.First, haveFirst: true, last: p.Last}
		s.discNext, s.frameDur, s.lastDTS, s.haveDTS = false, p.FrameDur, p.Last, true
		s.scan(p.PAT)
		s.scan(p.PMT)
	}
}
