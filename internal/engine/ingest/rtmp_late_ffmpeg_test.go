package ingest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// What FFmpeg encoded, sent like an encoder whose picture (or sound) starts
// after three seconds: the first session ends when it joins, the next one
// gets both, and FFmpeg decodes what came out without a complaint.
func TestRealLateTrack(t *testing.T) {
	needFFmpeg(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "in.flv")
	if out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=25", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", "8", "-c:v", "libx264", "-preset", "ultrafast", "-bf", "2", "-g", "50", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "96k", file).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	flv, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for late, name := range map[uint8]string{9: "picture", 8: "sound"} {
		t.Run(name, func(t *testing.T) {
			s := testServer(t, rtmpEntry())
			k := rtmpDial(t, s.Addr(RTMP))
			if code := k.publish("live", testKey); code != "NetStream.Publish.Start" {
				t.Fatal(code)
			}
			_ = k.c.SetDeadline(time.Now().Add(time.Minute))
			go func() {
				start := time.Now()
				var config []byte
				for b := flv[13:]; len(b) > 15; { // the file's header and the first tag's "size before"
					typ, n := b[0], int(b[1])<<16|int(b[2])<<8|int(b[3])
					ms := uint32(b[7])<<24 | uint32(b[4])<<16 | uint32(b[5])<<8 | uint32(b[6])
					data := b[11 : 11+n]
					b = b[11+n+4:]
					if typ != 8 && typ != 9 {
						continue
					}
					if d := time.Duration(ms)*time.Millisecond - time.Since(start); d > 0 {
						time.Sleep(d)
					}
					if typ == late {
						if ms < 3000 {
							if data[1] == 0 {
								config = data
							}
							continue
						}
						if config != nil {
							_, _ = k.c.Write(chunked(0, typ-4, 128, typ, 1, ms, config))
							config = nil
						}
					}
					_, _ = k.c.Write(chunked(0, typ-4, 128, typ, 1, ms, data))
				}
			}()
			waitFor(t, "the encoder", func() bool { return stateOf(s, "c1").Receiving })
			session := func(d time.Duration) ([]byte, error) {
				ctx, cancel := context.WithTimeout(context.Background(), d)
				defer cancel()
				var out []byte
				err := s.Run(ctx, "c1", func() time.Duration { return 2500 * time.Millisecond }, func(b []byte) { out = append(out, b...); source.PutBatch(b) })
				return out, err
			}
			one, err := session(8 * time.Second)
			if r := probe.Probe(one); source.KindOf(err) != source.KindTransient || (r.Video != nil) == (late == 9) || (len(r.Audio) == 1) == (late == 8) {
				t.Fatalf("before the %s: %v, %+v", name, err, r)
			}
			two, _ := session(3 * time.Second)
			if r := probe.Probe(two); r.Video == nil || len(r.Audio) != 1 {
				t.Fatalf("with the %s: %d bytes, %+v", name, len(two), r)
			}
			ts := filepath.Join(dir, name+".ts")
			if err := os.WriteFile(ts, two, 0o600); err != nil {
				t.Fatal(err)
			}
			for _, m := range []string{"0:v:0", "0:a:0"} {
				out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-i", ts, "-map", m, "-f", "framecrc", "-").Output()
				if n := strings.Count(string(out), "\n0,"); err != nil || n < 40 {
					t.Errorf("with the %s: %d frames of %s decoded, %v", name, n, m, err)
				}
			}
			if out, _ := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-i", ts, "-f", "null", "-").CombinedOutput(); len(out) > 0 {
				times, _ := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "packet=pts,dts,flags", "-of", "csv=p=0", "-read_intervals", "%+#12", ts).Output()
				t.Errorf("with the %s FFmpeg complains: %s\nthe first pictures (pts, dts): %s", name, out, strings.Join(strings.Fields(string(times)), " "))
			}
		})
	}
}
