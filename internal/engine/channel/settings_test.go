package channel

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// The channel settings of plan §8 (#102) the channel applies itself.

func waitLong(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestFPSDropRestartsSource: a source whose timestamps say 25 fps but that
// delivers 12.5 frames a second is reconnected once, then the backup takes
// over; the failure says why. Off, or with a source at its real rate, the
// detector does nothing.
func TestFPSDropRestartsSource(t *testing.T) {
	slow := func() *httptest.Server {
		s := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 25, GOP: 5}, -1, 80*time.Millisecond))
		t.Cleanup(s.Close)
		return s
	}
	tm := fast()
	tm.FPSWindow = time.Second

	t.Run("drop", func(t *testing.T) {
		t.Parallel()
		src := slow()
		backup := httptest.NewServer(tstest.Serve(&tstest.Gen{Base: 1_000, VideoPID: 0x401, AudioPID: 0x402, PMTPID: 0x400}, -1, 4*time.Millisecond))
		defer backup.Close()
		c := Start(context.Background(), Config{ID: "fps", Sources: []source.Spec{{URL: src.URL}, {URL: backup.URL}},
			Options: Options{FPSRestart: true, FPSThreshold: 85}}, tm, source.NewReader(), nil)
		defer c.Stop()
		_, release, err := c.Attach(context.Background(), 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		waitLong(t, "a frame rate failure", 5*time.Second, func() bool { return c.Status().Failures >= 1 })
		if st := c.Status(); !strings.Contains(st.LastFailure, "frame rate") || st.FailedSource != 0 {
			t.Fatalf("failure: %+v", st)
		}
		// the same source once more (plan 3.2), then the backup
		waitLong(t, "the backup after the second drop", 10*time.Second, func() bool { return c.Status().ActiveSource == 1 })
		if f := c.Status().Failures; f < 2 {
			t.Fatalf("failures %d: the slow source was not tried twice", f)
		}
	})
	t.Run("off", func(t *testing.T) {
		t.Parallel()
		c := Start(context.Background(), Config{ID: "fps-off", Sources: []source.Spec{{URL: slow().URL}}}, tm, source.NewReader(), nil)
		defer c.Stop()
		r, release, err := c.Attach(context.Background(), 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		readFor(t, r, 3*time.Second)
		if f := c.Status().Failures; f != 0 {
			t.Fatalf("FPS restart off, but %d failures", f)
		}
	})
	t.Run("real rate", func(t *testing.T) {
		t.Parallel()
		src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 25, GOP: 5}, -1, 40*time.Millisecond))
		defer src.Close()
		c := Start(context.Background(), Config{ID: "fps-ok", Sources: []source.Spec{{URL: src.URL}}, Options: Options{FPSRestart: true}}, tm, source.NewReader(), nil)
		defer c.Stop()
		r, release, err := c.Attach(context.Background(), 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		readFor(t, r, 3500*time.Millisecond)
		if f := c.Status().Failures; f != 0 {
			t.Fatalf("a source at its own rate failed %d times: %s", f, c.Status().LastFailure)
		}
	})
}

// serveBytes sends b in packet-aligned chunks, then keeps the connection
// open until the client goes away.
func serveBytes(b []byte, chunk int, every time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp2t")
		rc := http.NewResponseController(w)
		for i := 0; i < len(b); i += chunk {
			if _, err := w.Write(b[i:min(i+chunk, len(b))]); err != nil {
				return
			}
			_ = rc.Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(every):
			}
		}
		<-r.Context().Done()
	}
}

// TestDirectSourcePassesBytes: with Direct Source a viewer gets the
// source's packets byte for byte (PIDs, continuity counters, timestamps
// untouched), starting at the PAT before a keyframe; the backup source is
// never used.
func TestDirectSourcePassesBytes(t *testing.T) {
	g := &tstest.Gen{Base: 7_000_000, GOP: 10}
	src := g.Frames(1500)
	srv := httptest.NewServer(serveBytes(src, 20*ts.PacketSize, 5*time.Millisecond))
	defer srv.Close()
	backup := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer backup.Close()
	c := Start(context.Background(), Config{ID: "ds", Sources: []source.Spec{{URL: srv.URL}, {URL: backup.URL}}, Options: Options{DirectSource: true}},
		fast(), source.NewReader(), nil)
	defer c.Stop()
	r, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	out := readFor(t, r, time.Second)
	if len(out) < 50*ts.PacketSize {
		t.Fatalf("only %d bytes", len(out))
	}
	at := bytes.Index(src, out)
	if at < 0 || at%ts.PacketSize != 0 {
		t.Fatalf("the output is not the source's bytes (index %d)", at)
	}
	if ts.PID(out) != ts.PIDPAT || ts.PID(out[ts.PacketSize:]) != 0x0100 {
		t.Fatalf("the viewer did not start at the PAT and PMT: PIDs %#x %#x", ts.PID(out), ts.PID(out[ts.PacketSize:]))
	}
	// the first video packet is the keyframe's
	for i := 0; i+ts.PacketSize <= len(out); i += ts.PacketSize {
		if p := out[i:]; ts.PID(p) == 0x0101 {
			if decided, key := ts.KeyStart(0x1B, ts.PESData(p)); !ts.PUSI(p) || !decided || !key {
				t.Fatal("the first video after the start point is no keyframe")
			}
			break
		}
	}
	if st := c.Status(); len(st.SourceErrors) != 1 || st.Failures != 0 || st.Joints != 0 {
		t.Fatalf("status %+v: one source, no failure, no joint", st)
	}
	if s := c.Status().Keyframes; s < 2 {
		t.Fatalf("start points marked: %d", s)
	}
}

// TestDirectSourceReconnectIsAJoint: a new session of a Direct Source
// channel goes on with the source's bytes; its first start point is marked
// as a joint for HLS.
func TestDirectSourceReconnectIsAJoint(t *testing.T) {
	g := &tstest.Gen{GOP: 5}
	part := g.Frames(30)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(part) // ends: the source is read again
	}))
	defer srv.Close()
	c := Start(context.Background(), Config{ID: "ds2", Sources: []source.Spec{{URL: srv.URL}}, Options: Options{DirectSource: true}},
		fast(), source.NewReader(), nil)
	defer c.Stop()
	_, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	waitLong(t, "a joint", 5*time.Second, func() bool { return c.Status().Joints >= 1 })
}

// TestLLODv3StartsAtTheLiveEdge: an HLS source with LLOD v3 starts at its
// newest segment (the first keyframe the channel gets is the live edge's);
// without, three segments before it. A viewer of a cold v3 channel has its
// first keyframe at once.
func TestLLODv3StartsAtTheLiveEdge(t *testing.T) {
	g := &tstest.Gen{Base: 900_000, GOP: 25}
	segs := tstest.HLSSegments(g, 12, 25) // one second each, a keyframe at each start
	segStart := func(i int) int64 { return 900_000 + int64(i)*25*g.FrameTicks() }
	serve := func() string {
		h := &tstest.HLS{Segs: segs, Initial: 8, Window: 8, Target: 1, Start: time.Now()}
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return srv.URL + "/live/index.m3u8"
	}
	// the first video DTS the source hands on, as the channel opens it
	firstDTS := func(llod string) int64 {
		cfg := Config{Sources: []source.Spec{{URL: serve()}}, Options: Options{LLOD: llod}}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		got := int64(-1)
		source.NewReader().Run(ctx, cfg.SourceSpec(0), func() time.Duration { return 5 * time.Second }, func(b []byte) {
			for i := 0; got < 0 && i+ts.PacketSize <= len(b); i += ts.PacketSize {
				if p := b[i:]; ts.PID(p) == 0x0101 && ts.PUSI(p) {
					_, got, _ = ts.PESTimes(p)
					cancel()
				}
			}
			source.PutBatch(b)
		})
		return got
	}
	if v3 := firstDTS(LLODv3); v3 != segStart(7) {
		t.Fatalf("LLOD v3 started at DTS %d, want the newest segment's %d", v3, segStart(7))
	}
	if off := firstDTS(""); off != segStart(5) {
		t.Fatalf("without LLOD the start was DTS %d, want three segments back (%d)", off, segStart(5))
	}

	began := time.Now()
	c := Start(context.Background(), Config{ID: "llod", Sources: []source.Spec{{URL: serve()}}, Options: Options{LLOD: LLODv3}},
		hlsTiming(), source.NewReader(), nil)
	defer c.Stop()
	_, release, err := c.Attach(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	took := time.Since(began)
	if took > 2*time.Second {
		t.Fatalf("LLOD v3: the first keyframe took %v", took)
	}
	t.Logf("LLOD v3: a cold channel's first keyframe after %v", took)
}

// pmtOf is the last PMT in a channel's output.
func pmtOf(t *testing.T, out []byte) ts.PMT {
	t.Helper()
	var sec ts.Section
	var last ts.PMT
	found := false
	for i := 0; i+ts.PacketSize <= len(out); i += ts.PacketSize {
		if p := out[i : i+ts.PacketSize]; ts.PID(p) == norm.OutPMTPID {
			if s, ok := sec.Write(p); ok {
				if m, ok := ts.ParsePMT(s); ok {
					last, found = m, true
				}
			}
		}
	}
	if !found {
		t.Fatal("no PMT in the output")
	}
	return last
}

// TestStreamAllCodecsWithFFmpeg: FFmpeg makes a channel with H.264, two
// AAC tracks (English, German) and an MP2 track; off, the output carries
// the video and the first audio; with Stream All Codecs every track with
// its language. Both decode cleanly. Needs FFmpeg (PATH or Docker).
func TestStreamAllCodecsWithFFmpeg(t *testing.T) {
	ff := ffxtest.Runner(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "multi.ts")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := ff.FFmpegRun(ctx, "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=6",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=6",
		"-f", "lavfi", "-i", "sine=frequency=660:sample_rate=48000:duration=6",
		"-map", "0:v", "-map", "1:a", "-map", "2:a", "-map", "1:a",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-pix_fmt", "yuv420p",
		"-c:a:0", "aac", "-c:a:1", "aac", "-c:a:2", "mp2",
		"-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=deu", "-metadata:s:a:2", "language=fra",
		"-f", "mpegts", ffx.FileArg(file)); err != nil {
		t.Fatalf("making the clip: %v", err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	run := func(all bool) []byte {
		srv := httptest.NewServer(serveBytes(data, 100*ts.PacketSize, 2*time.Millisecond))
		defer srv.Close()
		c := Start(context.Background(), Config{ID: "all", AllStreams: all, Sources: []source.Spec{{URL: srv.URL}}}, hlsTiming(), source.NewReader(), nil)
		defer c.Stop()
		r, release, err := c.Attach(context.Background(), 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		return readFor(t, r, 1500*time.Millisecond)
	}
	langs := func(m ts.PMT) (video int, audio []string) {
		for _, s := range m.Streams {
			if ts.IsVideo(s.Type) {
				video++
				continue
			}
			lang := "?"
			for info := s.Info; len(info) >= 2 && 2+int(info[1]) <= len(info); info = info[2+int(info[1]):] {
				if info[0] == 0x0A && info[1] >= 3 {
					lang = string(info[2:5])
				}
			}
			audio = append(audio, lang)
		}
		return
	}
	off := run(false)
	if v, a := langs(pmtOf(t, off)); v != 1 || strings.Join(a, ",") != "eng" {
		t.Fatalf("Stream All Codecs off: %d video, audio %v; want the video and the first audio", v, a)
	}
	on := run(true)
	if v, a := langs(pmtOf(t, on)); v != 1 || strings.Join(a, ",") != "eng,deu,fra" {
		t.Fatalf("Stream All Codecs on: %d video, audio %v; want every track", v, a)
	}
	decodeClean(t, off)
	decodeClean(t, on)
}

// TestOptionsCheckAndSourceSpec: the options' rules, and the settings a
// channel puts on every source it opens.
func TestOptionsCheckAndSourceSpec(t *testing.T) {
	for _, bad := range []Options{{LLOD: "v1"}, {FPSThreshold: 101}, {FPSThreshold: -1}, {Probesize: -1},
		{Probesize: source.MaxProbesize + 1}, {AutoRestart: "6:00"}, {AutoRestart: "24:00"}, {DirectSource: true, DirectStream: true}} {
		if bad.Check() == nil {
			t.Errorf("%+v passed", bad)
		}
	}
	for _, ok := range []Options{{}, {LLOD: LLODv2, FPSRestart: true, FPSThreshold: 85, Probesize: 512000, AutoRestart: "06:00", GenPTS: true}} {
		if err := ok.Check(); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
	c := Config{Sources: []source.Spec{{URL: "rtmp://h/app/key"}}, Options: Options{GenPTS: true, NativeFrames: true, Probesize: 512000, LLOD: LLODv2}}
	if s := c.SourceSpec(0); !s.GenPTS || !s.NativeFrames || s.Probesize != 512000 || !s.LowLatency || s.LiveEdge {
		t.Fatalf("spec %+v", s)
	}
	c.LLOD = LLODv3
	if s := c.SourceSpec(0); s.LowLatency || !s.LiveEdge {
		t.Fatalf("v3 spec %+v", s)
	}
	if c.Sources[0].GenPTS {
		t.Fatal("the config's source was changed")
	}
}
