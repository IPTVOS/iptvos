package channel

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// After an update of the agent the viewers whose connection cannot leave the
// old process (TLS) go on reading the halted channel's buffer there. The same
// channel in the new process sends its output to that buffer: FeedTo on the
// new side, Feed on the old one, a local socket between them.
//
// A piece is a length (feedStart: its first packet is a start point) and that
// many bytes of whole packets.

const (
	feedStart = 1 << 31
	feedPiece = 348 * ts.PacketSize // about 64 KB
)

var errFeed = errors.New("channel: not a channel's output")

// FeedTo sends the channel's output from its very first packet on to w, until
// the channel stops, w fails or ctx ends. It counts as no viewer.
func (c *Channel) FeedTo(ctx context.Context, w io.Writer) error {
	rd, err := c.TapFirst(ctx, 24*time.Hour)
	if err != nil {
		return err
	}
	b := make([]byte, 4+feedPiece)
	for {
		n, m, err := rd.ReadMarked(ctx, b[4:], time.Minute)
		if errors.Is(err, buffer.ErrIdle) {
			continue
		}
		if err != nil {
			return err
		}
		head := uint32(n)
		if m.Start {
			head |= feedStart
		}
		binary.BigEndian.PutUint32(b, head)
		if _, err := w.Write(b[:4+n]); err != nil {
			return err
		}
	}
}

// Feed gives a halted channel's buffer what FeedTo sends, until r ends.
func (c *Channel) Feed(r io.Reader) error {
	b := make([]byte, feedPiece)
	for {
		if _, err := io.ReadFull(r, b[:4]); err != nil {
			return err
		}
		head := binary.BigEndian.Uint32(b)
		n := int(head &^ feedStart)
		if n == 0 || n > feedPiece || n%ts.PacketSize != 0 {
			return errFeed
		}
		if _, err := io.ReadFull(r, b[:n]); err != nil {
			return err
		}
		for i := 0; i < n; i += ts.PacketSize {
			c.buf.Append(b[i:i+ts.PacketSize], i == 0 && head&feedStart != 0)
		}
		c.buf.Flush()
	}
}
