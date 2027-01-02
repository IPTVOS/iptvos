package hls

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Variant is the playlist of a lower quality of an output. Its segments have
// the output's numbers, durations and discontinuities; each one is the
// quality's own file or, while there is none, a stand-in: the same segment of
// another quality or, if its picture is in the same codec, of the channel
// itself. So of an H.264 channel the playlist is there from the first request
// on and never stops because a conversion does. Of another channel it holds
// only what was converted, and when nothing more comes it is refused: a player
// then takes another quality while it still has something to play. Nobody
// waits for a playlist in either case.
//
// What stands for a number is decided once, when the playlist first names it
// or a player first asks for it, and stays: a player may ask for a segment
// twice, or in parts.
type Variant struct {
	o    *Output
	name string // the prefix of its files and addresses: "<name>-<seq>.ts"

	// Stand finds the stand-in for a segment (the path of a file that stays as
	// long as the output's own); "": there is none.
	Stand func(s Segment) string
	// Wait tells whether the quality's own segment is still to come.
	Wait func(s Segment) bool

	mu     sync.Mutex
	own    map[uint64]variantFile
	choice map[uint64]string // what was decided
	peak   int64             // the highest bit rate of an own segment (bit/s)
	gone   bool              // Remove
}

type variantFile struct {
	path      string
	size, dur int64
}

// NewVariant returns a lower quality of o; name is its key.
func (o *Output) NewVariant(name string) *Variant {
	return &Variant{o: o, name: name, own: map[uint64]variantFile{}, choice: map[uint64]string{}}
}

// Segment finds a segment the output still has.
func (o *Output) Segment(seq uint64) (Segment, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.segs) == 0 || seq < o.segs[0].Seq || seq >= o.nextSeq {
		return Segment{}, false
	}
	return o.segs[seq-o.segs[0].Seq], true
}

// Read returns the channel's own segment seq.
func (o *Output) Read(seq uint64) ([]byte, bool) {
	s, ok := o.Segment(seq)
	if !ok {
		return nil, false
	}
	b, err := os.ReadFile(s.path)
	return b, err == nil
}

// Head returns the first n bytes of the channel's own segment seq.
func (o *Output) Head(seq uint64, n int64) ([]byte, bool) {
	s, ok := o.Segment(seq)
	if !ok {
		return nil, false
	}
	f, err := os.Open(s.path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, n))
	return b, err == nil
}

// Put adds the quality's own segment seq and returns the channel's. false: the
// output no longer has that number.
func (v *Variant) Put(seq uint64, data []byte) (Segment, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	s, ok := v.o.Segment(seq)
	if !ok || v.gone {
		return s, false
	}
	path := filepath.Join(v.o.opt.Dir, v.name+"-"+strconv.FormatUint(seq, 10)+".ts")
	tmp := path + ".tmp"
	if os.WriteFile(tmp, data, 0o640) != nil || os.Rename(tmp, path) != nil { // the output's directory is gone: it ended
		_ = os.Remove(tmp)
		return s, false
	}
	v.own[seq] = variantFile{path: path, size: int64(len(data)), dur: s.Duration}
	if s.Duration > 0 {
		v.peak = max(v.peak, int64(len(data))*8*ts.ClockHz/s.Duration)
	}
	return s, true
}

// Prune drops what the output no longer has.
func (v *Variant) Prune() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.o.mu.Lock()
	first := v.o.nextSeq
	if len(v.o.segs) > 0 {
		first = v.o.segs[0].Seq
	}
	v.o.mu.Unlock()
	for seq, f := range v.own {
		if seq < first {
			_ = os.Remove(f.path)
			delete(v.own, seq)
		}
	}
	for seq := range v.choice {
		if seq < first {
			delete(v.choice, seq)
		}
	}
}

// Remove ends the quality and deletes its files.
func (v *Variant) Remove() {
	v.mu.Lock()
	v.gone = true
	v.mu.Unlock()
	v.Clear()
}

// Clear deletes the quality's files: the channel itself needs the room. What
// stood for a number is decided anew.
func (v *Variant) Clear() {
	v.mu.Lock()
	defer v.mu.Unlock()
	for seq, f := range v.own {
		_ = os.Remove(f.path)
		delete(v.own, seq)
	}
	clear(v.choice)
	v.peak = 0
}

// Again forgets the highest bit rate: from now on the quality is made with
// another limit.
func (v *Variant) Again() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.peak = 0
}

// Own is the file of the quality's own segment seq ("": there is none).
func (v *Variant) Own(seq uint64) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.own[seq].path
}

// decide is the file for s: what was decided, else the own one, else a
// stand-in unless wait says that the own one comes. It asks Stand without
// v.mu: two qualities may stand in for each other.
func (v *Variant) decide(s Segment, wait bool) string {
	v.mu.Lock()
	path := v.choice[s.Seq]
	if path == "" {
		path = v.own[s.Seq].path
	}
	if path != "" {
		v.choice[s.Seq] = path
	}
	v.mu.Unlock()
	if path != "" || wait && v.Wait != nil && v.Wait(s) || v.Stand == nil {
		return path
	}
	if path = v.Stand(s); path == "" {
		return ""
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if was := v.choice[s.Seq]; was != "" {
		return was
	}
	v.choice[s.Seq] = path
	return path
}

// h264Type is H.264's stream type in a PMT: every variant is in it.
const h264Type = 0x1B

// StandsIn tells whether the channel's own segment can stand for a variant's.
func (s Segment) StandsIn() bool { return s.Picture == h264Type }

// discsBefore is the discontinuity sequence disc of a playlist once gone, its
// first segments, left it.
func discsBefore(gone []Segment, disc uint64) uint64 {
	for _, s := range gone {
		if s.Disc {
			disc++
		}
	}
	return disc
}

// Playlist renders the quality's live media playlist; false: nothing of it is
// there and nothing stands in, or it ended while the channel goes on.
func (v *Variant) Playlist(query string) ([]byte, bool) {
	o := v.o
	o.mu.Lock()
	pl := append([]Segment(nil), o.playlist()...)
	disc := o.discSeq
	o.mu.Unlock()
	first, n, hole := 0, 0, false
	for wait := true; n == 0; wait = false { // an empty list helps nobody: rather a stand-in than the wait
		first = 0
		for i, s := range pl {
			if v.decide(s, wait) != "" {
				n++
				continue
			}
			if n > 0 {
				if v.Wait != nil && v.Wait(s) {
					break // the list has no hole: what follows comes later
				}
				hole = true
			}
			first, n = i+1, 0
		}
		if !wait && n == 0 {
			return nil, false
		}
	}
	if hole && !v.Covers() { // it ended, or has only just begun again
		return nil, false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.render(pl[first:first+n], discsBefore(pl[:first], disc), v.name+"-", query), true
}

// coverOf is how many segments a player that begins looks for: it starts up
// to three before the end of the list.
const coverOf = 3

// Covers tells whether a player that begins now finds as much in this playlist
// as in the channel's own one, with the channel's segments or with enough own
// ones. It decides nothing.
func (v *Variant) Covers() bool {
	v.o.mu.Lock()
	pl := append([]Segment(nil), v.o.playlist()...)
	v.o.mu.Unlock()
	n := 0
	for i := len(pl) - 1; i >= 0 && n < coverOf; i-- {
		switch s := pl[i]; {
		case v.Own(s.Seq) != "" || v.Stand != nil && v.Stand(s) != "":
			n++
		case i == len(pl)-1 && v.Wait != nil && v.Wait(s): // the newest one is being made
		default:
			return false
		}
	}
	return n == coverOf || n > 0 && !slices.ContainsFunc(pl, func(s Segment) bool { return !s.StandsIn() })
}

// Lookup finds the file of segment seq, as Output.Lookup does; own tells
// whether it is the quality's own one.
func (v *Variant) Lookup(seq uint64) (path string, state int, own bool) {
	if _, state := v.o.Lookup(seq); state != Found {
		return "", state, false
	}
	s, ok := v.o.Segment(seq)
	if !ok {
		return "", Gone, false
	}
	if path = v.decide(s, false); path == "" {
		return "", NotYet, false
	}
	return path, Found, path == v.Own(seq)
}

// Rates are the highest and the mean bit rate of the quality's own segments
// (0: it has none yet).
func (v *Variant) Rates() (peak, mean int64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	var size, dur int64
	for _, f := range v.own {
		size, dur = size+f.size, dur+f.dur
	}
	if dur > 0 {
		mean = size * 8 * ts.ClockHz / dur
	}
	return v.peak, mean
}

// MeanRate is the mean bit rate of the segments in the output's playlist.
func (o *Output) MeanRate() int64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	var size, dur int64
	for _, s := range o.playlist() {
		size, dur = size+s.Size, dur+s.Duration
	}
	if dur <= 0 {
		return 0
	}
	return size * 8 * ts.ClockHz / dur
}

// Rate is the mean bit rate of the channel's newest segments, at most span
// (90 kHz) of them, and how long they are. They are of one source: none from
// before the last discontinuity, whose segment is from, and no slate.
func (o *Output) Rate(span int64) (bps, dur int64, from uint64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var size int64
	for i := len(o.segs) - 1; i >= 0 && dur < span && !o.segs[i].Slate; i-- {
		size, dur = size+o.segs[i].Size, dur+o.segs[i].Duration
		if o.segs[i].Disc {
			break
		}
	}
	if dur <= 0 {
		return 0, 0, o.joint
	}
	return size * 8 * ts.ClockHz / dur, dur, o.joint
}

// Needs is how many more bytes the channel's own segments may come to take,
// with the one being written and one that is not deleted yet.
func (o *Output) Needs() int64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	var size, largest int64
	for _, s := range o.segs {
		size, largest = size+s.Size, max(largest, s.Size)
	}
	return max(0, int64(o.opt.Window+o.opt.Linger+2)*largest-size)
}

// Keeps is how much of the channel its segments come to hold (90 kHz).
func (o *Output) Keeps() int64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	return int64(o.opt.Window+o.opt.Linger) * o.maxDur
}

// Dir is where the segments are.
func (o *Output) Dir() string { return o.opt.Dir }

// Age is how long ago the segment was published.
func (s Segment) Age() time.Duration { return time.Since(s.at) }

// Path is the segment's file.
func (s Segment) Path() string { return s.path }
