package ffsrc

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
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
		return &schedule{epoch: epoch, durs: durs, cycle: 130 * m, bad: map[int]time.Time{}, fixed: []bool{false, false, true},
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
		{60*m - time.Second, 1, 2, 0, 0},                   // a joint a little early
		{60*m - 8*time.Second, 1, 2, 0, 0},                 // hardly shorter than it says
		{60*m - 20*time.Second, 1, 0, 0, 20 * time.Second}, // shorter: filled, the fixed one is on time
		{60*m + 20*time.Second, 1, 2, 20 * time.Second, 0}, // late: the guide is right
		{75 * m, 2, 0, 0, 15 * m},                          // the fixed one is shorter than it says
		{90 * m, 2, 1, 0, 0},
	} {
		s := mk()
		switch c.last { // the end of the slot that played
		case 0:
			s.airing = epoch.Add(50 * m)
		case 1:
			s.airing = epoch.Add(60 * m)
		case 2:
			s.airing = epoch.Add(90 * m)
		}
		if i, off, limit, _ := s.follow(epoch.Add(c.at), c.last); i != c.i || off != c.off || limit != c.limit {
			t.Errorf("after file %d at %v: file %d at %v for %v, want %d at %v for %v", c.last, c.at, i, off, limit, c.i, c.off, c.limit)
		}
	}
	one := &schedule{epoch: epoch, durs: durs[1:], cycle: 80 * m, bad: map[int]time.Time{},
		table: timetable.New(epoch, time.UTC, []timetable.Title{{Dur: durs[1]}, {Dur: durs[2], At: "12:00"}})}
	one.airing = epoch.Add(50 * m)
	if i, off, limit, _ := one.follow(epoch.Add(50*m+5*time.Second), 0); i != 0 || off != 5*time.Second || limit != 0 {
		t.Errorf("the only other title, a little late: file %d at %v for %v", i, off, limit)
	}
	// a fixed title that is over early does not come back after the filler
	s := mk()
	s.airing = epoch.Add(90 * m)
	if i, _, limit, back := s.follow(epoch.Add(63*m), 2); i != 0 || limit != 27*m || back {
		t.Errorf("over after 3 of 30 minutes: file %d for %v, back %v", i, limit, back)
	}
	if i, _, limit, back := s.next(epoch.Add(70*m), 0); i != 1 || limit != 20*m || back {
		t.Errorf("after the filler: file %d for %v, back %v", i, limit, back)
	}
	// a short slot before a fixed time is not passed over
	short := &schedule{epoch: epoch, durs: []time.Duration{59*m + 35*time.Second, 50 * m, 30 * m}, cycle: 140 * m, bad: map[int]time.Time{},
		table: timetable.New(epoch, time.UTC, []timetable.Title{{Dur: 59*m + 35*time.Second}, {Dur: 50 * m}, {Dur: 30 * m, At: "01:00"}})}
	short.airing = epoch.Add(59*m + 35*time.Second)
	if i, off, limit, _ := short.follow(epoch.Add(59*m+35*time.Second), 0); i != 1 || off != 0 || limit != 25*time.Second {
		t.Errorf("25 seconds before the fixed time: file %d at %v for %v", i, off, limit)
	}
	// this server's clock is behind
	if i, off, _, ok := mk().at(epoch.Add(-time.Second)); i != 0 || off != 0 || ok {
		t.Errorf("before the epoch: file %d at %v, %v", i, off, ok)
	}
	// another fixed title does not fill in
	two := &schedule{epoch: epoch, durs: durs, cycle: 130 * m, bad: map[int]time.Time{}, fixed: []bool{true, true, false},
		table: timetable.New(epoch, time.UTC, []timetable.Title{{Dur: durs[0], At: "01:00"}, {Dur: durs[1], At: "01:00"}, {Dur: durs[2]}})}
	two.failed(0, epoch.Add(61*m))
	if i, _, _, back := two.next(epoch.Add(61*m), 0); i != 2 || back {
		t.Errorf("a broken episode: file %d, back %v", i, back)
	}
	s = mk()
	s.failed(2, epoch.Add(61*m))
	if i, _, limit, back := s.next(epoch.Add(61*m), 2); i != 0 || limit != 29*m || back {
		t.Errorf("a broken fixed title: file %d for %v, back %v", i, limit, back)
	}
	if i, off, limit, back := s.next(epoch.Add(91*m), 0); i != 1 || off != m || limit != 0 || !back {
		t.Errorf("after its time: file %d at %v for %v, back %v", i, off, limit, back)
	}
}

// TestFixedTimePlays: a title with a fixed time begins on the minute, cutting
// off the one before it.
func TestFixedTimePlays(t *testing.T) {
	needFFmpeg(t)
	root := t.TempDir()
	makeFile(t, filepath.Join(root, "film.mp4"), "testsrc2", 440, 100, "")
	makeFile(t, filepath.Join(root, "news.mp4"), "testsrc", 880, 5, "")
	r := testRunner(t)
	r.Root = root
	now := time.Now().UTC()
	at := now.Add(20 * time.Second).Truncate(time.Minute).Add(time.Minute)
	spec := source.Spec{URL: "playout:", Playout: &source.Playout{Epoch: now, Zone: "UTC", Files: []source.PlayoutFile{
		{Path: "film.mp4", DurationMS: 100_000}, {Path: "news.mp4", DurationMS: 5_000, At: at.Format("15:04")}}}}
	ctx, cancel := context.WithDeadline(t.Context(), at.Add(8*time.Second))
	defer cancel()
	var joints []time.Time
	_ = r.Run(ctx, spec, func() time.Duration { return 2 * time.Second }, func(b []byte) {
		if len(b) == 0 {
			joints = append(joints, time.Now())
		}
		source.PutBatch(b)
	})
	if len(joints) != 2 {
		t.Fatalf("joints %v, want one into and one out of the news at %v", joints, at)
	}
	for i, want := range []time.Time{at, at.Add(5 * time.Second)} {
		if d := joints[i].Sub(want); d < -2500*time.Millisecond || d > 1500*time.Millisecond { // the pacer runs up to its lead ahead
			t.Errorf("joint %d is off by %v", i+1, d)
		}
	}
}
