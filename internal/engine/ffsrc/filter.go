package ffsrc

import (
	"io"
	"time"
)

// Filter is an FFmpeg that reads MPEG-TS on its stdin and writes MPEG-TS on
// its stdout: the visible fingerprint's encode (#108). It runs under the
// same rules as a source's FFmpeg: its own process group, the address-space
// limit, a pid file for Collect, SIGTERM then SIGKILL after the grace time,
// counted in Procs and stopped by StopAll.
type Filter struct{ p *proc }

// StartFilter starts FFmpeg with args (they must read pipe:0 and write
// pipe:1).
func (r *Runner) StartFilter(args []string) (*Filter, error) {
	p, err := r.startIO(args, true)
	if err != nil {
		return nil, err
	}
	return &Filter{p: p}, nil
}

// In is FFmpeg's stdin; closing it ends FFmpeg's input.
func (f *Filter) In() io.WriteCloser { return f.p.in }

// Out is FFmpeg's stdout; it ends (EOF) when FFmpeg is gone.
func (f *Filter) Out() io.Reader { return f.p.out }

// Done is closed when FFmpeg has ended.
func (f *Filter) Done() <-chan struct{} { return f.p.done }

// Stop ends FFmpeg (SIGTERM, SIGKILL after the grace time) and waits.
func (f *Filter) Stop() { f.p.stop() }

// Wait waits up to d for FFmpeg to end by itself; false: it still runs.
func (f *Filter) Wait(d time.Duration) bool { return f.p.wait(d) != errNotEnded }

// Err is the last line of FFmpeg's error output.
func (f *Filter) Err() string { return f.p.stderr.String() }

// Pid is FFmpeg's process id.
func (f *Filter) Pid() int { return f.p.cmd.Process.Pid }
