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
