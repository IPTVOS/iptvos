package ingest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// TestPinnedFFmpeg (#128): FFprobe and FFmpeg read a pinned source as
// descriptor 3 (no name, no extension): the usual containers are still
// recognised and remuxed. Needs FFmpeg installed (descriptors do not reach
// the Docker fallback).
func TestPinnedFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	r := ffxtest.Runner(t)
	dir := t.TempDir()
	var plan ffx.Plan
	for _, ext := range []string{".mkv", ".mp4", ".ts", ".avi"} {
		src := filepath.Join(dir, "src"+ext)
		ffxtest.Source(t, r, src, 2, 320, 240, "libx264", "aac")
		f, err := OpenBelow(dir, "src"+ext)
		if err != nil {
			t.Fatal(err)
		}
		ctx := ffx.WithInput(context.Background(), f)
		pr, err := (&FFmedia{R: r}).Probe(ctx, ffx.InputFD)
		if err != nil {
			t.Fatalf("%s: probe: %v", ext, err)
		}
		if _, ok := pr.Video(); !ok || pr.CheckFormat() != nil || pr.Duration < 1 {
			t.Fatalf("%s: probe %+v", ext, pr)
		}
		pl, err := ffx.Decide(pr, ffx.DefaultProfile)
		if err != nil {
			t.Fatal(err)
		}
		plan = pl
		dst := filepath.Join(dir, "out"+ext+".mp4")
		if err := (&FFmedia{R: r}).Conform(ctx, ffx.InputFD, pl, ffx.DefaultProfile, dst); err != nil {
			t.Fatalf("%s: conform: %v", ext, err)
		}
		f.Close()
		if st, err := os.Stat(dst); err != nil || st.Size() == 0 {
			t.Fatalf("%s: no output", ext)
		}
	}
	// a source in a format outside ffx.SourceFormats (its owner may rewrite
	// it after the probe, into a playlist for one) is not read: here a WAV
	// file, which FFprobe reads otherwise
	wav := filepath.Join(dir, "x.mkv")
	if err := r.FFmpegRun(context.Background(), "-f", "lavfi", "-i", "sine=duration=1", "-f", "wav", ffx.FileArg(wav)); err != nil {
		t.Fatal(err)
	}
	if pr, err := r.ProbeFile(context.Background(), wav); err != nil || pr.Format != "wav" {
		t.Fatalf("the WAV file: %v %q", err, pr.Format)
	}
	f, err := OpenBelow(dir, "x.mkv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ctx := ffx.WithInput(context.Background(), f)
	if pr, err := (&FFmedia{R: r}).Probe(ctx, ffx.InputFD); err == nil {
		t.Fatalf("a format outside the list probed: %q", pr.Format)
	}
	if err := (&FFmedia{R: r}).Conform(ctx, ffx.InputFD, plan, ffx.DefaultProfile, filepath.Join(dir, "x.mp4")); err == nil {
		t.Fatal("a format outside the list remuxed")
	}
}
