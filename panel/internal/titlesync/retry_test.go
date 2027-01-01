package titlesync

import (
	"testing"
	"time"
)

// TestDue: a provider is synced every interval; after a failed download it is
// tried again after the retry delay, not after the whole interval.
func TestDue(t *testing.T) {
	s := &Service{last: map[int64]time.Time{}, tried: map[int64]time.Time{}}
	now, every := time.Now(), 24*time.Hour
	if !s.due(1, every, now) {
		t.Fatal("never synced: due")
	}
	s.ran(1, false, now)
	if s.due(1, every, now.Add(retryAfter-time.Minute)) || !s.due(1, every, now.Add(retryAfter)) {
		t.Fatal("after a failure: due after the retry delay")
	}
	s.ran(1, true, now)
	if s.due(1, every, now.Add(retryAfter)) || !s.due(1, every, now.Add(every)) {
		t.Fatal("after a success: due after the interval")
	}
	s.ran(1, false, now.Add(every))
	if s.due(1, every, now.Add(every+time.Minute)) || !s.due(1, every, now.Add(every+retryAfter)) {
		t.Fatal("a failure after a success: due after the retry delay")
	}
}
