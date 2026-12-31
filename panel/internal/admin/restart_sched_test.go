package admin

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestRestartIsDue(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("tzdata missing")
	}
	utc := time.UTC
	at := func(s string) time.Time { // RFC3339 helper
		x, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	ptr := func(x time.Time) *time.Time { return &x }
	interval := func(h int) store.RestartSchedule { return store.RestartSchedule{Mode: "interval", EveryHours: h} }
	daily := func(clock string) store.RestartSchedule { return store.RestartSchedule{Mode: "daily", Time: clock} }
	weekly := func(clock string, days ...int) store.RestartSchedule {
		return store.RestartSchedule{Mode: "weekly", Time: clock, Days: days}
	}
	since := at("2026-10-20T10:00:00Z")

	for _, c := range []struct {
		name string
		sch  store.RestartSchedule
		last *time.Time
		now  time.Time
		loc  *time.Location
		want bool
	}{
		// interval
		{"interval: first run counts from the save", interval(12), nil, at("2026-10-20T21:59:00Z"), utc, false},
		{"interval: first run after every_hours", interval(12), nil, at("2026-10-20T22:00:00Z"), utc, true},
		{"interval: not yet since the last restart", interval(12), ptr(at("2026-10-21T00:00:00Z")), at("2026-10-21T11:59:00Z"), utc, false},
		{"interval: due since the last restart", interval(12), ptr(at("2026-10-21T00:00:00Z")), at("2026-10-21T12:00:30Z"), utc, true},
		{"interval: invalid hours never fire", interval(0), nil, at("2027-01-01T00:00:00Z"), utc, false},
		// daily, panel timezone Europe/Berlin (CEST, UTC+2 on 2026-10-21)
		{"daily: the minute in local time", daily("21:00"), nil, at("2026-10-21T19:00:10Z"), berlin, true},
		{"daily: same clock in UTC is a different minute", daily("21:00"), nil, at("2026-10-21T21:00:10Z"), berlin, false},
		{"daily: a minute early", daily("21:00"), nil, at("2026-10-21T18:59:50Z"), berlin, false},
		{"daily: a late tick still fires", daily("21:00"), nil, at("2026-10-21T19:04:00Z"), berlin, true},
		{"daily: saved in the afternoon waits for tomorrow", daily("03:00"), nil, at("2026-10-21T13:00:00Z"), berlin, false},
		{"daily: not twice (restarted at the due time, late tick)", daily("21:00"), ptr(at("2026-10-21T19:00:05Z")), at("2026-10-21T19:03:00Z"), berlin, false},
		{"daily: again the next day", daily("21:00"), ptr(at("2026-10-21T19:00:05Z")), at("2026-10-22T19:00:05Z"), berlin, true},
		{"daily: UTC panel", daily("21:00"), nil, at("2026-10-21T21:00:10Z"), utc, true},
		// weekly: 2026-10-21 is a Wednesday (ISO 3), 2026-10-25 a Sunday (7)
		{"weekly: a chosen weekday", weekly("03:00", 1, 3), nil, at("2026-10-21T01:00:20Z"), berlin, true},
		{"weekly: another weekday", weekly("03:00", 1, 5), nil, at("2026-10-21T01:00:20Z"), berlin, false},
		{"weekly: Sunday is 7", weekly("12:00", 7), nil, at("2026-10-25T11:00:00Z"), berlin, true},
		{"weekly: weekday judged in local time", weekly("00:30", 4), nil, at("2026-10-21T22:30:00Z"), berlin, true}, // Thu 00:30 CEST
		// the "not twice within a minute" rule holds for every mode
		{"never twice within a minute", interval(1), ptr(at("2026-10-21T12:00:00Z")), at("2026-10-21T12:00:40Z"), utc, false},
		{"off never fires", store.RestartSchedule{Mode: "off"}, nil, at("2026-10-21T12:00:00Z"), utc, false},
	} {
		got := restartIsDue(store.RestartCandidate{Schedule: c.sch, Since: since, LastAt: c.last}, c.now, c.loc, restartWindow)
		if got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// After a round of many restarts the next check comes late: what fell due
// meanwhile still runs, once.
func TestRestartAfterALongRound(t *testing.T) {
	daily := store.RestartSchedule{Mode: "daily", Time: "23:55"}
	due := time.Date(2026, 10, 21, 23, 55, 0, 0, time.UTC)
	late := due.Add(25 * time.Minute) // after midnight
	c := store.RestartCandidate{Schedule: daily}
	if restartIsDue(c, late, time.UTC, restartWindow) {
		t.Error("25 minutes late with a check a minute ago")
	}
	if !restartIsDue(c, late, time.UTC, 31*time.Minute) {
		t.Error("the restart is left out")
	}
	done := due.Add(20 * time.Minute)
	if c.LastAt = &done; restartIsDue(c, late, time.UTC, 31*time.Minute) {
		t.Error("restarted twice")
	}
	wed := store.RestartCandidate{Schedule: store.RestartSchedule{Mode: "weekly", Time: "23:55", Days: []int{3}}} // the 21st is a Wednesday
	if !restartIsDue(wed, late, time.UTC, 31*time.Minute) {
		t.Error("weekly: the day of the time counts, not the day of the check")
	}
}

func TestRestartScheduleValidate(t *testing.T) {
	for _, c := range []struct {
		in   store.RestartSchedule
		ok   bool
		want store.RestartSchedule
	}{
		{store.RestartSchedule{}, true, store.RestartSchedule{Mode: "off"}},
		{store.RestartSchedule{Mode: "off", EveryHours: 4, Time: "x"}, true, store.RestartSchedule{Mode: "off"}},
		{store.RestartSchedule{Mode: "interval", EveryHours: 12, Time: "21:00"}, true, store.RestartSchedule{Mode: "interval", EveryHours: 12}},
		{store.RestartSchedule{Mode: "interval"}, false, store.RestartSchedule{}},
		{store.RestartSchedule{Mode: "daily", Time: "21:00"}, true, store.RestartSchedule{Mode: "daily", Time: "21:00"}},
		{store.RestartSchedule{Mode: "daily", Time: "24:00"}, false, store.RestartSchedule{}},
		{store.RestartSchedule{Mode: "daily", Time: "9:00"}, false, store.RestartSchedule{}},
		{store.RestartSchedule{Mode: "weekly", Time: "03:00", Days: []int{5, 1, 5}}, true, store.RestartSchedule{Mode: "weekly", Time: "03:00", Days: []int{1, 5}}},
		{store.RestartSchedule{Mode: "weekly", Time: "03:00"}, false, store.RestartSchedule{}},
		{store.RestartSchedule{Mode: "weekly", Time: "03:00", Days: []int{0}}, false, store.RestartSchedule{}},
		{store.RestartSchedule{Mode: "hourly"}, false, store.RestartSchedule{}},
	} {
		got := c.in
		err := got.Validate()
		if (err == nil) != c.ok {
			t.Errorf("%+v: err %v, want ok=%v", c.in, err, c.ok)
			continue
		}
		if c.ok && (got.Mode != c.want.Mode || got.EveryHours != c.want.EveryHours || got.Time != c.want.Time || len(got.Days) != len(c.want.Days)) {
			t.Errorf("%+v: normalised to %+v, want %+v", c.in, got, c.want)
		}
	}
}
