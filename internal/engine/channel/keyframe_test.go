package channel

import (
	"errors"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// Keyframe takes the newest keyframe that is whole, through the normalizer
// and as Direct Source, and is no viewer.
func TestKeyframe(t *testing.T) {
	for name, shape := range map[string]func(b *buffer.Buffer) func([]byte){
		"normalized": func(b *buffer.Buffer) func([]byte) {
			return norm.New(norm.Options{}, func(p []byte, start bool) { b.Append(p, start) }).Write
		},
		"direct source": func(b *buffer.Buffer) func([]byte) { return newPassThrough(b, nil).Write },
	} {
		t.Run(name, func(t *testing.T) {
			c := &Channel{buf: buffer.New(time.Minute, 32<<20)}
			write := shape(c.buf)
			if _, err := c.Keyframe(false); !errors.Is(err, ErrNoKeyframe) {
				t.Fatalf("an empty buffer: %v", err)
			}
			g := &tstest.Gen{GOP: 10, KeySize: 30000}
			write(g.Frames(12)) // the second keyframe is whole
			first, err := c.Keyframe(false)
			if err != nil || len(first) < 30000 {
				t.Fatalf("%d bytes, %v", len(first), err)
			}
			write(g.Frames(8))
			next := g.Next() // the third one arrives in two parts
			half := len(next) / 2 / ts.PacketSize * ts.PacketSize
			write(next[:half])
			same, err := c.Keyframe(false)
			if err != nil || string(same) != string(first) {
				t.Fatalf("while the newest comes in, the one before it: %v", err)
			}
			write(next[half:])
			write(g.Frames(2))
			if newer, err := c.Keyframe(false); err != nil || string(newer) == string(first) {
				t.Fatalf("the newest keyframe: %v", err)
			}
			if !c.Unwatched() {
				t.Fatal("taking a keyframe counts as a viewer")
			}
			c.buf.Close()
			if _, err := c.Keyframe(false); !errors.Is(err, ErrNoKeyframe) {
				t.Fatalf("a stopped channel: %v", err)
			}
		})
	}
}
