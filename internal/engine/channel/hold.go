package channel

import (
	"context"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
)

// AddViewer counts a viewer that does not read the channel itself (an HLS
// session): the channel does not idle-stop while it lasts. release must be
// called when the viewer leaves.
func (c *Channel) AddViewer() (release func()) {
	c.viewers.Add(1)
	return sync.OnceFunc(func() {
		if c.viewers.Add(-1) == 0 {
			c.lastLeft.Store(time.Now().UnixNano())
		}
	})
}

// Hold keeps the channel running without counting a viewer (a recorder):
// it does not idle-stop while held. release must be called when done.
func (c *Channel) Hold() (release func()) {
	c.holds.Add(1)
	return sync.OnceFunc(func() {
		if c.holds.Add(-1) == 0 {
			c.lastLeft.Store(time.Now().UnixNano())
		}
	})
}

// Tap returns a reader of the channel's output that does not count as a
// viewer (the HLS segmenter: its sessions count instead). It waits up to
// wait for the first start point.
func (c *Channel) Tap(ctx context.Context, wait time.Duration) (*buffer.Reader, error) {
	return c.tap(ctx, wait, c.buf.NewReader)
}

// TapEarly is Tap for a new HLS output: on a running channel it begins one
// GOP earlier (AttachPlayer), so its first segment is complete sooner.
func (c *Channel) TapEarly(ctx context.Context, wait time.Duration) (*buffer.Reader, error) {
	return c.tap(ctx, wait, c.buf.NewEarlyReader)
}

func (c *Channel) tap(ctx context.Context, wait time.Duration, newReader func() (*buffer.Reader, bool)) (*buffer.Reader, error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		if r, ok := newReader(); ok {
			return r, nil
		}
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
