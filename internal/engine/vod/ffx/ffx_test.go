package ffx_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

func video(codec, pix, profile string, w, h int) ffx.Stream {
	return ffx.Stream{Index: 0, Type: "video", Codec: codec, PixFmt: pix, Profile: profile, Width: w, Height: h}
}

func audio(i int, codec string, ch int) ffx.Stream {
	return ffx.Stream{Index: i, Type: "audio", Codec: codec, Channels: ch}
}

// TestDecideTable: remux when every stream fits, encode once otherwise;
// the resolution changes only with a profile that says so.
func TestDecideTable(t *testing.T) {
	cases := []struct {
		name      string
		streams   []ffx.Stream
		prof      ffx.Profile
		action    ffx.Action
		videoCopy bool
		height    int    // scaled to (0: unchanged)
		audio     []bool // copy per audio stream
	}{
		{"h264 aac", []ffx.Stream{video("h264", "yuv420p", "High", 1920, 1080), audio(1, "aac", 2)}, ffx.DefaultProfile, ffx.Remux, true, 0, []bool{true}},
		{"hevc main10 eac3", []ffx.Stream{video("hevc", "yuv420p10le", "Main 10", 3840, 2160), audio(1, "eac3", 6)}, ffx.DefaultProfile, ffx.Remux, true, 0, []bool{true}},
		{"4K hevc without profile stays 4K", []ffx.Stream{video("hevc", "yuv420p", "Main", 3840, 2160), audio(1, "aac", 2)}, ffx.DefaultProfile, ffx.Remux, true, 0, []bool{true}},
		{"mpeg2 encoded, resolution kept", []ffx.Stream{video("mpeg2video", "yuv420p", "Main", 720, 576), audio(1, "mp2", 2)}, ffx.DefaultProfile, ffx.Encode, false, 0, []bool{false}},
		{"4K mpeg4 encoded, still 4K", []ffx.Stream{video("mpeg4", "yuv420p", "", 3840, 2160), audio(1, "aac", 2)}, ffx.DefaultProfile, ffx.Encode, false, 0, []bool{true}},
		{"h264 10-bit", []ffx.Stream{video("h264", "yuv420p10le", "High 10", 1920, 1080), audio(1, "aac", 2)}, ffx.DefaultProfile, ffx.Encode, false, 0, []bool{true}},
		{"dts only audio encoded", []ffx.Stream{video("h264", "yuv420p", "High", 1920, 1080), audio(1, "dts", 6), audio(2, "ac3", 6)}, ffx.DefaultProfile, ffx.Encode, true, 0, []bool{false, true}},
		{"truehd 7.1 to aac 5.1", []ffx.Stream{video("h264", "yuv420p", "High", 1920, 1080), audio(1, "truehd", 8)}, ffx.DefaultProfile, ffx.Encode, true, 0, []bool{false}},
		{"profile brings 4K to 1080p", []ffx.Stream{video("h264", "yuv420p", "High", 3840, 2160), audio(1, "aac", 2)}, ffx.Profile{Name: "1080p", AllowHEVC: true, MaxHeight: 1080}, ffx.Encode, false, 1080, []bool{true}},
		{"profile leaves 720p alone", []ffx.Stream{video("h264", "yuv420p", "High", 1280, 720), audio(1, "aac", 2)}, ffx.Profile{Name: "1080p", AllowHEVC: true, MaxHeight: 1080}, ffx.Remux, true, 0, []bool{true}},
		{"compat: hevc encoded", []ffx.Stream{video("hevc", "yuv420p", "Main", 1920, 1080), audio(1, "aac", 2)}, ffx.CompatProfile, ffx.Encode, false, 0, []bool{true}},
		{"compat: 4K hevc to 1080p", []ffx.Stream{video("hevc", "yuv420p", "Main", 3840, 2160), audio(1, "eac3", 6)}, ffx.CompatProfile, ffx.Encode, false, 1080, []bool{false}},
		{"compat: h264 1080p stereo fits", []ffx.Stream{video("h264", "yuv420p", "High", 1920, 1080), audio(1, "ac3", 2)}, ffx.CompatProfile, ffx.Remux, true, 0, []bool{true}},
		{"cover art is not the video", []ffx.Stream{{Index: 0, Type: "video", Codec: "mjpeg", Picture: true}, video("h264", "yuv420p", "High", 1280, 720), audio(2, "aac", 2)}, ffx.DefaultProfile, ffx.Remux, true, 0, []bool{true}},
		{"audio only", []ffx.Stream{audio(0, "flac", 2)}, ffx.DefaultProfile, ffx.Encode, false, 0, []bool{false}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for i := range c.streams {
				if c.streams[i].Type == "video" && !c.streams[i].Picture && c.name == "cover art is not the video" {
					c.streams[i].Index = 1
				}
			}
			pl, err := ffx.Decide(ffx.Probe{Streams: c.streams}, c.prof)
			if err != nil {
				t.Fatal(err)
			}
			if pl.Action != c.action {
				t.Fatalf("action %s, want %s (%+v)", pl.Action, c.action, pl)
			}
			if c.name == "audio only" {
				if pl.Video != nil {
					t.Fatal("video plan for an audio-only file")
				}
			} else {
				if pl.Video == nil || pl.Video.Copy != c.videoCopy || pl.Video.Height != c.height {
					t.Fatalf("video %+v, want copy %v height %d", pl.Video, c.videoCopy, c.height)
				}
				if c.name == "cover art is not the video" && pl.Video.Index != 1 {
					t.Fatalf("picked stream %d", pl.Video.Index)
				}
			}
			for i, cp := range c.audio {
				if pl.Audio[i].Copy != cp {
					t.Fatalf("audio %d copy %v, want %v (%+v)", i, pl.Audio[i].Copy, cp, pl.Audio[i])
				}
			}
		})
	}
}

// TestResolutionNeverReducedWithoutProfile: no stream of any size gets a
// scale from a profile without MaxHeight, and no args carry a scale filter.
func TestResolutionNeverReducedWithoutProfile(t *testing.T) {
	for _, codec := range []string{"h264", "hevc", "mpeg2video", "vc1", "mpeg4", "av1"} {
		for _, h := range []int{480, 1080, 2160, 4320} {
			p := ffx.Probe{Streams: []ffx.Stream{video(codec, "yuv420p", "", h*16/9, h), audio(1, "aac", 2)}}
			for _, prof := range []ffx.Profile{ffx.DefaultProfile, {Name: "no-hevc"}} {
				pl, err := ffx.Decide(p, prof)
				if err != nil {
					t.Fatal(err)
				}
				if pl.Video.Height != 0 {
					t.Fatalf("%s %dp under %s scaled to %d", codec, h, prof.Name, pl.Video.Height)
				}
				if args := strings.Join(pl.Args("in", "out", prof), " "); strings.Contains(args, "scale=") {
					t.Fatalf("%s %dp: scale in %s", codec, h, args)
				}
			}
		}
	}
}

func TestArgs(t *testing.T) {
	p := ffx.Probe{Streams: []ffx.Stream{video("hevc", "yuv420p", "Main", 3840, 2160), audio(1, "dts", 6), audio(2, "aac", 2),
		{Index: 3, Type: "subtitle", Codec: "subrip"}}}
	pl, _ := ffx.Decide(p, ffx.DefaultProfile)
	args := pl.Args("/in/-x.mkv", "/out/vod.mp4", ffx.DefaultProfile)
	got := strings.Join(args, " ")
	for _, want := range []string{"-i file:/in/-x.mkv", "-map 0:0 -map 0:1 -map 0:2", "-c:v:0 copy -tag:v:0 hvc1",
		"-c:a:0 aac", "-c:a:1 copy", "-sn", "-movflags +faststart", "-f mp4 file:/out/vod.mp4"} {
		if !strings.Contains(got, want) {
			t.Fatalf("args %q lack %q", got, want)
		}
	}
	cp, _ := ffx.Decide(p, ffx.CompatProfile)
	got = strings.Join(cp.Args("a", "b", ffx.CompatProfile), " ")
	for _, want := range []string{"-c:v:0 libx264", "-filter:v:0 scale=-2:1080", "-level:v:0 4.1", "-ac:a:0 2", "-c:a:1 copy"} {
		if !strings.Contains(got, want) {
			t.Fatalf("compat args %q lack %q", got, want)
		}
	}
}

func TestParseProbe(t *testing.T) {
	j := `{"streams":[{"index":0,"codec_name":"mjpeg","codec_type":"video","disposition":{"attached_pic":1}},
	{"index":1,"codec_name":"h264","codec_type":"video","profile":"High","pix_fmt":"yuv420p","width":1280,"height":720,"avg_frame_rate":"25/1","disposition":{"default":1}},
	{"index":2,"codec_name":"aac","codec_type":"audio","channels":2,"sample_rate":"48000","tags":{"language":"deu"}},
	{"index":3,"codec_name":"subrip","codec_type":"subtitle","tags":{"language":"eng"}}],
	"format":{"format_name":"matroska,webm","duration":"12.500000","size":"123456","bit_rate":"79000"}}`
	p, err := ffx.ParseProbe([]byte(j))
	if err != nil {
		t.Fatal(err)
	}
	v, ok := p.Video()
	if !ok || v.Index != 1 || v.FrameRate != 25 || p.Duration != 12.5 || p.Size != 123456 {
		t.Fatalf("%+v", p)
	}
	if a := p.Of("audio"); len(a) != 1 || a[0].Language != "deu" || a[0].SampleRate != 48000 {
		t.Fatalf("%+v", a)
	}
	if _, err := ffx.ParseProbe([]byte(`{"streams":[{"index":0,"codec_type":"subtitle"}],"format":{}}`)); !errors.Is(err, ffx.ErrNoMedia) {
		t.Fatalf("err %v", err)
	}
}

// TestSlotsVariantsFirst: a free slot goes to a waiting variant before an
// import that waited longer; variants stay under their own cap.
func TestSlotsVariantsFirst(t *testing.T) {
	s := ffx.NewSlots(2, 1)
	ctx := context.Background()
	r1, _ := s.Acquire(ctx, ffx.Import)
	r2, _ := s.Acquire(ctx, ffx.Import)
	order := make(chan string, 3)
	started := make(chan struct{}, 3)
	wait := func(c ffx.Class, name string) {
		started <- struct{}{}
		rel, err := s.Acquire(ctx, c)
		if err != nil {
			t.Error(err)
			return
		}
		order <- name
		_ = rel // held until the test ends
	}
	go wait(ffx.Import, "import")
	<-started
	waitFor(t, func() bool { return s.Usage().Waiting["import"] == 1 })
	go wait(ffx.Variant, "variant1")
	<-started
	// variant1 queued before variant2 starts: started only says the
	// goroutine runs, not that it waits yet (#124)
	waitFor(t, func() bool { return s.Usage().Waiting["variant"] == 1 })
	go wait(ffx.Variant, "variant2")
	<-started
	waitFor(t, func() bool { return s.Usage().Waiting["variant"] == 2 })
	r1()
	if got := <-order; got != "variant1" {
		t.Fatalf("first after release: %s", got)
	}
	r2() // the variant cap is 1: the import goes next, variant2 waits
	if got := <-order; got != "import" {
		t.Fatalf("second: %s", got)
	}
	select {
	case got := <-order:
		t.Fatalf("%s ran over the variant cap", got)
	case <-time.After(50 * time.Millisecond):
	}
	// a waiter that gives up leaves the queue
	cctx, cancel := context.WithCancel(ctx)
	errc := make(chan error, 1)
	go func() { _, err := s.Acquire(cctx, ffx.Import); errc <- err }()
	waitFor(t, func() bool { return s.Usage().Waiting["import"] == 1 })
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if u := s.Usage(); u.Waiting["import"] != 0 || u.Waiting["variant"] != 1 {
		t.Fatalf("%+v", u)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestRunnerStopsGroup: cancelling a run sends SIGTERM to its group and
// SIGKILL after the grace when the program ignores it; a child the program
// started goes too.
func TestRunnerStopsGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child")
	script := filepath.Join(dir, "stubborn")
	os.WriteFile(script, []byte("#!/bin/sh\ntrap '' TERM\nsleep 30 &\necho $! > "+pidFile+"\nwhile :; do sleep 1; done\n"), 0o755)
	r := ffx.NewRunner(ffx.Config{FFmpeg: script, RlimitASMB: -1}, nil)
	r.Grace = 300 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- r.FFmpegRun(ctx) }()
	waitFor(t, func() bool { b, _ := os.ReadFile(pidFile); return len(b) > 0 })
	start := time.Now()
	cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run not stopped")
	}
	if d := time.Since(start); d < 250*time.Millisecond {
		t.Fatalf("killed after %v: the grace was not given", d)
	}
	b, _ := os.ReadFile(pidFile)
	pid := strings.TrimSpace(string(b))
	waitFor(t, func() bool {
		out, _ := os.ReadFile("/proc/" + pid + "/stat")
		if len(out) > 0 { // Linux: a zombie until reaped by init counts as gone
			return strings.Contains(string(out), ") Z")
		}
		return !alive(pid)
	})
}

func TestRunnerError(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fail")
	os.WriteFile(script, []byte("#!/bin/sh\necho 'bad input' >&2\nexit 3\n"), 0o755)
	r := ffx.NewRunner(ffx.Config{FFmpeg: script, RlimitASMB: -1}, nil)
	err := r.FFmpegRun(context.Background(), "x")
	var re *ffx.RunError
	if !errors.As(err, &re) || !strings.Contains(re.Stderr, "bad input") {
		t.Fatalf("%v", err)
	}
}

// TestProbeReal probes files made with FFmpeg and checks the decision.
func TestProbeReal(t *testing.T) {
	r := ffxtest.Runner(t)
	dir := t.TempDir()
	ctx := context.Background()
	h264 := filepath.Join(dir, "a.mkv")
	ffxtest.Source(t, r, h264, 2, 320, 240, "libx264", "aac")
	p, err := r.ProbeFile(ctx, h264)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := p.Video(); !ok || v.Codec != "h264" || v.Height != 240 || len(p.Of("audio")) != 1 {
		t.Fatalf("%+v", p)
	}
	if pl, _ := ffx.Decide(p, ffx.DefaultProfile); pl.Action != ffx.Remux {
		t.Fatalf("%+v", pl)
	}
	mpeg2 := filepath.Join(dir, "b.mpg")
	ffxtest.Source(t, r, mpeg2, 2, 320, 240, "mpeg2video", "mp2")
	p, err = r.ProbeFile(ctx, mpeg2)
	if err != nil {
		t.Fatal(err)
	}
	pl, _ := ffx.Decide(p, ffx.DefaultProfile)
	if pl.Action != ffx.Encode || pl.Video.Copy || slices.ContainsFunc(pl.Audio, func(a ffx.StreamPlan) bool { return a.Copy }) {
		t.Fatalf("%+v", pl)
	}
	out := filepath.Join(dir, "vod.mp4")
	if err := r.FFmpegRun(ctx, pl.Args(mpeg2, out, ffx.DefaultProfile)...); err != nil {
		t.Fatal(err)
	}
	p, err = r.ProbeFile(ctx, out)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := p.Video(); v.Codec != "h264" || v.Height != 240 || p.Of("audio")[0].Codec != "aac" {
		t.Fatalf("encoded %+v", p)
	}
}

func alive(pid string) bool {
	n, err := strconv.Atoi(pid)
	return err == nil && syscall.Kill(n, 0) == nil
}

// TestCheckFormat: formats that read other files are not imported.
func TestCheckFormat(t *testing.T) {
	for f, ok := range map[string]bool{"matroska,webm": true, "mov,mp4,m4a,3gp,3g2,mj2": true, "mpegts": true, "avi": true,
		"hls": false, "concat": false, "image2": false, "png_pipe": false} {
		if err := (ffx.Probe{Format: f}).CheckFormat(); (err == nil) != ok {
			t.Fatalf("%s: %v", f, err)
		}
	}
}
