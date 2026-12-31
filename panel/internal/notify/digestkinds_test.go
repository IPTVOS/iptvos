package notify

import (
	"testing"
	"time"
)

// TestDigestKinds: the kinds of a report's line add up to its problems of the
// last hour, however long a channel has them already.
func TestDigestKinds(t *testing.T) {
	s := &Service{dg: &digest{chans: map[string]*chanStat{}, listed: map[string]bool{}, on: true}}
	hit := func(key string) {
		s.count(Event{Type: TypeStream, Level: LevelWarning, Key: key, Args: map[string]string{"stream": "A"}, Link: "/channels/1"})
	}
	back := func(d time.Duration) { // time passes
		c := s.dg.chans["/channels/1"]
		for i := range c.hits {
			c.hits[i].at = c.hits[i].at.Add(-d)
		}
		for k := range c.last {
			c.last[k] = c.last[k].Add(-d)
		}
	}
	for range 12 { // every ten minutes for two hours
		hit("notify.stream_frozen")
		back(10 * time.Minute)
	}
	hit("notify.stream_looping")
	lines := s.dg.collect(1)
	if len(lines) != 1 || lines[0].Count != 6 || lines[0].Kinds["frozen"] != 5 || lines[0].Kinds["looping"] != 1 {
		t.Fatalf("one hour at one every ten minutes: %+v", lines)
	}
}
