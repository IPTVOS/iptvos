package hls

import (
	"os"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Piece is a piece of an output's segments as they are written, for whoever
// follows the output (Follow): the lower qualities of the channel are made
// from it, so they have the same segments, numbers, discontinuities and
// timestamps, slate included, and the channel is read once.
type Piece struct {
	Begin bool   // a segment begins
	Seq   uint64 // of Begin: its number. A segment that is thrown away leaves its number to the next one
	Disc  bool   // of Begin: a discontinuity before it
	Data  []byte // whole packets of the segment that began last; the follower's own
}

type follower struct{ f func(Piece) }

// Follow has f get what the output writes from now on, in the order it is
// written; nil: nobody. It begins with the newest finished segment and what
// is there of the open one. f runs in the segmenter: it must not wait.
func (o *Output) Follow(f func(Piece)) {
	if f == nil {
		o.follow.Store(nil)
		return
	}
	o.follow.Store(&follower{f})
}

// next is the number the next published segment gets.
func (o *Output) next() uint64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.nextSeq
}

// Newest is the newest finished segment and its file; false: there is none.
func (o *Output) Newest() (Segment, string, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.segs) == 0 {
		return Segment{}, "", false
	}
	s := o.segs[len(o.segs)-1]
	return s, s.path, true
}

// follow switches to another follower and gives it what there is already.
func (s *segmenter) follow(fw *follower) {
	s.fw = fw
	if s.cur != nil {
		s.cur.tee, s.cur.copy = fw != nil, nil
	}
	if fw == nil {
		return
	}
	if seg, path, ok := s.o.Newest(); ok {
		if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
			fw.f(Piece{Begin: true, Seq: seg.Seq, Disc: seg.Disc})
			fw.f(Piece{Data: b})
		}
	}
	if s.cur == nil {
		return
	}
	fw.f(Piece{Begin: true, Seq: s.o.next(), Disc: s.cur.disc})
	if s.cur.w.Flush() != nil { // the next write fails as well and is reported there
		return
	}
	if b, err := os.ReadFile(s.cur.tmp); err == nil && len(b) >= ts.PacketSize {
		fw.f(Piece{Data: b[:len(b)/ts.PacketSize*ts.PacketSize]})
	}
}

// pass gives the follower what was written to f since the last time.
func (s *segmenter) pass(f *openFile) {
	if !f.tee || len(f.copy) == 0 {
		return
	}
	if s.fw != nil {
		s.fw.f(Piece{Data: f.copy})
	}
	f.copy = nil
}
