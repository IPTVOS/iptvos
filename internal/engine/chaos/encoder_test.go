package chaos

import (
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// encode runs an encoder that connects again a second after it was cut off,
// until the test ends.
func encode(t *testing.T, to string) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	out := []string{"-f", "flv", to}
	if strings.HasPrefix(to, "srt") {
		if b, _ := exec.Command(ff, "-hide_banner", "-protocols").Output(); !strings.Contains(string(b), " srt\n") {
			t.Skip("needs an FFmpeg with SRT")
		}
		out = []string{"-f", "mpegts", to}
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			cmd := exec.Command(ff, append([]string{"-v", "error", "-re", "-f", "lavfi", "-i", "testsrc=s=320x240:r=25", "-f", "lavfi", "-i", "sine",
				"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "25", "-c:a", "aac"}, out...)...)
			if cmd.Start() != nil {
				return
			}
			done := make(chan struct{})
			go func() { _ = cmd.Wait(); close(done) }()
			select {
			case <-stop:
				_ = cmd.Process.Kill()
				<-done
				return
			case <-done:
				time.Sleep(time.Second)
			}
		}
	}()
	t.Cleanup(func() { close(stop); wg.Wait() })
}

// TestChaosEncoder: an own encoder is cut off once by an update and plays as
// soon as it has connected again, while viewers over TLS stay with the old
// process, and after an update that failed.
func TestChaosEncoder(t *testing.T) {
	const key = "abcdefghijklmnopqrstuvwxyz012345"
	for _, proto := range []string{"rtmp", "srt"} {
		t.Run(proto, func(t *testing.T) {
			src := newPlainSource(t, false)
			port := freePort(t)
			to := "rtmp://" + port + "/live/" + key
			if proto == "srt" {
				to = "srt://" + port + "?streamid=" + key + "&pkt_size=1316"
			}
			r := newLBRig(t, newFakeMain(t), map[string]any{"ingest": map[string]any{proto + "_listen": port},
				"channels": []any{
					map[string]any{"id": "c101", "num": 101, "sources": []any{map[string]any{"url": src.srv.URL + "/ch.ts"}}},
					map[string]any{"id": "c102", "num": 102, "sources": []any{map[string]any{"url": "ingest:" + proto}}, "ingest": map[string]any{"key": key}},
				}})
			encode(t, to)
			other := r.watchTS(t, true, 1, 101) // it keeps the old process
			var plain, over *player
			eventually(t, "the encoder", 20*time.Second, func() bool { return strings.Contains(r.log.String(), "encoder connected") })
			plain, over = r.watchTS(t, false, 2, 102), r.watchTS(t, true, 3, 102)
			look := func(what string) {
				t.Helper()
				for name, p := range map[string]*player{"over HTTP": plain, "over TLS": over} {
					p.plays(t, "the viewer "+name+" "+what)
					_, conns, gap, gone := p.state()
					t.Logf("%s, %s: %d connections, longest wait %s", what, name, conns, gap.Round(10*time.Millisecond))
					// a second until it connects, its start and a keyframe
					if gap > 4*time.Second || gone != "" {
						t.Errorf("%s: the viewer %s waited %s %s", what, name, gap, gone)
					}
					p.resetGap()
				}
				other.plays(t, "the other channel's viewer "+what)
			}
			time.Sleep(3 * time.Second)
			plain.resetGap()
			over.resetGap()
			r.broken(t)
			time.Sleep(5 * time.Second)
			look("after an update that failed")
			r.upgrade(t)
			time.Sleep(5 * time.Second)
			look("after the update")
			if n := strings.Count(r.log.String(), "encoder connected"); n != 3 {
				t.Errorf("the encoder connected %d times", n)
			}
		})
	}
}
