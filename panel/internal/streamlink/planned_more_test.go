package streamlink

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The panel restarts (an update) and a plan's end falls before its server
// has reported again: the plan waits for the server, which has the whole
// recording, and nothing is told as failed.
func TestPlanWaitsForItsServer(t *testing.T) {
	r := newPlanRig(t)
	t0 := time.Date(2027, 3, 27, 18, 0, 0, 0, time.UTC)
	m := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }
	ch := r.channel("restart")
	p := r.add(plannedRec{StreamID: &ch, LibraryID: &r.films, Title: "Film", Start: m(1), End: m(30)})
	whole := func(now time.Time) uplink.Report {
		return goodReport(1<<40, &uplink.RecordReport{Disk: "ok", Archives: []uplink.RecordArchive{{Channel: chanID(ch), First: m(0).UnixMilli(), Last: now.UnixMilli()}}})
	}
	r.records(ch, r.srv, m(0), whole(m(0)))
	r.tick(m(0))
	r.tick(m(20))
	if got := r.plan(p.ID); got.State != planRecording || got.Server == nil {
		t.Fatalf("not recording: %+v", got)
	}
	r.restart()
	r.tick(m(30))
	if got := r.plan(p.ID); got.State != planRecording || got.Error != planErrWaiting || got.ErrorArg != "rec-1" || len(r.alerts.keys) != 0 {
		t.Fatalf("first tick after the restart: %s %s %q %v", got.State, got.Error, got.ErrorArg, r.alerts.keys)
	}
	r.restart() // and once more while it waits
	r.tick(m(31))
	r.records(ch, r.srv, m(32), whole(m(32)))
	r.tick(m(32))
	if got := r.plan(p.ID); got.State != planSaving || got.Missing != 0 || len(r.alerts.keys) != 0 {
		t.Fatalf("the server is back with the whole recording: %s %s missing %d %v", got.State, got.Error, got.Missing, r.alerts.keys)
	}

	// a server that stays away: the plan fails when the server no longer surely has the recording
	q := r.add(plannedRec{StreamID: &ch, LibraryID: &r.films, Title: "Film 2", Start: m(41), End: m(60)})
	r.tick(m(40))
	r.tick(m(45))
	delete(r.e.live, r.srv)
	r.tick(m(60))
	r.tick(m(60).Add(planWait - time.Second))
	if got := r.plan(q.ID); got.State != planRecording || got.Error != planErrWaiting {
		t.Fatalf("waiting: %s %s", got.State, got.Error)
	}
	r.tick(m(60).Add(planWait))
	if got := r.plan(q.ID); got.State != planFailed || got.Error != planErrServerAway || len(r.alerts.keys) != 1 {
		t.Fatalf("the server stayed away: %s %s %v", got.State, got.Error, r.alerts.keys)
	}
}

// A plan whose time passed while the panel did not run is taken from what a
// server has of the time: all of it on a channel with catch-up, a part of
// it otherwise. A plan that could not begin begins as soon as it can.
func TestMissedPlanIsTakenFromTheArchive(t *testing.T) {
	r := newPlanRig(t)
	t0 := time.Date(2027, 3, 27, 18, 0, 0, 0, time.UTC)
	m := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }
	ch, part, off := r.channel("catchup"), r.channel("part"), r.channel("later")
	r.exec(`UPDATE streams SET archive_days = 7 WHERE id = $1`, ch)
	r.exec(`UPDATE streams SET enabled = false WHERE id = $1`, off)
	p := r.add(plannedRec{StreamID: &ch, LibraryID: &r.films, Title: "Film", Start: m(1), End: m(30)})
	half := r.add(plannedRec{StreamID: &part, LibraryID: &r.films, Title: "Half", Start: m(0), End: m(30)})
	late := r.add(plannedRec{StreamID: &off, LibraryID: &r.films, Title: "Late", Start: m(40), End: m(90)})
	r.records(ch, r.srv, m(45), goodReport(1<<40, &uplink.RecordReport{Disk: "ok", Archives: []uplink.RecordArchive{
		{Channel: chanID(ch), First: m(-600).UnixMilli(), Last: m(45).UnixMilli()}, {Channel: chanID(part), First: m(15).UnixMilli(), Last: m(45).UnixMilli()}}}))
	r.records(part, r.srv, m(45), r.e.live[r.srv].rep)
	r.tick(m(45))
	if got := r.plan(p.ID); got.State != planSaving || got.Missing != 0 {
		t.Fatalf("the archive holds all of it: %s %s missing %d", got.State, got.Error, got.Missing)
	}
	if got := r.plan(half.ID); got.State != planSaving || got.Missing != 15*60 {
		t.Fatalf("the archive holds half of it: %s %s missing %d", got.State, got.Error, got.Missing)
	}
	if got := r.plan(late.ID); got.State != planPlanned || got.Error != planErrChannelOff {
		t.Fatalf("a plan that cannot begin: %s %s", got.State, got.Error)
	}
	r.exec(`UPDATE streams SET enabled = true WHERE id = $1`, off)
	r.tick(m(60))
	if got := r.plan(late.ID); got.State != planRecording || got.Error != "" || len(r.alerts.keys) != 0 {
		t.Fatalf("it begins when it can and records what is left: %s %s %v", got.State, got.Error, r.alerts.keys)
	}
}

// Times set by hand are fixed: the guide no longer moves the plan. Times
// that are the guide's programme follow it.
func TestEditedTimesAreFixed(t *testing.T) {
	t0 := time.Date(2027, 3, 27, 18, 0, 0, 0, time.UTC)
	m := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }
	guide := []store.EPGProgramme{{Title: "Match", Start: m(60), Stop: m(150)}}
	lib := vodLibrary{ID: 1, Kind: "movie"}
	gs := m(60)
	p := plannedRec{State: planPlanned, GuideTitle: "Match", GuideStart: &gs, Start: m(60), End: m(150), Title: "Match"}
	in := planInput{Title: "Match", GuideTitle: "Match", Start: m(60), End: m(210), Pre: 2, Post: 10} // an hour more
	if err := in.apply(&p, lib, guide, m(0)); err != nil || !p.Fixed || p.follows() {
		t.Fatalf("an end set by hand: fixed %v, %v", p.Fixed, err)
	}
	if followGuide(&p, guide, map[int64]bool{}, m(1)) || !p.End.Equal(m(210)) {
		t.Fatalf("the guide took the hand-set end back: %v", p.End)
	}
	in = planInput{Title: "Match", GuideTitle: "Match", Start: m(45), End: m(150)}
	if err := in.apply(&p, lib, guide, m(0)); err != nil || !p.Fixed || followGuide(&p, guide, map[int64]bool{}, m(1)) || !p.Start.Equal(m(45)) {
		t.Fatalf("a start set by hand: %+v %v", p, err)
	}
	// the programme chosen again, as the guide has it: it follows again
	in = planInput{Title: "Match", GuideTitle: " match", Start: m(60), End: m(150)}
	if err := in.apply(&p, lib, guide, m(0)); err != nil || p.Fixed || !p.follows() {
		t.Fatalf("the guide's programme: %+v %v", p, err)
	}
	guide[0].Start, guide[0].Stop = m(75), m(170)
	if !followGuide(&p, guide, map[int64]bool{}, m(1)) || !p.Start.Equal(m(75)) || !p.End.Equal(m(170)) {
		t.Fatalf("it does not follow: %v – %v", p.Start, p.End)
	}
	// a rule's plan stays the plan of its programme when it is fixed
	rule := int64(3)
	q := plannedRec{State: planPlanned, RuleID: &rule, GuideTitle: "Match", GuideStart: &gs, Start: m(60), End: m(150)}
	in = planInput{Title: "Match", GuideTitle: "Match", Start: m(50), End: m(150)}
	if err := in.apply(&q, lib, nil, m(0)); err != nil || !q.Fixed || q.GuideStart == nil || !q.GuideStart.Equal(m(60)) {
		t.Fatalf("a rule's plan: %+v %v", q, err)
	}
}

// A window over midnight belongs to the evening it begins.
func TestRuleWindowOverMidnight(t *testing.T) {
	r := recRule{GuideTitle: "Late", Weekdays: []int16{1}, FromMinute: ptr(23 * 60), ToMinute: ptr(60)} // Monday, 23:00 to 01:00
	mon := time.Date(2027, 3, 29, 23, 30, 0, 0, time.UTC)
	takes := func(at time.Time) bool { return r.takes(store.EPGProgramme{Title: "Late", Start: at}, time.UTC) }
	if !takes(mon) || !takes(mon.Add(time.Hour)) || takes(mon.Add(-23*time.Hour)) || takes(mon.Add(2*time.Hour)) || takes(mon.Add(24*time.Hour)) {
		t.Fatalf("Monday 23:30 %v, Tuesday 00:30 %v, Monday 00:30 %v, Tuesday 01:30 %v, Tuesday 23:30 %v",
			takes(mon), takes(mon.Add(time.Hour)), takes(mon.Add(-23*time.Hour)), takes(mon.Add(2*time.Hour)), takes(mon.Add(24*time.Hour)))
	}
}

// "Keep" deletes only what is the rule's own: recorded by it after the
// setting was made, or named by the operator when he made it, and still in
// its library as the rule saved it. What he moved or renamed stays for ever.
func TestKeepDeletesOnlyItsOwn(t *testing.T) {
	r := newPlanRig(t)
	t0 := time.Now().UTC().Add(-30 * 24 * time.Hour).Truncate(time.Hour)
	ch := r.channel("keep")
	rule := recRule{StreamID: ch, GuideTitle: "Show", LibraryID: r.shows, Title: "Show", Season: 1, Keep: "all"}
	var err error
	if rule.ID, err = r.e.d.saveRule(r.ctx, rule); err != nil {
		t.Fatal(err)
	}
	other := r.library("series")
	var files []int64
	for i := 0; i < 5; i++ {
		name, _ := keepName("Show", 0, 1, i+1, true)
		f, err := r.e.d.addVOD(r.ctx, VODFile{State: vodReady, Source: "record", SourceRef: "{}", Name: name, Kind: "series", LibraryID: &r.shows})
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f.ID)
		st, en := t0.Add(time.Duration(i)*24*time.Hour), t0.Add(time.Duration(i)*24*time.Hour+time.Hour)
		p := r.add(plannedRec{StreamID: &ch, RuleID: &rule.ID, LibraryID: &r.shows, Title: "Show", Season: 1, Episode: i + 1, Start: st, End: en, GuideStart: &st, GuideTitle: "Show"})
		p.State, p.FileID, p.FinishedAt = planDone, &f.ID, &en
		if err := r.e.d.savePlan(r.ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	r.exec(`UPDATE engine_vod_files SET library_id = $2, name = 'Keep me.ts' WHERE id = $1`, files[0], other) // moved and renamed by the operator
	state := func() (out string) {
		for _, id := range files {
			f, err := r.e.d.vodFile(r.ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			out += string(f.State[0])
		}
		return out
	}
	now := time.Now().UTC()
	// "for ever" becomes "the last 1": by itself nothing that was recorded before goes
	if rule, err = r.e.d.rule(r.ctx, rule.ID); err != nil {
		t.Fatal(err)
	}
	rule.Keep, rule.KeepN = "last", 1
	if _, err := r.e.d.saveRule(r.ctx, rule); err != nil {
		t.Fatal(err)
	}
	if _, err := r.e.d.saveRule(r.ctx, rule); !errors.Is(err, errPlanChanged) {
		t.Fatalf("a rule saved as it was read before: %v", err)
	}
	r.tick(now)
	if got := state(); got != "rrrrr" {
		t.Fatalf("a changed keep deleted by itself: %s", got)
	}
	// the operator is shown what would go: three, not the one he moved, not the last
	if rule, err = r.e.d.rule(r.ctx, rule.ID); err != nil {
		t.Fatal(err)
	}
	older, err := r.e.ruleOlder(r.ctx, rule, now)
	if err != nil || len(older) != 3 {
		t.Fatalf("%d older ones, %v", len(older), err)
	}
	r.exec(`UPDATE planned_recordings SET expires = true WHERE rule_id = $1 AND state = 'done'`, rule.ID) // he says: delete (even naming all)
	r.e.plan.followed = time.Time{}
	r.tick(now.Add(time.Minute))
	if got := state(); got != "rdddr" {
		t.Fatalf("after he said delete: %s (want the moved one and the last to stay)", got)
	}
	var detached, logged int
	if err := r.pool.QueryRow(r.ctx, `SELECT (SELECT count(*) FROM planned_recordings WHERE file_id = $1 AND rule_id IS NULL),
		(SELECT count(*) FROM audit_log WHERE action = 'engine.recording_keep_delete' AND target_name LIKE 'Show%')`, files[0]).Scan(&detached, &logged); err != nil || detached != 1 || logged < 3 {
		t.Fatalf("the moved one is the operator's now: %d; in the audit log: %d; %v", detached, logged, err)
	}
	// a plan is one per programme of a rule
	st := t0.Add(24 * time.Hour)
	if id, err := r.e.d.addPlan(r.ctx, plannedRec{StreamID: &ch, RuleID: &rule.ID, LibraryID: &r.shows, Title: "Show", Start: st, End: st.Add(time.Hour), GuideStart: &st, GuideTitle: "Show"}); err != nil || id != 0 {
		t.Fatalf("a second plan for the same programme: %d %v", id, err)
	}
}

// A rule is saved (the API plans at once) while the minute's run plans too:
// every programme gets one plan and every plan its own number.
func TestRulesRunOneAtATime(t *testing.T) {
	r := newPlanRig(t)
	now := time.Now().UTC().Truncate(time.Hour)
	var src int64
	if err := r.pool.QueryRow(r.ctx, `INSERT INTO epg_sources (name, url) VALUES ($1, 'http://guide.example.test/t.xml') RETURNING id`, fmt.Sprint("twice-", now.UnixNano())).Scan(&src); err != nil {
		t.Fatal(err)
	}
	defer r.exec(`DELETE FROM epg_sources WHERE id = $1`, src)
	ch := r.channel("twice")
	guide := fmt.Sprint("tw.", ch)
	r.exec(`UPDATE streams SET epg_channel_id = $2 WHERE id = $1`, ch, guide)
	r.exec(`INSERT INTO epg_channels (source_id, channel_id, name) VALUES ($1, $2, 'x')`, src, guide)
	r.exec(`INSERT INTO epg_programmes (source_id, channel_id, start, stop, title) SELECT $1, $3, $2::timestamptz + make_interval(hours => n), $2::timestamptz + make_interval(hours => n, mins => 30), 'Show'
		FROM generate_series(1, 100) n`, src, now, guide)
	if _, err := r.e.d.saveRule(r.ctx, recRule{StreamID: ch, GuideTitle: "Show", LibraryID: r.shows, Title: "Show", Season: 1, Keep: "all"}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); _ = r.e.planRules(r.ctx, now) }()
	}
	wg.Wait()
	var plans, starts, numbers int
	if err := r.pool.QueryRow(r.ctx, `SELECT count(*), count(DISTINCT starts_at), count(DISTINCT episode) FROM planned_recordings WHERE stream_id = $1`, ch).Scan(&plans, &starts, &numbers); err != nil {
		t.Fatal(err)
	}
	if plans != 100 || starts != 100 || numbers != 100 {
		t.Fatalf("%d plans for %d programmes, %d different episode numbers", plans, starts, numbers)
	}
}
