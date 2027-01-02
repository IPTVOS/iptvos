package ffsrc

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// needFFmpeg skips a test without FFmpeg and FFprobe (CI installs them).
func needFFmpeg(t *testing.T) {
	t.Helper()
	for _, p := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip("needs " + p)
		}
	}
}

// makeFile writes a test-pattern file: dur seconds, H.264 and AAC (vcodec
// overrides the video codec), one keyframe a second.
func makeFile(t *testing.T, path, pattern string, tone int, dur float64, vcodec string) {
	t.Helper()
	if vcodec == "" {
		vcodec = "libx264"
	}
	args := []string{"-v", "error", "-y", "-f", "lavfi", "-i", pattern + "=size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=" + strconv.Itoa(tone) + ":sample_rate=48000",
		"-t", strconv.FormatFloat(dur, 'f', 2, 64), "-c:v", vcodec, "-g", "25", "-pix_fmt", "yuv420p"}
	if vcodec == "libx264" {
		args = append(args, "-preset", "ultrafast", "-bf", "2")
	}
	args = append(args, "-c:a", "aac", "-b:a", "64k", "-shortest", "-movflags", "+faststart", path)
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("make %s: %v: %s", path, err, out)
	}
}

// mux reads FFmpeg sources with r and the rest natively (the agent's routing).
type mux struct {
	r  *Runner
	rd *source.Reader
}

func (m mux) Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	if Uses(spec) {
		return m.r.Run(ctx, spec, stall, sink)
	}
	return m.rd.Run(ctx, spec, stall, sink)
}

func testRunner(t *testing.T) *Runner {
	t.Helper()
	r := New(Config{RuntimeDir: t.TempDir(), RlimitASMB: 2048}, nil)
	return r
}

// record reads a viewer for d. The recording ends at its last start point
// (the PAT before a keyframe), so no PES is cut off at its end (FFmpeg
// would report the cut frame as a decode error).
func record(t *testing.T, r *buffer.Reader, d time.Duration) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	var out []byte
	dst := make([]byte, 64*188)
	for {
		n, err := r.Read(ctx, dst, d)
		out = append(out, dst[:n]...)
		if err != nil {
			break
		}
	}
	for i := len(out)/188*188 - 188; i > 0; i -= 188 {
		if out[i] == 0x47 && out[i+1]&0x40 != 0 && out[i+1]&0x1F == 0 && out[i+2] == 0 {
			return out[:i]
		}
	}
	return out
}

// decodeErrors decodes an MPEG-TS recording fully (as scripts/evidence
// does: ffmpeg -v error … -f null -) and returns FFmpeg's error output.
func decodeErrors(t *testing.T, ts []byte) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "out.ts")
	if err := os.WriteFile(f, ts, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-i", f, "-f", "null", "-").CombinedOutput()
	if err != nil {
		return fmt.Sprintf("ffmpeg: %v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// videoDTS returns the video packets' DTS (seconds) of a recording.
func videoDTS(t *testing.T, ts []byte) []float64 {
	t.Helper()
	f := filepath.Join(t.TempDir(), "out.ts")
	if err := os.WriteFile(f, ts, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "packet=dts_time",
		"-of", "csv=p=0", f).Output()
	if err != nil {
		t.Fatal(err)
	}
	var d []float64
	for _, l := range strings.Fields(string(out)) {
		if v, err := strconv.ParseFloat(strings.TrimSuffix(l, ","), 64); err == nil {
			d = append(d, v)
		}
	}
	return d
}

// TestPlayoutLoopSeamless: three short files loop through the channel's
// normalizer; the output decodes without an error, its video DTS never goes
// back or jumps at the joints, and it comes in real time.
func TestPlayoutLoopSeamless(t *testing.T) {
	needFFmpeg(t)
	root := t.TempDir()
	makeFile(t, filepath.Join(root, "a.mp4"), "testsrc2", 440, 2, "")
	makeFile(t, filepath.Join(root, "b.mp4"), "smptebars", 880, 2, "")
	makeFile(t, filepath.Join(root, "c.mp4"), "testsrc", 660, 2, "")
	r := testRunner(t)
	r.Root = root
	spec := source.Spec{URL: "playout:", Playout: &source.Playout{Files: []source.PlayoutFile{{Path: "a.mp4"}, {Path: "b.mp4"}, {Path: "c.mp4"}}}}
	start := time.Now()
	c := channel.Start(context.Background(), channel.Config{ID: "p", Sources: []source.Spec{spec}}, channel.Timing{}, r, nil)
	defer c.Stop()
	rd, release, err := c.Attach(context.Background(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	out := record(t, rd, 13*time.Second) // two loops and a bit
	took := time.Since(start)
	st := c.Status()
	if st.Failures != 0 {
		t.Errorf("failures: %d (%v)", st.Failures, st.SourceErrors)
	}
	if st.Joints < 5 {
		t.Errorf("joints: %d, want at least 5 (two loops of three files)", st.Joints)
	}
	if e := decodeErrors(t, out); e != "" {
		t.Fatalf("decode errors: %s", e)
	}
	dts := videoDTS(t, out)
	if len(dts) < 250 {
		t.Fatalf("%d video packets in %v", len(dts), took)
	}
	for i := 1; i < len(dts); i++ {
		step := dts[i] - dts[i-1]
		if step <= 0 || step > 0.2 {
			t.Fatalf("video DTS step %.3f s at packet %d (%.3f → %.3f)", step, i, dts[i-1], dts[i])
		}
	}
	// real time: the output covers about the recording time, not the files'
	// speed on disk; a viewer starts up to a GOP (1 s) back and the pacer
	// runs up to its lead (1 s) ahead
	span := dts[len(dts)-1] - dts[0]
	if span < 11 || span > 15.5 {
		t.Fatalf("output covers %.1f s of a 13 s recording", span)
	}
	if n := r.Procs(); n > 1 {
		t.Fatalf("%d FFmpeg processes at once", n)
	}
}

// TestPlayoutRefusesOtherCodec: a file whose video codec is not the first
// file's is skipped with the reason; the others play.
func TestPlayoutRefusesOtherCodec(t *testing.T) {
	needFFmpeg(t)
	root := t.TempDir()
	makeFile(t, filepath.Join(root, "a.mp4"), "testsrc2", 440, 1.5, "")
	makeFile(t, filepath.Join(root, "m.mp4"), "testsrc", 440, 1.5, "mpeg4")
	r := testRunner(t)
	r.Root = root
	var mu sync.Mutex
	var logged bytes.Buffer
	r.Log = slogTo(&mu, &logged)
	spec := source.Spec{URL: "playout:", Playout: &source.Playout{Files: []source.PlayoutFile{{Path: "a.mp4"}, {Path: "m.mp4"}, {Path: "missing.mp4"}}}}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	var n int
	err := r.Run(ctx, spec, func() time.Duration { return 2 * time.Second }, func(b []byte) { n += len(b); source.PutBatch(b) })
	if source.KindOf(err) != source.KindStopped {
		t.Fatalf("run: %v", err)
	}
	if n == 0 {
		t.Fatal("no data")
	}
	mu.Lock()
	l := logged.String()
	mu.Unlock()
	if !strings.Contains(l, "codecs mpeg4/aac, the list's first file has h264/aac") || !strings.Contains(l, "missing.mp4") {
		t.Fatalf("reasons not logged: %s", l)
	}
	// only refused files: dead, with the reason
	spec.Playout.Files = []source.PlayoutFile{{Path: "missing.mp4"}, {VOD: "nope"}}
	err = r.Run(context.Background(), spec, func() time.Duration { return time.Second }, func(b []byte) { source.PutBatch(b) })
	if source.KindOf(err) != source.KindDead || !strings.Contains(err.Error(), "no playable file") {
		t.Fatalf("only missing files: %v", err)
	}
}

func TestResolveStaysUnderRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	if err := os.MkdirAll(filepath.Join(root, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(base, "secret.mp4"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, "d", "ok.mp4"), []byte("x"), 0o644)
	if err := os.Symlink(filepath.Join(base, "secret.mp4"), filepath.Join(root, "link.mp4")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(base, filepath.Join(root, "up")); err != nil {
		t.Fatal(err)
	}
	r := New(Config{PlayoutRoot: root}, nil)
	if p, err := r.resolve(source.PlayoutFile{Path: "d/ok.mp4"}); err != nil || !strings.HasSuffix(p, "ok.mp4") {
		t.Fatalf("ok: %q %v", p, err)
	}
	for _, p := range []string{"link.mp4", "up/secret.mp4", "../secret.mp4", "/etc/passwd", "d/../../secret.mp4"} {
		if _, err := r.resolve(source.PlayoutFile{Path: p}); err == nil {
			t.Errorf("%s: resolved", p)
		}
	}
	if _, err := New(Config{}, nil).resolve(source.PlayoutFile{Path: "d/ok.mp4"}); err == nil {
		t.Error("no root: resolved")
	}
	r.Library = func(id string) (string, bool) { return "/lib/" + id + "/vod.mp4", id == "f1" }
	if p, err := r.resolve(source.PlayoutFile{VOD: "f1"}); err != nil || p != "/lib/f1/vod.mp4" {
		t.Fatalf("library: %q %v", p, err)
	}
	if _, err := r.resolve(source.PlayoutFile{VOD: "f2"}); err == nil {
		t.Fatal("a file not in the library resolved")
	}
}

func TestPosition(t *testing.T) {
	r := New(Config{}, nil)
	pl := &source.Playout{Epoch: time.Now().Add(-(2*time.Hour + 25*time.Minute)),
		Files: []source.PlayoutFile{{VOD: "a", DurationMS: 3600_000}, {VOD: "b", DurationMS: 1800_000}}}
	position := func() (int, time.Duration) {
		i, off, _, _ := r.scheduleOf(context.Background(), pl).at(time.Now())
		return i, off
	}
	i, off := position() // loop of 90 min: 145 min = one loop + 55 min
	if i != 0 || off < 54*time.Minute || off > 56*time.Minute {
		t.Fatalf("position %d %v", i, off)
	}
	pl.Epoch = pl.Epoch.Add(-10 * time.Minute) // 65 min into the loop: 5 min into b
	if i, off = position(); i != 1 || off < 4*time.Minute || off > 6*time.Minute {
		t.Fatalf("position %d %v", i, off)
	}
	pl.Epoch = time.Time{}
	if i, off = position(); i != 0 || off != 0 {
		t.Fatalf("no epoch: %d %v", i, off)
	}
}

// A list that lost a file to an error goes back to its schedule: the broken
// file's time is filled with what follows, for as long as it lasts.
func TestScheduleAfterBrokenFile(t *testing.T) {
	const m = time.Minute
	t0 := time.Now()
	s := &schedule{epoch: t0, durs: []time.Duration{60 * m, 120 * m, 30 * m, 90 * m}, cycle: 300 * m, bad: map[int]time.Time{}}
	step := func(at time.Duration, last int, wantFile int, wantOff, wantLimit time.Duration, wantBack bool) {
		t.Helper()
		i, off, limit, back := s.next(t0.Add(at), last)
		if i != wantFile || off != wantOff || limit != wantLimit || back != wantBack {
			t.Fatalf("at %v after file %d: file %d off %v limit %v back %v", at, last, i, off, limit, back)
		}
	}
	s.failed(1, t0.Add(60*m))
	step(60*m, 1, 2, 0, 120*m, false)
	step(90*m, 2, 3, 0, 90*m, false)
	step(180*m-time.Second, 3, 2, 0, 0, true) // its slot is over: the schedule again
	step(180*m+10*time.Second, 3, 2, 10*time.Second, 0, true)
	s.failed(1, t0.Add(360*m+40*m)) // the next round, 40 minutes into it
	step(400*m, 1, 2, 0, 80*m, false)
	s.failed(2, t0.Add(400*m)) // what fills in is broken too
	step(400*m, 2, 3, 0, 80*m, false)
	step(480*m, 3, 2, 0, 0, true) // its own turn: tried again
	s.failed(0, t0.Add(400*m))
	s.failed(3, t0.Add(400*m))
	step(400*m, 3, 0, 0, 80*m, false) // everything broken: in turn, as without a schedule
	s = &schedule{durs: make([]time.Duration, 3), bad: map[int]time.Time{}}
	s.failed(1, t0)
	step(0, 1, 2, 0, 0, true)
}

// Three titles of 3 s, the second missing: the joints go on (one session),
// and every title starts in its own time.
func TestPlayoutBackOnScheduleAfterBrokenFile(t *testing.T) {
	r := testRunner(t)
	r.Root = t.TempDir()
	// stands in for FFmpeg: prints the input file
	log := filepath.Join(t.TempDir(), "played")
	r.FFmpeg = fakeFFmpeg(t, `while [ $# -gt 0 ]; do [ "$1" = -i ] && { echo "${2##*/}" >> "`+log+`"; exec cat "${2#file:}"; }; shift; done`)
	for _, n := range []string{"a", "c"} { // probed already
		if err := os.WriteFile(filepath.Join(r.Root, n), (&tstest.Gen{}).Frames(75), 0o644); err != nil {
			t.Fatal(err)
		}
		real, err := r.resolve(source.PlayoutFile{Path: n})
		if err != nil {
			t.Fatal(err)
		}
		st, _ := os.Stat(real)
		r.media[real] = mediaInfo{size: st.Size(), mod: st.ModTime(), video: "h264", audio: []string{"aac"}, duration: 3 * time.Second}
	}
	pl := &source.Playout{Epoch: time.Now(), Files: []source.PlayoutFile{{Path: "a", DurationMS: 3000}, {Path: "b", DurationMS: 3000}, {Path: "c", DurationMS: 3000}}}
	ctx, cancel := context.WithTimeout(context.Background(), 16*time.Second)
	defer cancel()
	joints := 0
	err := r.runPlayout(ctx, pl, func() time.Duration { return 5 * time.Second }, func(b []byte) {
		if len(b) == 0 {
			joints++
		}
	})
	if source.KindOf(err) != source.KindStopped || joints < 4 {
		t.Fatalf("the session ended: %v, %d joints", err, joints)
	}
	played, _ := os.ReadFile(log)
	// a | b's time: c | c | a | b's time: c
	if got := strings.Join(strings.Fields(string(played)), ""); !strings.HasPrefix(got, "accac") {
		t.Fatalf("played in turn: %s", got)
	}
}

// TestPullHTTPFileIsPaced: an MP4 over HTTP comes out at real time.
func TestPullHTTPFileIsPaced(t *testing.T) {
	needFFmpeg(t)
	dir := t.TempDir()
	makeFile(t, filepath.Join(dir, "f.mp4"), "testsrc2", 440, 6, "")
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer srv.Close()
	r := testRunner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	var mu sync.Mutex
	var out []byte
	err := r.Run(ctx, source.Spec{URL: srv.URL + "/f.mp4"}, func() time.Duration { return 2 * time.Second }, func(b []byte) {
		mu.Lock()
		out = append(out, b...)
		mu.Unlock()
		source.PutBatch(b)
	})
	if source.KindOf(err) != source.KindStopped {
		t.Fatalf("run: %v", err)
	}
	dts := videoDTS(t, out)
	if len(dts) == 0 {
		t.Fatal("no video")
	}
	if span := dts[len(dts)-1] - dts[0]; span > 4.2 || span < 1 {
		t.Fatalf("2.5 s of reading gave %.1f s of a 6 s file (not paced)", span)
	}
	// a missing file: dead (404)
	err = r.Run(context.Background(), source.Spec{URL: srv.URL + "/none.mp4"}, func() time.Duration { return 2 * time.Second }, func(b []byte) {})
	if source.KindOf(err) != source.KindDead {
		t.Fatalf("404: %v", err)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// liveFFmpeg runs an FFmpeg test-pattern server (a listener) until the
// test ends.
func liveFFmpeg(t *testing.T, out ...string) {
	t.Helper()
	args := append([]string{"-nostdin", "-v", "error", "-re", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25",
		"-re", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-g", "25", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "64k"}, out...)
	cmd := exec.Command("ffmpeg", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("server ffmpeg: %s", stderr.String())
		}
	})
	time.Sleep(500 * time.Millisecond)
}

// pullLive pulls spec through a channel for d and checks the output.
// lossy: the transport may lose data on a loaded machine (SRT over UDP
// under the race detector drops late packets): decode errors are logged,
// not failed.
func pullLive(t *testing.T, spec source.Spec, d time.Duration, lossy bool) {
	t.Helper()
	r := testRunner(t)
	c := channel.Start(context.Background(), channel.Config{ID: "l", Sources: []source.Spec{spec}}, channel.Timing{}, r, nil)
	defer c.Stop()
	rd, release, err := c.Attach(context.Background(), 15*time.Second)
	if err != nil {
		t.Fatalf("%s: %v (%v)", spec.URL, err, c.Status().SourceErrors)
	}
	defer release()
	out := record(t, rd, d)
	if e := decodeErrors(t, out); e != "" && lossy {
		t.Logf("%s: decode errors (lossy transport on a loaded machine): %s", spec.URL, e)
	} else if e != "" {
		t.Fatalf("%s: decode errors: %s", spec.URL, e)
	}
	if dts := videoDTS(t, out); len(dts) < int(d.Seconds()*25/2) {
		t.Fatalf("%s: %d video packets in %v", spec.URL, len(dts), d)
	}
	if r.Procs() != 1 {
		t.Fatalf("%d FFmpeg processes", r.Procs())
	}
}

func TestPullRTMP(t *testing.T) {
	needFFmpeg(t)
	port := freePort(t)
	u := "rtmp://127.0.0.1:" + strconv.Itoa(port) + "/live/test"
	liveFFmpeg(t, "-f", "flv", "-listen", "1", u)
	pullLive(t, source.Spec{URL: u}, 4*time.Second, false)
}

func hasSRT(protocols []byte) bool {
	return slices.Contains(strings.Fields(string(protocols)), "srt")
}

func TestHasSRT(t *testing.T) {
	for _, tc := range []struct {
		list string
		want bool
	}{
		{"Input:\n  srtp\nOutput:\n  srtp\n", false},
		{"Input:\n  srtp\nOutput:\r\n  srt\r\n", true},
		{"", false},
	} {
		if got := hasSRT([]byte(tc.list)); got != tc.want {
			t.Errorf("hasSRT(%q) = %v, want %v", tc.list, got, tc.want)
		}
	}
}

func TestPullSRT(t *testing.T) {
	needFFmpeg(t)
	out, err := exec.Command("ffmpeg", "-hide_banner", "-protocols").Output()
	if err != nil {
		t.Fatalf("list FFmpeg protocols: %v", err)
	}
	if !hasSRT(out) {
		t.Skip("FFmpeg without SRT")
	}
	port := freePort(t)
	// a long SRT latency: a loaded test machine (the race detector) would
	// otherwise drop late packets, which is SRT working, not this code
	liveFFmpeg(t, "-f", "mpegts", "srt://127.0.0.1:"+strconv.Itoa(port)+"?mode=listener&latency=1000000")
	pullLive(t, source.Spec{URL: "srt://127.0.0.1:" + strconv.Itoa(port) + "?latency=1000000"}, 4*time.Second, raceOn)
}

// fakeFFmpeg writes an executable shell script standing in for FFmpeg.
func fakeFFmpeg(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestCrashGoesToBackup: an FFmpeg that crashes is a transient failure;
// the channel tries it once more, then the backup source plays.
func TestCrashGoesToBackup(t *testing.T) {
	r := testRunner(t)
	r.FFmpeg = fakeFFmpeg(t, "kill -SEGV $$")
	live := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer live.Close()
	tm := channel.Timing{StallWarm: 400 * time.Millisecond, StallNormal: 400 * time.Millisecond, PrimaryRetry: time.Hour, Backoff: 10 * time.Millisecond}
	c := channel.Start(context.Background(), channel.Config{ID: "b", Sources: []source.Spec{{URL: "rtmp://127.0.0.1:1/live/x"}, {URL: live.URL}}},
		tm, mux{r: r, rd: source.NewReader()}, nil)
	defer c.Stop()
	_, release, err := c.Attach(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	st := c.Status()
	if st.ActiveSource != 1 || st.Failures < 2 || !strings.Contains(st.SourceErrors[0], "crashed") {
		t.Fatalf("active %d, failures %d, errors %q", st.ActiveSource, st.Failures, st.SourceErrors)
	}
}

// TestStopGroupAndGrace: stop sends SIGTERM to the process group and
// SIGKILL after the grace time, so a child FFmpeg started and an FFmpeg
// that ignores SIGTERM both end.
func TestStopGroupAndGrace(t *testing.T) {
	dir := t.TempDir()
	child := filepath.Join(dir, "child.pid")
	r := testRunner(t)
	r.Grace = 300 * time.Millisecond
	r.FFmpeg = fakeFFmpeg(t, "trap '' TERM\nsleep 300 &\necho $! > "+child+"\nwait")
	p, err := r.start(nil)
	if err != nil {
		t.Fatal(err)
	}
	var cpid int
	deadline := time.Now().Add(3 * time.Second)
	for cpid == 0 && time.Now().Before(deadline) {
		b, _ := os.ReadFile(child)
		cpid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		time.Sleep(20 * time.Millisecond)
	}
	if cpid == 0 {
		t.Fatal("child not started")
	}
	if entries, _ := os.ReadDir(r.Dir); len(entries) != 1 {
		t.Fatalf("pid files: %d", len(entries))
	}
	t0 := time.Now()
	p.stop()
	if d := time.Since(t0); d < 250*time.Millisecond || d > 3*time.Second {
		t.Fatalf("stop took %v (grace 300 ms)", d)
	}
	time.Sleep(100 * time.Millisecond)
	if running(cpid) {
		t.Fatal("child of the group still runs")
	}
	if entries, _ := os.ReadDir(r.Dir); len(entries) != 0 {
		t.Fatalf("pid file left: %d", len(entries))
	}
	if r.Procs() != 0 {
		t.Fatalf("procs %d", r.Procs())
	}
}

// TestCollectOrphans: an FFmpeg whose agent is gone is stopped at start;
// one of a running agent, or a pid whose command line differs, is not.
func TestCollectOrphans(t *testing.T) {
	dir := t.TempDir()
	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	deadOwner := dead.Process.Pid
	start := func(owner int, args ...string) *exec.Cmd {
		cmd := exec.Command("sleep", args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		b := fmt.Sprintf(`{"owner":%d,"args":["sleep","%s"]}`, owner, args[0])
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(cmd.Process.Pid)), []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
		return cmd
	}
	orphan := start(deadOwner, "301")
	agent := exec.Command("sleep", "600") // an agent that still runs
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = agent.Process.Kill(); _ = agent.Wait() }()
	owned := start(agent.Process.Pid, "302")
	other := start(deadOwner, "303")
	os.WriteFile(filepath.Join(dir, strconv.Itoa(other.Process.Pid)), []byte(fmt.Sprintf(`{"owner":%d,"args":["sleep","999"]}`, deadOwner)), 0o600)
	waitDone := func(c *exec.Cmd) chan struct{} {
		ch := make(chan struct{})
		go func() { _, _ = c.Process.Wait(); close(ch) }()
		return ch
	}
	orphanDone := waitDone(orphan)
	if n := Collect(dir, nil); n != 1 {
		t.Fatalf("collected %d, want 1 (orphan %d, owned %d, other %d)", n, orphan.Process.Pid, owned.Process.Pid, other.Process.Pid)
	}
	select {
	case <-orphanDone:
	case <-time.After(3 * time.Second):
		t.Fatal("orphan still runs")
	}
	if !running(owned.Process.Pid) || !running(other.Process.Pid) {
		t.Fatal("a process that is not an orphan was stopped")
	}
	if _, err := os.Stat(filepath.Join(dir, strconv.Itoa(owned.Process.Pid))); err != nil {
		t.Fatal("a running agent's pid file was removed")
	}
	if _, err := os.Stat(filepath.Join(dir, strconv.Itoa(orphan.Process.Pid))); err == nil {
		t.Fatal("the orphan's pid file is still there")
	}
}

func slogTo(mu *sync.Mutex, b *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(lockedWriter{mu, b}, nil))
}

type lockedWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

// running: pid exists and is not a zombie (a test in a container without
// an init leaves the killed group's child unreaped).
func running(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	return err != nil || !strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}

// TestPacerAcrossFiles: the pacer's clock runs on across a file change:
// the next file's first PCR is due right after the last one.
func TestPacerAcrossFiles(t *testing.T) {
	var slept []time.Duration
	p := &pacer{lead: 0, sleep: func(_ context.Context, d time.Duration) bool { slept = append(slept, d); return true }}
	pcr := func(v int64) []byte { // one packet with a PCR (90 kHz base)
		b := make([]byte, 188)
		b[0], b[3], b[4], b[5] = 0x47, 0x20, 7, 0x10
		b[6], b[7], b[8], b[9], b[10] = byte(v>>25), byte(v>>17), byte(v>>9), byte(v>>1), byte(v<<7)
		return b
	}
	p.wait(context.Background(), pcr(900_000)) // file 1 starts at 10 s
	base := p.base
	p.wait(context.Background(), pcr(900_000+180_000)) // 2 s later
	p.next()
	if want := base.Add(2*time.Second + guard); !p.base.Equal(want) {
		t.Fatalf("next file at %v, want %v", p.base.Sub(base), want.Sub(base))
	}
	p.wait(context.Background(), pcr(126_000)) // file 2's clock starts at 1.4 s
	if p.pcr0 != 126_000 || !p.base.Equal(base.Add(2*time.Second+guard)) {
		t.Fatal("file 2 not anchored at the end of file 1")
	}
	if len(slept) != 2 || slept[1] < time.Second {
		t.Fatalf("slept %v", slept)
	}
}

func TestRedact(t *testing.T) {
	got := redact(`rtmp://user:pw@h.example:1935/live/secretkey?x=1: Connection refused; srt://h2:9000?passphrase=abc`)
	if strings.Contains(got, "secret") || strings.Contains(got, "pw") || strings.Contains(got, "abc") ||
		!strings.Contains(got, "rtmp://h.example:1935") || !strings.Contains(got, "srt://h2:9000") {
		t.Fatal(got)
	}
}

// TestNoStartAfterStopAll: once the agent stopped its FFmpeg processes, a
// session that was just about to start one does not.
func TestNoStartAfterStopAll(t *testing.T) {
	r := testRunner(t)
	r.FFmpeg = fakeFFmpeg(t, "sleep 30")
	r.StopAll()
	if _, err := r.start(nil); err != errClosed {
		t.Fatalf("start after StopAll: %v", err)
	}
}

// TestInputOptions: the channel's settings for FFmpeg's input (plan §8,
// #102) go before -i; without them the command line is as before.
func TestInputOptions(t *testing.T) {
	spec := source.Spec{URL: "rtmp://h/app/key"}
	plain := strings.Join(pullArgs(spec, time.Second), " ")
	for _, f := range []string{"-fflags", "-probesize", "-re", "low_delay"} {
		if strings.Contains(plain, f) {
			t.Fatalf("%s without the setting: %s", f, plain)
		}
	}
	spec.GenPTS, spec.NativeFrames, spec.Probesize, spec.LowLatency = true, true, 512000, true
	args := strings.Join(pullArgs(spec, time.Second), " ")
	in := args[:strings.Index(args, " -i ")]
	for _, f := range []string{"-fflags +genpts+nobuffer", "-flags low_delay", "-analyzeduration 500000", "-probesize 512000", "-re"} {
		if !strings.Contains(in, f) {
			t.Fatalf("%q missing before -i: %s", f, args)
		}
	}
}
