package retention

import (
	"context"
	"errors"
	"testing"
)

// TestSweepOnceADay: the files' sweep runs with the first cleanup and then
// not before a day has passed; one that failed runs again with the next.
func TestSweepOnceADay(t *testing.T) {
	calls, fail := 0, true
	s := &Service{}
	if err := s.runSweep(context.Background()); err != nil {
		t.Fatal("no sweep set:", err)
	}
	s.SetSweep(func(context.Context) (int, error) {
		calls++
		if fail {
			return 0, errors.New("no directory")
		}
		return 0, nil
	})
	if err := s.runSweep(context.Background()); err == nil || calls != 1 {
		t.Fatal("the first run:", calls, err)
	}
	fail = false
	for range 3 {
		if err := s.runSweep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatal("after a failed and a good run, calls:", calls)
	}
}
