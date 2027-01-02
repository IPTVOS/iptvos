package ingest

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// A real encoder with the x264 default of a keyframe every 250 pictures
// (10 s at 25 a second): viewers that come at some moment.
func TestRealLongGOP(t *testing.T) {
	needFFmpeg(t)
	for _, gop := range []string{"250", "50"} {
		s := testServer(t, Entry{Channel: "g" + gop, Proto: RTMP, Ingest: source.Ingest{Key: testKey + gop}})
		cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-re", "-f", "lavfi", "-i", "testsrc=size=640x360:rate=25",
			"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-c:v", "libx264", "-preset", "ultrafast", "-b:v", "1500k", "-g", gop, "-keyint_min", gop, "-sc_threshold", "0",
			"-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "96k", "-f", "flv", "rtmp://"+s.Addr(RTMP)+"/live/"+testKey+gop)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the encoder", func() bool { return stateOf(s, "g"+gop).Receiving })
		waitFor(t, "its streams", func() bool { p := pubOf(s, "g"+gop); p.mu.Lock(); defer p.mu.Unlock(); return p.probed })
		stalls, first := 0, []time.Duration{}
		for i := 0; i < 6; i++ {
			time.Sleep(time.Duration(700+i*900) * time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			start, got := time.Now(), time.Duration(-1)
			err := s.Run(ctx, "g"+gop, func() time.Duration { return 2500 * time.Millisecond }, func(b []byte) {
				if got < 0 {
					got = time.Since(start)
					cancel()
				}
				source.PutBatch(b)
			})
			cancel()
			var se *source.Error
			errors.As(err, &se)
			if se != nil && se.Kind == source.KindStall {
				stalls++
			}
			first = append(first, got.Round(100*time.Millisecond))
		}
		t.Logf("keyframe every %s pictures: %d of 6 viewers' sessions ended as a stall (stall time 2.5 s); first bytes after %v", gop, stalls, first)
		for _, d := range first {
			if d < 0 || d > 1500*time.Millisecond {
				t.Errorf("keyframe every %s pictures: first bytes after %v", gop, first)
				break
			}
		}
		if stalls > 0 {
			t.Errorf("keyframe every %s pictures: %d of 6 sessions called the sending encoder stalled", gop, stalls)
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
}
