package source

import (
	"bytes"
	"context"
	"encoding/binary"
	"sync/atomic"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Counters are what a session found wrong with its source's MPEG-TS so far
// (ts.Faults), for the one who started it to read while it runs. The readers
// of MPEG-TS over HTTP(S), of HLS segments that are MPEG-TS and of UDP count;
// what FFmpeg reads, RTSP and HLS segments in other formats are written as
// MPEG-TS here and have nothing to count.
type Counters struct {
	dropped, realigned, lost, flagged, broken atomic.Uint64
}

// Load returns the counts.
func (c *Counters) Load() ts.Faults {
	return ts.Faults{Dropped: c.dropped.Load(), Realigned: c.realigned.Load(), Lost: c.lost.Load(), Flagged: c.flagged.Load(), Broken: c.broken.Load()}
}

func (c *Counters) add(f ts.Faults) {
	c.dropped.Add(f.Dropped)
	c.realigned.Add(f.Realigned)
	c.lost.Add(f.Lost)
	c.flagged.Add(f.Flagged)
	c.broken.Add(f.Broken)
}

type countersKey struct{}

// WithCounters makes the session run with ctx count into c.
func WithCounters(ctx context.Context, c *Counters) context.Context {
	return context.WithValue(ctx, countersKey{}, c)
}

// CountersOf returns the counters of a session's context, nil without.
func CountersOf(ctx context.Context) *Counters {
	c, _ := ctx.Value(countersKey{}).(*Counters)
	return c
}

// counting is an aligner that hands its counts on to the session's counters.
type counting struct {
	ts.Aligner
	to   *Counters
	told ts.Faults
}

func newCounting(ctx context.Context) *counting { return &counting{to: CountersOf(ctx)} }

// tell passes on what was counted since the last call.
func (c *counting) tell() {
	if c.to != nil && c.Faults != c.told {
		c.to.add(c.Faults.Sub(c.told))
		c.told = c.Faults
	}
}

// A worker process reads the source, so its counts cross the data socket
// like a joint does (join.go): as a null packet with a fixed start, followed
// by the five counts since the last such packet. An agent that does not know
// it passes on a null packet.
var inputMark = []byte{ts.SyncByte, 0x1F, 0xFF, 0x10, 'I', 'P', 'T', 'V', 'O', 'S', '-', 'I', 'N', 'P', 'U', 'T', '-', '1'}

// InputMark returns a batch holding the counts packet.
func InputMark(f ts.Faults) []byte {
	b := append(GetBatch(1), inputMark...)
	for _, v := range [...]uint64{f.Dropped, f.Realigned, f.Lost, f.Flagged, f.Broken} {
		b = binary.BigEndian.AppendUint64(b, v)
	}
	return b[:ts.PacketSize]
}

// IsInputMark reads a counts packet.
func IsInputMark(p []byte) (ts.Faults, bool) {
	if len(p) < ts.PacketSize || !bytes.HasPrefix(p, inputMark) {
		return ts.Faults{}, false
	}
	v := p[len(inputMark):]
	return ts.Faults{Dropped: binary.BigEndian.Uint64(v), Realigned: binary.BigEndian.Uint64(v[8:]),
		Lost: binary.BigEndian.Uint64(v[16:]), Flagged: binary.BigEndian.Uint64(v[24:]), Broken: binary.BigEndian.Uint64(v[32:])}, true
}

// Tell adds to the session's counters what a worker counted since its last
// counts packet (the worker pool).
func (c *Counters) Tell(f ts.Faults) { c.add(f) }
