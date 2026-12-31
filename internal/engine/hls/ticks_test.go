package hls

import (
	"testing"
	"time"
)

// 2 s are 180000 ticks: one more, and a channel with a keyframe every 2 s
// had segments of 4 s.
func TestTicks(t *testing.T) {
	for d, want := range map[time.Duration]int64{2 * time.Second: 180_000, 500 * time.Millisecond: 45_000, 30 * time.Second: 2_700_000, 24 * time.Hour: 7_776_000_000} {
		if got := ticks(d); got != want {
			t.Errorf("%v: %d ticks, want %d", d, got, want)
		}
	}
}
