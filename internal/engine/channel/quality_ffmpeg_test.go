package channel

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// qualityCase is a source made by FFmpeg and what the quality meter must
// say about it once its first windows are over.
type qualityCase struct {
	name   string
	args   []string // FFmpeg's inputs and codecs (the output is added)
	secs   int
	want   Quality
	loops  int  // at least this many loops (0: none at all)
	direct bool // read as Direct Source (no normalizer)
}

const (
	x264  = "-c:v libx264 -preset veryfast -b:v 1500k -g 50 -pix_fmt yuv420p"
	aac   = "-c:a aac -b:a 128k"
	sine  = "sine=frequency=440:sample_rate=48000"
	quiet = "anullsrc=r=48000:cl=stereo"
	pat   = "testsrc2=size=640x360:rate=25"
)

func split(s string) []string {
	var out []string
	cur := ""
	for _, r := range s + " " {
		if r == ' ' {
			if cur != "" {
				out = append(out, cur)
			}
			cur = ""
			continue
		}
		cur += string(r)
	}
	return out
}

func lavfi(src string) []string { return []string{"-f", "lavfi", "-i", src} }

// TestQualityWithFFmpeg runs the quality meter over real encoder output
// (#131): still pictures in H.264, HEVC and MPEG-2, a black picture, moving
// and nearly still pictures that must not count as frozen, a source without
// audio, AAC and MP2 silence, a clip looped without re-encoding and a
// timestamp reset. The clock follows the stream's timestamps, so it runs as
// fast as the files are read.
func TestQualityWithFFmpeg(t *testing.T) {
	ff := ffxtest.Runner(t)
	dir := t.TempDir()
	still := filepath.Join(dir, "still.png")
	run := func(args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		if err := ff.FFmpegRun(ctx, append([]string{"-y", "-hide_banner", "-loglevel", "error"}, args...)...); err != nil {
			t.Fatalf("ffmpeg %v: %v", args, err)
		}
	}
	run(append(lavfi(pat), "-frames:v", "1", ffx.FileArg(still))...)
	stillIn := []string{"-loop", "1", "-framerate", "25", "-i", ffx.FileArg(still)}
	clip := filepath.Join(dir, "clip.mp4")
	run(append(append(append(lavfi(pat), lavfi(sine)...), split(x264+" "+aac)...), "-t", "12", ffx.FileArg(clip))...)

	cases := []qualityCase{
		{name: "moving H.264", args: append(append(lavfi(pat), lavfi(sine)...), split(x264+" "+aac)...)},
		{name: "moving HEVC", args: append(append(lavfi(pat), lavfi(sine)...), split("-c:v libx265 -preset ultrafast -x265-params log-level=error -g 50 "+aac)...)},
		{name: "moving MPEG-2", args: append(append(lavfi(pat), lavfi(sine)...), split("-c:v mpeg2video -b:v 3000k -g 12 "+aac)...)},
		{name: "still with grain", args: append(append(append([]string{}, stillIn...), lavfi(sine)...), split("-vf noise=alls=4:allf=t "+x264+" "+aac)...)},
		{name: "still with a small moving picture", args: append(append(append(append([]string{}, stillIn...), lavfi("testsrc2=size=96x54:rate=25")...), lavfi(sine)...),
			split("-filter_complex [0][1]overlay=24:24 -map 2:a "+x264+" "+aac)...)},
		{name: "moving, Direct Source", direct: true, args: append(append(lavfi(pat), lavfi(sine)...), split(x264+" "+aac)...)},

		{name: "still H.264", want: Quality{Frozen: true}, args: append(append(append([]string{}, stillIn...), lavfi(sine)...), split(x264+" "+aac)...)},
		{name: "still H.264 ultrafast", want: Quality{Frozen: true}, args: append(append(append([]string{}, stillIn...), lavfi(sine)...), split("-c:v libx264 -preset ultrafast -g 25 -pix_fmt yuv420p "+aac)...)},
		{name: "still HEVC", want: Quality{Frozen: true}, args: append(append(append([]string{}, stillIn...), lavfi(sine)...), split("-c:v libx265 -preset ultrafast -x265-params log-level=error -g 50 "+aac)...)},
		{name: "still MPEG-2", want: Quality{Frozen: true}, args: append(append(append([]string{}, stillIn...), lavfi(sine)...), split("-c:v mpeg2video -b:v 3000k -g 12 "+aac)...)},
		{name: "black", want: Quality{Frozen: true}, args: append(append(lavfi("color=black:size=640x360:rate=25"), lavfi(sine)...), split(x264+" "+aac)...)},
		{name: "still, Direct Source", direct: true, want: Quality{Frozen: true}, args: append(append(append([]string{}, stillIn...), lavfi(sine)...), split(x264+" "+aac)...)},

		{name: "no audio", want: Quality{NoAudio: true}, args: append(lavfi(pat), split(x264)...)},
		{name: "AAC silence", want: Quality{Silent: true}, args: append(append(lavfi(pat), lavfi(quiet)...), split(x264+" "+aac)...)},
		// MP2 is coded at a constant rate: silence cannot be told by size
		{name: "MP2 silence (not detectable)", args: append(append(lavfi(pat), lavfi(quiet)...), split(x264+" -c:a mp2 -b:a 192k")...)},

		{name: "clip looped without re-encoding", secs: 50, loops: 2, args: append([]string{"-stream_loop", "-1", "-i", ffx.FileArg(clip)}, split("-c copy")...)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			secs := c.secs
			if secs == 0 {
				secs = 40
			}
			f := filepath.Join(dir, strconv.Itoa(len(c.name))+"-"+filepath.Base(t.Name())+".ts")
			run(append(append(append([]string{}, c.args...), "-t", strconv.Itoa(secs), "-f", "mpegts"), ffx.FileArg(f))...)
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			samples := meterFile(t, [][]byte{b}, c.direct)
			checkSamples(t, samples, c.want, c.loops)
		})
	}

	// a source whose timestamps start again (an encoder restart, a file
	// played again from its start with its own timestamps): one loop
	t.Run("timestamp reset", func(t *testing.T) {
		f := filepath.Join(dir, "reset.ts")
		run(append(append(append(lavfi(pat), lavfi(sine)...), split(x264+" "+aac)...), "-t", "25", "-f", "mpegts", ffx.FileArg(f))...)
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, direct := range []bool{false, true} {
			// one loop: the jump, not again for the content that repeats after it
			if n := checkSamples(t, meterFile(t, [][]byte{b, b}, direct), Quality{}, 1); n != 1 {
				t.Fatalf("direct %v: %d loops, want 1", direct, n)
			}
		}
	})
}

// sample is the meter's state at a point of the stream.
type sample struct {
	at time.Duration
	q  Quality
}

// meterFile reads the files one after the other as one source (normalized,
// or passed through) and samples the meter once a second of stream time.
func meterFile(t *testing.T, files [][]byte, direct bool) []sample {
	t.Helper()
	m := newQualityMeter(direct)
	t0 := time.Unix(1_000_000, 0)
	clock := t0
	m.now = func() time.Time { return clock }
	var last, elapsed int64 // the video's DTS, 90 kHz over every file
	have := false
	feed := func(p []byte) {
		if ts.PUSI(p) && ts.PID(p) == m.videoPID {
			if _, dts, ok := ts.PESTimes(p); ok {
				switch d := ts.Diff(dts, last); {
				case !have:
				case d > 0 && d < 5*ts.ClockHz:
					elapsed += d
				default:
					elapsed += ts.ClockHz / 25 // a jump: the clock goes on by a frame
				}
				last, have = dts, true
				clock = t0.Add(time.Duration(elapsed) * time.Second / ts.ClockHz)
			}
		}
		m.packet(p)
	}
	var samples []sample
	next := t0.Add(time.Second)
	take := func() {
		for !clock.Before(next) {
			samples = append(samples, sample{at: next.Sub(t0), q: m.quality(next)})
			next = next.Add(time.Second)
		}
	}
	var n *norm.Normalizer
	if !direct {
		n = norm.New(norm.Options{}, func(pkt []byte, _ bool) { feed(pkt) })
	}
	for _, b := range files {
		for i := 0; i+ts.PacketSize <= len(b); i += 64 * ts.PacketSize {
			end := min(i+64*ts.PacketSize, len(b)/ts.PacketSize*ts.PacketSize)
			chunk := append([]byte(nil), b[i:end]...)
			if direct {
				for k := 0; k+ts.PacketSize <= len(chunk); k += ts.PacketSize {
					feed(chunk[k : k+ts.PacketSize])
				}
			} else {
				n.Write(chunk)
				m.jumped(n.Stats().Jumps)
			}
			take()
		}
	}
	return samples
}

// checkSamples: after the first 25 s (two windows and the no-audio wait),
// every sample says want; the loops reach at least loops (0: never one).
func checkSamples(t *testing.T, samples []sample, want Quality, loops int) int {
	t.Helper()
	if len(samples) < 30 {
		t.Fatalf("only %d s of stream", len(samples))
	}
	maxLoops := 0
	for _, s := range samples {
		maxLoops = max(maxLoops, s.q.Loops)
		if s.at < 25*time.Second {
			continue
		}
		got := s.q
		got.Loops = 0
		if got != want {
			t.Fatalf("at %v: %+v, want %+v", s.at, s.q, want)
		}
	}
	if loops == 0 && maxLoops > 0 {
		t.Fatalf("%d loops counted, want none", maxLoops)
	}
	if maxLoops < loops {
		t.Fatalf("%d loops counted, want at least %d", maxLoops, loops)
	}
	t.Logf("%d s: %+v, loops up to %d", len(samples), samples[len(samples)-1].q, maxLoops)
	return maxLoops
}
