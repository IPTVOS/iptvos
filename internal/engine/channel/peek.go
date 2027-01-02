package channel

import (
	"context"
	"errors"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	pic "github.com/IPTVOS/iptvos/internal/engine/picture"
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
	return upTo(r, int64(max/ts.PacketSize))
}

// Around copies what the buffer holds of the output before and after start
// point seq, up to max bytes of each. Like Peek it waits for nothing.
func (c *Channel) Around(seq int64, max int) (before, after []byte) {
	r, ok := c.buf.NewReaderAt(seq)
	if !ok {
		return nil, nil
	}
	n := int64(max / ts.PacketSize)
	after = upTo(r, n)
	for ; n > 0 && !r.MoveTo(seq-n); n /= 2 { // it holds less
	}
	if n > 0 {
		if before = upTo(r, n); r.Seq() != seq { // dropped while it was read
			before = nil
		}
	}
	return before, after
}

func upTo(r *buffer.Reader, packets int64) []byte {
	out := make([]byte, packets*ts.PacketSize)
	n := 0
	for n < len(out) {
		k, err := r.Read(context.Background(), out[n:], time.Millisecond)
		if err != nil || k == 0 {
			break
		}
		n += k
	}
	return out[:n]
}

// ErrNoKeyframe: the buffer holds no complete keyframe now.
var ErrNoKeyframe = errors.New("no complete keyframe in the buffer")

// keyframeChunk is how much of the buffer is copied at a time: the writer
// and the viewers wait for one such copy at most.
const keyframeChunk = 348 * ts.PacketSize

// Keyframe copies the newest complete keyframe of the output (MPEG-TS with
// tables of its own). Like Peek it is no viewer: it does not keep the channel
// running, holds nothing in the buffer and waits for nothing. While the
// newest keyframe is still coming in, it is the one before it. fields: with the
// access unit after it (picture.Cutter.Fields).
func (c *Channel) Keyframe(fields bool) ([]byte, error) {
	chunk := make([]byte, keyframeChunk)
	for back := 0; ; back++ {
		r, ok := c.buf.NewReaderBack(back)
		if !ok {
			return nil, ErrNoKeyframe
		}
		cut := pic.Cutter{Fields: fields}
		for {
			// a cancelled context: what is there is read, nothing is waited for
			n, err := r.Read(noWait, chunk, time.Second)
			if err != nil || r.Skips > 0 {
				break
			}
			done, err := cut.Write(chunk[:n])
			if err != nil {
				return nil, err
			}
			if done {
				return cut.Frame(), nil
			}
		}
	}
}

var noWait = func() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}()
