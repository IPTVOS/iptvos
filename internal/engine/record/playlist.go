package record

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Seg is one HLS segment of the recording: the GOPs that share a Seq, or
// one gap entry of a hole (Gap).
type Seg struct {
	Seq     uint64
	Start   int64 // unix ms
	Media   int64 // 90 kHz (0: unknown)
	Wall    int64 // ms
	Disc    bool  // a discontinuity (or hole) before it
	DiscSeq uint32
	Recs    int
	Gap     bool // a gap entry: no media (EXT-X-GAP); its URI answers 404
}

// Seconds is the segment's duration for EXTINF: by the media clock when
// known, else by the wall clock.
func (s Seg) Seconds() float64 {
	if s.Media > 0 {
		return float64(s.Media) / ts.ClockHz
	}
	return float64(s.Wall) / 1000
}

// end is the wall time after the segment, unix ms.
func (s Seg) end() int64 { return s.Start + max(s.Wall, 1) }

// ceilSeconds is the duration rounded up as EXT-X-TARGETDURATION needs it.
func (s Seg) ceilSeconds() int { return int(math.Ceil(s.Seconds() - 0.001)) }

// Segments groups records (oldest first) into segments.
func Segments(recs []Rec) []Seg {
	var out []Seg
	for _, r := range recs {
		if n := len(out); n > 0 && out[n-1].Seq == r.Seq {
			s := &out[n-1]
			if s.Media > 0 && r.Media > 0 {
				s.Media += r.Media
			} else {
				s.Media = 0 // unknown for a part: the wall clock counts
			}
			s.Wall = r.End() - s.Start
			s.Recs++
			continue
		}
		out = append(out, Seg{Seq: r.Seq, Start: r.Start, Media: r.Media, Wall: r.Wall, Disc: r.Disc(), DiscSeq: r.DiscSeq, Recs: 1})
	}
	return out
}

// gapEntries lists the gap entries of the hole after segment prev (oldest
// first) that start at or before upTo, at most the last keep of them. The
// writer reserved their numbers: those between prev's and next's (the
// first segment after the hole, starting at nextStart); next 0: the hole
// still lasts (the entries go on as long as needed). A hole of H ms gets
// c = ceil(H / gap) entries of gap ms, the last one shorter; when more
// numbers were reserved (after a crash) the last c−1+… entries share the
// rest. So an entry keeps its number, start and (but for the last one of a
// running hole) its duration from one playlist to the next.
func gapEntries(prev Seg, next uint64, nextStart, upTo int64, keep int, gap int64) []Seg {
	from := prev.end()
	if keep <= 0 || upTo < from || (next != 0 && next <= prev.Seq+1) {
		return nil
	}
	var m, c, h int64 // entries, entries of full length, hole length
	if next == 0 {
		m, c = math.MaxInt64/2, math.MaxInt64/2
	} else {
		m, h = int64(next-prev.Seq-1), max(nextStart-from, 0)
		c = max(gapCount(h, gap), 1)
	}
	at := func(k int64) (start, dur int64) {
		switch {
		case m >= c && k < c-1:
			return from + k*gap, gap
		case m >= c:
			if next == 0 { // a running hole: full length until it ends
				return from + k*gap, gap
			}
			rest, parts, j := h-(c-1)*gap, m-(c-1), k-(c-1)
			return from + (c-1)*gap + rest*j/parts, rest*(j+1)/parts - rest*j/parts
		default: // fewer numbers than the hole needs (not written by this writer): spread over them
			return from + h*k/m, h*(k+1)/m - h*k/m
		}
	}
	// the last entry that starts at or before upTo
	last := int64(sort.Search(int(min(m, 1<<40)), func(i int) bool { s, _ := at(int64(i)); return s > upTo })) - 1
	if last < 0 {
		return nil
	}
	first := max(0, last-int64(keep)+1)
	out := make([]Seg, 0, last-first+1)
	for k := first; k <= last; k++ {
		st, d := at(k)
		out = append(out, Seg{Seq: prev.Seq + 1 + uint64(k), Start: st, Wall: max(d, 1), DiscSeq: prev.DiscSeq, Gap: true})
	}
	return out
}

// withGaps inserts the gap entries of the holes between segs.
func (a *Archive) withGaps(segs []Seg) []Seg {
	out := make([]Seg, 0, len(segs))
	for i, s := range segs {
		if i > 0 {
			out = append(out, gapEntries(segs[i-1], s.Seq, s.Start, math.MaxInt64, math.MaxInt, a.opt.gapMs())...)
		}
		out = append(out, s)
	}
	return out
}

// Playlist kinds.
const (
	VOD   = "VOD"   // a finished programme: every segment, EXT-X-ENDLIST
	Event = "EVENT" // a running programme: segments are added until it ends
	Live  = ""      // a sliding window (Minute Delay)
)

// Playlist writes an HLS media playlist over segs. A discontinuity before a
// segment (after a hole or a joint) gets EXT-X-DISCONTINUITY and
// EXT-X-PROGRAM-DATE-TIME; the first segment carries the date as well. A
// gap entry gets EXT-X-GAP. target is the EXT-X-TARGETDURATION (raised if a
// segment is longer). end adds EXT-X-ENDLIST.
func Playlist(segs []Seg, kind string, end bool, target int, uri func(Seg) string) []byte {
	var sb strings.Builder
	for _, s := range segs {
		target = max(target, s.ceilSeconds())
	}
	sb.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-INDEPENDENT-SEGMENTS\n")
	fmt.Fprintf(&sb, "#EXT-X-TARGETDURATION:%d\n", max(target, 1))
	if kind != Live {
		fmt.Fprintf(&sb, "#EXT-X-PLAYLIST-TYPE:%s\n", kind)
	}
	if len(segs) > 0 {
		fmt.Fprintf(&sb, "#EXT-X-MEDIA-SEQUENCE:%d\n", segs[0].Seq)
		fmt.Fprintf(&sb, "#EXT-X-DISCONTINUITY-SEQUENCE:%d\n", segs[0].DiscSeq)
	}
	for i, s := range segs {
		if i > 0 && s.Disc {
			sb.WriteString("#EXT-X-DISCONTINUITY\n")
		}
		if i == 0 || s.Disc {
			fmt.Fprintf(&sb, "#EXT-X-PROGRAM-DATE-TIME:%s\n", time.UnixMilli(s.Start).UTC().Format("2006-01-02T15:04:05.000Z"))
		}
		if s.Gap {
			sb.WriteString("#EXT-X-GAP\n")
		}
		fmt.Fprintf(&sb, "#EXTINF:%.3f,\n%s\n", s.Seconds(), uri(s))
	}
	if end {
		sb.WriteString("#EXT-X-ENDLIST\n")
	}
	return []byte(sb.String())
}

// Target is the archive's EXT-X-TARGETDURATION in seconds: at least twice
// the joining length (8 s by default), else its longest segment since it
// was opened. It only goes up while the archive lives, so a running
// playlist's target stays the same unless a segment longer than any before
// is recorded.
func (a *Archive) Target() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.target
}

// CatchupPlaylist is the playlist of [from, to) (unix ms): an EVENT
// playlist while the programme runs (to is in the future and the channel is
// being recorded), else a VOD playlist. Only complete segments are listed;
// a hole between them is listed as gap entries (EXT-X-GAP), so the
// playlist's timeline is the wall clock's. ok is false when nothing of the
// span is recorded, or no segment of it is complete yet.
func (a *Archive) CatchupPlaylist(from, to int64, uri func(Seg) string) (pl []byte, kind string, ok bool, err error) {
	recs, err := a.Range(from, to)
	if err != nil || len(recs) == 0 {
		return nil, "", false, err
	}
	segs := Segments(recs)
	// the first and the last segment may reach outside the span: whole
	// segments are served, so their whole durations are listed
	for _, i := range []int{0, len(segs) - 1} {
		if full, _, err := a.Segment(segs[i].Seq); err == nil {
			if f := Segments(full); len(f) == 1 {
				segs[i] = f[0]
			}
		}
	}
	// a segment still being written is never listed; until it is complete,
	// or while the span has not ended, the playlist is EVENT (no ENDLIST:
	// once sent, it cannot be taken back)
	running := to > a.opt.Now().UnixMilli()
	if _, complete, err := a.Segment(segs[len(segs)-1].Seq); err == nil && !complete {
		segs = segs[:len(segs)-1]
		running = true
		if len(segs) == 0 { // nothing to play yet: a player gives up on an empty playlist
			return nil, "", false, nil
		}
	}
	kind = VOD
	if running {
		kind = Event
	}
	return Playlist(a.withGaps(segs), kind, !running, a.Target(), uri), kind, true, nil
}

// DelayPlaylist is the sliding playlist of a channel delayed by delay: the
// newest window entries that started at or before now − delay. A hole is
// listed as gap entries (EXT-X-GAP), also while it lasts, so a viewer plays
// through a hole of any length. ok is false when the recording does not
// reach back that far.
func (a *Archive) DelayPlaylist(delay time.Duration, window int, uri func(Seg) string) ([]byte, bool, error) {
	pos := a.opt.Now().Add(-delay).UnixMilli()
	last, ok, err := a.before(pos)
	if err != nil || !ok {
		return nil, false, err
	}
	back := max(int64(window)*a.opt.MinSegment.Milliseconds()*4, a.opt.MaxGOP.Milliseconds()*int64(window))
	recs, err := a.Range(last.Start-back, pos+1)
	if err != nil || len(recs) == 0 {
		return nil, false, err
	}
	segs := Segments(recs)
	for len(segs) > 0 && segs[len(segs)-1].Start > pos {
		segs = segs[:len(segs)-1]
	}
	if len(segs) == 0 {
		return nil, false, nil
	}
	if full, complete, err := a.Segment(segs[len(segs)-1].Seq); err == nil {
		if !complete {
			segs = segs[:len(segs)-1]
		} else if f := Segments(full); len(f) == 1 {
			segs[len(segs)-1] = f[0]
		}
	}
	if len(segs) == 0 {
		return nil, false, nil
	}
	ents := a.withGaps(segs)
	// the hole after the newest segment, up to now − delay
	tail := segs[len(segs)-1]
	nx, known, err := a.after(tail.Seq)
	if err != nil {
		return nil, false, err
	}
	switch {
	case known:
		ents = append(ents, gapEntries(tail, nx.Seq, nx.Start, pos, window, a.opt.gapMs())...)
	case a.attached() && pos-tail.end() > a.opt.HoleMin.Milliseconds():
		// nothing recorded since while a recorder waits for data: the hole
		// still lasts (without a recorder the window stays as it is)
		ents = append(ents, gapEntries(tail, 0, 0, pos, window, a.opt.gapMs())...)
	}
	// a long hole before the look-back: its gap entries (and what was before
	// it) fill the window
	for len(ents) < window && !ents[0].Gap {
		head := ents[0]
		prev, ok, err := a.before(head.Start - 1)
		if err != nil || !ok {
			break
		}
		full, _, err := a.Segment(prev.Seq)
		ps := Segments(full)
		if err != nil || len(ps) != 1 || ps[0].Seq >= head.Seq {
			break
		}
		ents = append(gapEntries(ps[0], head.Seq, head.Start, math.MaxInt64, window-len(ents), a.opt.gapMs()), ents...)
		if len(ents) < window {
			ents = append([]Seg{ps[0]}, ents...)
		}
	}
	if len(ents) > window {
		ents = ents[len(ents)-window:]
	}
	if !ents[0].Gap {
		if full, _, err := a.Segment(ents[0].Seq); err == nil { // the look-back may have cut it
			if f := Segments(full); len(f) == 1 {
				ents[0] = f[0]
			}
		}
	}
	return Playlist(ents, Live, false, a.Target(), uri), true, nil
}
