package ingest

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/source"
)

const testKey = "k0123456789abcdefkey"

func testServer(t *testing.T, entries ...Entry) *Server {
	t.Helper()
	s := New(Config{SRTListen: "127.0.0.1:0", RTMPListen: "127.0.0.1:0"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(s.Close)
	s.Set(entries)
	for _, e := range entries {
		waitFor(t, "the "+e.Proto+" port", func() bool { return s.Addr(e.Proto) != "" })
	}
	return s
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func stateOf(s *Server, channel string) State {
	for _, c := range s.Status().Channels {
		if c.Channel == channel {
			return c
		}
	}
	return State{}
}

// collect reads channel's encoder for d and returns what came.
func collect(t *testing.T, s *Server, channel string, d time.Duration) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	var mu sync.Mutex
	var out []byte
	err := s.Run(ctx, channel, func() time.Duration { return 5 * time.Second }, func(b []byte) {
		mu.Lock()
		out = append(out, b...)
		mu.Unlock()
		source.PutBatch(b)
	})
	return out, err
}

func ffmpegRTMP(t *testing.T, addr, key string, vcodec ...string) *exec.Cmd {
	t.Helper()
	codec := []string{"-c:v", "libx264", "-preset", "ultrafast", "-bf", "2"}
	if len(vcodec) > 0 {
		codec = vcodec
	}
	_, port, _ := net.SplitHostPort(addr)
	args := append([]string{"-hide_banner", "-loglevel", "error", "-re", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000"}, codec...)
	args = append(args, "-g", "25", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "96k", "-f", "flv",
		fmt.Sprintf("rtmp://127.0.0.1:%s/live/%s", port, key))
	cmd := exec.Command("ffmpeg", args...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return cmd
}

func needFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("needs ffmpeg")
	}
}

// An FFmpeg that publishes H.264 and AAC over RTMP becomes MPEG-TS; a wrong
// key and a second encoder are refused; after the encoder went a new one is
// let in.
func TestRTMPFromFFmpeg(t *testing.T) {
	needFFmpeg(t)
	s := testServer(t, Entry{Channel: "c1", Proto: RTMP, Ingest: source.Ingest{Key: testKey}})
	addr := s.Addr(RTMP)

	if _, err := collect(t, s, "c1", time.Second); source.KindOf(err) != source.KindTransient {
		t.Fatalf("without an encoder: %v", err)
	}
	bad := ffmpegRTMP(t, addr, "k0123456789abcdefKEY")
	if err := bad.Wait(); err == nil {
		t.Error("a wrong key was let in")
	}
	if r := s.Status().Refused; r == nil || r.Why != WhyKey || r.Addr != "127.0.0.1" {
		t.Errorf("the refused attempt: %+v", r)
	}

	first := ffmpegRTMP(t, addr, testKey)
	waitFor(t, "the encoder", func() bool { return stateOf(s, "c1").Receiving })
	waitFor(t, "its streams", func() bool { return stateOf(s, "c1").Tracks.Video != nil })
	st := stateOf(s, "c1")
	if v := st.Tracks.Video; v.Codec != "h264" || v.Width != 320 || v.Height != 240 || len(st.Tracks.Audio) != 1 || st.Tracks.Audio[0].Codec != "aac" {
		t.Errorf("streams: %+v %+v", st.Tracks.Video, st.Tracks.Audio)
	}

	second := ffmpegRTMP(t, addr, testKey)
	if err := second.Wait(); err == nil {
		t.Error("a second encoder was let in")
	}
	if r := stateOf(s, "c1").Refused; r == nil || r.Why != WhyBusy {
		t.Errorf("the second encoder's refusal: %+v", r)
	}

	out, err := collect(t, s, "c1", 4*time.Second)
	if source.KindOf(err) != source.KindStopped {
		t.Fatalf("reading: %v", err)
	}
	res := probe.Probe(out)
	if res.Video == nil || res.Video.Width != 320 || len(res.Audio) != 1 || len(out) < 50*188 {
		t.Fatalf("%d bytes, %+v", len(out), res)
	}

	_ = first.Process.Kill()
	waitFor(t, "the encoder to be gone", func() bool { return !stateOf(s, "c1").Receiving })
	ffmpegRTMP(t, addr, testKey)
	waitFor(t, "the new encoder", func() bool { return stateOf(s, "c1").Receiving })
}
