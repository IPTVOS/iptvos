package streamlink

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func at(t *testing.T, loc *time.Location, s string) time.Time {
	t.Helper()
	v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func ptr[T any](v T) *T { return &v }

// A rule's day and time are those of the panel's clock, also on the days the
// clocks change: the programme at 20:15 is taken before and after, although
// it is an hour earlier in UTC; a night window goes over midnight.
func TestRuleTakesByThePanelsClock(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	evening := recRule{GuideTitle: "the evening show", FromMinute: ptr(20 * 60), ToMinute: ptr(21 * 60)}
	for day, want := range map[string]bool{
		"2027-03-27 20:15": true, // winter time
		"2027-03-28 20:15": true, // the clocks went forward that morning
		"2027-03-29 20:15": true,
		"2027-10-31 20:15": true, // and back
		"2027-03-28 19:59": false,
		"2027-03-28 21:01": false,
	} {
		p := store.EPGProgramme{Title: " The Evening Show ", Start: at(t, loc, day).UTC()}
		if got := evening.takes(p, loc); got != want {
			t.Errorf("%s: %v, want %v", day, got, want)
		}
	}
	if before, after := at(t, loc, "2027-03-27 20:15").UTC(), at(t, loc, "2027-03-28 20:15").UTC(); after.Sub(before) != 23*time.Hour {
		t.Fatalf("the test's days: %v apart", after.Sub(before))
	}
	if evening.takes(store.EPGProgramme{Title: "Another", Start: at(t, loc, "2027-03-27 20:15")}, loc) {
		t.Error("another title taken")
	}
	// weekdays: 2027-03-28 is a Sunday there, and still Saturday in a zone far west
	sundays := recRule{GuideTitle: "x", Weekdays: []int16{0}}
	if p := (store.EPGProgramme{Title: "x", Start: at(t, loc, "2027-03-28 00:30")}); !sundays.takes(p, loc) || sundays.takes(p, time.FixedZone("west", -8*3600)) {
		t.Error("the weekday is not the panel's")
	}
	night := recRule{GuideTitle: "x", FromMinute: ptr(23 * 60), ToMinute: ptr(60)}
	for clock, want := range map[string]bool{"23:30": true, "00:45": true, "01:01": false, "22:59": false} {
		if got := night.takes(store.EPGProgramme{Title: "x", Start: at(t, loc, "2027-05-05 "+clock)}, loc); got != want {
			t.Errorf("night %s: %v", clock, got)
		}
	}
}

// A plan follows its programme when the guide moves it, until it begins;
// while it records only its end moves. Two episodes in a row keep their order.
func TestFollowGuide(t *testing.T) {
	t0 := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	h := func(d time.Duration) time.Time { return t0.Add(d) }
	plan := func(start, end time.Duration) plannedRec {
		s := h(start)
		return plannedRec{GuideTitle: "Show", GuideStart: &s, Start: s, End: h(end), Pre: 2, Post: 10, State: planPlanned}
	}
	guide := func(spans ...time.Duration) (out []store.EPGProgramme) {
		for i := 0; i < len(spans); i += 2 {
			out = append(out, store.EPGProgramme{Title: "show", Start: h(spans[i]), Stop: h(spans[i+1])})
		}
		return append(out, store.EPGProgramme{Title: "Other", Start: h(8 * time.Hour), Stop: h(9 * time.Hour)})
	}

	p := plan(8*time.Hour, 9*time.Hour)
	if followGuide(&p, guide(8*time.Hour, 9*time.Hour), map[int64]bool{}, t0) {
		t.Error("changed although the guide is the same")
	}
	if !followGuide(&p, guide(8*time.Hour+20*time.Minute, 9*time.Hour+40*time.Minute), map[int64]bool{}, t0) ||
		!p.Start.Equal(h(8*time.Hour+20*time.Minute)) || !p.End.Equal(h(9*time.Hour+40*time.Minute)) || !p.GuideStart.Equal(p.Start) {
		t.Errorf("not moved with the guide: %v – %v", p.Start, p.End)
	}
	// too far away is another broadcast; a guide without it leaves the plan alone
	p = plan(8*time.Hour, 9*time.Hour)
	if followGuide(&p, guide(20*time.Hour, 21*time.Hour), map[int64]bool{}, t0) || followGuide(&p, nil, map[int64]bool{}, t0) || !p.Start.Equal(h(8*time.Hour)) {
		t.Error("followed a broadcast a day away, or an empty guide")
	}
	// two in a row, both moved by ten minutes: each keeps its own
	a, b := plan(8*time.Hour, 8*time.Hour+30*time.Minute), plan(8*time.Hour+30*time.Minute, 9*time.Hour)
	g := guide(8*time.Hour+10*time.Minute, 8*time.Hour+40*time.Minute, 8*time.Hour+40*time.Minute, 9*time.Hour+10*time.Minute)
	taken := map[int64]bool{}
	followGuide(&a, g, taken, t0)
	followGuide(&b, g, taken, t0)
	if !a.Start.Equal(h(8*time.Hour+10*time.Minute)) || !b.Start.Equal(h(8*time.Hour+40*time.Minute)) || !b.End.Equal(h(9*time.Hour+10*time.Minute)) {
		t.Errorf("two in a row: %v, %v", a.Start, b.Start)
	}
	// it records: a later end is taken, a new start or an earlier end is not
	p = plan(time.Minute, time.Hour)
	p.State = planRecording
	if !followGuide(&p, guide(time.Minute, 90*time.Minute), map[int64]bool{}, h(10*time.Minute)) || !p.End.Equal(h(90*time.Minute)) || !p.Start.Equal(h(time.Minute)) {
		t.Errorf("the end was not extended: %v", p.End)
	}
	if followGuide(&p, guide(time.Minute, 30*time.Minute), map[int64]bool{}, h(10*time.Minute)) || followGuide(&p, guide(30*time.Minute, 3*time.Hour), map[int64]bool{}, h(10*time.Minute)) {
		t.Error("a running recording was shortened or moved")
	}
	// entered by hand: the guide does not touch it
	p = plan(8*time.Hour, 9*time.Hour)
	p.GuideTitle = ""
	if followGuide(&p, guide(8*time.Hour+20*time.Minute, 9*time.Hour), map[int64]bool{}, t0) {
		t.Error("a plan entered by hand followed the guide")
	}
}

// What a rule takes: every episode once, with numbers for a series (the
// guide's, else counted on), and with "only new" neither repeats nor what
// it has.
func TestRuleHits(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	prog := func(after time.Duration, sub string, season, episode, shown int) store.EPGProgramme {
		return store.EPGProgramme{Title: "Show", SubTitle: sub, Start: now.Add(after), Stop: now.Add(after + time.Hour), Season: season, Episode: episode, Shown: shown}
	}
	r := recRule{ID: 7, StreamID: 3, GuideTitle: "show", LibraryID: 2, Title: "The Show", Season: 4, Pre: 1, Post: 5, ViewersFirst: true}
	guide := []store.EPGProgramme{
		prog(-time.Hour, "on now", 0, 0, 0), // begun: not taken
		prog(day, "a", 0, 0, 0),
		{Title: "News", Start: now.Add(day + time.Hour), Stop: now.Add(day + 2*time.Hour)},
		prog(2*day, "b", 0, 0, 0),
		prog(3*day, "c", 2, 9, 0),
	}
	hits := ruleHits(r, guide, nil, true, time.UTC, now)
	if len(hits) != 3 {
		t.Fatalf("%d hits: %+v", len(hits), hits)
	}
	for i, want := range [][2]int{{4, 1}, {4, 2}, {2, 9}} {
		p := hits[i].Plan
		if hits[i].Skip != "" || p.Season != want[0] || p.Episode != want[1] || p.Title != "The Show" || p.Pre != 1 || p.Post != 5 || !p.ViewersFirst ||
			*p.RuleID != 7 || *p.StreamID != 3 || !p.GuideStart.Equal(guide[i+1+min(i, 1)].Start) {
			t.Errorf("hit %d: %+v", i, hits[i])
		}
	}
	// the numbers go on after what it has, and what it has is not planned twice
	had := []plannedRec{{Season: 4, Episode: 11, SubTitle: "a", State: planDone, Start: now.Add(-7 * day), End: now.Add(-7*day + time.Hour)},
		{State: planCancelled, GuideStart: ptr(now.Add(2 * day)), Start: now.Add(2 * day), End: now.Add(2*day + time.Hour)}}
	hits = ruleHits(r, guide, had, true, time.UTC, now)
	if hits[0].Skip != "" || hits[0].Plan.Episode != 12 || hits[1].Skip != "planned" {
		t.Errorf("after what it has: %+v", hits[:2])
	}
	// only new ones
	r.OnlyNew = true
	guide = []store.EPGProgramme{prog(day, "a", 0, 0, 0), prog(2*day, "d", 0, 0, store.EPGRepeat), prog(3*day, "e", 4, 11, store.EPGNew), prog(4*day, "f", 0, 0, 0)}
	hits = ruleHits(r, guide, had[:1], true, time.UTC, now)
	if got := []string{hits[0].Skip, hits[1].Skip, hits[2].Skip, hits[3].Skip}; got[0] != "recorded" || got[1] != "repeat" || got[2] != "recorded" || got[3] != "" {
		t.Errorf("only new: %v", got)
	}
	// films: each a title of its own
	hits = ruleHits(recRule{GuideTitle: "Show", Title: "Film Night"}, []store.EPGProgramme{prog(day, "One", 0, 0, 0), prog(2*day, "", 0, 0, 0)}, nil, false, time.UTC, now)
	if hits[0].Plan.Title != "Film Night · One" || hits[1].Plan.Title != "Film Night · 2027-01-12 12.00" || hits[0].Plan.Episode != 0 {
		t.Errorf("films: %q, %q", hits[0].Plan.Title, hits[1].Plan.Title)
	}
	// a repeat is a title of its own too: the second of a name gets its day and time
	hits = ruleHits(recRule{GuideTitle: "Show", Title: "Film Night"}, []store.EPGProgramme{prog(day, "One", 0, 0, 0), prog(day+6*time.Hour, "One", 0, 0, 0),
		prog(2*day, "", 0, 0, 0), prog(2*day+6*time.Hour, "", 0, 0, 0)}, nil, false, time.UTC, now)
	names := map[string]bool{}
	for _, h := range hits {
		names[h.Plan.Title] = h.Skip == ""
	}
	if len(names) != 4 || !names["Film Night · One · 2027-01-11 18.00"] {
		t.Errorf("repeats of a film: %v", names)
	}
	// a series has an episode once: the guide's number again is left out, also without "only new"
	hits = ruleHits(recRule{GuideTitle: "Show", Title: "The Show", Season: 2}, []store.EPGProgramme{prog(day, "", 2, 5, 0), prog(day+6*time.Hour, "", 2, 5, 0),
		prog(2*day, "", 0, 0, 0)}, nil, true, time.UTC, now)
	if hits[0].Skip != "" || hits[1].Skip != "recorded" || hits[2].Skip != "" || hits[2].Plan.Episode != 6 {
		t.Errorf("the same episode twice: %+v", hits)
	}
}

// A rule keeps the last N episodes or N days of what it recorded.
func TestRuleExpired(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	var done []plannedRec
	for i := range 5 { // 0: today … 4: four days ago
		end := now.Add(-time.Duration(i)*24*time.Hour - time.Hour)
		done = append(done, plannedRec{ID: int64(i), End: end, FinishedAt: &end})
	}
	ids := func(list []plannedRec) (out []int64) {
		for _, p := range list {
			out = append(out, p.ID)
		}
		return out
	}
	if got := ids(ruleExpired(recRule{Keep: "last", KeepN: 3}, done, now)); len(got) != 2 || got[0] != 3 || got[1] != 4 {
		t.Errorf("last 3: %v", got)
	}
	if got := ids(ruleExpired(recRule{Keep: "days", KeepN: 2}, done, now)); len(got) != 3 || got[0] != 2 {
		t.Errorf("2 days: %v", got)
	}
	if got := ruleExpired(recRule{Keep: "all"}, done, now); got != nil {
		t.Errorf("keep all: %v", got)
	}
	// what was recorded before the setting was made stays, unless the operator named it
	since := now.Add(-50 * time.Hour) // 0, 1 and 2 are newer
	if got := ids(ruleExpired(recRule{Keep: "last", KeepN: 1, KeepSince: since}, done, now)); len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Errorf("last 1 since two days: %v", got)
	}
	done[4].Expires = true
	if got := ids(ruleExpired(recRule{Keep: "days", KeepN: 1, KeepSince: now}, done, now)); len(got) != 1 || got[0] != 4 {
		t.Errorf("named in the confirmation: %v", got)
	}
}

// What the recording plans ask of a channel: the data stays for the longest
// plan and a while, and a viewer's channel goes first only when every plan
// on it says so.
func TestPlannedOf(t *testing.T) {
	t0 := time.Date(2027, 1, 10, 20, 0, 0, 0, time.UTC)
	plan := func(ch int64, state string, minutes int, first bool) plannedRec {
		return plannedRec{StreamID: &ch, State: state, Start: t0, End: t0.Add(time.Duration(minutes) * time.Minute), Pre: 2, Post: 10, ViewersFirst: first}
	}
	got := plannedOf([]plannedRec{plan(1, planRecording, 60, true), plan(1, planRecording, 90, false), plan(2, planRecording, 30, true),
		plan(3, planPlanned, 30, false), plan(4, planSaving, 30, false)})
	spare := int((planLead + planSpare) / time.Minute)
	if len(got) != 3 || got[1].Minutes != 90+12+spare+1 || got[1].Yields || got[2].Minutes != 30+12+spare+1 || !got[2].Yields || !got[1].on() || got[4].on() {
		t.Fatalf("%+v", got)
	}
	// a long plan whose part is not a file yet and a short one that records: the server keeps the long one's start
	long, short := plan(5, planSaving, 180, true), plan(5, planRecording, 30, true)
	short.Start, short.End = t0.Add(185*time.Minute), t0.Add(215*time.Minute)
	if n := plannedOf([]plannedRec{long, short})[5]; !n.on() || n.Minutes != 215+12+spare+1 {
		t.Fatalf("a short plan after a long one: %+v", n)
	}
	// a plan that waits for its server after its end does not keep the channel running
	waits := plan(6, planRecording, 30, true)
	waits.Error = planErrWaiting
	if n := plannedOf([]plannedRec{waits})[6]; n.on() || n.Minutes == 0 {
		t.Fatalf("a waiting plan: %+v", n)
	}
	// a channel with catch-up is recorded anyway: the plan changes nothing
	lc := withRecording(uplink.Channel{ID: "c1"}, recSettings{Days: 3})
	if lc = withPlan(lc, got[1]); lc.TimeshiftDays != 3 || lc.RecordMinutes != 0 || lc.RecordYields {
		t.Errorf("a channel with catch-up: %+v", lc)
	}
	if lc = withPlan(uplink.Channel{ID: "c2"}, got[2]); !lc.Record || lc.TimeshiftDays != 1 || lc.RecordMinutes != got[2].Minutes || !lc.RecordYields {
		t.Errorf("a channel without: %+v", lc)
	}
	if lc = withPlan(uplink.Channel{ID: "c3"}, plannedNow{}); lc.Record {
		t.Error("recorded without a plan")
	}
	if !(liveChannel{Plan: got[2]}).yieldsPlan() || (liveChannel{Plan: got[1]}).yieldsPlan() || (liveChannel{Plan: got[2], Rec: recSettings{Days: 1}}).yieldsPlan() {
		t.Error("who gives its connection to a viewer")
	}
}
