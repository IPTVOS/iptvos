package ffsrc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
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
	p, err := r.startIO(args, true, 0, r.RlimitAS)
	if err != nil {
		return nil, err
	}
	return &Filter{p: p}, nil
}

// ErrVariantLimit: a card's variant does not fit into the server's limits now.
var ErrVariantLimit = errors.New("ffmpeg: the limit of the conversions is reached")

// StartVariant is StartFilter for a card's variant of a channel, whose picture
// has that codec ("h264", "hevc"), height and frame rate. It counts against
// the server's limits of conversions (ErrVariantLimit) and is the first to go
// when they are passed; serving viewers and reading sources go first on a busy
// server.
func (r *Runner) StartVariant(channel, codec string, height int, fps float64, args []string) (*Filter, error) {
	j := &conv{channel: channel}
	if !r.admitVariant(j, Profile{Codec: codec, Height: height, FPS: int(fps + 0.5)}) {
		return nil, ErrVariantLimit
	}
	p, err := r.startIO(args, true, transcodeNice, r.transcodeAS())
	if err != nil {
		r.leave(j)
		return nil, err
	}
	p.hard = true // what it still holds when it is stopped is of no use
	r.runs(j, p.cmd.Process.Pid, p.stop)
	go func() {
		<-p.done
		r.leave(j)
	}()
	return &Filter{p: p}, nil
}

// CPU is the processor time FFmpeg used, once it has ended (0 before).
func (f *Filter) CPU() time.Duration {
	select {
	case <-f.p.done:
	default:
		return 0
	}
	if st := f.p.cmd.ProcessState; st != nil {
		return st.UserTime() + st.SystemTime()
	}
	return 0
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

// Failed is how FFmpeg ended once Done is closed; nil: as it should.
func (f *Filter) Failed() error { return f.p.err }

// Pid is FFmpeg's process id.
func (f *Filter) Pid() int { return f.p.cmd.Process.Pid }

// Convert runs FFmpeg once over in (args read pipe:0 and write pipe:1) at a
// low priority and returns its output, at most max bytes. It runs under the
// same rules as a Filter, in less memory (convertMem), and is stopped when ctx
// ends. Should the server run out of memory, it goes before anything else.
func (r *Runner) Convert(ctx context.Context, args []string, in []byte, max int) ([]byte, error) {
	as := r.RlimitAS
	if as > convertMem {
		as = convertMem
	}
	return r.once(ctx, args, in, max, as)
}

// Film is Convert for args that encode a short film: an encoder's threads need
// the memory of a transcode (with less, x265 waits for ever).
func (r *Runner) Film(ctx context.Context, args []string, max int) ([]byte, error) {
	return r.once(ctx, args, nil, max, r.transcodeAS())
}

func (r *Runner) once(ctx context.Context, args []string, in []byte, max int, as uint64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := r.startIO(args, true, lowPriority, as)
	if err != nil {
		return nil, err
	}
	ffx.FirstToGo(p.cmd.Process.Pid)
	stopped := context.AfterFunc(ctx, p.stop)
	defer p.stop()
	defer stopped()
	go func() {
		_, _ = p.in.Write(in) // FFmpeg may have enough before the end
		p.in.Close()
	}()
	out, err := io.ReadAll(io.LimitReader(p.out, int64(max)+1))
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, err
	case len(out) > max:
		return nil, fmt.Errorf("more than %d bytes", max)
	}
	select {
	case <-p.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if p.err != nil {
		if s := p.stderr.String(); s != "" {
			return nil, errors.New(s)
		}
		return nil, p.err
	}
	return out, nil
}

// lowPriority is the nice value of a Convert: everything else on the server
// goes first.
const lowPriority = 19

// convertMem is the address space of a Convert: a 4K HEVC frame takes less than
// 512 MB, a stream made to fill the memory gets no more than this.
const convertMem = 768 << 20
