package source

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func rtspServer(t *testing.T, o tstest.RTSPOptions) *tstest.RTSPServer {
	t.Helper()
	s, err := tstest.StartRTSP(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// collectRTSP reads spec for d (or until it ends) with reader rd.
func collectRTSP(t *testing.T, rd *Reader, spec Spec, stall, d time.Duration) ([]byte, error) {
	t.Helper()
	var mu sync.Mutex
	var got []byte
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	err := rd.Run(ctx, spec, func() time.Duration { return stall }, func(b []byte) {
		if len(b)%ts.PacketSize != 0 {
			t.Errorf("batch of %d bytes", len(b))
		}
		mu.Lock()
		got = append(got, b...)
		mu.Unlock()
		PutBatch(b)
	})
	mu.Lock()
	defer mu.Unlock()
	return got, err
}

// collectRTSPFrames reads spec with reader rd until the output holds at
// least frames video access units on pid, keys of them keyframes, or
// until limit. A fixed reading time made the tests depend on how fast the
// RTSP and TLS setup ran on a loaded machine (#98): the first keyframe can
// come up to a GOP (1 s) after PLAY, and on a busy CI runner the setup took
// the rest of a 2 s window, so nothing came out.
func collectRTSPFrames(t *testing.T, rd *Reader, spec Spec, pid uint16, videoType uint8, frames, keys int, limit time.Duration) ([]byte, error) {
	t.Helper()
	var mu sync.Mutex
	var got []byte
	var seen int
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	err := rd.Run(ctx, spec, func() time.Duration { return 5 * time.Second }, func(b []byte) {
		if len(b)%ts.PacketSize != 0 {
			t.Errorf("batch of %d bytes", len(b))
		}
		mu.Lock()
		defer mu.Unlock()
		got = append(got, b...)
		for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
			if p := b[i : i+ts.PacketSize]; ts.PID(p) == pid && ts.PUSI(p) {
				seen++
			}
		}
		PutBatch(b)
		// one more access unit started: the frames before it are complete
		if seen > frames && len(keyframes(got, pid, videoType)) >= keys {
			cancel()
		}
	})
	mu.Lock()
	defer mu.Unlock()
	if ctx.Err() == context.DeadlineExceeded {
		t.Fatalf("%v: %d bytes, %d access units, %d keyframes; want %d and %d", limit, len(got), seen,
			len(keyframes(got, pid, videoType)), frames, keys)
	}
	return got, err
}

// pcrGaps returns the largest PCR step (90 kHz) on pid and the number of
// PCRs.
func pcrGaps(b []byte, pid uint16) (maxGap int64, n int) {
	var last int64 = -1
	for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
		p := b[i : i+ts.PacketSize]
		if ts.PID(p) != pid {
			continue
		}
		if v, ok := ts.PCR(p); ok {
			if last >= 0 {
				maxGap = max(maxGap, ts.Diff(v, last))
			}
			last = v
			n++
		}
	}
	return maxGap, n
}

// ptsNotDTS reports whether a video PES carries a DTS different from its PTS.
func ptsNotDTS(b []byte, pid uint16) bool {
	for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
		p := b[i : i+ts.PacketSize]
		if ts.PID(p) == pid && ts.PUSI(p) {
			if pts, dts, ok := ts.PESTimes(p); ok && pts != dts {
				return true
			}
		}
	}
	return false
}

func checkRTSPOutput(t *testing.T, got []byte, videoType uint8, wantAudio bool) tstest.Report {
	t.Helper()
	if len(got) == 0 || len(got)%ts.PacketSize != 0 {
		t.Fatalf("got %d bytes", len(got))
	}
	rep, err := tstest.Check(got, 0x100, videoType)
	if err != nil {
		t.Fatal(err)
	}
	keys := keyframes(got, 0x100, videoType)
	if len(keys) < 1 || len(rep.DTS) < 20 {
		t.Fatalf("keyframes %v, frames %d", keys, len(rep.DTS))
	}
	if keys[0] != 0 {
		t.Fatal("the output does not start with a keyframe")
	}
	if wantAudio && rep.PIDs[0x101] == 0 {
		t.Fatalf("no audio: %v", rep.PIDs)
	}
	if rep.PIDs[ts.PIDPAT] == 0 || rep.PIDs[0x1000] == 0 {
		t.Fatalf("no PAT/PMT: %v", rep.PIDs)
	}
	gap, n := pcrGaps(got, 0x100)
	if n < 10 || gap > 100*ts.ClockHz/1000 {
		t.Fatalf("PCR on the video PID: %d PCRs, largest step %d ms", n, gap*1000/ts.ClockHz)
	}
	if fps := float64(len(rep.DTS)-1) * ts.ClockHz / float64(ts.Diff(rep.LastDTS, rep.FirstDTS)); fps < 24 || fps > 26 {
		t.Fatalf("frame rate from DTS %.2f, want 25", fps)
	}
	return rep
}

// keyframes returns the indexes of the video access units that are
// keyframes, deciding on the whole PES (an SEI can fill the first packet).
func keyframes(b []byte, pid uint16, videoType uint8) []int {
	var keys []int
	var es []byte
	n := -1
	done := func() {
		if n >= 0 {
			if _, key := ts.KeyStart(videoType, es); key {
				keys = append(keys, n)
			}
		}
	}
	for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
		p := b[i : i+ts.PacketSize]
		if ts.PID(p) != pid || !ts.HasPayload(p) {
			continue
		}
		if ts.PUSI(p) {
			done()
			n++
			es = append(es[:0], ts.PESData(p)...)
		} else if n >= 0 {
			es = append(es, ts.Payload(p)...)
		}
	}
	done()
	return keys
}

func TestRTSPSyntheticH264AAC(t *testing.T) {
	s := rtspServer(t, tstest.RTSPOptions{})
	got, err := collectRTSPFrames(t, NewReader(), Spec{URL: s.URL("", "live/a")}, 0x100, 0x1B, 30, 1, 20*time.Second)
	if KindOf(err) != KindStopped {
		t.Fatalf("err %v, want stopped", err)
	}
	checkRTSPOutput(t, got, 0x1B, true)
}

func TestRTSPFileH264BFramesAAC(t *testing.T) {
	s := rtspServer(t, tstest.RTSPOptions{File: "../tstest/testdata/h264_aac.ts"})
	got, err := collectRTSPFrames(t, NewReader(), Spec{URL: s.URL("", "cam")}, 0x100, 0x1B, 30, 2, 20*time.Second)
	if KindOf(err) != KindStopped {
		t.Fatalf("err %v, want stopped", err)
	}
	checkRTSPOutput(t, got, 0x1B, true)
	if k := keyframes(got, 0x100, 0x1B); len(k) < 2 {
		t.Fatalf("keyframes %v: one a second", k)
	}
	if !ptsNotDTS(got, 0x100) {
		t.Fatal("B frames, but DTS always equals PTS")
	}
}

func TestRTSPFileH265MP2(t *testing.T) {
	s := rtspServer(t, tstest.RTSPOptions{File: "../tstest/testdata/h265_mp2.ts"})
	got, err := collectRTSPFrames(t, NewReader(), Spec{URL: s.URL("", "cam")}, 0x100, 0x24, 30, 1, 20*time.Second)
	if KindOf(err) != KindStopped {
		t.Fatalf("err %v, want stopped", err)
	}
	checkRTSPOutput(t, got, 0x24, true)
	if !ptsNotDTS(got, 0x100) {
		t.Fatal("B frames, but DTS always equals PTS")
	}
}

func TestRTSPMPEGTSPassThrough(t *testing.T) {
	s := rtspServer(t, tstest.RTSPOptions{MPEGTS: true})
	got, err := collectRTSPFrames(t, NewReader(), Spec{URL: s.URL("", "ts")}, 0x101, 0x1B, 25, 1, 20*time.Second)
	if KindOf(err) != KindStopped {
		t.Fatalf("err %v, want stopped", err)
	}
	rep, err := tstest.Check(got, 0x101, 0x1B) // Gen's PIDs, unchanged
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.DTS) < 20 || rep.Keyframes < 1 {
		t.Fatalf("frames %d, keyframes %d", len(rep.DTS), rep.Keyframes)
	}
}

func TestRTSPKinds(t *testing.T) {
	s := rtspServer(t, tstest.RTSPOptions{User: "u1", Pass: "p1", Status: map[string]int{"gone": 404, "busy": 503, "deny": 403}})
	rd := NewReader()
	for _, c := range []struct {
		user, path string
		kind       Kind
		status     int
	}{
		{"u1:p1", "gone", KindDead, 404},
		{"u1:p1", "busy", KindTransient, 503},
		{"u1:p1", "deny", KindTransient, 403},
		{"u1:wrong", "live", KindTransient, 401},
		{"", "live", KindTransient, 401},
	} {
		_, err := collectRTSP(t, rd, Spec{URL: s.URL(c.user, c.path)}, time.Second, 3*time.Second)
		var e *Error
		if !errors.As(err, &e) || e.Kind != c.kind || e.Status != c.status {
			t.Errorf("%s %s: %v, want %v %d", c.user, c.path, err, c.kind, c.status)
		}
	}
	// the right credentials from the URL user info
	got, err := collectRTSP(t, rd, Spec{URL: s.URL("u1:p1", "live")}, time.Second, 1500*time.Millisecond)
	if KindOf(err) != KindStopped || len(got) == 0 {
		t.Fatalf("with credentials: %v, %d bytes", err, len(got))
	}
}

func TestRTSPNoServerIsTransient(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	start := time.Now()
	_, err = collectRTSP(t, NewReader(), Spec{URL: "rtsp://" + addr + "/x"}, time.Second, 10*time.Second)
	if KindOf(err) != KindTransient {
		t.Fatalf("err %v, want transient", err)
	}
	if time.Since(start) > 7*time.Second {
		t.Fatal("refused connection took too long")
	}
}

func TestRTSPStall(t *testing.T) {
	s := rtspServer(t, tstest.RTSPOptions{})
	go func() {
		time.Sleep(2200 * time.Millisecond) // past the second keyframe
		s.Pause(true)                       // connected, but no more media
	}()
	start := time.Now()
	got, err := collectRTSP(t, NewReader(), Spec{URL: s.URL("", "live")}, 400*time.Millisecond, 10*time.Second)
	if KindOf(err) != KindStall {
		t.Fatalf("err %v, want stall", err)
	}
	if d := time.Since(start); d > 3500*time.Millisecond {
		t.Fatalf("stall noticed after %v", d)
	}
	if len(got) == 0 {
		t.Fatal("no data before the stall")
	}
}

func TestRTSPNoOutputIsTransient(t *testing.T) {
	defer func(d time.Duration) { RTSPNoOutput = d }(RTSPNoOutput)
	RTSPNoOutput = 800 * time.Millisecond
	s := rtspServer(t, tstest.RTSPOptions{NoKeyframes: true}) // packets, but never a frame to start on
	start := time.Now()
	got, err := collectRTSP(t, NewReader(), Spec{URL: s.URL("", "live")}, time.Second, 10*time.Second)
	if KindOf(err) != KindTransient || !errors.Is(err, errNoOutput) {
		t.Fatalf("err %v, want transient (no output)", err)
	}
	if len(got) != 0 || time.Since(start) > 3*time.Second {
		t.Fatalf("%d bytes, ended after %v", len(got), time.Since(start))
	}
}

func TestRTSPHeaders(t *testing.T) {
	s := rtspServer(t, tstest.RTSPOptions{})
	spec := Spec{URL: s.URL("", "live"), UserAgent: "test-ua", Cookie: "a=b",
		Headers: map[string]string{"X-Token": "abc"}}
	for _, k := range []string{"CSeq", "session", "Transport"} {
		bad := spec
		bad.Headers = map[string]string{k: "1"}
		if _, err := collectRTSP(t, NewReader(), bad, time.Second, time.Second); KindOf(err) != KindDead {
			t.Fatalf("header %s: %v, want dead (configuration error)", k, err)
		}
	}
	if _, err := collectRTSP(t, NewReader(), spec, time.Second, 700*time.Millisecond); KindOf(err) != KindStopped {
		t.Fatal(err)
	}
	req := s.LastDescribe()
	if req == nil {
		t.Fatal("no DESCRIBE")
	}
	h := func(k string) string {
		if v := req.Header[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	if h("User-Agent") != "test-ua" || h("X-Token") != "abc" || h("Cookie") != "a=b" {
		t.Fatalf("headers %v", req.Header)
	}
}

func TestRTSPS(t *testing.T) {
	cert := httptest.NewUnstartedServer(nil)
	cert.StartTLS()
	defer cert.Close()
	s := rtspServer(t, tstest.RTSPOptions{TLS: &tls.Config{Certificates: cert.TLS.Certificates}})
	// untrusted certificate: transient
	if _, err := collectRTSP(t, NewReader(), Spec{URL: s.URL("", "live")}, time.Second, 3*time.Second); KindOf(err) != KindTransient {
		t.Fatalf("untrusted: %v", err)
	}
	rd := NewReader()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	rd.RTSPTLS = &tls.Config{RootCAs: roots}
	got, err := collectRTSPFrames(t, rd, Spec{URL: s.URL("", "live")}, 0x100, 0x1B, 30, 1, 20*time.Second)
	if KindOf(err) != KindStopped {
		t.Fatalf("err %v", err)
	}
	checkRTSPOutput(t, got, 0x1B, true)
}

func TestRTSPValidate(t *testing.T) {
	for _, u := range []string{"rtsp://cam.example/live", "rtsps://u:p@cam.example:322/a?b=c", "RTSP://cam.example/x"} {
		if err := (Spec{URL: u}).Validate(); err != nil {
			t.Errorf("%s: %v", u, err)
		}
		if !IsRTSP(u) {
			t.Errorf("%s: not RTSP", u)
		}
	}
	for _, u := range []string{"rtsp:///x", "rtmp://a/b", "http://a/b"} {
		if IsRTSP(u) && (Spec{URL: u}).Validate() == nil {
			t.Errorf("%s accepted as RTSP", u)
		}
	}
}

// TestRTSPDecodesWithFFmpeg muxes the FFmpeg test pattern files and decodes
// the output with FFmpeg (Docker image linuxserver/ffmpeg). It runs only
// with IPTV_FFMPEG=1:
//
//	IPTV_FFMPEG=1 go test -run DecodesWithFFmpeg -v ./internal/engine/source/
func TestRTSPDecodesWithFFmpeg(t *testing.T) {
	if os.Getenv("IPTV_FFMPEG") != "1" {
		t.Skip("set IPTV_FFMPEG=1 (needs Docker and linuxserver/ffmpeg)")
	}
	dir := t.TempDir()
	for _, c := range []struct{ file, want string }{
		{"h264_aac.ts", "h264,aac"},
		{"h265_mp2.ts", "hevc,mp2"},
	} {
		s := rtspServer(t, tstest.RTSPOptions{File: "../tstest/testdata/" + c.file})
		got, _ := collectRTSP(t, NewReader(), Spec{URL: s.URL("", "cam")}, time.Second, 4*time.Second)
		if err := os.WriteFile(filepath.Join(dir, c.file), got, 0o644); err != nil {
			t.Fatal(err)
		}
		probe, err := exec.Command("docker", "run", "--rm", "-v", dir+":/in:ro", "--entrypoint", "ffprobe",
			"linuxserver/ffmpeg:latest", "-v", "error", "-show_entries", "stream=codec_name", "-of", "csv=p=0",
			"/in/"+c.file).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: ffprobe: %v\n%s", c.file, err, probe)
		}
		var names []string // ffprobe lists the program's streams again
		for _, f := range strings.Fields(string(probe)) {
			if !slices.Contains(names, f) {
				names = append(names, f)
			}
		}
		if got := strings.Join(names, ","); got != c.want {
			t.Fatalf("%s: streams %q, want %q", c.file, got, c.want)
		}
		// decode every frame (framemd5: one line per decoded frame); any
		// warning of the decoders fails
		dec := exec.Command("docker", "run", "--rm", "-v", dir+":/in:ro", "linuxserver/ffmpeg:latest",
			"-v", "warning", "-i", "/in/"+c.file, "-f", "framemd5", "-")
		var stderr strings.Builder
		dec.Stderr = &stderr
		out, err := dec.Output()
		if err != nil || strings.TrimSpace(stderr.String()) != "" {
			t.Fatalf("%s: decoding: %v\n%s", c.file, err, stderr.String())
		}
		frames := 0
		for _, l := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(l, "0,") {
				frames++
			}
		}
		if frames < 50 {
			t.Fatalf("%s: %d video frames decoded", c.file, frames)
		}
		t.Logf("%s: %d bytes, streams %s, %d video frames decoded without a warning", c.file, len(got), c.want, frames)
	}
}
