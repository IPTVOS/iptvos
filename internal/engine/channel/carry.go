package channel

import (
	"context"
	"log/slog"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
)

// StartAt begins a channel whose output continues tl (the timeline of the
// same channel in the agent process before an upgrade): continuity
// counters, timestamps and the PMT version go on across the processes.
func StartAt(ctx context.Context, cfg Config, t Timing, rd Runner, log *slog.Logger, tl norm.Timeline) *Channel {
	return start(ctx, cfg, t, rd, log, &tl, nil)
}

// Timeline returns the output timeline of a stopped channel; ok is false
// while it runs or when it never had output.
func (c *Channel) Timeline() (norm.Timeline, bool) {
	select {
	case <-c.done:
	default:
		return norm.Timeline{}, false
	}
	return c.shape.Timeline()
}

// Halt stops the channel like Stop but leaves its buffer open, so viewers
// can read what it holds to the end (an agent upgrade hands each viewer
// over at the last packet the channel made); CloseBuffer ends them.
func (c *Channel) Halt() {
	c.halted.Store(true)
	c.cancel()
	<-c.done
}

// KeepBuffer has the channel leave its buffer open however it ends from now
// on. Before its source is taken away (the workers let go): the channel may
// end by that, before Halt.
func (c *Channel) KeepBuffer() { c.halted.Store(true) }

// CloseBuffer closes the buffer of a halted channel.
func (c *Channel) CloseBuffer() { c.buf.Close() }
