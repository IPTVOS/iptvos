package ffsrc

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/timetable"
)

// A list with a fixed time: what fills the time before it is cut off in time,
// a file that ends early or breaks leaves the rest of its slot to others, and
// the fixed title begins on the minute.
func TestFixedTimes(t *testing.T) {
	m := time.Minute
	epoch := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	durs := []time.Duration{50 * m, 50 * m, 30 * m}
	mk := func() *schedule {
		return &schedule{epoch: epoch, durs: durs, cycle: 130 * m, bad: map[int]time.Time{},
			table: timetable.New(epoch, time.UTC, []timetable.Title{{Dur: durs[0]}, {Dur: durs[1]}, {Dur: durs[2], At: "01:00"}})}
	}
	// 00:00 A, 00:50 B (cut), 01:00 C, 01:30 B, 02:20 A …
	for _, c := range []struct {
		at         time.Duration
		last, i    int
		off, limit time.Duration
	}{
		{50 * m, 0, 1, 0, 10 * m},
		{50*m + 4*time.Second, 0, 1, 4 * time.Second, 10*m - 4*time.Second},
		{60 * m, 1, 2, 0, 0},
		{60*m - 10*time.Second, 1, 2, 0, 0},                // a little early
		{60*m + 20*time.Second, 1, 2, 20 * time.Second, 0}, // late: the guide is right
		{75 * m, 2, 0, 0, 15 * m},                          // the fixed one is shorter than it says
		{90 * m, 2, 1, 0, 0},
	} {
		if i, off, limit := mk().follow(epoch.Add(c.at), c.last); i != c.i || off != c.off || limit != c.limit {
			t.Errorf("after file %d at %v: file %d at %v for %v, want %d at %v for %v", c.last, c.at, i, off, limit, c.i, c.off, c.limit)
		}
	}
	s := mk()
	s.failed(2, epoch.Add(61*m))
	if i, _, limit, back := s.next(epoch.Add(61*m), 2); i != 0 || limit != 29*m || back {
		t.Errorf("a broken fixed title: file %d for %v, back %v", i, limit, back)
	}
	if i, off, limit, back := s.next(epoch.Add(91*m), 0); i != 1 || off != m || limit != 0 || !back {
		t.Errorf("after its time: file %d at %v for %v, back %v", i, off, limit, back)
	}
}
