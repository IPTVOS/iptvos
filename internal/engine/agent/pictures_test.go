package agent

import (
	"bytes"
	"context"
	"errors"
	"hash/maphash"
	"image"
	"image/jpeg"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/picture"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// fakeRun is a running channel whose keyframes are all different.
type fakeRun struct {
	n    byte
	same bool
	err  error
	half bool // a keyframe alone is one field
}

func (f *fakeRun) Keyframe(fields bool) ([]byte, error) {
	if f.half && !fields {
		return []byte("half"), f.err
	}
	if !f.same {
		f.n++
	}
	return []byte{f.n}, f.err
}

// picRig is a scheduler with a clock of its own.
type picRig struct {
	p     *pictures
	now   time.Time
	runs  map[string]*fakeRun
	ready bool
	took  time.Duration // one decode
	bad   map[string]bool
	sent  []string
	tried int
}

func testJPEG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, picture.Width, picture.Height)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func newPicRig(t *testing.T, channels ...string) *picRig {
	jpg := testJPEG(t)
	r := &picRig{now: time.Unix(1000, 0), runs: map[string]*fakeRun{}, ready: true, bad: map[string]bool{}}
	r.p = &pictures{
		ready: func() bool { return r.ready },
		running: func(id string) frameSource {
			if f := r.runs[id]; f != nil {
				return f
			}
			return nil
		},
		decode: func(_ context.Context, frame []byte) ([]byte, error) {
			r.tried++
			r.now = r.now.Add(r.took)
			if string(frame) == "half" { // FFmpeg ends well and writes nothing
				return nil, nil
			}
			return jpg, nil
		},
		send: func(_ context.Context, ch string, _ []byte) error {
			if r.bad[ch] {
				return errors.New("refused")
			}
			r.sent = append(r.sent, ch)
			return nil
		},
		fail: func(string, int, error) {}, now: func() time.Time { return r.now }, cores: 4,
		seed: maphash.MakeSeed(), chs: map[string]*picChannel{},
	}
	r.p.tool.Store(true)
	r.p.ask(&uplink.Pictures{EverySeconds: 45, Channels: channels})
	return r
}

func (r *picRig) step() time.Duration { return r.p.step(context.Background()) }

// after lets d pass, one step a second.
func (r *picRig) after(d time.Duration) {
	for end := r.now.Add(d); r.now.Before(end); r.now = r.now.Add(time.Second) {
		r.step()
	}
}

func TestPicturesOnlyOfRunningChannels(t *testing.T) {
	r := newPicRig(t, "a", "b", "c")
	r.after(time.Minute)
	if r.tried != 0 {
		t.Fatal("a picture of a channel that does not run")
	}
	r.runs["b"], r.runs["other"] = &fakeRun{}, &fakeRun{}
	r.after(91 * time.Second)
	if !slices.Equal(r.sent, []string{"b", "b", "b"}) { // at 0, 45 and 90 s
		t.Fatalf("sent %v", r.sent)
	}
	delete(r.runs, "b")
	r.after(time.Minute)
	if len(r.sent) != 3 {
		t.Fatal("still after the channel stopped")
	}
	r.runs["b"] = &fakeRun{} // a new run: at once
	r.step()
	if len(r.sent) != 4 {
		t.Fatal("no picture soon after the channel's next start")
	}
	r.p.ask(nil)
	r.after(time.Hour)
	if len(r.sent) != 4 || len(r.p.chs) != 0 {
		t.Fatal("still after Main asked for none")
	}
	// asked again: at once, also when the two came between two steps
	again := &uplink.Pictures{EverySeconds: 45, Channels: []string{"b"}}
	r.p.ask(again)
	r.step()
	r.p.ask(nil)
	r.p.ask(again)
	r.step()
	if len(r.sent) != 6 {
		t.Fatalf("%d pictures", len(r.sent))
	}
}

// One picture per step, the longest waiting first, and a pause after each so
// that they use at most a sixteenth of the server.
func TestPicturesTakeTurnsAndRest(t *testing.T) {
	r := newPicRig(t, "a", "b", "c")
	r.took = 100 * time.Millisecond
	for _, ch := range []string{"a", "b", "c"} {
		r.runs[ch] = &fakeRun{}
	}
	for i := range 3 {
		if wait := r.step(); wait != 300*time.Millisecond { // one of 4 cores for 100 ms = 1/16 of 400 ms
			t.Fatalf("pause %v", wait)
		}
		if len(r.sent) != i+1 {
			t.Fatalf("%d pictures in %d steps", len(r.sent), i+1)
		}
	}
	if !slices.Equal(r.sent, []string{"a", "b", "c"}) {
		t.Fatalf("order %v", r.sent)
	}
	if wait := r.step(); wait != picIdle || r.tried != 3 {
		t.Fatalf("nothing is due: %v, %d", wait, r.tried)
	}
}

func TestPicturesBackOff(t *testing.T) {
	r := newPicRig(t, "a", "b")
	r.runs["a"], r.runs["b"] = &fakeRun{err: errors.New("scrambled")}, &fakeRun{}
	tries := 0
	r.p.fail = func(ch string, n int, _ error) {
		if tries++; ch != "a" || n != tries {
			t.Errorf("failure %d of %s", n, ch)
		}
	}
	r.after(time.Hour)
	// 10 s, 20 s … 640 s, then every 15 minutes
	if tries < 8 || tries > 10 {
		t.Errorf("%d tries in an hour", tries)
	}
	if n := len(r.sent); n < 75 {
		t.Errorf("the other channel got %d pictures", n)
	}
	r.runs["a"] = &fakeRun{}
	r.sent, tries = nil, 0
	r.after(2 * time.Second)
	if !slices.Contains(r.sent, "a") {
		t.Error("a new run starts over")
	}
	r.bad["a"] = true
	r.after(50 * time.Second)
	if c := r.p.chs["a"]; c.fails == 0 {
		t.Error("a picture Main does not take counts as a failure")
	}
}

func TestPicturesWaitForABetterMoment(t *testing.T) {
	r := newPicRig(t, "a")
	r.runs["a"] = &fakeRun{}
	for name, set := range map[string]func(off bool){
		"busy":      func(off bool) { r.p.cpu.Store(map[bool]int64{true: picBusyCPU}[off]) },
		"no FFmpeg": func(off bool) { r.p.tool.Store(!off) },
		"main away": func(off bool) { r.ready = !off },
	} {
		set(true)
		r.after(time.Minute)
		if len(r.sent) != 0 {
			t.Fatalf("%s: a picture all the same", name)
		}
		set(false)
	}
	r.step()
	if len(r.sent) != 1 {
		t.Fatal("no picture afterwards")
	}
	// the same keyframe is not decoded twice
	r.runs["a"].same = true
	r.after(3 * time.Minute)
	if r.tried != 1 {
		t.Fatalf("%d decodes", r.tried)
	}
}

func TestPicturesAvailable(t *testing.T) {
	r := newPicRig(t)
	if r.p.available("/nonexistent/ffmpeg") {
		t.Fatal("no FFmpeg there")
	}
	exe, _ := os.Executable()
	if r.p.available(exe) {
		t.Fatal("looked for it on every report")
	}
	r.now = r.now.Add(picToolEvery)
	if !r.p.available(exe) {
		t.Fatal("FFmpeg came and was not seen")
	}
}

// TestPicturesOverTheLink: Main asks, the agent makes a picture of the
// running channel, and never starts one for it.
func TestPicturesOverTheLink(t *testing.T) {
	m := newTestMain(t)
	var mu sync.Mutex
	got := map[string]int{}
	m.hub.OnPicture = func(lb uint32, ch string, jpg []byte) bool {
		mu.Lock()
		defer mu.Unlock()
		if lb != 7 || picture.Check(jpg) != nil {
			t.Errorf("lb %d, %d bytes", lb, len(jpg))
		}
		got[ch]++
		return true
	}
	exe, _ := os.Executable()
	jpg := testJPEG(t)
	r := newLBRig(t, m, 7, uplink.Policy{}, func(a *Agent) {
		a.ff.FFmpeg = exe // there, and never run
		a.pics.busy = 101  // also while the tests keep this machine busy
		a.pics.decode = func(_ context.Context, frame []byte) ([]byte, error) {
			if len(frame) == 0 {
				t.Error("an empty frame")
			}
			return jpg, nil
		}
	})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	waitUntil(t, "the report offers pictures", 5*time.Second, func() bool { rep, ok := m.lastReport(7); return ok && rep.Pictures })
	m.hub.Send(7, uplink.Message{Type: uplink.MsgPictures, Pictures: &uplink.Pictures{EverySeconds: 45, Channels: []string{"demo", "unknown"}}})
	time.Sleep(2500 * time.Millisecond)
	r.a.mu.Lock()
	running := len(r.a.running)
	r.a.mu.Unlock()
	mu.Lock()
	if running != 0 || len(got) != 0 {
		t.Fatalf("asking started %d channels, pictures %v", running, got)
	}
	mu.Unlock()
	v := play(t, r.srv.URL+"/live/101.ts?t="+m.token(7, 1, testNum, "127.0.0.1"))
	waitUntil(t, "a picture", 10*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return got["demo"] == 1 && len(got) == 1 })
	v.stillPlaying(t)
}

// TestPictureDecodeWithFFmpeg: the agent's own way of running FFmpeg, with
// its timeout and size limit.
func TestPictureDecodeWithFFmpeg(t *testing.T) {
	ff := ffxtest.Runner(t)
	m := newTestMain(t)
	r := newLBRig(t, m, 8, uplink.Policy{}, func(a *Agent) { a.ff.FFmpeg = ff.FFmpeg })
	b, err := os.ReadFile("../tstest/testdata/h264_aac.ts")
	if err != nil {
		t.Fatal(err)
	}
	var cut picture.Cutter
	if done, err := cut.Write(b); !done || err != nil {
		t.Fatal(done, err)
	}
	jpg, err := r.a.pics.decode(context.Background(), cut.Frame())
	if err != nil || picture.Check(jpg) != nil {
		t.Fatalf("%d bytes, %v", len(jpg), err)
	}
	if _, err := r.a.pics.decode(context.Background(), bytes.Repeat([]byte{0x47}, 188*50)); err == nil {
		t.Error("rubbish gave a picture")
	}
	if _, err := r.a.ff.Convert(context.Background(), picture.Args(), cut.Frame(), 100); err == nil {
		t.Error("more than the size limit was taken")
	}
	// a decoder that hangs is ended by the context
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	begin := time.Now()
	hang := []string{"-loglevel", "error", "-re", "-f", "lavfi", "-i", "testsrc2=rate=1", "-f", "null", "-"}
	if _, err := r.a.ff.Convert(ctx, hang, nil, 100); !errors.Is(err, context.DeadlineExceeded) || time.Since(begin) > 5*time.Second {
		t.Errorf("after %v: %v", time.Since(begin), err)
	}
}

// Interlaced video that sends each field on its own: the keyframe alone gives
// no picture, with the field after it there is one, and from then on it is
// taken together at once.
func TestPicturesOfSingleFields(t *testing.T) {
	r := newPicRig(t, "c1")
	r.runs["c1"] = &fakeRun{half: true}
	r.step()
	if len(r.sent) != 1 || r.tried != 2 {
		t.Fatalf("sent %v in %d tries", r.sent, r.tried)
	}
	r.after(46 * time.Second)
	if len(r.sent) != 2 || r.tried != 3 {
		t.Fatalf("sent %v in %d tries", r.sent, r.tried)
	}
}

// The FFmpeg processes are noted beside the workers' runtime directory: an
// installed agent may write nowhere else.
func TestFFmpegRuntimeDir(t *testing.T) {
	for _, c := range []struct{ workers, own, want string }{
		{"/run/iptvos-agent/workers", "", "/run/iptvos-agent/ffmpeg"},
		{"/run/iptvos-agent/workers", "/elsewhere", "/elsewhere"},
		{"", "", ffsrc.DefaultRuntimeDir},
	} {
		if got := ffmpegDir(c.own, c.workers); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}
