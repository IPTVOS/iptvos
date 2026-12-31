package notify

import (
	"testing"
	"time"
)

func TestWatcherDebounce(t *testing.T) {
	w := newWatcher()
	cpu := func(v string) Issue {
		return Issue{Level: LevelWarning, Key: "admin.issue_cpu", Server: "Main", Args: map[string]string{"server": "Main", "value": v}}
	}
	// A warning is reported after it lasted raiseWarning polls, once,
	// even though its value changes.
	for i := 1; i <= raiseWarning; i++ {
		evs := w.step([]Issue{cpu(string(rune('0' + i)))})
		if i < raiseWarning && len(evs) != 0 {
			t.Fatalf("poll %d: reported too early: %+v", i, evs)
		}
		if i == raiseWarning && (len(evs) != 1 || evs[0].Key != "notify.health_cpu") {
			t.Fatalf("poll %d: want one cpu event, got %+v", i, evs)
		}
	}
	if evs := w.step([]Issue{cpu("99")}); len(evs) != 0 {
		t.Fatalf("reported twice: %+v", evs)
	}
	// Recovery after resolveAfter polls without the issue.
	if evs := w.step(nil); len(evs) != 0 {
		t.Fatalf("resolved too early: %+v", evs)
	}
	evs := w.step(nil)
	if len(evs) != 1 || evs[0].Level != LevelResolved || evs[0].Key != "notify.resolved_cpu" {
		t.Fatalf("want resolved event, got %+v", evs)
	}
}

func TestWatcherShortBlipIsSilent(t *testing.T) {
	w := newWatcher()
	off := Issue{Level: LevelCritical, Key: "admin.issue_offline", Server: "LB1", Args: map[string]string{"server": "LB1"}}
	if evs := w.step([]Issue{off}); len(evs) != 0 {
		t.Fatalf("critical reported after one poll: %+v", evs)
	}
	// Gone again: nothing was reported, so nothing is resolved either.
	for i := 0; i < 3; i++ {
		if evs := w.step(nil); len(evs) != 0 {
			t.Fatalf("unexpected event: %+v", evs)
		}
	}
	// A critical problem is reported after two polls.
	w.step([]Issue{off})
	if evs := w.step([]Issue{off}); len(evs) != 1 || evs[0].Level != LevelCritical {
		t.Fatalf("want critical event, got %+v", evs)
	}
}

// A reported warning that gets critical is reported once more, whatever the
// value does after that; one open from before a restart too.
func TestWatcherEscalates(t *testing.T) {
	disk := func(level, v string) []Issue {
		return []Issue{{Level: level, Key: "admin.issue_disk", Server: "Main", Args: map[string]string{"server": "Main", "value": v}}}
	}
	reported := newWatcher()
	n := 0
	for range raiseWarning {
		n += len(reported.step(disk(LevelWarning, "86")))
	}
	if n != 1 {
		t.Fatalf("warning: %d events, want 1", n)
	}
	warning, critical := disk(LevelWarning, "86")[0], disk(LevelCritical, "97")[0]
	restarted := newWatcher()
	restarted.state[warning.identity()] = &tracked{reported: true, level: LevelWarning, issue: warning}
	for name, w := range map[string]*watcher{"running": reported, "restarted": restarted} {
		if evs := w.step(disk(LevelCritical, "95")); len(evs) != 0 {
			t.Fatalf("%s: critical reported after one poll: %+v", name, evs)
		}
		evs := w.step(disk(LevelCritical, "97"))
		if len(evs) != 1 || evs[0].Level != LevelCritical || evs[0].Incident != "health:"+warning.identity() {
			t.Fatalf("%s: want one critical event of the same incident, got %+v", name, evs)
		}
		for i := range 20 { // down to a warning and up again
			level := LevelWarning
			if i%6 > 2 {
				level = LevelCritical
			}
			if evs := w.step(disk(level, "90")); len(evs) != 0 {
				t.Fatalf("%s: reported again: %+v", name, evs)
			}
		}
	}
	// critical before the restart: nothing new
	w := newWatcher()
	w.state[critical.identity()] = &tracked{reported: true, level: LevelCritical, issue: critical}
	for range 5 {
		if evs := w.step(disk(LevelCritical, "97")); len(evs) != 0 {
			t.Fatalf("reported again after a restart: %+v", evs)
		}
	}
}

func TestInfoIgnored(t *testing.T) {
	w := newWatcher()
	for i := 0; i < 10; i++ {
		if evs := w.step([]Issue{{Level: LevelInfo, Key: "admin.issue_agent_outdated"}}); len(evs) != 0 {
			t.Fatalf("info issue reported: %+v", evs)
		}
	}
}

func TestRateLimit(t *testing.T) {
	s := &Service{burst: map[int][]time.Time{}, held: map[int]int{}}
	for i := 0; i < burstPerChan; i++ {
		if _, ok := s.allow(1); !ok {
			t.Fatalf("message %d blocked", i)
		}
	}
	if _, ok := s.allow(1); ok {
		t.Fatal("limit not applied")
	}
	if _, ok := s.allow(2); !ok {
		t.Fatal("other channel blocked")
	}
	if s.held[1] != 1 {
		t.Fatalf("held = %d, want 1", s.held[1])
	}
}
