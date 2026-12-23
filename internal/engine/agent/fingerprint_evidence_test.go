package agent

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/fpmark"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// pacedFile serves an MPEG-TS file as a live stream: in a loop, at about
// its own bit rate (duration seconds per pass).
func pacedFile(b []byte, duration time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp2t")
		chunk := 100 * ts.PacketSize
		every := time.Duration(int64(duration) * int64(chunk) / int64(len(b)))
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			for i := 0; i+chunk <= len(b); i += chunk {
				if _, err := w.Write(b[i : i+chunk]); err != nil {
					return
				}
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					return
				case <-t.C:
				}
			}
		}
	}
}

// TestFingerprintEvidence is the evidence scenario of #108 with real
// codecs (FFmpeg's test pattern, H.264 and AAC; FFmpeg from PATH or the
// Docker image): it runs only with IPTV_FP_EVIDENCE=<dir> and writes the
// recordings, their copies, the detector's output, frames of the visible
// fingerprint and evidence.json into dir.
func TestFingerprintEvidence(t *testing.T) {
	out := os.Getenv("IPTV_FP_EVIDENCE")
	if out == "" {
		t.Skip("IPTV_FP_EVIDENCE is not set")
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	ff := ffxtest.Runner(t)
	work, err := os.MkdirTemp("", "fp-evidence-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(work)
	ctx := context.Background()
	ev := map[string]any{"started": time.Now().UTC().Format(time.RFC3339)}
	save := func() {
		b, _ := json.MarshalIndent(ev, "", "  ")
		os.WriteFile(filepath.Join(out, "evidence.json"), b, 0o644)
	}
	defer save()

	// the source: 20 s of FFmpeg's test pattern, 1280x720 H.264 (2 s GOP) and AAC, served as a live channel
	srcFile := filepath.Join(work, "source.ts")
	ffxtest.Source(t, ff, srcFile, 20, 1280, 720, "libx264", "aac", "-b:v", "2500k")
	src, err := os.ReadFile(srcFile)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(pacedFile(src, 20*time.Second))
	defer srv.Close()

	m := newTestMain(t)
	state := t.TempDir()
	id, err := uplink.Enroll(ctx, m.enrollS.URL, m.enroll.NewCode(7), state)
	if err != nil {
		t.Fatal(err)
	}
	a := New(Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: t.TempDir()}, Fingerprint: FingerprintConfig{MaxOverlays: 2},
		Channels: []channel.Config{{ID: "demo", Num: testNum, Sources: []source.Spec{{URL: srv.URL}}}}}, channel.Timing{}, nil)
	a.ff.FFmpeg, a.ff.Dir = ff.FFmpeg, t.TempDir()
	lb, err := a.EnableLB(LBOptions{Identity: id, CertDir: state + "/play", PlayNames: []string{"play.test"},
		ReportEvery: 100 * time.Millisecond, Tick: 20 * time.Millisecond, Version: "evidence"})
	if err != nil {
		t.Fatal(err)
	}
	lctx, cancel := context.WithCancel(ctx)
	hs := httptest.NewServer(a.Handler())
	defer func() { cancel(); hs.Close(); a.Close() }()
	go lb.Run(lctx)
	r := &lbRig{m: m, a: a, lb: lb, srv: hs, id: 7}
	waitUntil(t, "connected", 5*time.Second, connected(r))
	r.setFingerprint(t, true)

	// the panel's key as the CLI takes it
	keyFile := filepath.Join(work, "mark.key")
	os.WriteFile(keyFile, []byte(hex.EncodeToString(fpPanelKey)), 0o600)
	cli := filepath.Join(work, "iptv-fingerprint")
	if b, err := exec.Command("go", "build", "-o", cli, "../../../cmd/iptv-fingerprint").CombinedOutput(); err != nil {
		t.Fatalf("building the CLI: %v %s", err, b)
	}
	detect := func(name, file string, key bool) string {
		args := []string{file}
		if key {
			args = append([]string{"-key", keyFile}, args...)
		}
		b, _ := exec.Command(cli, args...).CombinedOutput()
		s := strings.ReplaceAll(string(b), work+"/", "")
		os.WriteFile(filepath.Join(out, "detect-"+name+".txt"), []byte(s), 0o644)
		return s
	}
	decodeLog := map[string]string{}
	decodeErrors := func(file string) int {
		b, _ := exec.Command(ff.FFmpeg, "-v", "error", "-i", file, "-f", "null", "-").CombinedOutput()
		if s := strings.TrimSpace(string(b)); s != "" {
			decodeLog[filepath.Base(file)] = s
			return len(strings.Split(s, "\n"))
		}
		return 0
	}
	defer func() { ev["decode_messages"] = decodeLog }()
	remux := func(in, ext string, extra ...string) string {
		o := strings.TrimSuffix(in, filepath.Ext(in)) + "-copy." + ext
		args := append([]string{"-i", ffx.FileArg(in), "-c", "copy"}, extra...)
		if err := ff.FFmpegRun(ctx, append(args, ffx.FileArg(o))...); err != nil {
			t.Fatal(err)
		}
		return o
	}
	results := map[string]any{}
	check := func(name, file string, line uint64) {
		b, _ := os.ReadFile(file)
		s := &fpmark.Scanner{Key: fpPanelKey}
		s.Write(b)
		res := s.Close()
		ok := len(res.Groups) == 1 && res.Groups[0].Line == line && res.Groups[0].Valid && res.Invalid == 0
		results[name] = map[string]any{"bytes": len(b), "groups": res.Groups, "invalid": res.Invalid, "decode_errors": decodeErrors(file),
			"pass": ok, "cli": detect(name, file, true)}
		if !ok {
			t.Errorf("%s: %+v", name, res)
		}
	}

	// 1. two MPEG-TS viewers, 12 s each, at the same time
	type rec struct {
		line uint64
		b    []byte
	}
	got := make(chan rec, 2)
	for _, line := range []uint64{1001, 1002} {
		go func() { got <- rec{line, recordTS(t, r, line, 12*time.Second)} }()
	}
	for range 2 {
		v := <-got
		f := filepath.Join(work, fmt.Sprintf("ts-line%d.ts", v.line))
		os.WriteFile(f, v.b, 0o644)
		check(fmt.Sprintf("ts-line%d", v.line), f, v.line)
		check(fmt.Sprintf("ts-line%d-copy-mp4", v.line), remux(f, "mp4"), v.line)
		check(fmt.Sprintf("ts-line%d-copy-ts", v.line), remux(f, "ts", "-f", "mpegts"), v.line)
		check(fmt.Sprintf("ts-line%d-copy-mkv", v.line), remux(f, "mkv"), v.line)
	}

	// 2. an HLS session: four segments in a row
	_, body := get(t, noRedirect, hs.URL+"/live/101.m3u8?t="+m.token(7, 1003, testNum, "127.0.0.1"))
	variants, _, _ := uris(body)
	media := resolve(t, hs.URL+"/live/101.m3u8", variants[0])
	var segs []string
	waitUntil(t, "four segments", 40*time.Second, func() bool {
		_, body := get(t, noRedirect, media)
		segs, _, _ = uris(body)
		return len(segs) >= 4
	})
	var hlsBytes, rawBytes []byte
	for _, s := range segs[len(segs)-4:] {
		_, b := get(t, noRedirect, resolve(t, media, s))
		hlsBytes = append(hlsBytes, b...)
		// the same segment as the agent keeps it (unmarked): the comparison
		seq, _ := strconv.ParseUint(strings.TrimSuffix(strings.Split(s, "?")[0], ".ts"), 10, 64)
		path, _ := a.hls.running("demo").out.Lookup(seq)
		raw, _ := os.ReadFile(path)
		rawBytes = append(rawBytes, raw...)
	}
	hf := filepath.Join(work, "hls-line1003.ts")
	os.WriteFile(hf, hlsBytes, 0o644)
	rf := filepath.Join(work, "hls-unmarked.ts")
	os.WriteFile(rf, rawBytes, 0o644)
	results["hls-unmarked-same-segments"] = map[string]any{"bytes": len(rawBytes), "decode_errors": decodeErrors(rf)}
	check("hls-line1003", hf, 1003)
	check("hls-line1003-copy-mp4", remux(hf, "mp4"), 1003)

	// 3. a re-encode loses the mark (documented)
	re := filepath.Join(work, "ts-line1001-reencoded.mp4")
	if err := ff.FFmpegRun(ctx, "-i", ffx.FileArg(filepath.Join(work, "ts-line1001.ts")), "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "copy", ffx.FileArg(re)); err != nil {
		t.Fatal(err)
	}
	results["reencoded"] = map[string]any{"cli": detect("reencoded", re, true)}

	// 4. a forgery: marks signed with a key that is not this panel's
	forged := fpmark.NewMarker(fpmark.NewSigner(fpmark.LBKey(fpmark.PanelKey([]byte("someone else")), 7), 7), 1002, testNum)
	ffile := filepath.Join(work, "forged-line1002.ts")
	plain, _ := os.ReadFile(srcFile)
	os.WriteFile(ffile, forged.Append(nil, plain), 0o644)
	results["forged"] = map[string]any{"cli_with_key": detect("forged", ffile, true), "cli_without_key": detect("forged-nokey", ffile, false)}
	if s := results["forged"].(map[string]any)["cli_with_key"].(string); !strings.Contains(s, "wrong signature") {
		t.Errorf("forgery not reported: %s", s)
	}

	// 5. the visible fingerprint: line 1004 gets the text; its encode runs
	// while it watches and stops after it left
	procs0 := a.ff.Procs()
	r.setFingerprint(t, true, uplink.Overlay{Line: 1004, Channel: testNum, Text: "LINE 1004 TEST", Size: "large", Pos: "center", Opacity: 90, Period: 10, Visible: 7})
	startAt := time.Now()
	ob := recordTS(t, r, 1004, 15*time.Second)
	of := filepath.Join(work, "overlay-line1004.ts")
	os.WriteFile(of, ob, 0o644)
	procsDuring := 0
	for _, s := range a.ov.states() {
		if s.State == uplink.OverlayRunning {
			procsDuring++
		}
	}
	stopWait := time.Now()
	waitUntil(t, "the encode stops after its viewer", OverlayLinger+20*time.Second, func() bool { return a.ff.Procs() == procs0 })
	stopped := time.Since(stopWait)
	check("overlay-line1004", of, 1004)
	// frames: one a second, the text shows 7 s of every 10
	mosaic := filepath.Join(work, "overlay-line1004.png")
	if err := ff.FFmpegRun(ctx, "-i", ffx.FileArg(of), "-vf", "fps=1,scale=320:-1,tile=4x3", "-frames:v", "1", ffx.FileArg(mosaic)); err != nil {
		t.Error(err)
	}
	plainMosaic := filepath.Join(work, "plain-line1001.png")
	if err := ff.FFmpegRun(ctx, "-i", ffx.FileArg(filepath.Join(work, "ts-line1001.ts")), "-vf", "fps=1,scale=320:-1,tile=4x3", "-frames:v", "1", ffx.FileArg(plainMosaic)); err != nil {
		t.Error(err)
	}
	for _, f := range []string{mosaic, plainMosaic} { // FFmpeg (perhaps in Docker) writes only under the temporary directory
		if b, err := os.ReadFile(f); err == nil {
			os.WriteFile(filepath.Join(out, filepath.Base(f)), b, 0o644)
		}
	}
	pr, _ := ff.Probe(ctx, "-v", "error", "-show_entries", "stream=codec_name,width,height", "-of", "compact", ffx.FileArg(of))
	results["overlay"] = map[string]any{"bytes": len(ob), "encodes_running_while_watching": procsDuring, "stopped_after_viewer_left_s": stopped.Seconds(),
		"linger_s": OverlayLinger.Seconds(), "first_viewer_to_end_s": time.Since(startAt).Seconds(), "probe": strings.TrimSpace(string(pr)),
		"decode_errors": decodeErrors(of)}

	// 6. the per-server limit: max 2 encodes; three lines with a text
	r.setFingerprint(t, true,
		uplink.Overlay{Line: 2001, Channel: testNum, Text: "A"}, uplink.Overlay{Line: 2002, Channel: testNum, Text: "B"}, uplink.Overlay{Line: 2003, Channel: testNum, Text: "C"})
	var vs []*viewer
	for _, line := range []uint64{2001, 2002, 2003} {
		vs = append(vs, play(t, hs.URL+"/live/101.ts?t="+m.token(7, line, testNum, "127.0.0.1")))
	}
	limit := a.ov.states()
	for _, v := range vs {
		v.cancel()
	}
	results["limit"] = map[string]any{"max_overlays": 2, "states": limit, "ffmpeg_processes": a.ff.Procs()}
	ev["results"] = results
	ev["finished"] = time.Now().UTC().Format(time.RFC3339)
}
