package channel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// TestFailedSourcePassedOver: a channel that starts anew begins with the
// backup when its primary brought nothing just before, says why, and is back
// on the primary once that works again.
func TestFailedSourcePassedOver(t *testing.T) {
	var up atomic.Bool
	var hits atomic.Int32
	gen := tstest.Serve(&tstest.Gen{Base: 5_000_000}, -1, 4*time.Millisecond)
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if !up.Load() {
			http.Error(w, "away", http.StatusBadGateway)
			return
		}
		gen(w, r)
	}))
	defer primary.Close()
	backup := httptest.NewServer(tstest.Serve(&tstest.Gen{Base: 1_000}, -1, 4*time.Millisecond))
	defer backup.Close()
	var mem Failures
	cfg := cfgOf(source.Spec{URL: primary.URL}, source.Spec{URL: backup.URL})
	tm := fast()
	tm.Remember = 1500 * time.Millisecond
	run := func(cfg Config) *Channel {
		c := mem.Start(context.Background(), cfg, tm, source.NewReader(), nil)
		_, release, err := c.Attach(context.Background(), 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		release()
		return c
	}
	c := run(cfg)
	if st := c.Status(); st.ActiveSource != 1 || st.FirstPicture <= 0 {
		t.Fatalf("the backup plays and the time to its picture is known: %+v", st)
	}
	c.Stop()

	before := hits.Load()
	c = run(cfg)
	if st := c.Status(); st.ActiveSource != 1 || hits.Load() != before || st.SourceErrors[0] == "" || st.Failures != 0 {
		t.Fatalf("the failed primary was not passed over (requests %d → %d): %+v", before, hits.Load(), st)
	}
	up.Store(true)
	waitFor(t, "the primary is back", func() bool { return c.Status().ActiveSource == 0 })
	c.Stop()
	c = run(cfg)
	if st := c.Status(); st.ActiveSource != 0 {
		t.Fatalf("a primary that works again is used at the next start: %+v", st)
	}
	c.Stop()

	// by hand, or read in another way: the primary counts again
	mem.failed("t", cfg.Sources[0], "x", time.Now())
	other := cfg
	other.Sources = append([]source.Spec(nil), cfg.Sources...)
	other.Sources[0].UserAgent = "another player"
	c = run(other)
	if st := c.Status(); st.ActiveSource != 0 {
		t.Fatalf("the primary with other headers was passed over: %+v", st)
	}
	c.Stop()
	mem.failed("t", cfg.Sources[0], "x", time.Now())
	mem.Forget("t")
	c = run(cfg)
	if st := c.Status(); st.ActiveSource != 0 {
		t.Fatalf("started by hand, the primary was passed over: %+v", st)
	}
	c.Stop()

	// every source failed: the primary as always
	mem.failed("t", cfg.Sources[0], "x", time.Now())
	mem.failed("t", cfg.Sources[1], "x", time.Now())
	c = run(cfg)
	if st := c.Status(); st.ActiveSource != 0 {
		t.Fatalf("with every source failed the primary is first: %+v", st)
	}
	c.Stop()
}

// busy refuses the primary as a provider without a free connection does.
type busy struct{ *source.Reader }

func (b busy) Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	if spec.URL == "busy" {
		return &source.Error{Kind: source.KindTransient, Err: ErrBusy}
	}
	return b.Reader.Run(ctx, spec, stall, sink)
}

// TestBusyProviderNotRemembered: no free connection says nothing about the
// source.
func TestBusyProviderNotRemembered(t *testing.T) {
	backup := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer backup.Close()
	var mem Failures
	c := mem.Start(context.Background(), cfgOf(source.Spec{URL: "busy"}, source.Spec{URL: backup.URL}), fast(), busy{source.NewReader()}, nil)
	defer c.Stop()
	waitFor(t, "the backup plays", func() bool { return c.Status().ActiveSource == 1 })
	mem.mu.Lock()
	defer mem.mu.Unlock()
	if len(mem.m) != 0 {
		t.Fatalf("remembered: %+v", mem.m)
	}
}
