package ffsrc

import (
	"context"
	"errors"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// pacer releases MPEG-TS at the speed of its PCR (a file, or a file over
// HTTP, comes out of FFmpeg as fast as it can be read). Its clock runs on
// across files: next() places the following file's first PCR right after
// the last one, so the output keeps real time at every joint.
type pacer struct {
	lead    time.Duration
	base    time.Time // wall time of pcr0
	pcr0    int64
	lastPCR int64
	have    bool // pcr0 is set for the current file
	sleep   func(ctx context.Context, d time.Duration) bool
	until   func() time.Time // the file ends then (nil, or the zero time: at its own end)
}

// ends cuts b where the file's time is over: what is left ends before a
// picture begins, so nothing in it is half. false: the time is not over.
func (p *pacer) ends(b []byte) ([]byte, bool) {
	if p.until == nil {
		return b, false
	}
	at := p.until()
	if at.IsZero() || p.due().Before(at) {
		return b, false
	}
	for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
		if k := b[i : i+ts.PacketSize]; ts.PID(k) == firstPID && ts.PUSI(k) {
			return b[:i], true
		}
	}
	return b, false
}

// firstPID is where FFmpeg puts the first stream of an MPEG-TS: the picture.
const firstPID = 0x100

// guard is the step from a file's last PCR to the next file's first one;
// the normalizer puts the next file 40 ms after the last timestamp too.
const guard = 40 * time.Millisecond

func ticksToDur(t int64) time.Duration { return time.Duration(t) * time.Second / ts.ClockHz }

// wait blocks until the batch is due (less the lead). false: ctx ended.
func (p *pacer) wait(ctx context.Context, b []byte) bool {
	first, last := int64(-1), int64(-1)
	for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
		if pcr, ok := ts.PCR(b[i : i+ts.PacketSize]); ok {
			if first < 0 {
				first = pcr
			}
			last = pcr
		}
	}
	if first < 0 {
		return true
	}
	now := time.Now()
	if !p.have {
		p.have, p.pcr0 = true, first
		if p.base.IsZero() {
			p.base = now
		}
	}
	due := p.base.Add(ticksToDur(ts.Diff(first, p.pcr0)))
	switch {
	case due.Sub(now) > 10*time.Second || now.Sub(due) > 5*time.Second:
		// a jump of the file's clock, or far behind: start the clock again here
		p.base, p.pcr0, due = now, first, now
	case due.Sub(now) > p.lead:
		if !p.sleep(ctx, due.Sub(now)-p.lead) {
			return false
		}
	}
	p.lastPCR = last
	return true
}

// next: the following data is another file.
func (p *pacer) next() {
	if p.have {
		p.base = p.base.Add(ticksToDur(ts.Diff(p.lastPCR, p.pcr0)) + guard)
		p.have = false
	}
}

// due is when the next file's first packet belongs in the output.
func (p *pacer) due() time.Time {
	at, now := p.base, time.Now()
	if p.have {
		at = at.Add(ticksToDur(ts.Diff(p.lastPCR, p.pcr0)) + guard)
	}
	if now.Sub(at) > 5*time.Second { // nothing sent yet, or so far behind that the clock starts again (wait)
		return now
	}
	return at
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// outcome is how one FFmpeg run ended.
type outcome struct {
	data    bool  // it sent packets
	stalled bool  // no output for the stall time: it was stopped
	stopped bool  // ctx ended
	exitErr error // the process's error (nil: exit status 0)
}

const batchPackets = 64

// pump hands p's output to sink in aligned batches until it ends; pace
// may be nil (live input). first is called before the first batch. Before
// the first output FFmpeg has startWait (connecting and probing the input
// take a while), after it the stall time.
func pump(ctx context.Context, p *proc, stall func() time.Duration, startWait time.Duration, pace *pacer, first func(), sink func([]byte)) outcome {
	rctx, rcancel := context.WithCancel(ctx)
	defer rcancel()
	defer p.out.Close() // also when FFmpeg ended on its own (stop closes it too) // the reader goroutine ends (a batch it still queued is left to the collector)
	type chunk struct {
		b   []byte
		err error
	}
	ch := make(chan chunk, 4)
	go func() { // reads the pipe; blocks while the pacer waits (FFmpeg then waits on the pipe)
		buf := make([]byte, 64*1024)
		have := 0
		var al ts.Aligner // FFmpeg writes whole packets: nothing is counted
		for {
			n, err := p.out.Read(buf[have:])
			have += n
			data, used := al.Align(buf[:have])
			for len(data) > 0 {
				k := min(len(data)/ts.PacketSize, batchPackets)
				b := append(source.GetBatch(batchPackets), data[:k*ts.PacketSize]...)
				select {
				case ch <- chunk{b: b}:
				case <-rctx.Done():
					source.PutBatch(b)
					return
				}
				data = data[k*ts.PacketSize:]
			}
			have = copy(buf, buf[used:have])
			if err != nil {
				select {
				case ch <- chunk{err: err}:
				case <-rctx.Done():
				}
				return
			}
		}
	}()
	var o outcome
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	waiting := time.Now()
	for {
		select {
		case <-ctx.Done():
			p.stop()
			o.stopped = true
			return o
		case c := <-ch:
			if c.err != nil {
				// EOF: FFmpeg closed its output; it ends right after
				if err := p.wait(5 * time.Second); errors.Is(err, errNotEnded) {
					p.stop()
					o.exitErr = p.err
				} else {
					o.exitErr = err
				}
				return o
			}
			if !o.data {
				o.data = true
				if first != nil {
					first()
				}
			}
			if pace != nil && !pace.wait(ctx, c.b) {
				source.PutBatch(c.b)
				p.stop()
				o.stopped = true
				return o
			}
			if pace != nil {
				if b, over := pace.ends(c.b); over {
					if len(b) > 0 {
						sink(b)
					}
					p.hard = true // it only reads: nothing to wait for, the next file is due
					p.stop()
					return o
				}
			}
			sink(c.b)
			waiting = time.Now()
		case <-tick.C:
			limit := stall()
			if !o.data {
				limit = max(limit, startWait)
			}
			if time.Since(waiting) > limit {
				p.stop()
				o.stalled = true
				return o
			}
		}
	}
}
