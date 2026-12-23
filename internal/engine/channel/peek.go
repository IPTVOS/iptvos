package channel

import (
	"context"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Peek copies up to max bytes of the channel's output from its newest start
// point (a keyframe with PAT and PMT before it) without being a viewer: it
// does not keep the channel running and waits for nothing (the probe of the
// panel's channel editor, #82). Nil when there is no start point yet.
func (c *Channel) Peek(max int) []byte {
	r, ok := c.buf.NewReader()
	if !ok {
		return nil
	}
	out := make([]byte, max/ts.PacketSize*ts.PacketSize)
	n := 0
	for n+ts.PacketSize <= len(out) {
		k, err := r.Read(context.Background(), out[n:], time.Millisecond)
		if err != nil || k == 0 {
			break
		}
		n += k
	}
	return out[:n]
}
