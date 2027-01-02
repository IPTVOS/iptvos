package card

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// FFmpeg's own test channel has its picture on this PID.
const testVideo = 256

func shapeIn(data []byte, v *probe.Video) Shape {
	return ShapeOf(data[:min(len(data), 1<<20/188*188)], testVideo, v)
}

// testChannel makes a test channel with FFmpeg: 720p25 and sound.
func testChannel(t *testing.T, ff string, seconds string, enc ...string) ([]byte, probe.Video) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "s.ts")
	args := append([]string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=25", "-f", "lavfi", "-i", "sine", "-t", seconds}, enc...)
	if o, err := exec.Command(ff, append(args, "-c:a", "mp2", "-f", "mpegts", f)...).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, o)
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	pr := probe.Probe(b[:min(len(b), 2<<20)])
	if pr.Video == nil {
		t.Fatal("no picture")
	}
	return b, *pr.Video
}

// variantOf runs a variant's FFmpeg over data: feed is called for every packet
// with write, which gives it to FFmpeg, and out tells whether a keyframe of the
// variant with a PTS is there.
type variantOf struct {
	mu   sync.Mutex
	pics map[int64]bool // PTS → keyframe
	errs bytes.Buffer
}

func (v *variantOf) has(pts int64) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.pics[pts]
}

func (v *variantOf) start(t *testing.T, ff string, args []string) (write func([]byte), end func()) {
	t.Helper()
	cmd := exec.Command(ff, args...)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = &v.errs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	v.pics = map[int64]bool{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		r := &pictures{note: func(pts int64, key bool) {
			v.mu.Lock()
			v.pics[pts] = key
			v.mu.Unlock()
		}}
		b := make([]byte, 64*ts.PacketSize)
		have := 0
		for {
			n, err := out.Read(b[have:])
			have += n
			whole := have / ts.PacketSize * ts.PacketSize
			r.write(b[:whole])
			for p := b[:whole]; len(p) > 0; p = p[ts.PacketSize:] {
			}
			have = copy(b, b[whole:have])
			if err != nil {
				return
			}
		}
	}()
	return func(b []byte) { _, _ = in.Write(b) }, func() {
		in.Close()
		<-done
		_ = cmd.Wait()
	}
}

// TestVariantDelay: a keyframe comes out of FFmpeg as soon as its decoder can
// know it: here, with two B-frames, when the fourth picture after it begins,
// with or without a card. Every picture FFmpeg waits for beyond that is a
// longer pause where a card begins.
func TestVariantDelay(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	data, v := testChannel(t, ff, "10", "-c:v", "libx264", "-preset", "veryfast", "-bf", "2", "-g", "50", "-b:v", "3M")
	sh := shapeIn(data, &v)
	if !sh.Whole || sh.Delay != 7200 {
		t.Fatalf("shape %+v, want whole pictures, two of them between decoding and showing", sh)
	}
	args, err := Args(v, testPNG(t, t.TempDir()), 960, 160, "bottom", sh.Whole)
	if err != nil {
		t.Fatal(err)
	}
	var out variantOf
	write, end := out.start(t, ff, args)
	defer end()
	keys, after, key := 0, 0, int64(-1)
	src := &pictures{note: func(pts int64, k bool) {
		if k {
			if keys++; keys == 3 {
				key = pts
			}
		}
		if keys >= 3 {
			after++
		}
	}}
	for p := data; len(p) >= ts.PacketSize; p = p[ts.PacketSize:] {
		was := after
		src.write(p[:ts.PacketSize])
		write(p[:ts.PacketSize])
		if after == was {
			continue
		}
		wait := time.Second
		if after == 1 {
			wait = 4 * time.Second // FFmpeg starts
		}
		if after == 5 {
			wait = 10 * time.Second
		}
		for until := time.Now().Add(wait); time.Now().Before(until) && !out.has(key); time.Sleep(5 * time.Millisecond) {
		}
		if out.has(key) {
			t.Logf("the keyframe is out when %d pictures have begun", after)
			return
		}
		if after == 5 {
			t.Fatalf("the keyframe is not out when 5 pictures have begun; ffmpeg: %s", out.errs.String())
		}
	}
}

// TestVariantClock: the clock of MPEG-TS has 33 bits and begins again every
// 26.5 hours. Wherever in a card that happens, every picture keeps its PTS.
func TestVariantClock(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	data, v := testChannel(t, ff, "8", "-c:v", "libx264", "-preset", "veryfast", "-bf", "2", "-g", "50", "-b:v", "3M")
	args, err := Args(v, testPNG(t, t.TempDir()), 960, 160, "bottom", shapeIn(data, &v).Whole)
	if err != nil {
		t.Fatal(err)
	}
	for _, before := range []int64{4, 30, 300} { // seconds from the start to the new beginning
		d := bytes.Clone(data)
		by := int64(1)<<33 - before*ts.ClockHz - 126000
		want := map[int64]bool{}
		src := &pictures{note: func(pts int64, key bool) { want[pts] = key }}
		for p := d; len(p) >= ts.PacketSize; p = p[ts.PacketSize:] {
			ts.ShiftPCR(p[:ts.PacketSize], by)
			if pid := ts.PID(p); ts.PUSI(p) && pid >= testVideo && pid < testVideo+2 {
				ts.ShiftPES(p[:ts.PacketSize], by)
			}
			src.write(p[:ts.PacketSize])
		}
		var out variantOf
		write, end := out.start(t, ff, args)
		write(d)
		end()
		missing := 0
		for pts, key := range want {
			if k, ok := out.pics[pts]; !ok || k != key {
				missing++
			}
		}
		if missing > 3 { // the last may be cut off with the input
			t.Errorf("the clock begins again after %d s: %d of %d pictures are not there as they were; ffmpeg: %s", before, missing, len(want), out.errs.String())
		}
		for pts := range out.pics {
			if _, ok := want[pts]; !ok {
				t.Errorf("a picture with PTS %d the channel does not have", pts)
			}
		}
	}
}
