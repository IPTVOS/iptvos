package ladder

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/hls"
	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// clip is an MPEG-TS of secs seconds: a moving test picture and a tone.
func clip(t *testing.T, size, rate string, secs int, args ...string) []byte {
	t.Helper()
	f := filepath.Join(t.TempDir(), "clip.ts")
	a := append([]string{"-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=" + size + ":rate=" + rate, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", strconv.Itoa(secs), "-c:a", "aac"}, args...)
	if out, err := exec.Command("ffmpeg", append(a, "-f", "mpegts", f)...).CombinedOutput(); err != nil {
		t.Fatalf("clip: %v: %s", err, out)
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// play writes b about speed times as fast as it plays.
func (r *rig) play(b []byte, secs int, speed float64) {
	steps := secs * 20
	size := len(b) / ts.PacketSize / steps * ts.PacketSize
	for len(b) > 0 {
		k := min(len(b), size)
		r.write(b[:k])
		b = b[k:]
		time.Sleep(time.Duration(float64(time.Second) / 20 / speed))
	}
}

var psnrMin = regexp.MustCompile(`min:([0-9.]+|inf)`)

// samePictures compares the two streams' pictures of the same timestamps and
// returns the worst likeness (dB); different pictures have less than 20.
func samePictures(t *testing.T, a, b []byte, w, h int) float64 {
	t.Helper()
	dir := t.TempDir()
	fa, fb := filepath.Join(dir, "a.ts"), filepath.Join(dir, "b.ts")
	if os.WriteFile(fa, a, 0o600) != nil || os.WriteFile(fb, b, 0o600) != nil {
		t.Fatal("no room")
	}
	graph := fmt.Sprintf("[0:v:0]bwdif=mode=send_frame:deint=interlaced,scale=%d:%d,format=yuv420p[a];[1:v:0]format=yuv420p[b];[a][b]psnr=shortest=1", w, h)
	out, err := exec.Command("ffmpeg", "-hide_banner", "-nostats", "-copyts", "-i", fa, "-copyts", "-i", fb, "-filter_complex", graph, "-an", "-f", "null", "-").CombinedOutput()
	m := psnrMin.FindSubmatch(out)
	if err != nil || m == nil {
		t.Fatalf("%v: %s", err, out)
	}
	v, _ := strconv.ParseFloat(string(m[1]), 64)
	return v
}

// The qualities a real FFmpeg makes have the channel's pictures at the
// channel's times, in the channel's segments, whatever the source is, through
// a fault and a change of the source.
func TestRealAlignment(t *testing.T) {
	needFFmpeg(t)
	h264 := []string{"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "50", "-sc_threshold", "0", "-bf", "2"}
	one := clip(t, "1280x720", "25", 14, h264...)
	for _, c := range []struct {
		name  string
		then  []byte
		pause time.Duration
		open  bool
	}{
		{"one source", one, 0, false},
		{"a fault", one, 5 * time.Second, false},
		{"open GOP", clip(t, "1280x720", "25", 14, "-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-x264-params", "open-gop=1:keyint=50:min-keyint=50:scenecut=0:bframes=3"), 0, true},
		{"interlaced", clip(t, "1920x1080", "50", 10, "-vf", "tinterlace=4,setfield=tff", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-flags", "+ilme+ildct", "-g", "25"), 0, false},
		{"MPEG-2", clip(t, "1024x576", "25", 10, "-c:v", "mpeg2video", "-b:v", "6M", "-g", "12", "-bf", "2"), 0, true},
		{"HEVC", clip(t, "1280x720", "30000/1001", 10, "-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "log-level=error:keyint=60:min-keyint=60:scenecut=0", "-pix_fmt", "yuv420p"), 0, true}, // x265's GOPs are open ones
	} {
		t.Run(c.name, func(t *testing.T) {
			run := ffsrc.New(ffsrc.Config{RuntimeDir: t.TempDir(), RlimitASMB: -1}, slog.Default())
			t.Cleanup(run.StopAll)
			r := newRig(t, hls.Options{Window: 100})
			played := make(chan struct{})
			speed := 4.0
			if c.pause > 0 {
				speed = 1 // what came ahead of time would play on, without a slate
			}
			go func() { r.play(one, 14, speed); close(played) }()
			r.ready()
			began := time.Now()
			l := Start(Options{Out: r.out, Runner: run, Channel: "test"}, []Quality{q480(), {Key: "p7", Profile: ffsrc.Profile{Height: 240, MaxKbps: 600}}})
			t.Cleanup(l.Close)
			t.Logf("the ladder started in %s", time.Since(began))
			<-played
			if c.pause > 0 {
				time.Sleep(c.pause)
			} else {
				r.joint()
			}
			secs := 10
			if len(c.then) == len(one) {
				secs = 14
			}
			r.play(c.then, secs, min(speed, 3))
			time.Sleep(6 * time.Second)
			newest, _, _ := r.out.Newest()
			discs := 0
			for _, key := range []string{"480p", "p7"} {
				v := l.Variant(key)
				var all, mine []byte
				n, worst := 0, int64(0)
				for seq := uint64(0); seq < newest.Seq; seq++ {
					path := v.Own(seq)
					src, ok := r.out.Read(seq)
					if !ok {
						continue
					}
					if path == "" {
						if seg, _ := r.out.Segment(seq); n > 0 && !seg.Slate { // a slate's two pictures a second take long

							t.Errorf("%s: segment %d is missing", key, seq)
						}
						continue
					}
					b, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					n++
					all, mine = append(all, src...), append(mine, b...)
					x, y := contentOf(src), contentOf(b)
					if len(x.pts) == 0 || len(y.pts) == 0 || x.pts[0] != y.pts[0] {
						t.Fatalf("%s %d: begins at %v, the channel's at %v", key, seq, y.pts, x.pts)
					}
					if !bytes.Equal(x.rest, y.rest) {
						t.Errorf("%s %d: the sound differs", key, seq)
					}
					slices.Sort(x.pts)
					slices.Sort(y.pts)
					// the pictures of an open GOP that are shown before its keyframe are in
					// the segment before
					d := ts.Diff(y.pts[len(y.pts)-1], x.pts[len(x.pts)-1])
					worst = max(worst, d, -d)
					if !c.open && fmt.Sprint(x.pts) != fmt.Sprint(y.pts) {
						t.Errorf("%s %d: pictures\n%v, the channel's\n%v", key, seq, y.pts, x.pts)
					}
				}
				if n < 8 {
					t.Errorf("%s has %d segments of its own of %d", key, n, newest.Seq)
				}
				p := probe.Probe(mine).Video
				if p == nil || p.Codec != "h264" {
					t.Fatalf("%s is %+v", key, p)
				}
				if worst > 120*ts.ClockHz/1000 { // three pictures at 25 a second
					t.Errorf("%s: a segment ends %d ms from the channel's", key, worst/90)
				}
				t.Logf("%s: %d segments of %d, %dx%d %s, the last picture of a segment differs by %d ms at most", key, n, newest.Seq, p.Width, p.Height, p.Tag, worst/90)
				if c.name == "one source" || c.name == "a fault" { // one size throughout
					if db := samePictures(t, all, mine, p.Width, p.Height); db < 22 {
						t.Errorf("%s: a picture is not the channel's at its time (%.1f dB)", key, db)
					} else {
						t.Logf("%s: every picture is the channel's at its time, %.1f dB at the worst", key, db)
					}
				}
			}
			for _, s := range l.States() {
				t.Logf("%+v", s)
				if !s.On {
					t.Errorf("%s is not offered: %s %s", s.Key, s.Note, s.Detail)
				}
			}
			for _, s := range bytes.Split(r.out.Playlist(""), []byte("\n")) {
				if string(s) == "#EXT-X-DISCONTINUITY" {
					discs++
				}
			}
			if discs == 0 {
				t.Error("no discontinuity: the test tests nothing")
			}
		})
	}
}

var hevcArgs = []string{"-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "log-level=error:keyint=50:min-keyint=50:scenecut=0:open-gop=0", "-pix_fmt", "yuv420p"}

// A channel in HEVC through a fault of its source: the quality's list goes on
// with the channel's all the time, slate included, and holds nothing in HEVC.
func TestRealOtherCodecThroughAFault(t *testing.T) {
	needFFmpeg(t)
	for name, args := range map[string][]string{"HEVC": hevcArgs, "MPEG-2": {"-c:v", "mpeg2video", "-b:v", "6M", "-g", "12", "-bf", "2"}} {
		t.Run(name, func(t *testing.T) { throughAFault(t, clip(t, "1280x720", "25", 20, args...)) })
	}
}

func throughAFault(t *testing.T, one []byte) {
	run := ffsrc.New(ffsrc.Config{RuntimeDir: t.TempDir(), RlimitASMB: -1}, slog.Default())
	t.Cleanup(run.StopAll)
	r := newRig(t, hls.Options{Window: 6})
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.play(one, 20, 1)
		time.Sleep(8 * time.Second)
		r.joint()
		r.play(one, 20, 1)
	}()
	r.ready()
	l := Start(Options{Out: r.out, Runner: run, Channel: "test"}, []Quality{q480()})
	t.Cleanup(l.Close)
	v := l.Variant("480p")
	began := time.Now()
	soon(t, "offered", 20*time.Second, func() bool { return l.States()[0].Listed })
	t.Logf("offered after %s", time.Since(began))
	behind, refused, asked := 0, 0, 0
	seen := map[string]bool{}
	for tick := time.NewTicker(500 * time.Millisecond); ; <-tick.C {
		select {
		case <-done:
			tick.Stop()
			t.Logf("%d lists, %d refused, %d segments behind at most, %d segments, %d of them slate", asked, refused, behind, len(seen), r.out.Status().SlateSegments)
			if refused > 0 || behind > 4 || r.out.Status().SlateSegments == 0 {
				t.Errorf("the quality did not go on: %+v", l.States()[0])
			}
			return
		default:
		}
		b, ok := v.Playlist("")
		asked++
		if !ok {
			refused++
			continue
		}
		mine, channels := uris(b), uris(r.out.Playlist(""))
		last, _ := strconv.Atoi(mine[len(mine)-1][len("480p-") : len(mine[len(mine)-1])-len(".ts")])
		newest, _ := strconv.Atoi(channels[len(channels)-1][:len(channels[len(channels)-1])-len(".ts")])
		behind = max(behind, newest-last)
		for _, u := range mine {
			if seen[u] {
				continue
			}
			seen[u] = true
			seq, _ := strconv.ParseUint(u[len("480p-"):len(u)-len(".ts")], 10, 64)
			path, _, own := v.Lookup(seq)
			b, err := os.ReadFile(path)
			if err != nil || !own || contentOf(b).vtype != 0x1B {
				t.Errorf("%s: %v, its own %v", u, err, own)
			}
		}
	}
}

// Sources FFmpeg makes no keyframe of where a segment begins: no segment of a
// quality is longer than the channel's.
func TestRealMissedKeyframes(t *testing.T) {
	needFFmpeg(t)
	run := ffsrc.New(ffsrc.Config{RuntimeDir: t.TempDir(), RlimitASMB: -1}, slog.Default())
	t.Cleanup(run.StopAll)
	r := newRig(t, hls.Options{Window: 100})
	one := clip(t, "1280x720", "25", 40, "-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-x264-params", "intra-refresh=1:keyint=50:bframes=0:scenecut=0", "-b:v", "3M")
	done := make(chan struct{})
	go func() { r.play(one, 40, 2); close(done) }()
	r.ready()
	l := Start(Options{Out: r.out, Runner: run, Channel: "test"}, []Quality{q480()})
	t.Cleanup(l.Close)
	<-done
	time.Sleep(3 * time.Second)
	newest, _, _ := r.out.Newest()
	n := 0
	for seq := range newest.Seq {
		path := l.Variant("480p").Own(seq)
		if path == "" {
			continue
		}
		n++
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		src, _ := r.out.Read(seq)
		if x, y := contentOf(src), contentOf(b); len(y.pts) > len(x.pts)+3 {
			t.Errorf("segment %d holds %d pictures, the channel's %d", seq, len(y.pts), len(x.pts))
		}
	}
	s := l.States()[0]
	t.Logf("%d of %d segments are its own, state %+v", n, newest.Seq, s)
	if s.On || s.Note != NoteKeyframes {
		t.Errorf("the quality is still offered")
	}
}
