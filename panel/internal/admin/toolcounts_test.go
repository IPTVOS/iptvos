package admin

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

// TestToolCountsDoNotPileUp: while one request counts a tool's lines, the
// others get an answer at once (pending, or the last count) and start no
// count of their own; a count that failed is an error, not a 0; after a run
// the count is taken again.
func TestToolCountsDoNotPileUp(t *testing.T) {
	var c toolCounts
	var runs atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	slow := func() (int, error) {
		runs.Add(1)
		close(started)
		<-release
		return 7, nil
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if n, pending, err := c.count("k", slow); n != 7 || pending || err != nil {
			t.Errorf("the counting request: %d %v %v", n, pending, err)
		}
	}()
	<-started
	for i := 0; i < 20; i++ {
		_, pending, err := c.count("k", func() (int, error) { runs.Add(1); return 0, nil })
		if !pending || err != nil {
			t.Fatalf("while it is counted: pending %v, %v", pending, err)
		}
	}
	close(release)
	wg.Wait()
	if n, pending, err := c.count("k", func() (int, error) { runs.Add(1); return 0, nil }); n != 7 || pending || err != nil {
		t.Fatalf("the cached count: %d %v %v", n, pending, err)
	}
	if runs.Load() != 1 {
		t.Fatalf("counted %d times, want once", runs.Load())
	}
	boom := errors.New("boom")
	if _, _, err := c.count("bad", func() (int, error) { return 0, boom }); !errors.Is(err, boom) {
		t.Fatalf("a failed count: %v", err)
	}
	if _, _, err := c.count("bad", func() (int, error) { return 0, nil }); !errors.Is(err, boom) {
		t.Fatalf("a failed count, asked again within the minute: %v", err)
	}
	c.forget()
	if n, _, _ := c.count("k", func() (int, error) { return 3, nil }); n != 3 {
		t.Fatalf("after a run: %d, want a new count", n)
	}
}
