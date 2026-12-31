package mainmove

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// TestWorkersStopWhenMoved: the panel's background work runs while it has
// not moved; the move cancels every runner's context, and a panel that
// moved (a restart) starts none and runs no tick.
func TestWorkersStopWhenMoved(t *testing.T) {
	ctx := context.Background()
	st := &memStore{m: map[string]string{}}
	dir := t.TempDir()
	s := New(st, dir)
	w := s.Workers(ctx)
	var ticks atomic.Int64
	stopped := make(chan struct{})
	runner := func(ctx context.Context) {
		defer close(stopped)
		tk := time.NewTicker(5 * time.Millisecond)
		defer tk.Stop()
		for {
			ticks.Add(1)
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
			}
		}
	}
	if !w.Go("ticker", runner) {
		t.Fatal("a panel that did not move started no runner")
	}
	deadline := time.Now().Add(5 * time.Second)
	for ticks.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	// the move (a claim): the runner stops
	_, r, err := s.Prepare(ctx, "203.0.113.7", "https://198.51.100.1:8444", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkMoved(ctx, r.ID, "https://203.0.113.7:8444", "https://panel.example.com", 0, false); err != nil {
		t.Fatal(err)
	}
	if w.Context().Err() == nil {
		t.Fatal("the move did not cancel the runners' context")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the runner did not stop after the move")
	}
	n := ticks.Load()
	if w.Go("late", func(context.Context) { ticks.Add(1000) }) {
		t.Fatal("a runner started after the move")
	}
	time.Sleep(30 * time.Millisecond)
	if ticks.Load() != n {
		t.Fatalf("ticks after the move: %d, then %d", n, ticks.Load())
	}

	// a restart of the moved panel: nothing starts, no tick runs
	s2 := New(st, dir)
	if err := s2.Load(ctx); err != nil {
		t.Fatal(err)
	}
	w2 := s2.Workers(ctx)
	var ran atomic.Bool
	if w2.Go("newsletters", func(context.Context) { ran.Store(true) }) {
		t.Fatal("a moved panel started a runner")
	}
	time.Sleep(20 * time.Millisecond)
	if ran.Load() || len(w2.Started()) != 0 || w2.Context().Err() == nil {
		t.Fatalf("a moved panel ran a tick (started %v)", w2.Started())
	}
}

// TestWorkersFinish: the panel's end waits for a runner that finishes what it
// is doing, but not longer than it is given.
func TestWorkersFinish(t *testing.T) {
	s := New(&memStore{m: map[string]string{}}, t.TempDir())
	ctx, stop := context.WithCancel(context.Background())
	w := s.Workers(ctx)
	var done atomic.Bool
	w.Go("sender", func(ctx context.Context) {
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond) // the e-mail under way
		done.Store(true)
	})
	stop()
	if !w.Wait(context.Background()) || !done.Load() {
		t.Fatal("did not wait for the runner")
	}

	ctx, stop = context.WithCancel(context.Background())
	w = s.Workers(ctx)
	hang := make(chan struct{})
	defer close(hang)
	w.Go("stuck", func(context.Context) { <-hang })
	stop()
	limit, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if w.Wait(limit) {
		t.Fatal("a runner that hangs counts as finished")
	}
}
