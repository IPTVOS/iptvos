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
	one := &schedule{epoch: epoch, durs: durs[1:], cycle: 80 * m, bad: map[int]time.Time{},
		table: timetable.New(epoch, time.UTC, []timetable.Title{{Dur: durs[1]}, {Dur: durs[2], At: "12:00"}})}
	if i, off, limit := one.follow(epoch.Add(50*m+5*time.Second), 0); i != 0 || off != 5*time.Second || limit != 0 {
		t.Errorf("the only other title, a little late: file %d at %v for %v", i, off, limit)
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
