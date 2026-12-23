package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// TestRecordingDecodesWithFFmpeg records a real H.264/AAC test pattern made
// by FFmpeg (Docker image linuxserver/ffmpeg), then plays the catch-up as
// HLS segments and as one TS stream and decodes both with FFmpeg. It runs
// only with IPTV_FFMPEG=1:
//
//	IPTV_FFMPEG=1 go test -run RecordingDecodesWithFFmpeg -v ./internal/engine/agent/
func TestRecordingDecodesWithFFmpeg(t *testing.T) {
	if os.Getenv("IPTV_FFMPEG") != "1" {
		t.Skip("set IPTV_FFMPEG=1 (needs Docker and linuxserver/ffmpeg)")
	}
	dir := t.TempDir()
	const secs = 20
	gen := exec.Command("docker", "run", "--rm", "-v", dir+":/out", "linuxserver/ffmpeg:latest", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", "20", "-c:v", "libx264", "-g", "25", "-bf", "2", "-b:v", "1M", "-c:a", "aac", "-b:a", "96k", "-f", "mpegts", "/out/src.ts")
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	src, err := os.ReadFile(filepath.Join(dir, "src.ts"))
	if err != nil {
		t.Fatal(err)
	}
	// served once, four times faster than real time; then the connection stays open
	rate := len(src) * 4 / secs // bytes per second
	srv0 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		const step = 188 * 50
		for i := 0; i < len(src); i += step {
			w.Write(src[i:min(i+step, len(src))])
			rc.Flush()
			time.Sleep(time.Duration(step) * time.Second / time.Duration(rate))
		}
		<-r.Context().Done()
	}))
	defer srv0.Close()
	a := New(Config{BufferBudgetMB: 512, Channels: []channel.Config{{ID: "real", Sources: []source.Spec{{URL: srv0.URL}},
		Settings: record.Settings{Record: true, TimeshiftDays: 1}}}}, channel.Timing{StallWarm: time.Hour, StallNormal: time.Hour}, nil)
	a.RecordTuning = recTuning()
	began := time.Now()
	if err := a.StartRecording(RecordConfig{Dir: filepath.Join(dir, "rec"), Node: "n"}); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	time.Sleep(time.Duration(secs)*time.Second/4 + 2*time.Second)
	a.recr().close()

	base := srv.URL + "/timeshift/u/p/10/" + xtreamStart(began) + "/real"
	resp, body := fetch(t, base+".m3u8")
	if resp.StatusCode != 200 || !strings.Contains(string(body), "#EXTINF") {
		t.Fatalf("playlist: %d\n%s", resp.StatusCode, body)
	}
	var hlsTS []byte
	segs := 0
	for _, l := range strings.Split(string(body), "\n") {
		if strings.HasSuffix(l, ".ts") {
			resp, b := fetch(t, resolve(t, base+".m3u8", l))
			if resp.StatusCode != 200 {
				t.Fatalf("segment %s: %d", l, resp.StatusCode)
			}
			hlsTS = append(hlsTS, b...)
			segs++
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+".ts", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var tsForm strings.Builder
	buf := make([]byte, 64<<10)
	for {
		n, err := resp.Body.Read(buf)
		tsForm.Write(buf[:n])
		if err != nil {
			break
		}
	}
	resp.Body.Close()
	for name, b := range map[string][]byte{"hls.ts": hlsTS, "ts-form.ts": []byte(tsForm.String())} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
		dec := exec.Command("docker", "run", "--rm", "-v", dir+":/in:ro", "linuxserver/ffmpeg:latest",
			"-v", "warning", "-i", "/in/"+name, "-f", "framemd5", "-")
		var stderr strings.Builder
		dec.Stderr = &stderr
		out, err := dec.Output()
		if err != nil || strings.TrimSpace(stderr.String()) != "" {
			t.Fatalf("%s: decoding: %v\n%s", name, err, stderr.String())
		}
		video, audio := 0, 0
		for _, l := range strings.Split(string(out), "\n") {
			switch {
			case strings.HasPrefix(l, "0,"):
				video++
			case strings.HasPrefix(l, "1,"):
				audio++
			}
		}
		if video < secs*25*8/10 || audio == 0 {
			t.Fatalf("%s: %d video and %d audio frames decoded", name, video, audio)
		}
		t.Logf("%s: %d bytes, %d video and %d audio frames decoded without a warning (%d HLS segments)", name, len(b), video, audio, segs)
	}
}
