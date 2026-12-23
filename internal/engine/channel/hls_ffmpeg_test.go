package channel

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// hlsClips are HLS renditions FFmpeg made of its test patterns (H.264 and
// AAC, one-second TS segments): a 640x360 and a 320x180 rendition of
// pattern A, A again encrypted with AES-128 by FFmpeg, and a pattern B
// with another timeline (for a discontinuity, and as a backup source).
type hlsClips struct {
	hi, lo, enc, b []tstest.HLSSegment
	key            []byte
}

var (
	clipsOnce sync.Once
	clips     hlsClips
	clipsErr  error
)

func makeClips(t *testing.T) hlsClips {
	t.Helper()
	ff := ffxtest.Runner(t)
	clipsOnce.Do(func() {
		dir, err := os.MkdirTemp("", "hlsclips")
		if err != nil {
			clipsErr = err
			return
		}
		clips.key = bytes.Repeat([]byte{0x5A}, 16)
		keyFile := filepath.Join(dir, "key.bin")
		if clipsErr = os.WriteFile(keyFile, clips.key, 0o600); clipsErr != nil {
			return
		}
		info := filepath.Join(dir, "keyinfo")
		if clipsErr = os.WriteFile(info, []byte("key.bin\n"+keyFile+"\n"), 0o600); clipsErr != nil {
			return
		}
		make1 := func(name, pattern, size, rate string, tone, secs int, extra ...string) []tstest.HLSSegment {
			if clipsErr != nil {
				return nil
			}
			out := filepath.Join(dir, name)
			if clipsErr = os.MkdirAll(out, 0o755); clipsErr != nil {
				return nil
			}
			args := []string{"-f", "lavfi", "-i", pattern + "=size=" + size + ":rate=25:duration=" + strconv.Itoa(secs),
				"-f", "lavfi", "-i", "sine=frequency=" + strconv.Itoa(tone) + ":sample_rate=48000:duration=" + strconv.Itoa(secs),
				"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "25", "-keyint_min", "25", "-sc_threshold", "0",
				"-b:v", rate, "-bf", "2", "-c:a", "aac", "-b:a", "96k"}
			args = append(args, extra...)
			args = append(args, "-f", "hls", "-hls_time", "1", "-hls_list_size", "0", "-hls_playlist_type", "vod",
				"-hls_segment_type", "mpegts", "-hls_segment_filename", filepath.Join(out, "s%d.ts"), filepath.Join(out, "index.m3u8"))
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if clipsErr = ff.FFmpegRun(ctx, args...); clipsErr != nil {
				return nil
			}
			var segs []tstest.HLSSegment
			segs, clipsErr = tstest.LoadHLS(filepath.Join(out, "index.m3u8"))
			return segs
		}
		clips.hi = make1("hi", "testsrc2", "640x360", "800k", 440, 30)
		clips.lo = make1("lo", "testsrc2", "320x180", "200k", 440, 30)
		clips.enc = make1("enc", "testsrc2", "640x360", "800k", 440, 30, "-hls_key_info_file", info)
		clips.b = make1("b", "smptebars", "640x360", "800k", 880, 30, "-output_ts_offset", "1000")
		os.RemoveAll(dir)
	})
	if clipsErr != nil {
		t.Fatalf("making HLS clips with FFmpeg: %v", clipsErr)
	}
	return clips
}

// decodeClean decodes a viewer's output with FFmpeg and fails on any error
// (-xerror). The output is cut before its last keyframe, so the end is not
// a frame the read cut short.
func decodeClean(t *testing.T, out []byte) {
	t.Helper()
	last := -1
	for i := 0; i+ts.PacketSize <= len(out); i += ts.PacketSize {
		if ts.PID(out[i:]) == ts.PIDPAT {
			last = i
		}
	}
	if last <= 0 {
		t.Fatalf("no keyframe to cut at in %d bytes", len(out))
	}
	f := filepath.Join(t.TempDir(), "out.ts")
	if err := os.WriteFile(f, out[:last], 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := ffxtest.Runner(t).FFmpegRun(ctx, "-xerror", "-i", ffx.FileArg(f), "-f", "null", "-"); err != nil {
		t.Fatalf("decoding the output: %v", err)
	}
}

func hlsTiming() Timing {
	return Timing{IdleStop: time.Minute, StallWarm: 1500 * time.Millisecond, StallNormal: 2500 * time.Millisecond,
		PrimaryRetry: time.Hour, PrimaryKeyWait: 2 * time.Second, MinPlay: 10 * time.Second, Backoff: 10 * time.Millisecond, BreakerAfter: time.Minute}
}

// watch runs a channel over sources with one viewer for d and returns the
// viewer's output and the channel's status at the end.
func watch(t *testing.T, sources []source.Spec, d time.Duration) ([]byte, Status) {
	t.Helper()
	c := Start(context.Background(), Config{ID: "hls", Sources: sources}, hlsTiming(), source.NewReader(), nil)
	defer c.Stop()
	r, release, err := c.Attach(context.Background(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	out := readFor(t, r, d)
	if _, err := tstest.Check(out, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatalf("output: %v", err)
	}
	if r.Skips != 0 {
		t.Fatalf("viewer skipped %d times", r.Skips)
	}
	return out, c.Status()
}

func live(t *testing.T, h *tstest.HLS) string {
	t.Helper()
	h.Start = time.Now()
	if h.Window == 0 {
		h.Window, h.Target = 5, 1
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL + "/live/index.m3u8"
}

// TestHLSSourcesWithFFmpeg reads FFmpeg-made HLS through a channel and
// decodes what a viewer got: AES-128, a discontinuity, the variant choice,
// a playlist that stops advancing (stall, then the backup) and a 404
// (dead). Needs FFmpeg (on PATH, or the Docker image ffxtest uses).
func TestHLSSourcesWithFFmpeg(t *testing.T) {
	cl := makeClips(t)
	t.Run("aes-128", func(t *testing.T) {
		t.Parallel()
		u := live(t, &tstest.HLS{Segs: cl.enc, Initial: 4, Key: cl.key, Encrypted: true})
		out, st := watch(t, []source.Spec{{URL: u}}, 6*time.Second)
		if st.Failures != 0 || len(out) < 300_000 {
			t.Fatalf("%d bytes, status %+v", len(out), st)
		}
		decodeClean(t, out)
	})
	t.Run("discontinuity", func(t *testing.T) {
		t.Parallel()
		segs := append(append([]tstest.HLSSegment(nil), cl.hi[:6]...), cl.b...)
		segs[6].Disc = true
		u := live(t, &tstest.HLS{Segs: segs, Initial: 4})
		out, st := watch(t, []source.Spec{{URL: u}}, 8*time.Second)
		if st.Failures != 0 || st.Joints < 1 {
			t.Fatalf("no joint at the discontinuity: %+v", st)
		}
		decodeClean(t, out)
	})
	t.Run("variant", func(t *testing.T) {
		t.Parallel()
		hi := &tstest.HLS{Segs: cl.hi, Initial: 4, Window: 5, Target: 1, Start: time.Now()}
		lo := &tstest.HLS{Segs: cl.lo, Initial: 4, Window: 5, Target: 1, Start: time.Now()}
		mux := http.NewServeMux()
		mux.Handle("/hi/", http.StripPrefix("/hi", hi))
		mux.Handle("/lo/", http.StripPrefix("/lo", lo))
		mux.HandleFunc("/master.m3u8", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=300000,RESOLUTION=320x180\nlo/live/index.m3u8\n" +
				"#EXT-X-STREAM-INF:BANDWIDTH=1000000,RESOLUTION=640x360\nhi/live/index.m3u8\n"))
		})
		srv := httptest.NewServer(mux)
		defer srv.Close()
		out, _ := watch(t, []source.Spec{{URL: srv.URL + "/master.m3u8"}}, 3*time.Second)
		if hi.Hits("/live/index.m3u8") == 0 || lo.Hits("/live/index.m3u8") != 0 {
			t.Fatal("the highest bandwidth was not chosen")
		}
		decodeClean(t, out)
		out, _ = watch(t, []source.Spec{{URL: srv.URL + "/master.m3u8", HLSMaxBandwidth: 500_000}}, 3*time.Second)
		if lo.Hits("/live/index.m3u8") == 0 {
			t.Fatal("hls_max_bandwidth did not choose the low variant")
		}
		decodeClean(t, out)
	})
	t.Run("stall-then-backup", func(t *testing.T) {
		t.Parallel()
		h := &tstest.HLS{Segs: cl.hi, Initial: 4}
		h.FreezeAt.Store(6) // stops advancing 2 s in
		primary := live(t, h)
		backup := live(t, &tstest.HLS{Segs: cl.b, Initial: 4})
		out, st := watch(t, []source.Spec{{URL: primary}, {URL: backup}}, 10*time.Second)
		if st.Stalls < 1 || st.ActiveSource != 1 || st.Joints < 1 {
			t.Fatalf("no stall and switch to the backup: %+v", st)
		}
		decodeClean(t, out)
	})
	t.Run("404-dead", func(t *testing.T) {
		t.Parallel()
		h := &tstest.HLS{Segs: cl.hi, Initial: 4}
		u := live(t, h)
		out, st := watch(t, []source.Spec{{URL: u[:len(u)-len("index.m3u8")] + "gone.m3u8"}, {URL: u}}, 4*time.Second)
		if st.ActiveSource != 1 || !st.BreakerOpen[0] || st.Stalls != 0 {
			t.Fatalf("404 is not dead: %+v", st)
		}
		decodeClean(t, out)
	})
}
