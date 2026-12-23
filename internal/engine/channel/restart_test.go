package channel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// TestRestartKeepsViewer: Main's restart connects to the source again (a
// new request to it, the primary although a backup played, its breaker
// closed) while the viewer reads on without a break, and it is no failure.
func TestRestartKeepsViewer(t *testing.T) {
	var primaryUp atomic.Bool
	var hits atomic.Int32
	gen := tstest.Serve(&tstest.Gen{Base: 5_000_000}, -1, 4*time.Millisecond)
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if !primaryUp.Load() {
			http.NotFound(w, r) // dead: its breaker opens
			return
		}
		gen(w, r)
	}))
	defer primary.Close()
	backup := httptest.NewServer(tstest.Serve(&tstest.Gen{Base: 1_000, VideoPID: 0x401, AudioPID: 0x402, PMTPID: 0x400}, -1, 4*time.Millisecond))
	defer backup.Close()
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: primary.URL}, {URL: backup.URL}}}, fast(), source.NewReader(), nil)
	defer c.Stop()
	r, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	waitFor(t, "the backup plays", func() bool { st := c.Status(); return st.ActiveSource == 1 && st.BreakerOpen[0] })
	if st := c.Status(); st.FailedSource != 0 || st.LastFailure == "" {
		t.Fatalf("the failure names the primary: %+v", st)
	}
	failures := c.Status().Failures

	primaryUp.Store(true)
	before := hits.Load()
	done := make(chan []byte)
	go func() { done <- readFor(t, r, 1500*time.Millisecond) }()
	time.Sleep(200 * time.Millisecond)
	c.Restart()
	out := <-done
	if _, err := tstest.Check(out, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatalf("the output broke at the restart: %v", err)
	}
	if r.Skips != 0 {
		t.Fatalf("the viewer skipped %d times", r.Skips)
	}
	st := c.Status()
	if st.ActiveSource != 0 || st.BreakerOpen[0] || hits.Load() == before {
		t.Fatalf("after the restart the primary plays again: %+v (requests %d → %d)", st, before, hits.Load())
	}
	if st.Failures != failures {
		t.Fatalf("the restart counted as a failure: %d → %d", failures, st.Failures)
	}
	if st.Joints < 1 { // the backup was the first output: the primary after the restart is joined to it
		t.Fatalf("the restart was not joined: %+v", st)
	}
}

// TestPeek: a copy of the output from the newest start point, without
// counting as a viewer.
func TestPeek(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src.Close()
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: src.URL}}}, fast(), source.NewReader(), nil)
	defer c.Stop()
	if b := c.Peek(1 << 16); b != nil {
		t.Fatalf("a peek before any output: %d bytes", len(b))
	}
	_, release, err := c.Attach(context.Background(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	release()
	b := c.Peek(100*ts.PacketSize + 50)
	if len(b) == 0 || len(b)%ts.PacketSize != 0 || len(b) > 100*ts.PacketSize {
		t.Fatalf("peek: %d bytes", len(b))
	}
	if ts.PID(b) != ts.PIDPAT {
		t.Fatalf("a peek starts at the PAT before a keyframe, got PID %#x", ts.PID(b))
	}
	if st := c.Status(); st.Viewers != 0 {
		t.Fatalf("the peek counts as a viewer: %d", st.Viewers)
	}
}
