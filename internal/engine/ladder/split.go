package ladder

import (
	"github.com/IPTVOS/iptvos/internal/engine/hls"
	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// tables reads the program's tables.
type tables struct {
	pat, pmt ts.Section
	pmtPID   uint16
	vid      uint16 // 0: no picture, or not known yet
	typ      uint8
	known    bool // the program is known
}

// read takes a packet; true: it was one of the tables'.
func (t *tables) read(p []byte) bool {
	switch pid := ts.PID(p); {
	case pid == ts.PIDPAT:
		if sec, ok := t.pat.Write(p); ok {
			if _, n, ok := ts.ParsePAT(sec); ok {
				t.pmtPID = n
			}
		}
		return true
	case t.pmtPID != 0 && pid == t.pmtPID:
		if sec, ok := t.pmt.Write(p); ok {
			if m, ok := ts.ParsePMT(sec); ok {
				t.vid, t.typ, t.known = 0, 0, true
				for _, s := range m.Streams {
					if ts.IsVideo(s.Type) {
						t.vid, t.typ = s.PID, s.Type
						break
					}
				}
			}
		}
		return true
	}
	return false
}

// A feed is a piece of the channel's picture on its way to the qualities.
type feed struct {
	begin bool   // a segment begins with it
	seq   uint64 // of begin
	key   int64  // of begin: the PTS of the segment's first picture, as the channel has it
	fresh bool   // of begin: another FFmpeg from here on
	base  int64  // what was added to the timestamps
	data  []byte // whole packets, shared: not to be changed
}

// splitter takes the picture out of the output's segments.
type splitter struct {
	l      *Ladder
	t      tables
	opened bool // a segment began and its first picture is being collected
	seq    uint64
	disc   bool
	first  []byte // the packets of the first picture

	started bool // a segment was handed on since the reset
	base    int64
	from    int64 // the PTS base belongs to
	last    int64 // the newest DTS
	cc      uint8
	now     probe.Video // the newest segment's picture
	learn   bool        // read the newest segment when the next one begins
}

// reset: pieces were lost; go on with the next segment.
func (s *splitter) reset() { *s = splitter{l: s.l, now: s.now} }

func (s *splitter) piece(p hls.Piece) {
	if p.Begin {
		if s.learn {
			s.learn = false
			s.l.learn()
		}
		s.opened, s.seq, s.disc, s.first = true, p.Seq, p.Disc, nil
		s.t.known = false
		return
	}
	var out []byte
	for b := p.Data; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		q := b[:ts.PacketSize]
		if s.t.read(q) {
			if s.opened && s.t.known && s.t.vid == 0 && s.now.Codec != "" {
				s.now = probe.Video{} // the channel lost its picture
				s.l.began(s.seq, nil, true)
			}
			continue
		}
		if s.t.vid == 0 || ts.PID(q) != s.t.vid || !ts.HasPayload(q) {
			continue
		}
		if s.opened {
			if ts.PUSI(q) && len(s.first) > 0 { // the first picture is complete
				s.begin()
			} else {
				if len(s.first) > 0 || ts.PUSI(q) {
					s.first = append(s.first, q...)
				}
				continue
			}
		}
		if s.started {
			out = append(out, s.packet(q)...)
		}
	}
	if len(out) > 0 {
		s.l.give(feed{data: out})
	}
}

// packet readies a packet for FFmpeg, in its place.
func (s *splitter) packet(q []byte) []byte {
	ts.SetCC(q, s.cc)
	s.cc = (s.cc + 1) & 0x0F
	ts.ShiftPCR(q, s.base)
	if ts.PUSI(q) {
		if _, dts, ok := ts.PESTimes(q); ok {
			s.last = dts
		}
		ts.ShiftPES(q, s.base)
	}
	return q
}

// begin hands the segment's first picture on.
func (s *splitter) begin() {
	s.opened = false
	pts, dts, ok := ts.PESTimes(s.first)
	if !ok {
		return
	}
	psi := hls.Tables(s.t.vid, s.t.typ)
	v := s.now
	if r := probe.Probe(append(psi, s.first...)); r.Video != nil && (r.Video.Width > 0 || r.Video.Codec != s.now.Codec) {
		v = *r.Video
		v.FPS = 0
	}
	changed := v != s.now
	s.now = v
	s.learn = s.learn || changed
	s.l.began(s.seq, &v, changed)
	// a discontinuity: what FFmpeg holds of the time before it comes at once
	// when its input ends, not when enough of the new one is there
	fresh := !s.started || changed || s.disc
	if !fresh {
		gap := ts.Diff(dts, s.last)
		fresh = gap < 0 || gap > jumpAfter || ts.Diff(pts, s.from) > freshAfter
	}
	if fresh {
		s.base, s.from, s.cc = ts.Add(baseAhead, -pts), pts, 0
	}
	s.started = true
	for b := s.first; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		s.packet(b[:ts.PacketSize])
	}
	// the tables go before every segment: a quality may start with any of them
	s.l.give(feed{begin: true, seq: s.seq, key: pts, fresh: fresh, base: s.base, data: append(hls.Tables(s.t.vid, s.t.typ), s.first...)})
	s.first = nil
}
