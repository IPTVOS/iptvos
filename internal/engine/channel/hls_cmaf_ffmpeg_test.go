package channel

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

const clipSecs = 20

// flashClip makes HLS of a picture that flashes white for one frame and
// beeps at every whole second (as makeAVClip): fMP4 segments of one second.
// video and audio pick the tracks; extra are codec and muxer arguments. It
// cuts FFmpeg's fragmented MP4 at its fragments: some releases of FFmpeg's
// HLS muxer leave out the audio's edit list, and the clip itself is then
// out of sync (hlsMuxerClip).
func flashClip(t *testing.T, video, audio bool, extra ...string) []tstest.HLSSegment {
	t.Helper()
	f := filepath.Join(t.TempDir(), "clip.mp4")
	if !slices.Contains(extra, "-movflags") {
		extra = append(slices.Clone(extra), "-movflags", "+frag_keyframe+empty_moov+default_base_moof+delay_moov")
	}
	if !video {
		extra = append(slices.Clone(extra), "-frag_duration", "1000000")
	}
	flashRun(t, video, audio, append(slices.Clone(extra), "-f", "mp4", f)...)
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	var segs []tstest.HLSSegment
	var init []byte
	for len(b) >= 8 {
		n := int(binary.BigEndian.Uint32(b))
		if n < 8 || n > len(b) {
			t.Fatalf("FFmpeg's MP4: a box of %d bytes", n)
		}
		box := b[:n]
		b = b[n:]
		switch typ := string(box[4:8]); {
		case typ == "moof":
			segs = append(segs, tstest.HLSSegment{Data: box, Dur: 1})
		case typ == "mfra" || typ == "sidx":
		case segs == nil:
			init = append(init, box...)
		default:
			s := &segs[len(segs)-1]
			s.Data = append(bytes.Clone(s.Data), box...)
		}
	}
	for i := range segs {
		segs[i].Init = init
	}
	if len(segs) < clipSecs-1 || len(segs) > clipSecs+1 {
		t.Fatalf("FFmpeg's MP4 has %d fragments", len(segs))
	}
	return segs
}

// hlsMuxerClip is the clip as FFmpeg's HLS muxer writes fMP4.
func hlsMuxerClip(t *testing.T, extra ...string) []tstest.HLSSegment {
	t.Helper()
	dir := t.TempDir()
	flashRun(t, true, true, append(slices.Clone(extra), "-f", "hls", "-hls_time", "1", "-hls_list_size", "0", "-hls_playlist_type", "vod", "-hls_segment_type", "fmp4",
		"-hls_segment_filename", filepath.Join(dir, "s%d.m4s"), filepath.Join(dir, "index.m3u8"))...)
	segs, err := tstest.LoadHLS(filepath.Join(dir, "index.m3u8"))
	if err != nil || len(segs) < clipSecs-1 || segs[0].Init == nil {
		t.Fatalf("FFmpeg's fMP4 playlist: %d segments, %v", len(segs), err)
	}
	return segs
}

func flashRun(t *testing.T, video, audio bool, extra ...string) {
	t.Helper()
	d := fmt.Sprint(clipSecs)
	args := []string{
		"-f", "lavfi", "-i", "color=c=black:s=320x180:r=25:d=" + d + ",drawbox=x=0:y=0:w=iw:h=ih:color=white:t=fill:enable='lt(mod(t,1),0.04)'",
		"-f", "lavfi", "-i", "aevalsrc=exprs='if(lt(mod(t,1),0.1),sin(2*PI*1000*t),0)':s=48000:d=" + d}
	if video {
		args = append(args, "-map", "0:v", "-pix_fmt", "yuv420p")
	}
	if audio {
		args = append(args, "-map", "1:a")
	}
	args = append(args, extra...)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := ffxtest.Runner(t).FFmpegRun(ctx, args...); err != nil {
		t.Fatalf("making fMP4 with FFmpeg: %v", err)
	}
}

var (
	flashH264 = []string{"-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-keyint_min", "25", "-sc_threshold", "0", "-bf", "2"}
	flashAAC  = []string{"-c:a", "aac", "-b:a", "96k"}
)

func joinArgs(parts ...[]string) (all []string) {
	for _, p := range parts {
		all = append(all, p...)
	}
	return all
}

// serveRenditions serves video and audio segments live as the two
// renditions of a master playlist.
func serveRenditions(t *testing.T, video, audio []tstest.HLSSegment) string {
	t.Helper()
	start := time.Now()
	mux := http.NewServeMux()
	for name, segs := range map[string][]tstest.HLSSegment{"v": video, "a": audio} {
		mux.Handle("/"+name+"/", http.StripPrefix("/"+name, renditionHandler(&tstest.HLS{Segs: segs, Initial: 4, Window: 5, Target: 1, Start: start})))
	}
	mux.HandleFunc("/master.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",NAME=\"x\",DEFAULT=YES,LANGUAGE=\"eng\",URI=\"a/index.m3u8\"\n" +
			"#EXT-X-STREAM-INF:BANDWIDTH=1000000,AUDIO=\"a\"\nv/index.m3u8\n"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/master.m3u8"
}

// restarted is a packager's restart after n segments: a discontinuity, the
// timeline back to its start.
func restarted(segs []tstest.HLSSegment, n int) []tstest.HLSSegment {
	out := append(append([]tstest.HLSSegment(nil), segs[:n]...), segs...)
	out[n].Disc = true
	return out
}

// play watches a source and checks it: joints, no failure, a decodable
// output with sound in sync.
func play(t *testing.T, url string, joints uint64) {
	t.Helper()
	out, st := watch(t, []source.Spec{{URL: url}}, 8*time.Second)
	if st.Failures != 0 || st.Stalls != 0 || uint64(st.Joints) != joints {
		t.Fatalf("want %d joints and no failure: %+v", joints, st)
	}
	checkAV(t, out, int(joints))
}

// TestHLSCMAFWithFFmpeg reads fMP4 HLS that FFmpeg made through a channel:
// every viewer output decodes with -xerror and every flash has its beep
// within one frame. Needs FFmpeg.
func TestHLSCMAFWithFFmpeg(t *testing.T) {
	muxed := flashClip(t, true, true, joinArgs(flashH264, flashAAC)...)
	videoOnly := flashClip(t, true, false, flashH264...)
	audioOnly := flashClip(t, false, true, flashAAC...)
	t.Run("muxed", func(t *testing.T) {
		t.Parallel()
		play(t, live(t, &tstest.HLS{Segs: muxed, Initial: 4}), 0)
	})
	t.Run("hls-muxer", func(t *testing.T) { // decodable; the sync is the muxer's
		t.Parallel()
		segs := hlsMuxerClip(t, joinArgs(flashH264, flashAAC)...)
		out, st := watch(t, []source.Spec{{URL: live(t, &tstest.HLS{Segs: segs, Initial: 4})}}, 6*time.Second)
		if st.Failures != 0 || st.Joints != 0 || countAudio(out) < 100 {
			t.Fatalf("status %+v, %d audio packets", st, countAudio(out))
		}
		decodeClean(t, out)
	})
	t.Run("negative-offsets", func(t *testing.T) {
		segs := flashClip(t, true, true, joinArgs(flashH264, flashAAC, []string{"-movflags", "+frag_keyframe+empty_moov+default_base_moof+delay_moov+negative_cts_offsets"})...)
		if !signedOffsets(segs[0].Data) {
			t.Fatal("no negative composition offsets in the clip")
		}
		t.Parallel()
		play(t, live(t, &tstest.HLS{Segs: segs, Initial: 4}), 0)
	})
	t.Run("aes-128", func(t *testing.T) {
		t.Parallel()
		play(t, live(t, &tstest.HLS{Segs: muxed, Initial: 4, Key: bytes.Repeat([]byte{0x5A}, 16)}), 0)
	})
	t.Run("discontinuity", func(t *testing.T) {
		t.Parallel()
		// and another initialization section after it
		other := flashClip(t, true, true, joinArgs([]string{"-c:v", "libx264", "-preset", "veryfast", "-g", "25", "-keyint_min", "25", "-sc_threshold", "0", "-vf", "scale=480:270"}, flashAAC)...)
		segs := append(append([]tstest.HLSSegment(nil), muxed[:7]...), other...)
		segs[7].Disc = true
		play(t, live(t, &tstest.HLS{Segs: segs, Initial: 4}), 1)
	})
	t.Run("audio-rendition", func(t *testing.T) {
		t.Parallel()
		play(t, serveRenditions(t, videoOnly, audioOnly), 0)
	})
	t.Run("audio-rendition-restart", func(t *testing.T) {
		t.Parallel()
		play(t, serveRenditions(t, restarted(videoOnly, 7), restarted(audioOnly, 7)), 1)
	})
	t.Run("epoch-times", func(t *testing.T) { // live packagers count from 1970
		t.Parallel()
		play(t, serveRenditions(t, shiftTfdt(t, videoOnly), shiftTfdt(t, audioOnly)), 0)
	})
	t.Run("packed-aac-rendition", func(t *testing.T) {
		t.Parallel()
		play(t, serveRenditions(t, videoOnly, packedAAC(t, 0)), 0)
	})
	t.Run("packed-aac-without-timestamp", func(t *testing.T) {
		t.Parallel()
		segs := packedAAC(t, 0)
		for i := range segs {
			segs[i].Data = segs[i].Data[73:] // the ID3 tag
		}
		play(t, serveRenditions(t, videoOnly, segs), 0)
	})
	t.Run("ac3", func(t *testing.T) {
		t.Parallel()
		play(t, live(t, &tstest.HLS{Segs: flashClip(t, true, true, joinArgs(flashH264, []string{"-c:a", "ac3", "-b:a", "192k"})...), Initial: 4}), 0)
	})
	t.Run("eac3", func(t *testing.T) {
		t.Parallel()
		play(t, live(t, &tstest.HLS{Segs: flashClip(t, true, true, joinArgs(flashH264, []string{"-c:a", "eac3", "-b:a", "192k"})...), Initial: 4}), 0)
	})
	t.Run("mp3", func(t *testing.T) {
		t.Parallel()
		play(t, live(t, &tstest.HLS{Segs: flashClip(t, true, true, joinArgs(flashH264, []string{"-c:a", "libmp3lame", "-b:a", "128k"})...), Initial: 4}), 0)
	})
}

// TestHLSHEVCWithFFmpeg: HEVC in fMP4, with the parameter sets in the
// initialization section (hvc1) and in the samples too (hev1).
func TestHLSHEVCWithFFmpeg(t *testing.T) {
	for _, tag := range []string{"hvc1", "hev1"} {
		segs := flashClip(t, true, true, joinArgs([]string{"-c:v", "libx265", "-preset", "ultrafast", "-tag:v", tag,
			"-x265-params", "keyint=25:min-keyint=25:scenecut=0:bframes=2:log-level=error"}, flashAAC)...)
		t.Run(tag, func(t *testing.T) {
			t.Parallel()
			c := Start(context.Background(), Config{ID: "hevc", Sources: []source.Spec{{URL: live(t, &tstest.HLS{Segs: segs, Initial: 4})}}}, hlsTiming(), source.NewReader(), nil)
			defer c.Stop()
			r, release, err := c.Attach(context.Background(), 10*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			out := readFor(t, r, 8*time.Second)
			if _, err := tstest.Check(out, norm.OutFirstPID, 0x24); err != nil {
				t.Fatalf("output: %v", err)
			}
			if st := c.Status(); st.Failures != 0 || st.Joints != 0 || st.Keyframes < 8 {
				t.Fatalf("status %+v", st)
			}
			checkAV(t, out, 0)
		})
	}
}

// TestHLSPackedAACOnlyWithFFmpeg: packed AAC as the only track, a radio
// station's HLS, over a discontinuity.
func TestHLSPackedAACOnlyWithFFmpeg(t *testing.T) {
	t.Parallel()
	segs := restarted(packedAAC(t, 7*ts.ClockHz), 7)
	c := Start(context.Background(), Config{ID: "radio", Sources: []source.Spec{{URL: live(t, &tstest.HLS{Segs: segs, Initial: 4})}}}, hlsTiming(), source.NewReader(), nil)
	defer c.Stop()
	r, release, err := c.Attach(context.Background(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	out := readFor(t, r, 8*time.Second)
	if _, err := tstest.Check(out, norm.OutFirstPID, 0x0F); err != nil {
		t.Fatalf("output: %v", err)
	}
	if st := c.Status(); st.Failures != 0 || st.Joints != 1 {
		t.Fatalf("status %+v", st)
	}
	decodeClean(t, out)
	first, last, n := int64(0), int64(0), 0
	for i := 0; i+ts.PacketSize <= len(out); i += ts.PacketSize {
		if p := out[i : i+ts.PacketSize]; ts.PID(p) == norm.OutFirstPID && ts.PUSI(p) {
			if pts, _, ok := ts.PESTimes(p); ok {
				if n++; n == 1 {
					first = pts
				}
				last = pts
			}
		}
	}
	if d := float64(ts.Diff(last, first)) / ts.ClockHz; d < 7 || math.Abs(float64(n-1)*1024/48000-d) > 0.15 {
		t.Fatalf("%d frames over %.2f s", n, d)
	}
}

// packedAAC is the flash clip's sound as packed audio: ADTS frames in
// segments of about a second, each after an ID3 tag with the time of its
// first frame, base later than the clip's.
func packedAAC(t *testing.T, base int64) []tstest.HLSSegment {
	t.Helper()
	f := filepath.Join(t.TempDir(), "a.aac")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := ffxtest.Runner(t).FFmpegRun(ctx, "-f", "lavfi", "-i", fmt.Sprintf("aevalsrc=exprs='if(lt(mod(t,1),0.1),sin(2*PI*1000*t),0)':s=48000:d=%d", clipSecs),
		"-c:a", "aac", "-b:a", "96k", "-f", "adts", f); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	var segs []tstest.HLSSegment
	frame, start := 0, 0
	var cur []byte
	end := func() {
		// the encoder's 1024 samples of priming come before time 0
		at := (base + int64(start-1)*1920) & ts.TimeMask
		priv := append([]byte("com.apple.streaming.transportStreamTimestamp\x00"), binary.BigEndian.AppendUint64(nil, uint64(at))...)
		tag := append([]byte("PRIV\x00\x00\x00"), byte(len(priv)), 0, 0)
		tag = append(tag, priv...)
		id3 := append([]byte("ID3\x04\x00\x00\x00\x00\x00"), byte(len(tag)))
		segs = append(segs, tstest.HLSSegment{Data: append(append(id3, tag...), cur...), Dur: float64(frame-start) * 1024 / 48000})
		start, cur = frame, nil
	}
	for len(b) >= 7 {
		n := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5]>>5)
		if n < 7 || n > len(b) {
			t.Fatalf("frame %d: %d bytes", frame, n)
		}
		cur = append(cur, b[:n]...)
		b = b[n:]
		if frame++; frame*1024 >= (len(segs)+1)*48000 {
			end()
		}
	}
	return segs
}

// walk calls f with the body of every box of a type in an MP4 file.
func walk(b []byte, typ string, f func([]byte)) {
	for len(b) >= 8 {
		n := int(binary.BigEndian.Uint32(b))
		if n < 8 || n > len(b) {
			return
		}
		switch ty := string(b[4:8]); ty {
		case typ:
			f(b[8:n])
		case "moof", "traf":
			walk(b[8:n], typ, f)
		}
		b = b[n:]
	}
}

func signedOffsets(seg []byte) (yes bool) {
	walk(seg, "trun", func(b []byte) { yes = yes || b[0] == 1 && b[2]&0x08 != 0 })
	return yes
}

// shiftTfdt moves a clip's decode times to 2026 (seconds since 1970).
func shiftTfdt(t *testing.T, segs []tstest.HLSSegment) []tstest.HLSSegment {
	t.Helper()
	scale := uint64(0)
	if i := bytes.Index(segs[0].Init, []byte("mdhd")); i > 0 {
		scale = uint64(binary.BigEndian.Uint32(segs[0].Init[i+16:]))
	}
	out := append([]tstest.HLSSegment(nil), segs...)
	for i := range out {
		out[i].Data = bytes.Clone(out[i].Data)
		n := 0
		walk(out[i].Data, "tfdt", func(b []byte) {
			if b[0] == 1 {
				binary.BigEndian.PutUint64(b[4:], binary.BigEndian.Uint64(b[4:])+1_780_000_000*scale)
				n++
			}
		})
		if n == 0 || scale == 0 {
			t.Fatal("no 64-bit tfdt to move")
		}
	}
	return out
}
