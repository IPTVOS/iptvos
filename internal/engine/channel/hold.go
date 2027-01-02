package channel

import (
	"context"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
)

// epoch gives the idle stop a clock that a step of the server's time (NTP, by
// hand) does not move.
var epoch = time.Now()

// left notes that the last viewer or hold went now.
func (c *Channel) left() { c.lastLeft.Store(int64(time.Since(epoch))) }

// AddViewer counts a viewer that does not read the channel itself (an HLS
// session): the channel does not idle-stop while it lasts. release must be
// called when the viewer leaves.
func (c *Channel) AddViewer() (release func()) {
	c.viewers.Add(1)
	return sync.OnceFunc(func() {
		if c.viewers.Add(-1) == 0 {
			c.left()
		}
	})
}

// Hold keeps the channel running without counting a viewer (a recorder):
// it does not idle-stop while held. release must be called when done.
func (c *Channel) Hold() (release func()) {
	c.holds.Add(1)
	return sync.OnceFunc(func() {
		if c.holds.Add(-1) == 0 {
			c.left()
		}
	})
}

// Tap returns a reader of the channel's output that does not count as a
// viewer (the HLS segmenter: its sessions count instead). It waits up to
// wait for the first start point.
func (c *Channel) Tap(ctx context.Context, wait time.Duration) (*buffer.Reader, error) {
	return c.tap(ctx, wait, c.buf.NewReader)
}

// TapSince is Tap for an output that has everything up to t already
// (buffer.NewReaderSince).
func (c *Channel) TapSince(ctx context.Context, wait time.Duration, t time.Time) (*buffer.Reader, error) {
	return c.tap(ctx, wait, func() (*buffer.Reader, bool) { return c.buf.NewReaderSince(t) })
}

// TapFirst is Tap for an output that goes on where the process before an
// update of the agent ended: from the channel's very first packet.
func (c *Channel) TapFirst(ctx context.Context, wait time.Duration) (*buffer.Reader, error) {
	return c.tap(ctx, wait, c.buf.NewFirstReader)
}

// TapEarly is Tap for a new HLS output: on a running channel it begins one
// GOP earlier (AttachPlayer), or the channel's start buffer earlier
// (AttachPlayerBehind), so its first segments are complete at once.
func (c *Channel) TapEarly(ctx context.Context, wait time.Duration) (*buffer.Reader, error) {
	return c.tap(ctx, wait, c.early(c.StartBehind()))
}

func (c *Channel) tap(ctx context.Context, wait time.Duration, newReader func() (*buffer.Reader, bool)) (*buffer.Reader, error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		if r, ok := newReader(); ok {
			return r, nil
		}
		c.want()
		select {
		case <-c.buf.Wait():
		case <-timer.C:
			return nil, ErrNotReady
		case <-c.done:
			return nil, ErrStopped
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// ReaderAt returns a player's reader at the start point seq of the channel's
// output (buffer.NewReaderAt), holding its place like a player's; ok is false
// when the channel no longer has it. It counts no viewer: the caller is one
// already.
func (c *Channel) ReaderAt(seq int64) (rd *buffer.Reader, release func(), ok bool) {
	r, ok := c.buf.NewReaderAt(seq)
	if !ok {
		return nil, nil, false
	}
	return r, r.Hold(), true
}

// NewBuffer returns a buffer for another form of a channel's output (a card's
// variant) that keeps the places of slow connections as the channel's does.
func (t Timing) NewBuffer(maxBytes int) *buffer.Buffer {
	t = t.withDefaults()
	b := buffer.New(t.Window, maxBytes)
	b.Lag(t.Behind, t.Spare)
	return b
}
