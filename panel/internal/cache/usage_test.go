package cache

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

// Uses adds up the days it is asked for, and no older one.
func TestUses(t *testing.T) {
	ctx := context.Background()
	c, err := New(ctx, Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 3, 1, 0, 30, 0, 0, time.UTC)
	for _, ago := range []int{0, 0, 1, 29, 30, 45} {
		c.CountUse(ctx, "x", now.AddDate(0, 0, -ago))
	}
	c.CountUse(ctx, "y", now)
	for days, want := range map[int]int64{1: 2, 2: 3, 30: 4, 31: 5} {
		if got, err := c.Uses(ctx, "x", days, now); err != nil || got != want {
			t.Errorf("%d days: %d (%v), want %d", days, got, err, want)
		}
	}
	if got, _ := c.Uses(ctx, "nothing", 30, now); got != 0 {
		t.Errorf("never used: %d", got)
	}
}
