package hls

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// slateRig drives a segmenter by hand: the channel's normalized output in
// GOPs, the clock given by the test.
type slateRig struct {
	t      *testing.T
	o      *Output
	s      *segmenter
	n      *norm.Normalizer
	gops   [][]byte
	now    time.Time
	jointN bool // the next start point is a joint
}

func newSlateRig(t *testing.T) *slateRig {
	opt := testOptions(filepath.Join(t.TempDir(), "out"))
	opt.SlateAfter = 1500 * time.Millisecond // a GOP (1 s) arrives at once
	opt = opt.withDefaults()
	if err := os.MkdirAll(opt.Dir, 0o750); err != nil {
		t.Fatal(err)
	}
	o := &Output{opt: opt, full: map[uint64]bool{}, ready: make(chan struct{}), done: make(chan struct{})}
	r := &slateRig{t: t, o: o, now: time.Unix(1000, 0),
		s: newSegmenter(o, opt)}
	r.s.lastWrite = r.now
	r.n = norm.New(norm.Options{}, func(p []byte, start bool) {
		if start {
			r.gops = append(r.gops, nil)
		}
		if len(r.gops) > 0 {
			r.gops[len(r.gops)-1] = append(r.gops[len(r.gops)-1], p...)
		}
	})
	return r
}

// play writes frames of g through the normalizer into the segmenter in real
// time (one call per GOP).
func (r *slateRig) play(g *tstest.Gen, frames int) {
	r.n.Write(g.Frames(frames))
	for _, b := range r.gops {
		if err := r.s.data(b, buffer.Mark{Start: true, Joint: r.jointN}, 0, r.now); err != nil {
			r.t.Fatal(err)
		}
		r.jointN = false
		r.now = r.now.Add(time.Second * time.Duration(g.GOP) / time.Duration(g.FPS))
		if err := r.s.gap(r.now); err != nil {
			r.t.Fatal(err)
		}
	}
	r.gops = r.gops[:0]
}

// pause lets d pass without data: the slate fills it.
func (r *slateRig) pause(d time.Duration) {
	for end := r.now.Add(d); r.now.Before(end); {
		r.now = r.now.Add(100 * time.Millisecond)
		if err := r.s.gap(r.now); err != nil {
			r.t.Fatal(err)
		}
	}
}

// output is every segment published, in order.
func (r *slateRig) output() (b []byte, slates int) {
	if err := r.s.finish(true); err != nil {
		r.t.Fatal(err)
	}
	for _, sg := range r.o.segs {
		d, err := os.ReadFile(sg.path)
		if err != nil {
			r.t.Fatal(err)
		}
		b = append(b, d...)
		if sg.Slate {
			slates++
		}
	}
	return b, slates
}

// timeline checks what an HLS client that plays across the discontinuities
// depends on: every PID's DTS goes up, the PCR does not go back, no audio
// frame overlaps the one before, and the picture never stops longer than
// maxGap. It returns the largest picture gap (90 kHz).
func timeline(b []byte, video, audio uint16, maxGap int64) (int64, error) {
	last := map[uint16]int64{}
	var pcr int64 = -1
	var audioEnd int64 = -1
	var audioES []byte
	var audioPTS int64 = -1
	var gap int64
	flushAudio := func() error {
		if audioPTS < 0 {
			return nil
		}
		if audioEnd >= 0 && ts.Diff(audioPTS, audioEnd) < 0 {
			return fmt.Errorf("audio PES at %d overlaps the one before (ended %d)", audioPTS, audioEnd)
		}
		var frames int64
		for i := 0; i+7 <= len(audioES); {
			if audioES[i] != 0xFF || audioES[i+1]&0xF6 != 0xF0 {
				return fmt.Errorf("audio PES at %d: no ADTS frame at byte %d", audioPTS, i)
			}
			n := int(audioES[i+3]&3)<<11 | int(audioES[i+4])<<3 | int(audioES[i+5]>>5)
			if n < 7 {
				return fmt.Errorf("audio PES at %d: ADTS length %d", audioPTS, n)
			}
			i += n
			frames++
		}
		audioEnd = ts.Add(audioPTS, frames*1024*ts.ClockHz/48000)
		return nil
	}
	for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
		p := b[i : i+ts.PacketSize]
		pid := ts.PID(p)
		if v, ok := ts.PCR(p); ok {
			if pcr >= 0 && ts.Diff(v, pcr) < 0 {
				return gap, fmt.Errorf("PCR %d after %d", v, pcr)
			}
			pcr = v
		}
		if pid == ts.PIDPAT || pid == norm.OutPMTPID {
			continue
		}
		if !ts.PUSI(p) {
			if pid == audio && audioPTS >= 0 {
				audioES = append(audioES, ts.Payload(p)...)
			}
			continue
		}
		pts, dts, ok := ts.PESTimes(p)
		if !ok {
			continue
		}
		if l, seen := last[pid]; seen {
			d := ts.Diff(dts, l)
			if d <= 0 {
				return gap, fmt.Errorf("pid %#x: DTS %d after %d (%+.3f s)", pid, dts, l, float64(d)/ts.ClockHz)
			}
			if pid == video {
				gap = max(gap, d)
				if d > maxGap {
					return gap, fmt.Errorf("pid %#x: DTS gap %.3f s", pid, float64(d)/ts.ClockHz)
				}
			}
		}
		last[pid] = dts
		if pid == audio {
			if err := flushAudio(); err != nil {
				return gap, err
			}
			audioPTS = pts
			audioES = append(audioES[:0], ts.PESData(p)...)
		}
	}
	return gap, flushAudio()
}

// The live output after a slate goes on after the slate's time, so an HLS
// client never sees the timeline go back or audio overlap there (#97).
func TestLiveContinuesAfterTheSlate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		joint bool  // the source comes back as a new session
		skew  int64 // audio timestamps against the video (90 kHz)
	}{
		{"new session", true, 0},
		{"same session", false, 0},
		{"new session, audio ahead", true, 9000},
		{"new session, audio behind", true, -9000},
		{"same session, audio ahead", false, 9000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newSlateRig(t)
			g := &tstest.Gen{FPS: 25, GOP: 25, ADTS: true, PTSDelay: 2, AudioSkew: tc.skew}
			r.play(g, 75)
			r.pause(3 * time.Second)
			if !r.s.slating {
				t.Fatal("no slate in the gap")
			}
			if tc.joint {
				r.n.NewSession()
				r.jointN = true
				g = &tstest.Gen{FPS: 25, GOP: 25, ADTS: true, PTSDelay: 2, AudioSkew: tc.skew, Base: 5_000_000}
			}
			r.play(g, 75)
			r.pause(3 * time.Second) // a second slate
			r.play(g, 50)
			b, slates := r.output()
			if slates != 2*4 || r.s.o.discs != 4 {
				t.Fatalf("%d slate segments, %d discontinuities; want 8 and 4 (into and out of each slate)", slates, r.s.o.discs)
			}
			// the picture stops for at most a slate picture and a little more
			// (the joint's guard, an audio frame, the skew)
			gap, err := timeline(b, norm.OutFirstPID, norm.OutFirstPID+1, 9000+3600+1920+9000+3600)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("largest picture step %.3f s", float64(gap)/ts.ClockHz)
		})
	}
}

// A window handed to an agent upgrade carries the shift, so the new
// process's segments go on after the old one's slate.
func TestShiftIsCarried(t *testing.T) {
	r := newSlateRig(t)
	g := &tstest.Gen{FPS: 25, GOP: 25, ADTS: true}
	r.play(g, 50)
	r.pause(2 * time.Second)
	r.s.endSlate() // as run does when it ends during a slate
	if r.s.shift == 0 {
		t.Fatal("no shift after a slate")
	}
	r.o.mu.Lock()
	w := r.o.windowLocked()
	r.o.mu.Unlock()
	if w.Shift != r.s.shift {
		t.Fatalf("window shift %d, segmenter %d", w.Shift, r.s.shift)
	}
	o2 := &Output{opt: Options{Dir: filepath.Join(t.TempDir(), "b"), Window: 6}, full: map[uint64]bool{}, ready: make(chan struct{})}
	o2.adopt(*w)
	if o2.shift != w.Shift {
		t.Fatalf("adopted shift %d, want %d", o2.shift, w.Shift)
	}
}
