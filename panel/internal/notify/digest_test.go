package notify

import (
	"testing"
	"time"
)

func TestDigestCount(t *testing.T) {
	s := &Service{dg: &digest{chans: map[string]*chanStat{}, listed: map[string]bool{}, on: true}}
	ev := func(key, name, link, level string) Event {
		return Event{Type: TypeStream, Level: level, Key: key, Args: map[string]string{"stream": name}, Link: link}
	}
	// a single hiccup: not listed
	s.count(ev("notify.stream_frozen", "A", "/channels/1", LevelWarning))
	// the same problem again at once: one episode
	s.count(ev("notify.stream_frozen", "A", "/channels/1", LevelWarning))
	// B: many problems (older episodes put back in time)
	for i := 0; i < 6; i++ {
		s.count(ev("notify.stream_backup", "B", "/channels/2?tab=source", LevelWarning))
		s.dg.chans["/channels/2"].last["backup"] = time.Now().Add(-digestEpisode - time.Second)
	}
	// C: down once – listed while down
	s.count(ev("notify.stream_down", "C", "/channels/3", LevelCritical))
	// not a channel event: passes through
	if s.count(Event{Type: TypeHealth, Level: LevelWarning, Key: "notify.x", Link: "/servers"}); channelEvent(Event{Type: TypeHealth}) {
		t.Fatal("health counted as a channel event")
	}
	lines := s.dg.collect(5)
	if len(lines) != 2 || lines[0].Name != "C" || !lines[0].Down || lines[1].Name != "B" || lines[1].Count != 6 || !lines[1].New {
		t.Fatalf("got %+v", lines)
	}
	if s.dg.chans["/channels/1"].kinds["frozen"] != 1 {
		t.Fatalf("A: %+v", s.dg.chans["/channels/1"])
	}
	// C plays again: no longer listed; B is not new the second time
	s.count(ev("notify.stream_back", "C", "/channels/3", LevelResolved))
	lines = s.dg.collect(5)
	if len(lines) != 1 || lines[0].Name != "B" || lines[0].New {
		t.Fatalf("second report: %+v", lines)
	}
	// D was down before the panel restarted: down again in the report without a new problem
	down := ev("notify.streams_dead", "D", "/channels/4", LevelCritical)
	down.Repeat = true
	s.count(down)
	if lines = s.dg.collect(5); len(lines) != 2 || lines[0].Name != "D" || !lines[0].Down || lines[0].Count != 0 {
		t.Fatalf("still down: %+v", lines)
	}
	// reports off: nothing is taken
	s.dg.on = false
	if s.count(ev("notify.stream_frozen", "A", "/channels/1", LevelWarning)) {
		t.Fatal("counted while off")
	}
}
