package channel

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// TestFeed hands a channel on and feeds the old one's buffer from the new
// one: a viewer of the old one reads on without a joint, and one that comes
// to the old buffer later begins at a start point.
func TestFeed(t *testing.T) {
	url, conns, _ := oneAtATime(t, &tstest.Gen{FPS: 25, GOP: 50}, 5*time.Millisecond)
	cfg := Config{ID: "ch", Sources: []source.Spec{{URL: url}}}
	old := Start(context.Background(), cfg, Timing{}, source.NewReader(), nil)
	rd, release, err := old.Attach(context.Background(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	out := readAll(t, rd, 300_000, 5*time.Second)
	carried := old.HandOver()
	tl, ok := old.Timeline()
	if carried == nil || !ok {
		t.Fatalf("carried %+v %v", carried, ok)
	}
	carried, tl2 := travel(t, carried, tl)
	next := (*Failures)(nil).StartAt(context.Background(), cfg, Timing{}, source.NewReader(), nil, tl2, carried)
	defer next.Stop()
	here, there := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sent := make(chan error, 1)
	go func() { sent <- next.FeedTo(ctx, there); there.Close() }()
	fed := make(chan error, 1)
	go func() { fed <- old.Feed(here) }()
	out = append(out, readAll(t, rd, 800_000, 5*time.Second)...)
	rep, err := tstest.Check(out, norm.OutFirstPID, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(rep.DTS); i++ {
		if d := rep.DTS[i] - rep.DTS[i-1]; d != 3600 {
			t.Fatalf("picture %d of %d comes %d after the one before", i, len(rep.DTS), d)
		}
	}
	if conns.Load() != 1 {
		t.Errorf("%d source connections", conns.Load())
	}
	late, ok := old.buf.NewReader()
	if !ok {
		t.Fatal("no start point in the old buffer")
	}
	b := make([]byte, 2*ts.PacketSize)
	if n, err := late.Read(context.Background(), b, time.Second); err != nil || n < ts.PacketSize || ts.PID(b) != ts.PIDPAT {
		t.Errorf("a late reader gets %d bytes of PID %d, %v", n, ts.PID(b), err)
	}
	cancel()
	for _, c := range []chan error{sent, fed} {
		select {
		case <-c:
		case <-time.After(5 * time.Second):
			t.Fatal("the feed does not end")
		}
	}
	old.CloseBuffer()
}

// TestFeedRefuses: what is no channel's output does not reach the buffer.
func TestFeedRefuses(t *testing.T) {
	c := Start(context.Background(), Config{ID: "ch"}, Timing{}, source.NewReader(), nil)
	for _, n := range []uint32{0, 187, feedPiece + ts.PacketSize, feedStart} {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], n)
		if err := c.Feed(bytes.NewReader(append(b[:], make([]byte, 1<<17)...))); err != errFeed {
			t.Errorf("length %#x: %v", n, err)
		}
	}
}
