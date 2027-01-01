package ffx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func adts(rate, ch byte, size int) []byte {
	b := make([]byte, size)
	b[0], b[1], b[2] = 0xff, 0xf1, 1<<6|rate<<2|ch>>2
	b[3], b[4], b[5] = ch<<6|byte(size>>11), byte(size>>3), byte(size<<5)
	return b
}

func TestADTSHeaders(t *testing.T) {
	for _, x := range []struct {
		name   string
		parts  [][3]int // rate index, channel configuration, frames
		ch     int
		varies bool
	}{
		{"one layout", [][3]int{{3, 2, 500}}, 2, false},
		{"stereo, then 5.1", [][3]int{{3, 2, 100}, {3, 6, 500}}, 6, true},
		{"another sample rate", [][3]int{{4, 2, 100}, {3, 2, 500}}, 2, true},
		{"a few damaged headers", [][3]int{{3, 2, 500}, {3, 6, 3}, {3, 2, 500}}, 2, false},
	} {
		var all []byte
		for _, p := range x.parts {
			for i := range p[2] {
				all = append(all, adts(byte(p[0]), byte(p[1]), 200+i%50)...)
			}
		}
		var h adtsHeaders
		for len(all) > 0 { // in pieces that cut headers
			k := min(333, len(all))
			h.Write(all[:k])
			all = all[k:]
		}
		if ch, v := h.result(); ch != x.ch || v != x.varies {
			t.Errorf("%s: %d %v", x.name, ch, v)
		}
	}
}

// TestAACChangeFFmpeg: a transport stream that goes from stereo to 5.1 is
// encoded, and decodes without an error from start to end.
func TestAACChangeFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	r := NewRunner(Config{}, nil)
	ctx, dir := context.Background(), t.TempDir()
	part := func(name, ch, rate string) []byte {
		p := filepath.Join(dir, name)
		if err := r.FFmpegRun(ctx, "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=12", "-f", "lavfi", "-i", "sine=duration=12",
			"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", "-ac", ch, "-ar", rate, p); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	stereo, surround, cd := part("a.ts", "2", "48000"), part("b.ts", "6", "48000"), part("c.ts", "2", "44100")
	for _, x := range []struct {
		name   string
		b      []byte
		varies bool
	}{{"same", append(append([]byte{}, stereo...), stereo...), false}, {"layout", append(append([]byte{}, stereo...), surround...), true},
		{"rate", append(append([]byte{}, stereo...), cd...), true}} {
		src, dst := filepath.Join(dir, x.name+".ts"), filepath.Join(dir, x.name+".mp4")
		os.WriteFile(src, x.b, 0o640)
		p, err := r.ProbeSource(ctx, src)
		if err != nil {
			t.Fatal(err)
		}
		r.AACVaries(ctx, src, &p)
		pl, err := Decide(p, DefaultProfile)
		if err != nil || pl.Audio[0].Copy == x.varies || !pl.Video.Copy {
			t.Fatalf("%s: %+v %v", x.name, pl, err)
		}
		if err := r.FFmpegRun(ctx, pl.Args(src, dst, DefaultProfile)...); err != nil {
			t.Fatal(err)
		}
		said, err := r.errors(ctx, []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-i", dst, "-map", "0:a", "-f", "null", "-"})
		if err != nil || said != "" {
			t.Errorf("%s: %s %v", x.name, said, err)
		}
	}
}

// TestLengthFFmpeg: a film's length is that of its picture and sound, not
// of a subtitle long after them.
func TestLengthFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	r := NewRunner(Config{}, nil)
	ctx, dir := context.Background(), t.TempDir()
	srt := filepath.Join(dir, "s.srt")
	os.WriteFile(srt, []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n\n2\n00:02:30,000 --> 00:02:35,000\nLate\n"), 0o640)
	p := filepath.Join(dir, "f.mkv")
	if err := r.FFmpegRun(ctx, "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=12", "-f", "lavfi", "-i", "sine=duration=12", "-i", srt,
		"-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-c:s", "srt", p); err != nil {
		t.Fatal(err)
	}
	pr, err := r.ProbeSource(ctx, p)
	if err != nil || pr.Duration < 100 || pr.Length() < 11 || pr.Length() > 13 {
		t.Fatalf("duration %v, length %v, %v", pr.Duration, pr.Length(), err)
	}
}
