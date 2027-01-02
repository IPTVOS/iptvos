package hls

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Variant is the playlist of a lower quality of an output. Its segments have
// the output's numbers, durations and discontinuities; each one is the
// quality's own file or, while there is none, a stand-in: the same segment of
// another quality or of the channel itself. So the playlist is there from the
// first request on and never stops because a conversion does.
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
	fresh  chan struct{}     // closed and replaced with every own segment
}

type variantFile struct {
	path      string
	size, dur int64
}

// NewVariant returns a lower quality of o; name is its key.
func (o *Output) NewVariant(name string) *Variant {
	return &Variant{o: o, name: name, own: map[uint64]variantFile{}, choice: map[uint64]string{}, fresh: make(chan struct{})}
}

// segment finds a segment the output still has.
func (o *Output) segment(seq uint64) (Segment, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.segs) == 0 || seq < o.segs[0].Seq || seq >= o.nextSeq {
		return Segment{}, false
	}
	return o.segs[seq-o.segs[0].Seq], true
}

// Read returns the channel's own segment seq.
func (o *Output) Read(seq uint64) ([]byte, bool) {
	s, ok := o.segment(seq)
	if !ok {
		return nil, false
	}
	b, err := os.ReadFile(s.path)
	return b, err == nil
}

// Put adds the quality's own segment seq and tells how long after the
// channel's own one it came. false: the output no longer has that number.
func (v *Variant) Put(seq uint64, data []byte) (time.Duration, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	s, ok := v.o.segment(seq)
	if !ok || v.gone {
		return 0, false
	}
	path := filepath.Join(v.o.opt.Dir, v.name+"-"+strconv.FormatUint(seq, 10)+".ts")
	tmp := path + ".tmp"
	if os.WriteFile(tmp, data, 0o640) != nil || os.Rename(tmp, path) != nil { // the output's directory is gone: it ended
		_ = os.Remove(tmp)
		return 0, false
	}
	v.own[seq] = variantFile{path: path, size: int64(len(data)), dur: s.Duration}
	if s.Duration > 0 {
		v.peak = max(v.peak, int64(len(data))*8*ts.ClockHz/s.Duration)
	}
	close(v.fresh)
	v.fresh = make(chan struct{})
	return s.Age(), true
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
	defer v.mu.Unlock()
	for seq, f := range v.own {
		_ = os.Remove(f.path)
		delete(v.own, seq)
	}
	clear(v.choice)
	if !v.gone {
		v.gone = true
		close(v.fresh)
	}
}

// Own is the file of the quality's own segment seq ("": there is none).
func (v *Variant) Own(seq uint64) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.own[seq].path
}

// Fresh is closed when the next own segment is there.
func (v *Variant) Fresh() <-chan struct{} {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.fresh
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

// Playlist renders the quality's live media playlist; false: nothing of it is
// there yet and nothing stands in.
func (v *Variant) Playlist(query string) ([]byte, bool) {
	o := v.o
	o.mu.Lock()
	pl := append([]Segment(nil), o.playlist()...)
	disc := o.discSeq
	o.mu.Unlock()
	first, n := 0, 0
	for wait := true; n == 0; wait = false { // an empty list helps nobody: rather a stand-in than the wait
		for i, s := range pl {
			if v.decide(s, wait) != "" {
				n++
			} else if n > 0 {
				break // the list has no hole: what follows comes later
			} else {
				first = i + 1
			}
		}
		if n == 0 {
			if !wait {
				return nil, false
			}
			first = 0
		}
	}
	for _, s := range pl[:first] { // the discontinuities before the first one listed
		if s.Disc {
			disc++
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.render(pl[first:first+n], disc, v.name+"-", query), true
}

// Lookup finds the file of segment seq, as Output.Lookup does; own tells
// whether it is the quality's own one.
func (v *Variant) Lookup(seq uint64) (path string, state int, own bool) {
	if _, state := v.o.Lookup(seq); state != Found {
		return "", state, false
	}
	s, ok := v.o.segment(seq)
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

// Age is how long ago the segment was published.
func (s Segment) Age() time.Duration { return time.Since(s.at) }

// Path is the segment's file.
func (s Segment) Path() string { return s.path }
