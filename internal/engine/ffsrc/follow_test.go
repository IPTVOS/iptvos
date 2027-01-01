package ffsrc

import (
	"testing"
	"time"
)

func TestScheduleFollow(t *testing.T) {
	epoch := time.Unix(1_700_000_000, 0)
	s := &schedule{epoch: epoch, durs: []time.Duration{20 * time.Minute, 30 * time.Minute, 10 * time.Minute}, cycle: time.Hour, bad: map[int]time.Time{}}
	for _, c := range []struct {
		name string
		at   time.Duration
		last int
		i    int
		off  time.Duration
	}{
		{"on time", 20 * time.Minute, 0, 1, 0},
		{"a little late", 20*time.Minute + 5*time.Second, 0, 1, 0},
		{"late", 20*time.Minute + 40*time.Second, 0, 1, 40 * time.Second},
		{"early", 19*time.Minute + 30*time.Second, 0, 1, 0},
		{"a whole file late", 51 * time.Minute, 0, 2, time.Minute},
		{"late at the loop's start", time.Hour + time.Minute, 2, 0, time.Minute},
		{"early at the loop's start", 59*time.Minute + 50*time.Second, 2, 0, 0},
	} {
		if i, off := s.follow(epoch.Add(c.at), c.last); i != c.i || off != c.off {
			t.Errorf("%s: file %d at %v, want %d at %v", c.name, i, off, c.i, c.off)
		}
	}
	// one file, an hour shorter than the list says: again from its start
	short := &schedule{epoch: epoch, durs: []time.Duration{2 * time.Hour}, cycle: 2 * time.Hour}
	if i, off := short.follow(epoch.Add(time.Hour), 0); i != 0 || off != 0 {
		t.Errorf("a file that ended early: %d at %v", i, off)
	}
	if _, off := short.follow(epoch.Add(2*time.Hour+time.Minute), 0); off != time.Minute {
		t.Errorf("a loop a minute late: at %v", off)
	}
	none := &schedule{durs: make([]time.Duration, 2)}
	if i, off := none.follow(epoch, 1); i != 0 || off != 0 {
		t.Errorf("without a schedule: file %d at %v", i, off)
	}
}
