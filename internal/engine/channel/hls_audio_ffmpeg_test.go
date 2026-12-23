package channel

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// avClip is an HLS stream FFmpeg made with its audio in a separate
// rendition (-var_stream_map with an audio group, -master_pl_name): the
// picture flashes white for one frame and the audio beeps at every whole
// second, so the output's A/V sync can be measured.
type avClip struct {
	master      []byte
	video, audo []tstest.HLSSegment
	videoDir    string // the master playlist's names of the renditions
	audioDir    string
}

var (
	avOnce sync.Once
	av     avClip
	avErr  error
)

func makeAVClip(t *testing.T) avClip {
	t.Helper()
	ff := ffxtest.Runner(t)
	avOnce.Do(func() {
		dir, err := os.MkdirTemp("", "hlsav")
		if err != nil {
			avErr = err
			return
		}
		defer os.RemoveAll(dir)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		const secs = "30"
		if avErr = ff.FFmpegRun(ctx,
			"-f", "lavfi", "-i", "color=c=black:s=320x180:r=25:d="+secs+",drawbox=x=0:y=0:w=iw:h=ih:color=white:t=fill:enable='lt(mod(t,1),0.04)'",
			"-f", "lavfi", "-i", "aevalsrc=exprs='if(lt(mod(t,1),0.1),sin(2*PI*1000*t),0)':s=48000:d="+secs,
			"-map", "0:v", "-map", "1:a",
			"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "25", "-keyint_min", "25", "-sc_threshold", "0", "-bf", "2",
			"-c:a", "aac", "-b:a", "96k",
			"-f", "hls", "-hls_time", "1", "-hls_list_size", "0", "-hls_playlist_type", "vod", "-hls_segment_type", "mpegts",
			"-master_pl_name", "master.m3u8", "-var_stream_map", "a:0,agroup:aud,default:yes,language:eng v:0,agroup:aud",
			"-hls_segment_filename", filepath.Join(dir, "%v", "s%d.ts"), filepath.Join(dir, "%v", "index.m3u8")); avErr != nil {
			return
		}
		if av.master, avErr = os.ReadFile(filepath.Join(dir, "master.m3u8")); avErr != nil {
			return
		}
		// FFmpeg numbers the renditions in -var_stream_map's order: 0 audio, 1 video
		m := regexp.MustCompile(`URI="([^"/]+)/index.m3u8"`).FindSubmatch(av.master)
		if m == nil {
			avErr = os.ErrNotExist
			return
		}
		av.audioDir = string(m[1])
		for _, l := range strings.Split(string(av.master), "\n") {
			if strings.HasSuffix(l, "/index.m3u8") && !strings.HasPrefix(l, "#") {
				av.videoDir = strings.TrimSuffix(l, "/index.m3u8")
			}
		}
		if av.audo, avErr = tstest.LoadHLS(filepath.Join(dir, av.audioDir, "index.m3u8")); avErr != nil {
			return
		}
		av.video, avErr = tstest.LoadHLS(filepath.Join(dir, av.videoDir, "index.m3u8"))
	})
	if avErr != nil {
		t.Fatalf("making the A/V clip with FFmpeg: %v", avErr)
	}
	return av
}

// renditionHandler serves an HLS test server under the names of FFmpeg's
// master playlist: <dir>/index.m3u8 and <dir>/seg/<n>.ts.
func renditionHandler(h *tstest.HLS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/live" + r.URL.Path
		h.ServeHTTP(w, r2)
	})
}

// avOffsets decodes a TS file and returns, for every white flash of the
// picture, how far the nearest beep start of the audio is (seconds), and
// how many flashes have no beep within 200 ms (the last flash is not
// counted: the recording may end before its beep).
func avOffsets(t *testing.T, file string) (offs []float64, missing int) {
	t.Helper()
	ff := ffxtest.Runner(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	tags := func(graph, tag string) []float64 {
		out, err := ff.Probe(ctx, "-v", "error", "-f", "lavfi", "-i", graph, "-show_entries", "frame_tags="+tag, "-of", "csv=p=0")
		if err != nil {
			t.Fatalf("ffprobe %s: %v", graph, err)
		}
		var v []float64
		for _, l := range strings.Fields(string(out)) {
			if f, err := strconv.ParseFloat(strings.Trim(l, ","), 64); err == nil {
				v = append(v, f)
			}
		}
		return v
	}
	flashes := tags("movie="+file+",blackdetect=d=0:pix_th=0.5:pic_th=0.5[out0]", "lavfi.black_end")
	beeps := tags("amovie="+file+",silencedetect=n=-30dB:d=0.05[out0]", "lavfi.silence_end")
	for _, f := range flashes {
		best := math.Inf(1)
		for _, b := range beeps {
			if math.Abs(b-f) < math.Abs(best) {
				best = b - f
			}
		}
		if math.Abs(best) < 0.2 { // a beep is 100 ms long, a second from the next
			offs = append(offs, best)
		} else if f < flashes[len(flashes)-1] {
			t.Logf("the flash at %.3f s has no beep", f)
			missing++
		}
	}
	return offs, missing
}

// serveAV serves the clip's master playlist with the two renditions live
// over video and audio segments.
func serveAV(t *testing.T, clip avClip, video, audio []tstest.HLSSegment) (url string, vh, ah *tstest.HLS) {
	t.Helper()
	start := time.Now()
	vh = &tstest.HLS{Segs: video, Initial: 4, Window: 5, Target: 1, Start: start}
	ah = &tstest.HLS{Segs: audio, Initial: 4, Window: 5, Target: 1, Start: start}
	mux := http.NewServeMux()
	mux.Handle("/"+clip.videoDir+"/", http.StripPrefix("/"+clip.videoDir, renditionHandler(vh)))
	mux.Handle("/"+clip.audioDir+"/", http.StripPrefix("/"+clip.audioDir, renditionHandler(ah)))
	mux.HandleFunc("/master.m3u8", func(w http.ResponseWriter, r *http.Request) { w.Write(clip.master) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/master.m3u8", vh, ah
}

// checkAV decodes a viewer's output (no error, an audio stream) and checks
// that every flash of the picture has its beep within one frame (40 ms),
// except at most maxMissing that have none.
func checkAV(t *testing.T, out []byte, maxMissing int) {
	t.Helper()
	if n := countAudio(out); n < 100 {
		t.Fatalf("%d audio packets in the output", n)
	}
	decodeClean(t, out)
	f := filepath.Join(t.TempDir(), "av.ts")
	if err := os.WriteFile(f, out, 0o600); err != nil {
		t.Fatal(err)
	}
	offs, missing := avOffsets(t, f)
	if missing > maxMissing {
		t.Errorf("%d flashes without a beep (at most %d)", missing, maxMissing)
	}
	if len(offs) < 4 {
		t.Fatalf("only %d flashes with a beep in the output", len(offs))
	}
	for i, o := range offs {
		if math.Abs(o) > 0.040 {
			t.Errorf("flash %d: the beep is %.0f ms off (more than one frame)", i, o*1000)
		}
	}
	t.Logf("A/V offsets of %d flashes (ms): %v", len(offs), msList(offs))
}

// TestHLSAudioRenditionWithFFmpeg: FFmpeg's HLS with the audio in its own
// rendition (EXT-X-MEDIA TYPE=AUDIO with a URI), served live as FFmpeg
// wrote it, plays through a channel with that audio: the viewer's output
// decodes without an error, has an audio stream, and every flash of the
// picture has its beep within one frame. With a restart of the packager in
// both renditions (a discontinuity, the timeline back to its start) the
// channel joins once and stays in sync. Needs FFmpeg.
func TestHLSAudioRenditionWithFFmpeg(t *testing.T) {
	clip := makeAVClip(t)
	t.Run("live", func(t *testing.T) {
		t.Parallel()
		u, vh, ah := serveAV(t, clip, clip.video, clip.audo)
		out, st := watch(t, []source.Spec{{URL: u}}, 9*time.Second)
		if st.Failures != 0 || st.Stalls != 0 || st.Joints != 0 {
			t.Fatalf("status %+v", st)
		}
		if ah.Hits("/live/index.m3u8") < 2 || vh.Hits("/live/index.m3u8") < 2 {
			t.Fatalf("playlist reloads: audio %d, video %d", ah.Hits("/live/index.m3u8"), vh.Hits("/live/index.m3u8"))
		}
		checkAV(t, out, 0)
	})
	t.Run("restart-in-both", func(t *testing.T) {
		t.Parallel()
		restart := func(segs []tstest.HLSSegment) []tstest.HLSSegment {
			out := append(append([]tstest.HLSSegment(nil), segs[:7]...), segs[:12]...)
			out[7].Disc = true
			return out
		}
		u, _, _ := serveAV(t, clip, restart(clip.video), restart(clip.audo))
		out, st := watch(t, []source.Spec{{URL: u}}, 9*time.Second)
		if st.Failures != 0 || st.Stalls != 0 || st.Joints != 1 {
			t.Fatalf("want one joint and no failure: %+v", st)
		}
		// the audio PES that overlaps the end of the old session's audio is
		// dropped at the joint (an audio-only rendition packs about 0.4 s in
		// one PES): one beep may be missing there
		checkAV(t, out, 1)
	})
}

func msList(v []float64) []int {
	out := make([]int, len(v))
	for i, x := range v {
		out[i] = int(math.Round(x * 1000))
	}
	return out
}

// countAudio counts the packets of the output's audio stream (the second
// elementary stream the normalizer writes).
func countAudio(out []byte) int {
	n := 0
	for i := 0; i+ts.PacketSize <= len(out); i += ts.PacketSize {
		if ts.PID(out[i:]) == norm.OutFirstPID+1 {
			n++
		}
	}
	return n
}
