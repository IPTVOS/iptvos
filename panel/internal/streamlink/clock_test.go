package streamlink

import (
	"testing"
	"time"
)

func TestClockWatch(t *testing.T) {
	now := time.Now()
	run := func(off time.Duration, ways ...time.Duration) *ServerIssue {
		var c clockWatch
		for i := range clockReports {
			way := 20 * time.Millisecond
			if len(ways) > 0 {
				way = ways[i%len(ways)]
			}
			at := now.Add(time.Duration(i) * time.Second)
			c.seen(at.Add(off-way), at)
		}
		return c.issue()
	}
	for _, c := range []struct {
		name  string
		off   time.Duration
		ways  []time.Duration
		level string
		value string
	}{
		{"right", 0, nil, "", ""},
		{"a slow link is no wrong clock", 0, []time.Duration{4 * time.Second, 100 * time.Millisecond}, "", ""},
		{"a little behind", -1600 * time.Millisecond, nil, "warning", "1.6"},
		{"behind", -3 * time.Second, nil, "critical", "3.0"},
		{"a little ahead", 4 * time.Second, nil, "", ""},
		{"ahead", 8 * time.Second, nil, "warning", "8.0"},
		{"far ahead", time.Hour, nil, "critical", "3600.0"},
	} {
		is := run(c.off, c.ways...)
		if c.level == "" {
			if is != nil {
				t.Errorf("%s: %+v", c.name, is)
			}
			continue
		}
		if is == nil || is.Level != c.level || is.Args["value"] != c.value || !is.Alarm || is.Since == nil {
			t.Errorf("%s: %+v", c.name, is)
		}
	}
	// too few reports say nothing; a clock set right clears it
	var c clockWatch
	c.seen(now.Add(-time.Minute), now)
	if c.issue() != nil {
		t.Fatal("one report is no proof")
	}
	for range clockReports {
		c.seen(now.Add(-time.Minute), now)
	}
	if c.issue() == nil {
		t.Fatal("a minute behind")
	}
	c.seen(now, now)
	if c.issue() != nil || !c.since.IsZero() {
		t.Fatal("set right, still wrong")
	}
}
