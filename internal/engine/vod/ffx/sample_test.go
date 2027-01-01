package ffx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDamageLines(t *testing.T) {
	if n, _ := damage("[h264 @ 0x1] reference picture missing during reorder\n[hevc @ 0x1] Could not find ref with POC 12\n"); n != 0 {
		t.Fatalf("an open GOP counts as damage: %d", n)
	}
	if n, first := damage("[h264 @ 0x1] Invalid NAL unit size (0 > 812).\n[h264 @ 0x1] missing picture in access unit with size 816\n"); n != 2 || first != "Invalid NAL unit size" {
		t.Fatalf("%d %q", n, first)
	}
}

// TestDamagedFFmpeg: whole films made by FFmpeg are in order, one with
// zeros written over its middle is not.
func TestDamagedFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	r := NewRunner(Config{}, nil)
	ctx, dir := context.Background(), t.TempDir()
	for name, args := range map[string][]string{
		"ipb.mp4":  {"-c:v", "libx264", "-preset", "ultrafast", "-bf", "3", "-g", "50"},
		"open.mp4": {"-c:v", "libx264", "-preset", "ultrafast", "-bf", "3", "-g", "50", "-x264-params", "open-gop=1"},
	} {
		p := filepath.Join(dir, name)
		all := append([]string{"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=60", "-f", "lavfi", "-i", "sine=duration=60"}, args...)
		if err := r.FFmpegRun(ctx, append(all, "-c:a", "aac", "-movflags", "+faststart", p)...); err != nil {
			t.Fatal(err)
		}
		if said, err := r.Damaged(ctx, p, 60); err != nil || said != "" {
			t.Errorf("%s: %q %v", name, said, err)
		}
		f, err := os.OpenFile(p, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		st, _ := f.Stat()
		f.WriteAt(make([]byte, st.Size()/3), st.Size()/3)
		f.Close()
		if said, err := r.Damaged(ctx, p, 60); err != nil || said == "" {
			t.Errorf("%s with a hole: nothing found (%v)", name, err)
		}
	}
}
