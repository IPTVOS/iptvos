// Package ffxtest finds FFmpeg for tests: the programs on PATH, else the
// Docker image linuxserver/ffmpeg:latest through small wrapper scripts that
// mount the system temporary directory. Tests that need FFmpeg skip when
// neither is there (IPTV_FFX_DOCKER=0 turns the Docker fallback off).
package ffxtest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
)

// Image is the Docker image used when FFmpeg is not installed.
const Image = "linuxserver/ffmpeg:latest"

var (
	once    sync.Once
	ffmpeg  string
	ffprobe string
	whyNot  string
)

func find() {
	if a, err := exec.LookPath("ffmpeg"); err == nil {
		if b, err := exec.LookPath("ffprobe"); err == nil {
			ffmpeg, ffprobe = a, b
			return
		}
	}
	if os.Getenv("IPTV_FFX_DOCKER") == "0" {
		whyNot = "ffmpeg not installed"
		return
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		whyNot = "ffmpeg not installed and no docker"
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, docker, "image", "inspect", Image).Run(); err != nil {
		whyNot = "ffmpeg not installed and no local " + Image
		return
	}
	dir, err := os.MkdirTemp("", "ffxtest-bin-")
	if err != nil {
		whyNot = err.Error()
		return
	}
	tmp, _ := filepath.EvalSymlinks(os.TempDir())
	mounts := " -v " + strconv.Quote(tmp+":"+tmp)
	if alias := filepath.Clean(os.TempDir()); alias != tmp { // macOS: /var → /private/var
		mounts += " -v " + strconv.Quote(tmp+":"+alias)
	}
	for _, prog := range []string{"ffmpeg", "ffprobe"} {
		script := "#!/bin/sh\nexec " + strconv.Quote(docker) + " run --rm -i --log-driver none" + mounts +
			" --entrypoint " + prog + " " + Image + " \"$@\"\n"
		if err := os.WriteFile(filepath.Join(dir, prog), []byte(script), 0o755); err != nil {
			whyNot = err.Error()
			return
		}
	}
	ffmpeg, ffprobe = filepath.Join(dir, "ffmpeg"), filepath.Join(dir, "ffprobe")
}

// Runner returns a runner for tests, or skips the test.
func Runner(t testing.TB) *ffx.Runner {
	t.Helper()
	once.Do(find)
	if ffmpeg == "" {
		t.Skip(whyNot)
	}
	r := ffx.NewRunner(ffx.Config{FFmpeg: ffmpeg, FFprobe: ffprobe, RlimitASMB: -1}, nil)
	return r
}

// Source writes a test file made with FFmpeg's testsrc2 (and a sine tone
// unless codecA is empty) to path: seconds long, w×h, the given codecs and
// container (by extension). Extra arguments go before the output.
func Source(t testing.TB, r *ffx.Runner, path string, seconds, w, h int, codecV, codecA string, extra ...string) {
	t.Helper()
	args := []string{"-f", "lavfi", "-i", "testsrc2=size=" + strconv.Itoa(w) + "x" + strconv.Itoa(h) + ":rate=25:duration=" + strconv.Itoa(seconds)}
	if codecA != "" {
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration="+strconv.Itoa(seconds))
	}
	args = append(args, "-c:v", codecV, "-g", "50")
	if codecV == "libx264" || codecV == "libx265" {
		args = append(args, "-preset", "ultrafast", "-pix_fmt", "yuv420p")
	}
	if codecA != "" {
		args = append(args, "-c:a", codecA)
	}
	args = append(args, extra...)
	args = append(args, ffx.FileArg(path))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := r.FFmpegRun(ctx, args...); err != nil {
		t.Fatalf("making %s: %v", path, err)
	}
}
