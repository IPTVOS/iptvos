package playout

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestPlaceholderBlocks: the blocks of a placeholder programme begin at
// midnight of the panel's time zone, also where that is no full hour of UTC,
// are the same whatever is asked, and end two days ahead.
func TestPlaceholderBlocks(t *testing.T) {
	v := store.GuideView{Fill: 3, Name: "Sample"}
	now := time.Now()
	for _, zone := range []string{"UTC", "Europe/Berlin", "Asia/Kolkata", "Australia/Adelaide", "America/St_Johns"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		all := placeholders("x", v, loc, now.Add(-30*time.Hour), now.Add(8*24*time.Hour), 0)
		if len(all) < 24 || len(all) > 28 {
			t.Fatalf("%s: %d blocks of three hours from 30 hours back to two days ahead", zone, len(all))
		}
		for i, p := range all {
			at := p.Start.In(loc)
			next := time.Date(at.Year(), at.Month(), at.Day()+1, 0, 0, 0, 0, loc)
			if at.Minute() != 0 || at.Second() != 0 || p.Stop.Sub(p.Start) > 3*time.Hour || p.Stop.After(next) || p.Title != "Sample" {
				t.Errorf("%s: block %s - %s", zone, at, p.Stop.In(loc))
			}
			if i > 0 && !all[i-1].Stop.Equal(p.Start) {
				t.Errorf("%s: a gap before %s", zone, at)
			}
			if p.Stop.Sub(p.Start) == 3*time.Hour && at.Sub(time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, loc))%(3*time.Hour) != 0 && next.Sub(next.AddDate(0, 0, -1)) == 24*time.Hour {
				t.Errorf("%s: block at %s is not on the day's hours", zone, at)
			}
		}
		if first, last := all[0], all[len(all)-1]; first.Start.After(now.Add(-30*time.Hour)) || !first.Stop.After(now.Add(-30*time.Hour)) ||
			!last.Start.Before(now.Add(fillAhead)) || last.Stop.Before(now.Add(fillAhead-time.Hour)) {
			t.Errorf("%s: from %s to %s", zone, first.Start, last.Stop)
		}
		// a part of it: the same blocks
		part := placeholders("x", v, loc, now.Add(20*time.Minute), now.Add(5*time.Hour), 0)
		if len(part) < 2 || len(part) > 3 {
			t.Fatalf("%s: %d blocks in five hours", zone, len(part))
		}
		for _, p := range part {
			found := false
			for _, q := range all {
				found = found || q.Start.Equal(p.Start) && q.Stop.Equal(p.Stop)
			}
			if !found {
				t.Errorf("%s: block %s of a part is none of the whole", zone, p.Start)
			}
		}
		if one := placeholders("x", v, loc, now, now.Add(24*time.Hour), 1); len(one) != 1 || one[0].Start.After(now) || !one[0].Stop.After(now) {
			t.Errorf("%s: the block now: %+v", zone, one)
		}
	}
}
