package ffsrc

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// clip is an MPEG-TS of 6 seconds made with args (codecs, size).
func clip(t *testing.T, size string, args ...string) []byte {
	t.Helper()
	f := filepath.Join(t.TempDir(), "clip.ts")
	a := append([]string{"-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=" + size + ":rate=25", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "6"}, args...)
	if out, err := exec.Command("ffmpeg", append(a, "-f", "mpegts", f)...).CombinedOutput(); err != nil {
		t.Fatalf("clip: %v: %s", err, out)
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// clips sends them as one source session, with a joint between them, and
// ends with io.EOF.
func clips(list ...[]byte) func(context.Context, func([]byte)) error {
	return func(ctx context.Context, sink func([]byte)) error {
		for i, b := range list {
			if i > 0 {
				sink(source.GetBatch(1))
			}
			for len(b) > 0 && ctx.Err() == nil {
				k := min(len(b), batchPackets*ts.PacketSize)
				sink(append(source.GetBatch(batchPackets), b[:k]...))
				b = b[k:]
			}
		}
		if ctx.Err() != nil {
			return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
		}
		return &source.Error{Kind: source.KindTransient, Err: io.EOF}
	}
}

// probeOut is what ffprobe says of an MPEG-TS: "h264 640x360 yuv420p progressive | aac 2".
func probeOut(t *testing.T, b []byte) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "out.ts")
	if err := os.WriteFile(f, b, 0o644); err != nil {
		t.Fatal(err)
	}
	get := func(stream, what string) string {
		out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", stream, "-show_entries", "stream="+what, "-of", "default=nk=1:nw=1", f).Output()
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Fields(string(out))
		n := strings.Count(what, ",") + 1 // a program repeats its streams
		return strings.Join(lines[:min(n, len(lines))], " ")
	}
	return get("v:0", "codec_name,width,height,pix_fmt,field_order") + " | " + get("a:0", "codec_name,channels")
}

func TestTranscode(t *testing.T) {
	needFFmpeg(t)
	big := clip(t, "1280x720", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "25", "-c:a", "mp2")
	small := clip(t, "320x180", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "25", "-c:a", "mp2")
	interlaced := clip(t, "720x576", "-c:v", "mpeg2video", "-flags", "+ildct+ilme", "-top", "1", "-b:v", "4M", "-g", "12", "-ac", "6", "-c:a", "ac3")
	tenBit := clip(t, "640x360", "-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "log-level=error:keyint=25", "-pix_fmt", "yuv420p10le", "-c:a", "aac")
	radio := clip(t, "64x64", "-vn", "-map", "1:a", "-c:a", "mp2")
	late := clip(t, "640x360", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "25", "-c:a", "aac", "-af", "atrim=start=2")
	for _, c := range []struct {
		name   string
		in     [][]byte
		want   string
		joints int
		secs   float64
	}{
		{"scaled", [][]byte{big}, "h264 854 480 yuv420p progressive | aac 2", 0, 6},
		{"interlaced, surround", [][]byte{interlaced}, "h264 600 480 yuv420p progressive | aac 2", 0, 6},
		{"10 bit, small", [][]byte{tenBit}, "h264 640 360 yuv420p progressive | aac 2", 0, 6},
		{"another size", [][]byte{small, big, small}, "h264 320 180 yuv420p progressive | aac 2", 2, 18},
		{"another codec", [][]byte{big, tenBit}, "h264 854 480 yuv420p progressive | aac 2", 1, 12},
		{"late sound", [][]byte{late}, "h264 640 360 yuv420p progressive | aac 2", 0, 6},
		{"radio", [][]byte{radio}, " | aac 2", 0, 6},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := testRunner(t)
			var parts [][]byte
			part, joints := []byte{}, 0
			began := time.Now()
			err := r.Transcode(t.Context(), Job{Profile: Profiles["480p"]}, func(b []byte) {
				if len(b) == 0 {
					joints++
					parts, part = append(parts, part), []byte{}
				}
				part = append(part, b...)
			}, clips(c.in...))
			parts = append(parts, part)
			if !errors.Is(err, io.EOF) {
				t.Errorf("ended with %v", err)
			}
			if got := probeOut(t, parts[0]); got != c.want {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
			if joints != c.joints {
				t.Errorf("%d joints, want %d", joints, c.joints)
			}
			if r.Procs() != 0 {
				t.Errorf("%d FFmpeg left", r.Procs())
			}
			secs := 0.0
			for i, p := range parts {
				if e := decodeErrors(t, p); e != "" {
					t.Errorf("part %d: %s", i, e)
				}
				if c.name == "radio" {
					secs = c.secs
					continue
				}
				d := videoDTS(t, p)
				if len(d) < 2 {
					t.Fatalf("part %d: %d frames", i, len(d))
				}
				secs += d[len(d)-1] - d[0]
				for k := 1; k < len(d); k++ {
					if s := d[k] - d[k-1]; s <= 0 || s > 0.3 {
						t.Errorf("part %d: a step of %.3f s at frame %d", i, s, k)
					}
				}
			}
			if secs < c.secs-1 || secs > c.secs+1 {
				t.Errorf("%.1f seconds, want %.0f", secs, c.secs)
			}
			t.Logf("%d joints, %.1f s in %v, %s", joints, secs, time.Since(began).Round(time.Millisecond), probeOut(t, parts[len(parts)-1]))
		})
	}
}

// TestTranscodeEnds: a source that ends says its own reason, and a stopped
// channel leaves nothing behind. An FFmpeg that fails does not end the
// session: the source is passed on as it is (TestTranscodeLadder).
func TestTranscodeEnds(t *testing.T) {
	video := func() []byte { return (&tstest.Gen{}).Frames(60) }
	forever := func(ctx context.Context, sink func([]byte)) error {
		for g := (&tstest.Gen{}); ctx.Err() == nil; {
			sink(append(source.GetBatch(batchPackets), g.Next()...))
			time.Sleep(5 * time.Millisecond)
		}
		return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
	}
	once := func(ctx context.Context, sink func([]byte)) error {
		sink(append(source.GetBatch(batchPackets), video()...))
		<-ctx.Done()
		return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
	}
	dead := func(context.Context, func([]byte)) error {
		return &source.Error{Kind: source.KindDead, Status: 404}
	}
	short := func(_ context.Context, sink func([]byte)) error {
		sink(append(source.GetBatch(batchPackets), video()...))
		return &source.Error{Kind: source.KindDead, Status: 404}
	}
	for _, c := range []struct {
		name, ffmpeg string
		run          func(context.Context, func([]byte)) error
		kind         source.Kind
	}{
		{"FFmpeg fails", "sleep 0.1; echo 'no such encoder' >&2; exit 1", forever, source.KindStopped},
		{"FFmpeg fails while the source waits", "sleep 0.1; echo 'no such encoder' >&2; exit 1", once, source.KindStopped},
		{"FFmpeg ends", "exit 0", forever, source.KindStopped},
		{"the source is gone", "cat >/dev/null", dead, source.KindDead},
		{"the source ends at once", "cat >/dev/null; exit 1", short, source.KindDead},
		{"stopped", "cat >/dev/null", forever, source.KindStopped},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := testRunner(t)
			r.FFmpeg = fakeFFmpeg(t, c.ffmpeg)
			r.Grace = 200 * time.Millisecond
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			began := time.Now()
			err := r.Transcode(ctx, Job{Profile: Profiles["480p"]}, func(b []byte) { source.PutBatch(b) }, c.run)
			if source.KindOf(err) != c.kind {
				t.Errorf("%v", err)
			}
			if c.kind == source.KindStopped && time.Since(began) < 1900*time.Millisecond {
				t.Errorf("the session ended after %v: FFmpeg's end is not the source's", time.Since(began))
			}
			if r.Procs() != 0 {
				t.Errorf("%d FFmpeg left", r.Procs())
			}
		})
	}
}

// TestTranscodeSlow: an FFmpeg that takes packets more slowly than they come
// is told, and that it is over at the session's end.
func TestTranscodeSlow(t *testing.T) {
	r := testRunner(t)
	r.slowAfter = 300 * time.Millisecond
	r.FFmpeg = fakeFFmpeg(t, "while dd bs=65536 count=1 2>/dev/null; do sleep 0.05; done")
	r.Grace = 200 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var said []bool
	_ = r.Transcode(ctx, Job{Profile: Profiles["480p"], Slow: func(on bool) { said = append(said, on) }}, func(b []byte) { source.PutBatch(b) },
		func(ctx context.Context, sink func([]byte)) error {
			for g := (&tstest.Gen{}); ctx.Err() == nil; {
				sink(append(source.GetBatch(batchPackets), g.Next()...))
			}
			return ctx.Err()
		})
	if len(said) != 2 || !said[0] || said[1] {
		t.Errorf("said %v", said)
	}
}

// tcRun converts what run sends, as the agent's runner does.
type tcRun struct {
	r   *Runner
	run func(ctx context.Context, spec source.Spec, sink func([]byte)) error
}

func (x tcRun) Run(ctx context.Context, spec source.Spec, _ func() time.Duration, sink func([]byte)) error {
	return x.r.Transcode(ctx, Job{Profile: Profiles["480p"]}, sink, func(ctx context.Context, sink func([]byte)) error { return x.run(ctx, spec, sink) })
}

// TestTranscodeNoPicture: a source that sends data without a keyframe is left
// for the backup, and as a returning main source it is given up again.
func TestTranscodeNoPicture(t *testing.T) {
	r := testRunner(t)
	r.FFmpeg = fakeFFmpeg(t, "exec cat")
	defer r.StopAll()
	var open, tries atomic.Int32
	x := tcRun{r: r, run: func(ctx context.Context, spec source.Spec, sink func([]byte)) error {
		g := &tstest.Gen{}
		if spec.URL == "http://a/main" {
			tries.Add(1)
			open.Add(1)
			defer open.Add(-1)
			g.GOP = 1 << 30
			b := g.Next() // the tables; its only keyframe is left out
			sink(append(source.GetBatch(batchPackets), b[:2*ts.PacketSize]...))
		}
		for ctx.Err() == nil {
			sink(append(source.GetBatch(batchPackets), g.Next()...))
			time.Sleep(10 * time.Millisecond)
		}
		return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
	}}
	c := channel.Start(context.Background(), channel.Config{ID: "b", Sources: []source.Spec{{URL: "http://a/main"}, {URL: "http://a/backup"}}},
		channel.Timing{PrimaryKeyWait: 500 * time.Millisecond, PrimaryRetry: time.Second, Backoff: time.Millisecond}, x, nil)
	defer c.Stop()
	_, release, err := c.Attach(context.Background(), 8*time.Second)
	if err != nil {
		t.Fatalf("no backup: %v, %+v", err, c.Status())
	}
	defer release()
	before, given := tries.Load(), false
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end) && !given; time.Sleep(20 * time.Millisecond) {
		given = tries.Load() > before+1 // opened beside the backup, given up, opened again
	}
	if !given || open.Load() > 1 {
		t.Errorf("the main source: opened %d times, %d open", tries.Load(), open.Load())
	}
}

// TestTranscodeSlowOver: the word "too slow" is taken back when the stream
// becomes an easier one.
func TestTranscodeSlowOver(t *testing.T) {
	r := testRunner(t)
	r.slowAfter = 300 * time.Millisecond
	once := filepath.Join(t.TempDir(), "once")
	r.FFmpeg = fakeFFmpeg(t, "if [ ! -e "+once+" ]; then touch "+once+"; while [ $(head -c 262144 | wc -c) -gt 0 ]; do sleep 0.02; done; else exec cat; fi")
	// what waits for the slow one when the source changes is some megabytes:
	// a loaded machine needs a while for them
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	began := time.Now()
	var over atomic.Bool
	slow := false
	_ = r.Transcode(ctx, Job{Profile: Profiles["480p"], Slow: func(on bool) {
		if slow && !on && ctx.Err() == nil {
			over.Store(true)
			cancel()
		}
		slow = on
	}}, func(b []byte) { source.PutBatch(b) }, func(ctx context.Context, sink func([]byte)) error {
		for g := (&tstest.Gen{KeySize: 30000, FrameSize: 30000}); ctx.Err() == nil && time.Since(began) < time.Second; {
			sink(append(source.GetBatch(batchPackets), g.Next()...))
		}
		sink(source.GetBatch(1))
		for g := (&tstest.Gen{VideoType: 0x24}); ctx.Err() == nil; {
			sink(append(source.GetBatch(batchPackets), g.Next()...))
			time.Sleep(20 * time.Millisecond)
		}
		return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
	})
	if !over.Load() {
		t.Error("still too slow")
	}
}

// without leaves the packets of pid out of b from byte from on.
func without(b []byte, pid uint16, from int) []byte {
	out := append([]byte(nil), b[:from]...)
	for b = b[from:]; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		if ts.PID(b) != pid {
			out = append(out, b[:ts.PacketSize]...)
		}
	}
	return out
}

// TestTranscodeSound: sound that is announced and never comes, stops or comes
// later does not hold up the picture; a stopped channel ends its FFmpeg at once.
func TestTranscodeSound(t *testing.T) {
	needFFmpeg(t)
	enc := []string{"-t", "14", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "25"}
	full := clip(t, "640x360", append(enc, "-c:a", "mp2")...)
	two := clip(t, "640x360", append(enc, "-map", "0:v", "-map", "1:a", "-map", "1:a", "-c:a", "mp2", "-metadata:s:a:0", "language=deu", "-metadata:s:a:1", "language=eng")...)
	third := len(full) / ts.PacketSize / 3 * ts.PacketSize
	later := append(without(full[:third], 0x101, 0), full[third:]...)
	for _, c := range []struct {
		name   string
		in     []byte
		all    bool
		joints int
		sound  int // audio tracks at the end
	}{
		{"all there", two, true, 0, 2},
		{"never", without(full, 0x101, 0), false, 0, 0},
		{"one of two never", without(two, 0x102, 0), true, 0, 1},
		{"stops", without(full, 0x101, third), false, 0, 1},
		{"comes later", later, false, 1, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := testRunner(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			began, last := time.Now(), time.Now()
			var gap time.Duration
			var out []byte
			var stopped time.Time
			joints := 0
			err := r.Transcode(ctx, Job{Profile: Profiles["480p"], AllAudio: c.all}, func(b []byte) {
				if len(b) == 0 {
					joints, out = joints+1, nil
				}
				if len(b) > ts.PacketSize {
					gap, last = max(gap, time.Since(last)), time.Now()
				}
				out = append(out, b...)
			}, func(ctx context.Context, sink func([]byte)) error {
				p := &pacer{sleep: sleepCtx}
				for b := c.in; len(b) > 0 && time.Since(began) < 11*time.Second; {
					k := min(len(b), 7*ts.PacketSize)
					if !p.wait(ctx, b[:k]) {
						break
					}
					sink(append(source.GetBatch(batchPackets), b[:k]...))
					b = b[k:]
				}
				stopped = time.Now()
				cancel()
				return &source.Error{Kind: source.KindStopped, Err: context.Canceled}
			})
			if source.KindOf(err) != source.KindStopped || time.Since(stopped) > time.Second {
				t.Errorf("ended %v after the stop: %v", time.Since(stopped), err)
			}
			if gap > 4*time.Second {
				t.Errorf("nothing for %v", gap)
			}
			if res := probe.Probe(out); res.Video == nil || len(res.Audio) != c.sound || joints != c.joints {
				t.Errorf("%d joints, %+v %+v", joints, res.Video, res.Audio)
			} else if c.sound == 2 && res.Audio[0].Language+res.Audio[1].Language != "deueng" {
				t.Errorf("languages %+v", res.Audio)
			}
			t.Logf("longest silence %v, %d joints", gap.Round(time.Millisecond), joints)
		})
	}
}

// paced sends clip again and again at the speed it plays (its bytes spread
// evenly over its six seconds), as a live source does.
func paced(clip []byte) func(ctx context.Context, spec source.Spec, sink func([]byte)) error {
	return func(ctx context.Context, _ source.Spec, sink func([]byte)) error {
		const step = 20 * time.Millisecond
		per := len(clip) / int(6*time.Second/step) / ts.PacketSize * ts.PacketSize
		tick := time.NewTicker(step)
		defer tick.Stop()
		for {
			for b := clip; len(b) > 0; {
				select {
				case <-ctx.Done():
					return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
				case <-tick.C:
				}
				k := min(len(b), max(per, ts.PacketSize))
				sink(append(source.GetBatch(batchPackets), b[:k]...))
				b = b[k:]
			}
			sink(source.GetBatch(1)) // the file starts again
		}
	}
}

type plainRun struct {
	run func(ctx context.Context, spec source.Spec, sink func([]byte)) error
}

func (x plainRun) Run(ctx context.Context, spec source.Spec, _ func() time.Duration, sink func([]byte)) error {
	return x.run(ctx, spec, sink)
}

// TestTranscodeJoinTime measures what a viewer waits for who joins a channel
// that runs already: until the first bytes come, which begin at a keyframe.
// A converted channel must not be slower than one that is passed on.
func TestTranscodeJoinTime(t *testing.T) {
	needFFmpeg(t)
	src := clip(t, "640x360", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "25", "-c:a", "mp2")
	r := testRunner(t)
	defer r.StopAll()
	join := func(rd channel.Runner) (median, worst time.Duration) {
		c := channel.Start(context.Background(), channel.Config{ID: "j", Sources: []source.Spec{{URL: "http://a/main"}}}, channel.Timing{}, rd, nil)
		defer c.Stop()
		first, release, err := c.Attach(context.Background(), 20*time.Second)
		if err != nil {
			t.Fatalf("no picture: %v", err)
		}
		defer release()
		go func() { // the channel keeps a viewer
			dst := make([]byte, 64*ts.PacketSize)
			for {
				if _, err := first.Read(context.Background(), dst, 30*time.Second); err != nil {
					return
				}
			}
		}()
		time.Sleep(3 * time.Second) // it runs
		var took []time.Duration
		dst := make([]byte, 64*ts.PacketSize)
		for i := range 12 {
			time.Sleep(time.Duration(150+i*37) * time.Millisecond) // at every place between two keyframes
			began := time.Now()
			rd, rel, err := c.Attach(context.Background(), 10*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			n, err := rd.Read(context.Background(), dst, 10*time.Second)
			took = append(took, time.Since(began))
			rel()
			if err != nil || n == 0 {
				t.Fatalf("a viewer got nothing: %v", err)
			}
		}
		slices.Sort(took)
		return took[len(took)/2], took[len(took)-1]
	}
	passedMed, passedWorst := join(plainRun{paced(src)})
	convMed, convWorst := join(tcRun{r: r, run: paced(src)})
	t.Logf("join of a running channel: passed on median %v worst %v, converted median %v worst %v", passedMed, passedWorst, convMed, convWorst)
	if convMed > passedMed+50*time.Millisecond || convWorst > passedWorst+250*time.Millisecond {
		t.Errorf("a converted channel starts more slowly: median %v against %v, worst %v against %v", convMed, passedMed, convWorst, passedWorst)
	}
}

// TestTranscodeProfileReal: an own profile with everything in it, through the
// real FFmpeg: HEVC, another frame rate, AC-3 5.1, even loudness and a logo.
func TestTranscodeProfileReal(t *testing.T) {
	needFFmpeg(t)
	in := clip(t, "1280x720", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "25", "-c:a", "mp2")
	logo := filepath.Join(t.TempDir(), "logo.png")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=red@0.5:size=200x100,format=rgba", "-frames:v", "1", logo).CombinedOutput(); err != nil {
		t.Fatalf("logo: %v: %s", err, out)
	}
	png, err := os.ReadFile(logo)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		p    Profile
		want string
	}{
		{"HEVC, 30 frames, AC-3 5.1, logo", Profile{Codec: "hevc", Height: 360, FPS: 30, Quality: 28, MaxKbps: 1200, Keyframe: 1, Deinterlace: true, AudioCodec: "ac3", AudioKbps: 384, AudioChannels: 6, Normalize: true, Hardware: HardwareCPU,
			Logo: &Logo{PNG: png, Corner: "br", Size: 15, Margin: 2, Opacity: 70}}, "hevc 640 360 yuv420p unknown | ac3 6"},
		{"H.264 as the source, MP2 mono, logo", Profile{MaxKbps: 2500, AudioCodec: "mp2", AudioKbps: 96, AudioChannels: 1, Logo: &Logo{PNG: png, Corner: "tl", Size: 10, Margin: 0, Opacity: 100}}, "h264 1280 720 yuv420p progressive | mp2 1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := c.p.Check(); err != nil {
				t.Fatal(err)
			}
			r := testRunner(t)
			var out []byte
			err := r.Transcode(t.Context(), Job{Channel: "ch", Profile: c.p}, func(b []byte) {
				out = append(out, b...)
				source.PutBatch(b)
			}, clips(in))
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			if got := probeOut(t, out); got != c.want {
				t.Errorf("%s, want %s", got, c.want)
			}
			if r.Procs() != 0 {
				t.Errorf("%d FFmpeg left", r.Procs())
			}
		})
	}
}

// TestAudioPairs: every sound a profile may ask for is one FFmpeg's encoder
// makes, of noise in every channel (the hardest there is for it): each codec
// with each number of channels at each bit rate between its limits.
func TestAudioPairs(t *testing.T) {
	needFFmpeg(t)
	noise := filepath.Join(t.TempDir(), "noise.wav")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "anoisesrc=color=pink:sample_rate=48000:duration=1", "-ac", "6", noise).CombinedOutput(); err != nil {
		t.Fatalf("noise: %v: %s", err, out)
	}
	n := 0
	for _, codec := range []string{"aac", "mp2", "ac3"} {
		for _, ch := range []int{1, 2, 6} {
			p := Profile{MaxKbps: 2000, AudioCodec: codec, AudioChannels: ch}
			if p.Check() != nil {
				continue // MP2 has no 5.1
			}
			for _, k := range []int{32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 448, 512, 576, 640} {
				if k < MinAudioKbps(codec, ch) || k > MaxAudioKbps(codec, ch) {
					continue
				}
				n++
				rate := strconv.Itoa(audioKbps(codec, ch, k)) + "k"
				if out, err := exec.Command("ffmpeg", "-v", "error", "-i", noise, "-c:a", codec, "-b:a", rate, "-ac", strconv.Itoa(ch), "-ar", "48000", "-f", "mpegts", "-y", os.DevNull).CombinedOutput(); err != nil {
					t.Errorf("%s, %d channels, %d kbit/s (as %s): %v: %s", codec, ch, k, rate, err, out)
				}
			}
		}
	}
	t.Logf("%d pairs", n)
}

// realTime sends a clip of d as fast as it plays, then waits for the end.
func realTime(b []byte, d time.Duration) func(context.Context, func([]byte)) error {
	return func(ctx context.Context, sink func([]byte)) error {
		began := time.Now()
		for sent := 0; sent < len(b) && ctx.Err() == nil; time.Sleep(10 * time.Millisecond) {
			for want := int(float64(len(b)) * float64(time.Since(began)) / float64(d)); sent < min(want, len(b)); {
				k := min(len(b)-sent, batchPackets*ts.PacketSize)
				sink(append(source.GetBatch(batchPackets), b[sent:sent+k]...))
				sent += k
			}
		}
		<-ctx.Done()
		return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
	}
}

// TestLoudnessStart: evening out the loudness does not make a viewer wait
// longer for the first picture.
func TestLoudnessStart(t *testing.T) {
	needFFmpeg(t)
	src := clip(t, "640x360", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "25", "-c:a", "mp2")
	first := func(normalize bool) time.Duration {
		var all []time.Duration
		for range 3 {
			r := testRunner(t)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			began := time.Now()
			var took time.Duration
			_ = r.Transcode(ctx, Job{Channel: "ch", Profile: Profile{Height: 360, MaxKbps: 1500, Normalize: normalize}}, func(b []byte) {
				if len(b) > 2*ts.PacketSize && took == 0 {
					took = time.Since(began)
					cancel()
				}
				source.PutBatch(b)
			}, realTime(src, 6*time.Second))
			cancel()
			if took == 0 {
				t.Fatal("no picture")
			}
			all = append(all, took)
		}
		slices.Sort(all)
		return all[1]
	}
	plain, even := first(false), first(true)
	t.Logf("first picture: %v as the source is, %v with the loudness evened out", plain.Round(time.Millisecond), even.Round(time.Millisecond))
	if even > plain+200*time.Millisecond {
		t.Errorf("evening out the loudness holds the first picture back: %v against %v", even, plain)
	}
}
