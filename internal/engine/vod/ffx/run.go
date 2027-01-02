// Package ffx runs FFmpeg and FFprobe for the VOD import and its variants,
// and decides from a probe whether a file is only remuxed or encoded once.
//
// FFmpeg is used only here, never on the live path. Every run is a child
// process in its own process group, with a lower priority (nice), an
// address-space limit (RLIMIT_AS, Linux) and a stop that sends SIGTERM to
// the group and SIGKILL 3 s later. How many runs go at once is bounded by
// Slots, which also puts variants ahead of imports.
package ffx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Config is the FFmpeg part of the VOD config.
type Config struct {
	FFmpeg     string `json:"ffmpeg,omitempty"`       // path; default "ffmpeg" from PATH
	FFprobe    string `json:"ffprobe,omitempty"`      // path; default "ffprobe" from PATH
	RlimitASMB int    `json:"rlimit_as_mb,omitempty"` // address-space limit per run (Linux); default 4096, -1 none
	Nice       int    `json:"nice,omitempty"`         // priority of the runs; default 10
}

// Runner starts FFmpeg and FFprobe.
type Runner struct {
	FFmpeg, FFprobe string
	RlimitAS        uint64        // bytes, 0: none
	Nice            int           // 0: unchanged
	Grace           time.Duration // SIGTERM → SIGKILL; default 3 s
	Log             *slog.Logger
}

// NewRunner applies the config's defaults.
func NewRunner(c Config, log *slog.Logger) *Runner {
	r := &Runner{FFmpeg: c.FFmpeg, FFprobe: c.FFprobe, Nice: c.Nice, Grace: 3 * time.Second, Log: log}
	if r.FFmpeg == "" {
		r.FFmpeg = "ffmpeg"
	}
	if r.FFprobe == "" {
		r.FFprobe = "ffprobe"
	}
	if r.Nice == 0 {
		r.Nice = 10
	}
	switch {
	case c.RlimitASMB == 0:
		r.RlimitAS = 4096 << 20
	case c.RlimitASMB > 0:
		r.RlimitAS = uint64(c.RlimitASMB) << 20
	}
	if r.Log == nil {
		r.Log = slog.Default()
	}
	return r
}

// Available reports whether both programs can be started.
func (r *Runner) Available() error {
	for _, p := range []string{r.FFmpeg, r.FFprobe} {
		if _, err := exec.LookPath(p); err != nil {
			return err
		}
	}
	return nil
}

// RunError is a run that ended with an error; Stderr holds the end of
// the program's error output.
type RunError struct {
	Program string
	Err     error
	Stderr  string
}

func (e *RunError) Error() string {
	if e.Stderr == "" {
		return fmt.Sprintf("%s: %v", e.Program, e.Err)
	}
	return fmt.Sprintf("%s: %v: %s", e.Program, e.Err, e.Stderr)
}

func (e *RunError) Unwrap() error { return e.Err }

// maxStdout bounds what a run may print (FFprobe's JSON).
const maxStdout = 16 << 20

// stderrTail is how much of the error output is kept.
const stderrTail = 2048

// Probe runs FFprobe with args and returns its output.
func (r *Runner) Probe(ctx context.Context, args ...string) ([]byte, error) {
	return r.run(ctx, r.FFprobe, args)
}

// FFmpegRun runs FFmpeg with args.
func (r *Runner) FFmpegRun(ctx context.Context, args ...string) error {
	_, err := r.run(ctx, r.FFmpeg, append([]string{"-hide_banner", "-nostdin", "-y", "-loglevel", "error"}, args...))
	return err
}

// FFmpegProgress runs FFmpeg with args and tells at how far into the output
// it is, about twice a second.
func (r *Runner) FFmpegProgress(ctx context.Context, at func(time.Duration), args ...string) error {
	var errb tailBuffer
	return r.stream(ctx, r.FFmpeg, append([]string{"-hide_banner", "-nostdin", "-y", "-loglevel", "error", "-nostats", "-progress", "pipe:1"}, args...),
		&progressWriter{at: at}, &errb)
}

// Filters tells whether FFmpeg has all of these filters.
func (r *Runner) Filters(ctx context.Context, names ...string) bool {
	out, err := r.run(ctx, r.FFmpeg, []string{"-hide_banner", "-loglevel", "error", "-filters"})
	if err != nil {
		return false
	}
	has := map[string]bool{}
	for _, l := range strings.Split(string(out), "\n") {
		if f := strings.Fields(l); len(f) >= 3 {
			has[f[1]] = true
		}
	}
	for _, n := range names {
		if !has[n] {
			return false
		}
	}
	return true
}

// progressWriter reads FFmpeg's -progress lines.
type progressWriter struct {
	at   func(time.Duration)
	rest []byte
}

func (w *progressWriter) Write(p []byte) (int, error) {
	w.rest = append(w.rest, p...)
	for {
		i := bytes.IndexByte(w.rest, '\n')
		if i < 0 {
			break
		}
		line := string(w.rest[:i])
		w.rest = w.rest[i+1:]
		if v, ok := strings.CutPrefix(line, "out_time_us="); ok {
			if us, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && us >= 0 {
				w.at(time.Duration(us) * time.Microsecond)
			}
		}
	}
	if len(w.rest) > 4096 { // no line is that long
		w.rest = w.rest[:0]
	}
	return len(p), nil
}

func (r *Runner) run(ctx context.Context, bin string, args []string) ([]byte, error) {
	var errb tailBuffer
	return r.runTo(ctx, bin, args, &errb)
}

// runTo is run with the end of the error output left in errb.
func (r *Runner) runTo(ctx context.Context, bin string, args []string, errb *tailBuffer) ([]byte, error) {
	var out limitedBuffer
	out.max = maxStdout
	err := r.stream(ctx, bin, args, &out, errb)
	var re *RunError
	switch {
	case err != nil && !errors.As(err, &re):
		return nil, err
	case err != nil:
		return out.Bytes(), err
	case out.over:
		return nil, &RunError{Program: bin, Err: errors.New("output too large")}
	}
	return out.Bytes(), nil
}

// stream runs a program with its output written to out.
func (r *Runner) stream(ctx context.Context, bin string, args []string, out io.Writer, errb *tailBuffer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd := exec.Command(bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // stopped as a group
	if f := inputOf(ctx); f != nil {
		cmd.ExtraFiles = []*os.File{f} // descriptor 3: InputFD
	}
	cmd.Stdout, cmd.Stderr = out, errb
	if err := cmd.Start(); err != nil {
		return &RunError{Program: bin, Err: err}
	}
	pid := cmd.Process.Pid
	// right after the start, before the program has opened its input or
	// started its threads (see limits_*.go)
	if err := limit(pid, r.RlimitAS, r.Nice); err != nil {
		r.Log.Warn("ffx: limits not applied", "program", bin, "err", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		grace := r.Grace
		if grace <= 0 {
			grace = 3 * time.Second
		}
		t := time.NewTimer(grace)
		select {
		case err = <-done:
			t.Stop()
		case <-t.C:
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			err = <-done
		}
		_ = syscall.Kill(-pid, syscall.SIGKILL) // anything the program left in its group
		return ctx.Err()
	}
	if err != nil {
		return &RunError{Program: bin, Err: err, Stderr: strings.TrimSpace(errb.String())}
	}
	return nil
}

type limitedBuffer struct {
	bytes.Buffer
	max  int
	over bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.max {
		b.over = true
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

// tailBuffer keeps the last stderrTail bytes.
type tailBuffer struct{ b []byte }

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > stderrTail {
		t.b = append(t.b[:0], t.b[len(t.b)-stderrTail:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.b) }

var _ io.Writer = (*tailBuffer)(nil)

// Limit applies an address-space limit (bytes, 0: none; Linux only) and a
// priority (0: unchanged) to a process just started; the live FFmpeg
// sources (internal/engine/ffsrc) use it too.
func Limit(pid int, as uint64, nice int) error { return limit(pid, as, nice) }
