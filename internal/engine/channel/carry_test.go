package channel

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// letGoRunner is the worker pool's side of an upgrade: its sessions end as
// stopped when the pool lets its workers go.
type letGoRunner struct {
	Runner
	gone chan struct{}
}

func (r letGoRunner) Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-r.gone:
			cancel()
		case <-ctx.Done():
		}
	}()
	return r.Runner.Run(ctx, spec, stall, sink)
}

// A channel whose worker is let go ends before Halt is called; its viewers
// still read all it made.
func TestKeepBufferOutlivesTheSource(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src.Close()
	rd := letGoRunner{source.NewReader(), make(chan struct{})}
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: src.URL}}}, fast(), rd, nil)
	r, release, err := c.Attach(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	waitFor(t, "output", func() bool { return r.Pending() > 50 })
	c.KeepBuffer()
	close(rd.gone)
	<-c.done // it ended by itself
	c.Halt()
	if r.Pending() < 50 {
		t.Fatalf("%d packets pending", r.Pending())
	}
	if got := len(readFor(t, r, 100*time.Millisecond)) / 188; got < 50 || r.Pending() != 0 {
		t.Errorf("read %d packets, %d are left", got, r.Pending())
	}
	c.CloseBuffer()
}
