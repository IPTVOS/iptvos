package admin

import (
	"testing"
	"time"
)

// TestPreviewWindow: with a time offset the preview asks the source for the
// window the channel shows, so the programme on air with the offset is in it
// (IPT-322).
func TestPreviewWindow(t *testing.T) {
	now := time.Date(2026, 11, 27, 20, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		offset int
		from   time.Time
	}{
		{0, now},
		{90, now.Add(-90 * time.Minute)}, // shown 90 min later: what the source ends until 18:30 is on air now
		{-60, now.Add(time.Hour)},
		{1441, now}, // out of range: none
		{-1441, now},
	} {
		from, to := previewWindow(now, c.offset)
		if !from.Equal(c.from) || to.Sub(from) != 48*time.Hour {
			t.Errorf("offset %d: %s – %s, want from %s, 48 h", c.offset, from, to, c.from)
		}
	}
}
