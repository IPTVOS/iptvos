package ffsrc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// No server with a graphics card runs these tests: a stand-in "ffmpeg" (a
// shell script) plays the build and the driver. What it shows is the agent's
// side: which test encodes it runs, what it concludes, and the way down the
// ladder. That a real card makes a good picture it cannot show.

// standIn is an ffmpeg that lists encoders, fails the test encodes whose
// arguments match a pattern of fail, and as a converter passes its input on,
// unless its encoder matches a pattern of dead (then it fails at once). It
// writes every encoder it converts with to the file log.
func standIn(t *testing.T, encoders, fail, dead string) (path, log string) {
	t.Helper()
	log = filepath.Join(t.TempDir(), "log")
	return fakeFFmpeg(t, `
case " $* " in
*" -encoders "*) for e in `+encoders+`; do echo " V....D $e x"; done; exit 0 ;;
esac
enc=; prev=
for a in "$@"; do [ "$prev" = "-c:v" ] && enc=$a; prev=$a; done
case " $* " in
*" lavfi "*)
	case "$enc" in `+orNone(fail)+`) echo "Cannot load the driver's library" >&2; exit 1 ;; esac
	case " $* " in *" -re "*) sleep 0.2 ;; esac
	exit 0 ;;
esac
echo "$enc" >>`+log+`
case "$enc" in `+orNone(dead)+`) echo "the card is gone" >&2; exit 1 ;; esac
exec cat`), log
}

func orNone(p string) string {
	if p == "" {
		return "-"
	}
	return p
}

// devices makes the device files of a server under a root of its own.
func devices(t *testing.T, r *Runner, files ...string) {
	t.Helper()
	r.devRoot = t.TempDir()
	for _, f := range files {
		p := filepath.Join(r.devRoot, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("0x8086\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func cardsOf(r *Runner) map[string]Card {
	out := map[string]Card{}
	for _, c := range r.State(time.Now()).Cards {
		out[c.Kind] = c
	}
	return out
}

func TestDetect(t *testing.T) {
	all := "libx264 libx265 h264_nvenc hevc_nvenc h264_qsv hevc_qsv h264_vaapi hevc_vaapi"
	t.Run("no card", func(t *testing.T) {
		r := testRunner(t)
		r.FFmpeg, _ = standIn(t, all, "", "")
		devices(t, r)
		r.Detected(t.Context())
		if s := r.State(time.Now()); len(s.Cards) != 0 || !s.Detected {
			t.Errorf("%+v", s)
		}
	})
	t.Run("NVIDIA", func(t *testing.T) {
		r := testRunner(t)
		r.FFmpeg, _ = standIn(t, all, "", "")
		r.nvidiaSMI = fakeFFmpeg(t, `case "$*" in *name*) echo "Test Card 1, 550.1" ;; *) echo "3, 42" ;; esac`)
		devices(t, r, "dev/nvidia0")
		r.Detected(t.Context())
		c := cardsOf(r)[EncNVENC]
		if c.Why != "" || !slices.Equal(c.Codecs, []string{"h264", "hevc"}) || c.Name != "Test Card 1" || c.Driver != "nvidia 550.1" || c.Max != 0 {
			t.Errorf("%+v", c)
		}
		if len(cardsOf(r)) != 1 {
			t.Errorf("no render node, no other card: %+v", cardsOf(r))
		}
		// what the driver says of all programs comes with a later report
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && cardsOf(r)[EncNVENC].Load != 42; time.Sleep(20 * time.Millisecond) {
		}
		if c := cardsOf(r)[EncNVENC]; c.Load != 42 || c.Sessions != 3 {
			t.Errorf("load %d, sessions %d", c.Load, c.Sessions)
		}
	})
	t.Run("the driver limits the sessions", func(t *testing.T) {
		r := testRunner(t)
		dir := t.TempDir()
		// three encodes at once, as a consumer card's driver allows
		r.FFmpeg = fakeFFmpeg(t, `
case " $* " in *" -encoders "*) echo " V h264_nvenc x"; exit 0 ;; esac
case " $* " in *" -re "*) ;; *) exit 0 ;; esac
for i in 1 2 3; do if mkdir `+dir+`/$i 2>/dev/null; then sleep 0.5; exit 0; fi; done
echo "OpenEncodeSessionEx failed: out of memory (10)" >&2; exit 1`)
		devices(t, r, "dev/nvidia0")
		r.Detected(t.Context())
		if c := cardsOf(r)[EncNVENC]; c.Max != 3 || !slices.Equal(c.Codecs, []string{"h264"}) {
			t.Errorf("%+v", c)
		}
	})
	t.Run("the build has no encoder", func(t *testing.T) {
		r := testRunner(t)
		r.FFmpeg, _ = standIn(t, "libx264 h264_vaapi hevc_vaapi", "", "")
		devices(t, r, "dev/nvidia0", "dev/dri/renderD128", "sys/class/drm/renderD128/device/vendor")
		r.Detected(t.Context())
		c := cardsOf(r)
		if n := c[EncNVENC]; len(n.Codecs) != 0 || !strings.Contains(n.Why, "built without the encoder h264_nvenc") {
			t.Errorf("%+v", n)
		}
		if q := c[EncQSV]; len(q.Codecs) != 0 || !strings.Contains(q.Why, "h264_qsv") || q.Name != "Intel" {
			t.Errorf("%+v", q)
		}
		if v := c[EncVAAPI]; v.Why != "" || len(v.Codecs) != 2 {
			t.Errorf("%+v", v)
		}
	})
	t.Run("the driver is missing", func(t *testing.T) {
		r := testRunner(t)
		r.FFmpeg, _ = standIn(t, all, "*_nvenc", "")
		devices(t, r, "dev/nvidia0")
		r.Detected(t.Context())
		if c := cardsOf(r)[EncNVENC]; len(c.Codecs) != 0 || c.Why != "the test encode failed: Cannot load the driver's library" {
			t.Errorf("%+v", c)
		}
	})
	t.Run("one codec only", func(t *testing.T) {
		r := testRunner(t)
		r.FFmpeg, _ = standIn(t, all, "hevc_vaapi|*_qsv", "")
		devices(t, r, "dev/dri/renderD128")
		r.Detected(t.Context())
		if c := cardsOf(r)[EncVAAPI]; c.Why != "" || !slices.Equal(c.Codecs, []string{"h264"}) {
			t.Errorf("%+v", c)
		}
	})
	t.Run("no FFmpeg", func(t *testing.T) {
		r := testRunner(t)
		r.FFmpeg = filepath.Join(t.TempDir(), "none")
		devices(t, r, "dev/nvidia0")
		r.Detected(t.Context())
		if c := cardsOf(r)[EncNVENC]; c.Why != "FFmpeg does not run on this server" {
			t.Errorf("%+v", c)
		}
	})
}

// endless sends a test stream until it is stopped; it counts its sessions.
func endless(sessions *atomic.Int32) func(context.Context, func([]byte)) error {
	return func(ctx context.Context, sink func([]byte)) error {
		sessions.Add(1)
		for g := (&tstest.Gen{}); ctx.Err() == nil; {
			sink(append(source.GetBatch(batchPackets), g.Next()...))
			time.Sleep(5 * time.Millisecond)
		}
		return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
	}
}

// convert runs one conversion for d and returns its state shortly before the
// end, the encoders the stand-in was started with, and how many bytes and
// joints came out.
func convert(t *testing.T, r *Runner, log string, p Profile, d time.Duration) (js JobState, encoders []string, bytes, joints int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), d)
	defer cancel()
	var sessions atomic.Int32
	var mu sync.Mutex
	go func() {
		time.Sleep(d - 200*time.Millisecond)
		mu.Lock()
		js = r.State(time.Now()).Jobs["ch"]
		mu.Unlock()
	}()
	err := r.Transcode(ctx, Job{Channel: "ch", Profile: p}, func(b []byte) {
		if len(b) == 0 {
			joints++
		}
		bytes += len(b)
		source.PutBatch(b)
	}, endless(&sessions))
	if source.KindOf(err) != source.KindStopped || sessions.Load() != 1 {
		t.Errorf("the source's session: %v, %d sessions", err, sessions.Load())
	}
	if b, err := os.ReadFile(log); err == nil {
		encoders = strings.Fields(string(b))
	}
	mu.Lock()
	defer mu.Unlock()
	return js, encoders, bytes, joints
}

func TestTranscodeLadder(t *testing.T) {
	all := "libx264 libx265 h264_nvenc hevc_nvenc"
	nvidia := func(t *testing.T, fail, dead string) (*Runner, string) {
		r := testRunner(t)
		var log string
		r.FFmpeg, log = standIn(t, all, fail, dead)
		r.Grace = 200 * time.Millisecond
		r.nvidiaSMI = fakeFFmpeg(t, "exit 1")
		devices(t, r, "dev/nvidia0")
		r.Detected(t.Context())
		return r, log
	}
	auto := Profile{Height: 480, MaxKbps: 1500}
	t.Run("the card", func(t *testing.T) {
		r, log := nvidia(t, "", "")
		js, enc, n, _ := convert(t, r, log, auto, time.Second)
		if js.Encoder != EncNVENC || js.Note != "" || !slices.Equal(enc, []string{"h264_nvenc"}) || n == 0 {
			t.Errorf("%+v %v %d bytes", js, enc, n)
		}
		if c := cardsOf(r)[EncNVENC]; c.InUse != 0 {
			t.Errorf("%d sessions still counted", c.InUse)
		}
	})
	t.Run("HEVC on the card", func(t *testing.T) {
		r, log := nvidia(t, "", "")
		p := auto
		p.Codec = "hevc"
		if js, enc, _, _ := convert(t, r, log, p, time.Second); js.Encoder != EncNVENC || !slices.Equal(enc, []string{"hevc_nvenc"}) {
			t.Errorf("%+v %v", js, enc)
		}
	})
	t.Run("the processor, as the profile says", func(t *testing.T) {
		r, log := nvidia(t, "", "")
		p := auto
		p.Hardware = HardwareCPU
		if js, enc, _, _ := convert(t, r, log, p, time.Second); js.Encoder != EncCPU || js.Note != "" || !slices.Equal(enc, []string{"libx264"}) {
			t.Errorf("%+v %v", js, enc)
		}
	})
	t.Run("no card", func(t *testing.T) {
		r := testRunner(t)
		var log string
		r.FFmpeg, log = standIn(t, all, "", "")
		devices(t, r)
		r.Detected(t.Context())
		if js, enc, _, _ := convert(t, r, log, auto, time.Second); js.Encoder != EncCPU || js.Note != "" || !slices.Equal(enc, []string{"libx264"}) {
			t.Errorf("automatic: %+v %v", js, enc)
		}
		p := auto
		p.Hardware = HardwareCard
		if js, _, _, _ := convert(t, r, log, p, time.Second); js.Encoder != EncCPU || js.Note != NoteNoCard {
			t.Errorf("a card wanted: %+v", js)
		}
	})
	t.Run("the card cannot make the codec", func(t *testing.T) {
		r, log := nvidia(t, "hevc_nvenc", "")
		p := auto
		p.Codec = "hevc"
		if js, enc, _, _ := convert(t, r, log, p, time.Second); js.Encoder != EncCPU || !slices.Equal(enc, []string{"libx265"}) {
			t.Errorf("%+v %v", js, enc)
		}
	})
	t.Run("the card is gone", func(t *testing.T) {
		r, log := nvidia(t, "", "*_nvenc")
		js, enc, n, joints := convert(t, r, log, auto, 1500*time.Millisecond)
		if js.Encoder != EncCPU || js.Note != NoteCardFailed || js.Detail != "the card is gone" || !slices.Equal(enc, []string{"h264_nvenc", "libx264"}) || n == 0 || joints != 1 {
			t.Errorf("%+v %v %d bytes, %d joints", js, enc, n, joints)
		}
		// the next channel does not try it again at once
		if js, enc, _, _ := convert(t, r, log, auto, time.Second); js.Encoder != EncCPU || js.Note != NoteCardFailed || len(enc) != 3 || enc[2] != "libx264" {
			t.Errorf("the next one: %+v %v", js, enc)
		}
	})
	t.Run("the card is full", func(t *testing.T) {
		r, log := nvidia(t, "", "")
		r.hw.cards[0].Max = 1
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		var n atomic.Int32
		go func() {
			defer close(done)
			_ = r.Transcode(ctx, Job{Channel: "first", Profile: auto}, func(b []byte) { source.PutBatch(b) }, endless(&n))
		}()
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end) && cardsOf(r)[EncNVENC].InUse == 0; time.Sleep(10 * time.Millisecond) {
		}
		js, _, _, _ := convert(t, r, log, auto, time.Second)
		if js.Encoder != EncCPU || js.Note != NoteCardFull {
			t.Errorf("%+v", js)
		}
		if s := r.State(time.Now()); s.Jobs["first"].Encoder != EncNVENC || s.Running != 1 {
			t.Errorf("%+v", s)
		}
		cancel()
		<-done
	})
	t.Run("everything fails", func(t *testing.T) {
		r, log := nvidia(t, "", "*")
		js, enc, n, _ := convert(t, r, log, auto, 1500*time.Millisecond)
		if js.Encoder != "" || js.Note != NoteFailed || js.Detail != "the card is gone" || !slices.Equal(enc, []string{"h264_nvenc", "libx264"}) {
			t.Errorf("%+v %v", js, enc)
		}
		if n == 0 {
			t.Error("the channel is black: nothing was passed on")
		}
	})
	t.Run("the limit of channels", func(t *testing.T) {
		r, log := nvidia(t, "", "")
		r.SetLimits(Limits{Channels: 1})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		var n atomic.Int32
		go func() {
			defer close(done)
			_ = r.Transcode(ctx, Job{Channel: "first", Profile: auto}, func(b []byte) { source.PutBatch(b) }, endless(&n))
		}()
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end) && r.State(time.Now()).Running == 0; time.Sleep(10 * time.Millisecond) {
		}
		js, enc, bytes, _ := convert(t, r, log, auto, time.Second)
		if js.Encoder != "" || js.Note != NoteLimit || len(enc) != 1 || bytes == 0 {
			t.Errorf("%+v %v %d bytes", js, enc, bytes)
		}
		cancel()
		<-done
	})
	t.Run("the processor's share", func(t *testing.T) {
		r := testRunner(t)
		var log string
		r.FFmpeg, log = standIn(t, all, "", "")
		r.Grace = 200 * time.Millisecond
		devices(t, r)
		r.Detected(t.Context())
		r.SetLimits(Limits{CPU: 50})
		// every conversion "uses" all cores
		var ticks atomic.Uint64
		began := time.Now()
		r.cpuTicks = func(int) (uint64, bool) {
			ticks.Store(uint64(time.Since(began).Seconds() * ticksPerSecond * float64(runtime.NumCPU())))
			return ticks.Load(), true
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		var n atomic.Int32
		go func() {
			defer close(done)
			_ = r.Transcode(ctx, Job{Channel: "first", Profile: auto}, func(b []byte) { source.PutBatch(b) }, endless(&n))
		}()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && r.State(time.Now()).CPU < 90; time.Sleep(100 * time.Millisecond) {
		}
		s := r.State(time.Now())
		if s.CPU < 90 || s.CPU > 110 || s.Jobs["first"].CPU < 90 {
			t.Fatalf("measured %+v", s)
		}
		if js, _, bytes, _ := convert(t, r, log, auto, time.Second); js.Encoder != "" || js.Note != NoteLimit || bytes == 0 {
			t.Errorf("%+v %d bytes", js, bytes)
		}
		cancel()
		<-done
	})
}

// TestEncoderFailureIsNotTheSource: FFmpeg that fails again and again, or
// takes everything and sends nothing, opens no breaker and changes to no
// backup; the channel plays its main source, passed on as it is.
func TestEncoderFailureIsNotTheSource(t *testing.T) {
	t.Run("fails", func(t *testing.T) { encoderFails(t, "echo 'Cannot allocate memory' >&2; exit 1") })
	t.Run("hangs", func(t *testing.T) { encoderFails(t, "cat >/dev/null; sleep 60") })
}

func encoderFails(t *testing.T, ffmpeg string) {
	r := testRunner(t)
	r.encoderStart = time.Second
	r.FFmpeg = fakeFFmpeg(t, ffmpeg)
	r.Grace = 200 * time.Millisecond
	defer r.StopAll()
	var opened [2]atomic.Int32
	x := tcRun{r: r, run: func(ctx context.Context, spec source.Spec, sink func([]byte)) error {
		if spec.URL == "http://a/backup" {
			opened[1].Add(1)
		} else {
			opened[0].Add(1)
		}
		for g := (&tstest.Gen{}); ctx.Err() == nil; {
			sink(append(source.GetBatch(batchPackets), g.Next()...))
			time.Sleep(10 * time.Millisecond)
		}
		return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
	}}
	c := channel.Start(context.Background(), channel.Config{ID: "b", Sources: []source.Spec{{URL: "http://a/main"}, {URL: "http://a/backup"}}},
		channel.Timing{Backoff: time.Millisecond, PrimaryKeyWait: 3 * time.Second}, x, nil)
	defer c.Stop()
	_, release, err := c.Attach(context.Background(), 10*time.Second)
	if err != nil {
		t.Fatalf("a black channel: %v, %+v", err, c.Status())
	}
	defer release()
	time.Sleep(time.Second)
	st := c.Status()
	if opened[0].Load() != 1 || opened[1].Load() != 0 || st.Failures != 0 || st.ActiveSource != 0 || slices.Contains(st.BreakerOpen, true) {
		t.Errorf("main opened %d times, backup %d times, %+v", opened[0].Load(), opened[1].Load(), st)
	}
}

func TestProfileCheck(t *testing.T) {
	good := Profile{Codec: "hevc", Height: 720, FPS: 25, Quality: 24, MaxKbps: 3000, Keyframe: 2, AudioCodec: "ac3", AudioKbps: 384, AudioChannels: 6, Hardware: HardwareCard}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Profile){
		"codec":       func(p *Profile) { p.Codec = "vp9 -i /etc/passwd" },
		"height":      func(p *Profile) { p.Height = 9000 },
		"fps":         func(p *Profile) { p.FPS = 500 },
		"quality":     func(p *Profile) { p.Quality = 5 },
		"no bit rate": func(p *Profile) { p.MaxKbps = 0 },
		"keyframe":    func(p *Profile) { p.Keyframe = 60 },
		"audio codec": func(p *Profile) { p.AudioCodec = "copy" },
		"audio rate":  func(p *Profile) { p.AudioKbps = 5000 },
		"channels":    func(p *Profile) { p.AudioChannels = 3 },
		"MP2 5.1":     func(p *Profile) { p.AudioCodec = "mp2" },
		"hardware":    func(p *Profile) { p.Hardware = "gpu1" },
		"logo corner": func(p *Profile) { p.Logo = &Logo{PNG: onePixel, Corner: "x", Size: 10, Opacity: 100} },
		"logo size":   func(p *Profile) { p.Logo = &Logo{PNG: onePixel, Corner: "tl", Size: 80, Opacity: 100} },
		"no PNG":      func(p *Profile) { p.Logo = &Logo{PNG: []byte("GIF89a"), Corner: "tl", Size: 10, Opacity: 100} },
	} {
		p := good
		if change(&p); p.Check() == nil {
			t.Errorf("%s: taken", name)
		}
	}
	for name, p := range Profiles {
		if err := p.Check(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// onePixel is a PNG of one transparent pixel.
var onePixel = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xaeB`\x82")

func TestTranscodeArgs(t *testing.T) {
	has := func(args []string, want ...string) bool {
		return strings.Contains(" "+strings.Join(args, " ")+" ", " "+strings.Join(want, " ")+" ")
	}
	// the built-in profile gives the command line it always gave
	a := Profiles["720p"].transcodeArgs(EncCPU, "", []uint16{257}, picture{1920, 1080, true}, "")
	for _, want := range [][]string{
		{"-protocol_whitelist", "pipe", "-analyzeduration", "500000", "-threads", "4", "-f", "mpegts", "-i", "pipe:0", "-map", "0:v:0?"},
		{"-vf", "bwdif=mode=send_frame:deint=interlaced,scale=w=-2:h='2*trunc(min(720,ih)/2)',format=yuv420p"},
		{"-map", "0:i:257?"},
		{"-c:v", "libx264", "-threads", "6", "-preset", "veryfast", "-x264-params", "rc-lookahead=5:sync-lookahead=0:sliced-threads=1", "-profile:v", "high", "-crf", "23", "-maxrate", "3500k", "-bufsize", "7000k", "-force_key_frames", "expr:gte(t,n_forced*2)"},
		{"-c:a", "aac", "-b:a", "160k", "-ac", "2", "-ar", "48000", "-af", "aresample=async=1000", "-max_interleave_delta", "500000"},
	} {
		if !has(a, want...) {
			t.Errorf("720p: no %v in\n%v", want, a)
		}
	}
	p := Profile{Codec: "hevc", Height: 1080, FPS: 30, Quality: 20, MaxKbps: 8000, Keyframe: 4, AudioCodec: "ac3", AudioKbps: 384, AudioChannels: 6, Normalize: true,
		Logo: &Logo{PNG: onePixel, Corner: "br", Size: 10, Margin: 2, Opacity: 80}}
	a = p.transcodeArgs(EncNVENC, "", nil, picture{3840, 2160, true}, "/run/logo.png")
	for _, want := range [][]string{
		{"-hwaccel", "cuda", "-protocol_whitelist", "pipe"},
		{"-f", "image2", "-c:v", "png", "-i", "/run/logo.png", "-filter_complex", "[0:v:0]bwdif=mode=send_frame:deint=interlaced,fps=30,scale=w=-2:h='2*trunc(min(1080,ih)/2)'[m];[1:v]format=rgba,colorchannelmixer=aa=0.80,scale=192:-1[l];[m][l]overlay=x=main_w-overlay_w-38:y=main_h-overlay_h-38,format=yuv420p[v]", "-map", "[v]"},
		{"-c:v", "hevc_nvenc", "-preset", "p4", "-rc", "vbr", "-cq", "20", "-b:v", "0", "-maxrate", "8000k", "-bufsize", "16000k", "-forced-idr", "1", "-force_key_frames", "expr:gte(t,n_forced*4)"},
		{"-c:a", "ac3", "-b:a", "384k", "-ac", "6", "-ar", "48000", "-af", "aresample=async=1000,dynaudnorm=f=100:g=5"},
	} {
		if !has(a, want...) {
			t.Errorf("own profile: no %v in\n%v", want, a)
		}
	}
	// a radio channel gets no logo: the graph would name a picture that is not there
	if a := p.transcodeArgs(EncCPU, "", nil, picture{}, "/run/logo.png"); has(a, "-filter_complex") || !has(a, "-c:v", "libx265") || !has(a, "-crf", "25") || !has(a, "-forced-idr", "1") {
		t.Errorf("%v", a)
	}
	// a picture whose size is not known yet: the logo's is that of a 16:9 picture
	if a := p.transcodeArgs(EncCPU, "", nil, picture{video: true}, "/run/logo.png"); !has(a, "-map", "[v]") || !strings.Contains(strings.Join(a, " "), "scale=192:-1[l]") {
		t.Errorf("%v", a)
	}
	// a picture that gets another size is made progressive first, whatever the profile says
	if a := strings.Join((Profile{Height: 480, MaxKbps: 2000}).transcodeArgs(EncCPU, "", nil, picture{}, ""), " "); !strings.Contains(a, "-vf bwdif=mode=send_frame:deint=interlaced,scale=") {
		t.Errorf("%v", a)
	}
	if a := (Profile{FPS: 25, MaxKbps: 2000}).transcodeArgs(EncCPU, "", nil, picture{}, ""); !has(a, "-vf", "fps=25,format=yuv420p") {
		t.Errorf("%v", a)
	}
	// AC-3 5.1 below what its encoder takes is made with the lowest rate it takes
	if a := (Profile{MaxKbps: 2000, AudioCodec: "ac3", AudioChannels: 6, AudioKbps: 64}).transcodeArgs(EncCPU, "", nil, picture{}, ""); !has(a, "-c:a", "ac3", "-b:a", "192k", "-ac", "6") {
		t.Errorf("%v", a)
	}
	if a := (Profile{MaxKbps: 2000}).transcodeArgs(EncVAAPI, "/dev/dri/renderD128", nil, picture{}, ""); !has(a, "-vaapi_device", "/dev/dri/renderD128") || !has(a, "-vf", "format=nv12,hwupload") || !has(a, "-c:v", "h264_vaapi", "-b:v", "1500k", "-maxrate", "2000k") {
		t.Errorf("%v", a)
	}
	if a := (Profile{MaxKbps: 2000}).testArgs(EncQSV, ""); !has(a, "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25", "-frames:v", "25", "-vf", "format=nv12", "-c:v", "h264_qsv") || !has(a, "-an", "-f", "null", "-") {
		t.Errorf("%v", a)
	}
}

// TestAudioKbps: MP2 has its own bit rates, FFmpeg refuses others.
func TestAudioKbps(t *testing.T) {
	for _, c := range []struct {
		codec        string
		ch, in, want int
	}{{"aac", 2, 100, 100}, {"aac", 2, 640, 320}, {"aac", 1, 640, 192}, {"aac", 6, 640, 640}, {"ac3", 2, 640, 640}, {"ac3", 2, 32, 32}, {"ac3", 6, 32, 192}, {"ac3", 6, 448, 448},
		{"mp2", 2, 32, 32}, {"mp2", 2, 100, 96}, {"mp2", 2, 192, 192}, {"mp2", 2, 640, 384}, {"mp2", 1, 640, 192}} {
		if got := audioKbps(c.codec, c.ch, c.in); got != c.want {
			t.Errorf("%s, %d channels, at %d: %d, want %d", c.codec, c.ch, c.in, got, c.want)
		}
	}
}

func TestParseTicks(t *testing.T) {
	line := "4242 (ffmpeg (x) y) S 1 4242 4242 0 -1 4194304 500 0 0 0 1234 66 0 0 25 5 9 0 100 1000 200 18446744073709551615 1 1 0 0 0 0 0 0 0 0 0 0 17 3 0 0 0 0 0\n"
	if n, ok := parseTicks(line); !ok || n != 1300 {
		t.Errorf("%d %v", n, ok)
	}
	if _, ok := parseTicks("garbage"); ok {
		t.Error("garbage taken")
	}
}

// TestTranscodeLoop: a source that plays the same file again and again is
// seen before the conversion (FFmpeg never makes the same bytes twice of it,
// and its timestamps run on).
func TestTranscodeLoop(t *testing.T) {
	r := testRunner(t)
	r.FFmpeg = fakeFFmpeg(t, "exec cat")
	r.Grace = 200 * time.Millisecond
	loop := channel.NewLoopMeter()
	file := (&tstest.Gen{}).Frames(150)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err := r.Transcode(ctx, Job{Profile: Profiles["480p"], Tap: loop.Packet, Jumps: loop.Jumped}, func(b []byte) { source.PutBatch(b) },
		func(ctx context.Context, sink func([]byte)) error {
			for range 4 {
				for b := file; len(b) > 0 && ctx.Err() == nil; {
					k := min(len(b), batchPackets*188)
					sink(append(source.GetBatch(batchPackets), b[:k]...))
					b = b[k:]
				}
			}
			return &source.Error{Kind: source.KindDead, Status: 404}
		})
	if source.KindOf(err) != source.KindDead {
		t.Fatal(err)
	}
	if n := loop.Loops(time.Now()); n < 3 {
		t.Errorf("%d loops seen, the file was played four times", n)
	}
	loop.Restart()
	if n := loop.Loops(time.Now()); n < 3 {
		t.Errorf("%d loops after a reconnect: they stay", n)
	}
}

// keepRunning starts a conversion of channel that goes on until the test ends
// or stop is called.
func keepRunning(t *testing.T, r *Runner, channel string, p Profile) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	var n atomic.Int32
	go func() {
		defer close(done)
		_ = r.Transcode(ctx, Job{Channel: channel, Profile: p}, func(b []byte) { source.PutBatch(b) }, endless(&n))
	}()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

// jobIs waits until channel's conversion is as want says.
func jobIs(t *testing.T, r *Runner, channel string, d time.Duration, want func(JobState) bool) JobState {
	t.Helper()
	var js JobState
	for end := time.Now().Add(d); ; time.Sleep(20 * time.Millisecond) {
		var ok bool
		if js, ok = r.State(time.Now()).Jobs[channel]; ok && want(js) {
			return js
		}
		if time.Now().After(end) {
			t.Fatalf("channel %s: %+v (there: %v)", channel, js, ok)
		}
	}
}

// A channel whose sources are read again has two sessions for a moment: they
// are one conversion for the server's limit and for the card's sessions.
func TestOneChannelCountsOnce(t *testing.T) {
	r := testRunner(t)
	r.FFmpeg, _ = standIn(t, "libx264 h264_nvenc", "", "")
	r.Grace = 200 * time.Millisecond
	r.nvidiaSMI = fakeFFmpeg(t, "exit 1")
	devices(t, r, "dev/nvidia0")
	r.Detected(t.Context())
	r.hw.cards[0].Max = 1
	r.SetLimits(Limits{Channels: 1})
	p := Profile{Height: 480, MaxKbps: 1500}
	nvenc := func(js JobState) bool { return js.Encoder == EncNVENC }
	stopOld := keepRunning(t, r, "a", p)
	jobIs(t, r, "a", 2*time.Second, nvenc)
	keepRunning(t, r, "a", p) // the next session, beside the old one
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end) && cardsOf(r)[EncNVENC].InUse < 2; time.Sleep(10 * time.Millisecond) {
	}
	if c := cardsOf(r)[EncNVENC]; c.InUse != 2 {
		t.Fatalf("the channel's next session is not on the card: %+v, %+v", c, r.State(time.Now()).Jobs)
	}
	stopOld()
	if js := jobIs(t, r, "a", 2*time.Second, nvenc); js.Note != "" {
		t.Errorf("%+v", js)
	}
	if s := r.State(time.Now()); s.Running != 1 {
		t.Errorf("running %d", s.Running)
	}
	// another channel is one too many
	keepRunning(t, r, "b", p)
	jobIs(t, r, "b", 2*time.Second, func(js JobState) bool { return js.Encoder == "" && js.Note == NoteLimit })
}

// A channel that starts while the cards are looked for waits for the answer
// and gets the card; on a server without a card's device file nothing waits.
func TestStartWhileCardsAreLookedFor(t *testing.T) {
	p := Profile{Height: 480, MaxKbps: 1500}
	t.Run("a card", func(t *testing.T) {
		r := testRunner(t)
		r.FFmpeg, _ = standIn(t, "libx264 h264_nvenc", "", "")
		r.Grace = 200 * time.Millisecond
		r.nvidiaSMI = fakeFFmpeg(t, "sleep 1; exit 1")
		devices(t, r, "dev/nvidia0")
		r.Detect()
		keepRunning(t, r, "early", p)
		r.Detected(t.Context())
		if js := jobIs(t, r, "early", 3*time.Second, func(js JobState) bool { return js.Encoder != "" }); js.Encoder != EncNVENC {
			t.Errorf("%+v", js)
		}
	})
	t.Run("the source waits with it", func(t *testing.T) {
		r := testRunner(t)
		r.cardWait = 400 * time.Millisecond
		devices(t, r, "dev/nvidia0")
		block := make(chan struct{})
		r.hw.started, r.hw.done = true, block // a look that never ends
		defer close(block)
		began := time.Now()
		var opened time.Duration
		err := r.Transcode(t.Context(), Job{Channel: "a", Profile: p}, func(b []byte) { source.PutBatch(b) }, func(context.Context, func([]byte)) error {
			opened = time.Since(began)
			return &source.Error{Kind: source.KindDead, Status: 404}
		})
		if opened < r.cardWait || source.KindOf(err) != source.KindDead {
			t.Errorf("opened after %v (%v): a source nobody reads is one that stalls", opened, err)
		}
	})
	t.Run("the look takes too long", func(t *testing.T) {
		r := testRunner(t)
		r.FFmpeg, _ = standIn(t, "libx264 h264_nvenc", "", "")
		r.Grace = 200 * time.Millisecond
		r.nvidiaSMI = fakeFFmpeg(t, "sleep 3; exit 1")
		r.cardWait = 300 * time.Millisecond
		devices(t, r, "dev/nvidia0")
		r.Detect()
		began := time.Now()
		keepRunning(t, r, "early", p)
		js := jobIs(t, r, "early", 2*time.Second, func(js JobState) bool { return js.Encoder != "" })
		if d := time.Since(began); js.Encoder != EncCPU || d < 300*time.Millisecond {
			t.Errorf("%+v after %v", js, d)
		}
		r.Detected(t.Context())
	})
	t.Run("no card", func(t *testing.T) {
		r := testRunner(t)
		r.FFmpeg, _ = standIn(t, "libx264", "", "")
		r.Grace = 200 * time.Millisecond
		devices(t, r)
		block := make(chan struct{})
		r.hw.started, r.hw.done = true, block // a look that never ends
		defer close(block)
		began := time.Now()
		r.awaitCards(t.Context(), p)
		if d := time.Since(began); d > 200*time.Millisecond {
			t.Errorf("waited %v", d)
		}
	})
}

// What was found of the cards is kept for the agent that starts next, as
// long as FFmpeg, the cards and their drivers are the same.
func TestCardsAreKept(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	ffmpeg, _ := standIn(t, "libx264 h264_nvenc hevc_nvenc", "", "")
	asked := filepath.Join(t.TempDir(), "asked")
	smi := fakeFFmpeg(t, `case "$*" in *name*) echo x >>`+asked+`; echo "Test Card 1, 550.1" ;; *) echo "3, 42" ;; esac`)
	version := filepath.Join(root, "proc/driver/nvidia/version")
	for f, c := range map[string]string{filepath.Join(root, "dev/nvidia0"): "", version: "550.1\n"} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	look := func() (Card, int) {
		r := New(Config{RuntimeDir: dir, FFmpeg: ffmpeg}, nil)
		r.devRoot, r.nvidiaSMI = root, smi
		r.Detected(t.Context())
		b, _ := os.ReadFile(asked)
		return cardsOf(r)[EncNVENC], strings.Count(string(b), "x")
	}
	first, n := look()
	if n != 1 || len(first.Codecs) != 2 || first.Name != "Test Card 1" {
		t.Fatalf("%+v, looked %d times", first, n)
	}
	again, n := look()
	if n != 1 || !slices.Equal(again.Codecs, first.Codecs) || again.Name != first.Name || again.Driver != first.Driver || again.Max != first.Max || again.Sessions != -1 {
		t.Errorf("kept: %+v, looked %d times", again, n)
	}
	if err := os.WriteFile(version, []byte("560.2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, n := look(); n != 2 {
		t.Errorf("another driver: looked %d times", n)
	}
	if err := os.MkdirAll(filepath.Join(root, "usr/lib/x86_64-linux-gnu/dri"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, n := look(); n != 3 {
		t.Errorf("a VA-API driver was installed: looked %d times", n)
	}
	// a card that cannot be used is looked at again the next time
	ffmpeg, _ = standIn(t, "libx264 h264_nvenc hevc_nvenc", "*_nvenc", "")
	if c, n := look(); n != 4 || c.Why == "" {
		t.Errorf("%+v, looked %d times", c, n)
	}
	if _, n := look(); n != 5 {
		t.Errorf("an unusable card was kept: looked %d times", n)
	}
}

// A card that cannot be used beside one that can (Intel's Quick Sync without
// its library beside VA-API, or beside an NVIDIA card) does not make the agent
// look at the good one again: it is known at once, the other is looked at
// beside that.
func TestUsableCardsAreKeptBesideOthers(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	tested := filepath.Join(t.TempDir(), "tested")
	ffmpeg := fakeFFmpeg(t, `
case " $* " in *" -encoders "*) echo " V h264_nvenc h264_qsv x"; exit 0 ;; esac
case " $* " in *" h264_nvenc "*) echo nvenc >>`+tested+`; exit 0 ;; esac
echo qsv >>`+tested+`; sleep 0.5; echo "no library" >&2; exit 1`)
	look := func() (*Runner, string) {
		_ = os.Remove(tested)
		r := New(Config{RuntimeDir: dir, FFmpeg: ffmpeg}, nil)
		r.devRoot, r.nvidiaSMI = root, fakeFFmpeg(t, "exit 1")
		r.Detected(t.Context())
		b, _ := os.ReadFile(tested)
		return r, string(b)
	}
	for _, f := range []string{"dev/nvidia0", "dev/dri/renderD128", "sys/class/drm/renderD128/device/vendor"} {
		f = filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("0x8086\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if r, b := look(); !strings.Contains(b, "nvenc") || len(cardsOf(r)[EncNVENC].Codecs) != 1 || cardsOf(r)[EncQSV].Why == "" {
		t.Fatalf("%+v, tested %q", cardsOf(r), b)
	}
	r, _ := look()
	if c := cardsOf(r)[EncNVENC]; len(c.Codecs) != 1 {
		t.Errorf("not known at once: %+v", c)
	}
	for end := time.Now().Add(5 * time.Second); cardsOf(r)[EncQSV].Why == ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the card that cannot be used is not told: %+v", cardsOf(r))
		}
	}
	if b, _ := os.ReadFile(tested); strings.Contains(string(b), "nvenc") {
		t.Errorf("the good card was tested again: %q", b)
	}
}

// A driver that makes its device file after the agent started (the server
// boots): the card is found then, not only after the agent's next start.
func TestCardThatComesLater(t *testing.T) {
	r := testRunner(t)
	r.FFmpeg, _ = standIn(t, "libx264 h264_nvenc", "", "")
	r.nvidiaSMI = fakeFFmpeg(t, "exit 1")
	devices(t, r)
	r.Detected(t.Context())
	if c := cardsOf(r); len(c) != 0 {
		t.Fatalf("%+v", c)
	}
	if err := os.MkdirAll(filepath.Join(r.devRoot, "dev"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.devRoot, "dev/nvidia0"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r.Detected(t.Context())
	if c := cardsOf(r)[EncNVENC]; len(c.Codecs) != 1 {
		t.Errorf("%+v", cardsOf(r))
	}
}

// ticksOf makes every FFmpeg "take" share of the processors of r.
func ticksOf(r *Runner, share float64) {
	began := time.Now()
	r.cpuTicks = func(int) (uint64, bool) {
		return uint64(time.Since(began).Seconds() * ticksPerSecond * share * r.cores), true
	}
}

// Channels that start together are counted by an estimate until they are
// measured: they do not all pass a limit none of them has reached yet.
func TestShareOfManyThatStartTogether(t *testing.T) {
	r := testRunner(t)
	r.FFmpeg, _ = standIn(t, "libx264", "", "")
	r.Grace = 200 * time.Millisecond
	r.cores = 4
	devices(t, r)
	r.Detected(t.Context())
	r.SetLimits(Limits{CPU: 50})
	ticksOf(r, 0.07)
	p := Profile{Height: 480, MaxKbps: 1500, Hardware: HardwareCPU}
	est := p.estimate(EncCPU, 4)
	if est < 5 || est > 10 {
		t.Fatalf("480p is estimated as %.1f %% of four cores", est)
	}
	want := int(50 / est)
	for i := range 20 {
		keepRunning(t, r, "c"+string(rune('a'+i)), p)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && len(r.State(time.Now()).Jobs) < 20; time.Sleep(20 * time.Millisecond) {
	}
	s := r.State(time.Now())
	passed := 0
	for _, js := range s.Jobs {
		if js.Encoder == "" && js.Note == NoteLimit {
			passed++
		}
	}
	if s.Running != want || passed != 20-want {
		t.Errorf("%d are converted, %d passed on; the estimate allows %d", s.Running, passed, want)
	}
}

// A conversion that runs for a while but was not measured yet (nobody asked
// meanwhile) still counts as its estimate, not as nothing.
func TestEstimateUntilMeasured(t *testing.T) {
	r := testRunner(t)
	r.cores = 4
	devices(t, r)
	r.Detected(t.Context())
	r.SetLimits(Limits{CPU: 60})
	ticksOf(r, 0.4)
	p := Profile{Height: 1080, MaxKbps: 6000, Hardware: HardwareCPU} // 37.5 % of four cores
	first, second := &conv{channel: "first"}, &conv{channel: "second"}
	r.admit(first, p)
	r.runs(first, 1, nil)
	r.hw.mu.Lock()
	first.began = time.Now().Add(-time.Minute)
	r.hw.sampled = time.Time{}
	r.hw.mu.Unlock()
	if r.admit(second, p); first.enc != EncCPU || second.enc != "" || second.note != NoteLimit {
		t.Errorf("first %q, second %q %q", first.enc, second.enc, second.note)
	}
}

// Conversions that take more than the limit for a while: the one that
// started last is passed on, one at a time, and stays so.
func TestOverTheLimitOneIsPassedOn(t *testing.T) {
	r := testRunner(t)
	r.FFmpeg, _ = standIn(t, "libx264", "", "")
	r.Grace = 200 * time.Millisecond
	r.cores = 4
	r.overFor = 1500 * time.Millisecond
	devices(t, r)
	r.Detected(t.Context())
	r.SetLimits(Limits{CPU: 50})
	ticksOf(r, 0.3) // each takes 30 %, far more than its estimate
	p := Profile{Height: 480, MaxKbps: 1500, Hardware: HardwareCPU}
	cpu := func(js JobState) bool { return js.Encoder == EncCPU }
	for _, ch := range []string{"first", "second", "third"} {
		keepRunning(t, r, ch, p)
		jobIs(t, r, ch, 2*time.Second, cpu)
	}
	began := time.Now()
	limit := func(js JobState) bool { return js.Encoder == "" && js.Note == NoteLimit }
	jobIs(t, r, "third", 6*time.Second, limit)
	if s := r.State(time.Now()); s.Running != 2 || time.Since(began) < time.Second {
		t.Fatalf("after %v: %+v", time.Since(began), s.Jobs)
	}
	jobIs(t, r, "second", 6*time.Second, limit)
	// 30 % is under the limit: the first one goes on, the others stay passed on
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if s := r.State(time.Now()); s.Running != 1 || s.Jobs["first"].Encoder != EncCPU {
			t.Fatalf("%+v", s.Jobs)
		}
	}
	// a channel that starts now is counted by what the others were measured to take
	time.Sleep(learnAfter - time.Since(began))
	r.State(time.Now())
	keepRunning(t, r, "fourth", p)
	jobIs(t, r, "fourth", 2*time.Second, limit)
}

// A card's variant starts only where the limits leave room for it, says
// nothing about its channel, keeps no channel from being converted, and is
// the first to go when the conversions take too much.
func TestVariantGivesWay(t *testing.T) {
	r := testRunner(t)
	r.FFmpeg, _ = standIn(t, "libx264", "", "")
	r.Grace = 200 * time.Millisecond
	r.cores = 4
	r.overFor = 500 * time.Millisecond
	devices(t, r)
	r.Detected(t.Context())
	args := []string{"-c:v", "libx264", "pipe:1"}
	ended := func(f *Filter, d time.Duration) bool {
		select {
		case <-f.Done():
			return true
		case <-time.After(d):
		}
		select { // both at once
		case <-f.Done():
			return true
		default:
			return false
		}
	}
	count := func() int { r.hw.mu.Lock(); defer r.hw.mu.Unlock(); return len(r.hw.jobs) }

	r.SetLimits(Limits{CPU: 30})
	if _, err := r.StartVariant("one", "h264", 1080, 25, args); !errors.Is(err, ErrVariantLimit) || count() != 0 {
		t.Fatalf("an estimate above the limit: %v, %d jobs", err, count())
	}
	r.SetLimits(Limits{CPU: 50, Channels: 1})
	ticksOf(r, 0.1)
	f, err := r.StartVariant("one", "h264", 720, 25, args) // 17 % of four cores
	if err != nil {
		t.Fatal(err)
	}
	defer f.Stop()
	if _, err := r.StartVariant("two", "h264", 480, 25, args); !errors.Is(err, ErrVariantLimit) {
		t.Fatalf("one conversion at most: %v", err)
	}
	if s := r.State(time.Now()); len(s.Jobs) != 0 || s.Running != 0 {
		t.Errorf("the variant is reported as its channel's conversion: %+v", s)
	}
	// the one conversion allowed is the channel's: the variant does not take its place
	p := Profile{Height: 1080, MaxKbps: 6000, Hardware: HardwareCPU}
	keepRunning(t, r, "one", p)
	jobIs(t, r, "one", 2*time.Second, func(js JobState) bool { return js.Encoder == EncCPU })
	if ended(f, 700*time.Millisecond) {
		t.Fatal("the variant ended although there is room")
	}
	ticksOf(r, 0.3) // both together take 60 %
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end) && !ended(f, 100*time.Millisecond); {
		r.State(time.Now())
	}
	if !ended(f, 0) {
		t.Fatal("above the limit the variant goes on")
	}
	if js := r.State(time.Now()).Jobs["one"]; js.Encoder != EncCPU {
		t.Errorf("the channel's conversion went for the variant: %+v", js)
	}
}

// One channel that fails on the card does not take the card from the
// others, nor do several of one profile: it rests when channels of two
// profiles fail, or when the card cannot make the test picture any more.
func TestCardRestsOnlyWhenItIsTheCard(t *testing.T) {
	p := Profile{Height: 480, MaxKbps: 1500}
	bad := Profile{Height: 480, MaxKbps: 1500, Codec: "hevc"}
	failed := func(js JobState) bool { return js.Encoder == EncCPU && js.Note == NoteCardFailed }
	nvenc := func(js JobState) bool { return js.Encoder == EncNVENC }
	setup := func(t *testing.T, script string) *Runner {
		r := testRunner(t)
		broken := filepath.Join(t.TempDir(), "broken")
		// the card makes the test picture until the file "broken" is there;
		// its HEVC encoder fails every channel
		r.FFmpeg = fakeFFmpeg(t, `
case " $* " in
*" -encoders "*) for e in libx264 libx265 h264_nvenc hevc_nvenc; do echo " V....D $e x"; done; exit 0 ;;
*" lavfi "*) [ -e `+broken+` ] && exit 1; exit 0 ;;
*" hevc_nvenc "*) echo "no such picture" >&2; exit 1 ;;
esac
exec cat`)
		r.Grace = 200 * time.Millisecond
		r.nvidiaSMI = fakeFFmpeg(t, "exit 1")
		devices(t, r, "dev/nvidia0")
		r.Detected(t.Context())
		if script == "broken" {
			if err := os.WriteFile(broken, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	t.Run("one channel", func(t *testing.T) {
		r := setup(t, "")
		keepRunning(t, r, "a", bad)
		jobIs(t, r, "a", 3*time.Second, failed)
		time.Sleep(300 * time.Millisecond) // the test encode after the failure
		keepRunning(t, r, "b", p)
		jobIs(t, r, "b", 3*time.Second, nvenc)
		// the channel itself does not try the card again at once
		keepRunning(t, r, "a", bad)
		time.Sleep(500 * time.Millisecond)
		jobIs(t, r, "a", 3*time.Second, failed)
		if _, err := os.Stat(r.cardsFile()); err != nil {
			t.Errorf("what was found of the cards is gone: %v", err)
		}
	})
	t.Run("two channels of one profile", func(t *testing.T) {
		r := setup(t, "")
		for _, ch := range []string{"a", "b"} {
			keepRunning(t, r, ch, bad)
			jobIs(t, r, ch, 3*time.Second, failed)
		}
		keepRunning(t, r, "c", p)
		jobIs(t, r, "c", 3*time.Second, nvenc)
	})
	t.Run("two channels of two profiles", func(t *testing.T) {
		r := setup(t, "")
		keepRunning(t, r, "a", bad)
		jobIs(t, r, "a", 3*time.Second, failed)
		keepRunning(t, r, "b", Profile{Height: 720, MaxKbps: 3000, Codec: "hevc"})
		jobIs(t, r, "b", 3*time.Second, failed)
		keepRunning(t, r, "c", p)
		jobIs(t, r, "c", 3*time.Second, failed)
		if _, err := os.Stat(r.cardsFile()); err == nil {
			t.Error("a card that rests is still kept as found")
		}
	})
	t.Run("the test encode fails", func(t *testing.T) {
		r := setup(t, "broken")
		keepRunning(t, r, "a", bad)
		jobIs(t, r, "a", 3*time.Second, failed)
		time.Sleep(300 * time.Millisecond)
		keepRunning(t, r, "b", p)
		jobIs(t, r, "b", 3*time.Second, failed)
	})
}

// KeepLogos removes the logo files no profile has any more; a conversion
// that starts writes its own again.
func TestKeepLogos(t *testing.T) {
	r := testRunner(t)
	a, b := r.logoFile([]byte("one")), r.logoFile([]byte("two"))
	r.KeepLogos([][]byte{[]byte("two")})
	if _, err := os.Stat(a); err == nil {
		t.Error("the logo of no profile is still there")
	}
	if _, err := os.Stat(b); err != nil {
		t.Error(err)
	}
	if again := r.logoFile([]byte("one")); again != a {
		t.Errorf("%s, was %s", again, a)
	} else if _, err := os.Stat(a); err != nil {
		t.Error(err)
	}
	r.KeepLogos(nil)
	if left, _ := filepath.Glob(filepath.Join(r.Dir, "logo-*")); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
}

// TestWhatEndsFirst: when the conversions take too much, a card's variant
// goes first, then a lower quality, then what the processor encodes, then
// what started last.
func TestWhatEndsFirst(t *testing.T) {
	variant, extra := &conv{enc: EncCPU, variant: true, seq: 1}, &conv{enc: EncCPU, extra: true, seq: 2}
	newer, older, card := &conv{enc: EncCPU, seq: 4}, &conv{enc: EncCPU, seq: 3}, &conv{enc: EncNVENC, seq: 5}
	order := []*conv{variant, extra, newer, older, card}
	for i, a := range order {
		for j, b := range order {
			if i != j && goesBefore(a, b) != (i < j) {
				t.Errorf("%d before %d: %v", i, j, goesBefore(a, b))
			}
		}
	}
}
