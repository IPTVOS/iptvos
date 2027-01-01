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

// A channel reported as unstable every five minutes for the failures of the
// last hours counts once per window; what goes on now counts per episode.
func TestDigestCountsWindowOnce(t *testing.T) {
	s := &Service{queue: make(chan Event, 100), sent: map[string]time.Time{},
		dg: &digest{chans: map[string]*chanStat{}, listed: map[string]bool{}, on: true}}
	hour := func(link, key, level, dedupe string, window time.Duration) {
		for range 12 {
			s.Notify(Event{Type: TypeStream, Level: level, Key: "notify." + key, Args: map[string]string{"stream": "A"}, Link: link, Dedupe: dedupe, Window: window})
			kind := eventKind("notify." + key)
			for _, last := range []map[string]time.Time{s.dg.chans[link].last, s.dg.day[link].last} { // 5 minutes pass
				if at, ok := last[kind]; ok {
					last[kind] = at.Add(-digestEpisode - time.Second)
				}
			}
		}
	}
	hour("/channels/1", "stream_unstable", LevelWarning, "stream_unstable:1", 6*time.Hour)
	if n := len(s.dg.chans["/channels/1"].hits); n != 1 {
		t.Fatalf("unstable: %d problems in the report, want 1", n)
	}
	if n := s.dg.day["/channels/1"].hits; n != 1 {
		t.Fatalf("unstable: %d problems in the daily e-mail, want 1", n)
	}
	// the window ended: it counts again
	s.sent["count:stream_unstable:1"] = time.Now().Add(-7 * time.Hour)
	hour("/channels/1", "stream_unstable", LevelWarning, "stream_unstable:1", 6*time.Hour)
	if n := len(s.dg.chans["/channels/1"].hits); n != 2 {
		t.Fatalf("unstable in the next window: %d problems, want 2", n)
	}
	hour("/channels/2", "stream_frozen", LevelWarning, "stream_frozen:2", time.Hour)
	if n := len(s.dg.chans["/channels/2"].hits); n != 12 {
		t.Fatalf("frozen for an hour: %d problems, want 12", n)
	}
	hour("/channels/3", "streams_dead", LevelCritical, "dead:3", 6*time.Hour)
	if n := len(s.dg.chans["/channels/3"].hits); n != 12 || !s.dg.chans["/channels/3"].down {
		t.Fatalf("down: %d problems, want 12, down %v", n, s.dg.chans["/channels/3"].down)
	}
	if len(s.queue) != 0 {
		t.Fatalf("%d messages although the report is on", len(s.queue))
	}
	// report off: sent once, although it was counted
	s.dg.on = false
	hour("/channels/1", "stream_unstable", LevelWarning, "stream_unstable:1", 6*time.Hour)
	if len(s.queue) != 1 {
		t.Fatalf("report off: %d messages, want 1", len(s.queue))
	}
}

// The message about the channels the checks found broken is sent at once: it is
// no event of one channel for the stream report.
func TestCheckSummaryIsNoChannelEvent(t *testing.T) {
	ev := Event{Type: TypeStream, Level: LevelWarning, Key: "notify.stream_checks_failed", Args: map[string]string{"n": "2", "names": "a, b"}, Link: "/channels?health=dead"}
	if channelEvent(ev) || incidentKey(ev) != "" {
		t.Error("the summary goes to the stream report or opens an incident")
	}
}
