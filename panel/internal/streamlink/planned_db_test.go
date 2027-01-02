package streamlink

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/alert"
	paneldb "github.com/IPTVOS/iptvos/panel/internal/db"
)

type planAlerts struct{ keys []string }

func (n *planAlerts) Notify(ev alert.Event) {
	n.keys = append(n.keys, ev.Key+" "+ev.Args["title"]+ev.Args["n"])
}

// planRig is a panel's engine that nobody drives but the test: the clock is
// the time each tick is given, the servers are what the test says they report.
type planRig struct {
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	e      *Engine
	alerts *planAlerts
	loc    *time.Location
	films  int
	shows  int
	srv    uint32 // the server that records, "rec-1"
}

func newPlanRig(t *testing.T) *planRig {
	t.Helper()
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := paneldb.Connect(ctx, paneldb.PoolOptions{URL: dbURL, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := paneldb.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	r := &planRig{t: t, ctx: ctx, pool: pool, alerts: &planAlerts{}, loc: time.UTC}
	clean := func() {
		for _, q := range []string{`DELETE FROM planned_recordings`, `DELETE FROM recording_rules`, `DELETE FROM engine_vod_files WHERE source = 'record'`,
			`DELETE FROM settings WHERE key = 'engine_planned_max'`} {
			if _, err := pool.Exec(context.Background(), q); err != nil {
				t.Error(err)
			}
		}
	}
	clean()
	t.Cleanup(clean)
	r.films, r.shows = r.library("movie"), r.library("series")
	if err := pool.QueryRow(ctx, `INSERT INTO engine_servers (name, status) VALUES ('rec-1', 'active') RETURNING id`).Scan(&r.srv); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM engine_servers WHERE id = $1`, r.srv) })
	r.restart()
	return r
}

// restart is the panel starting again: what it knew of the servers is gone,
// the plans are in the database.
func (r *planRig) restart() {
	r.e = &Engine{log: slog.New(slog.NewTextHandler(io.Discard, nil)), o: Options{Pool: r.pool, Notify: r.alerts, Location: func() *time.Location { return r.loc }},
		d: db{r.pool}, servers: map[uint32]Server{r.srv: {ID: r.srv, Name: "rec-1", Status: StatusActive}},
		live: map[uint32]*lbLive{}, chanInfo: map[string]liveChannel{}, planView: map[string]*seed.Plan{}}
	r.e.plan.inline = true
}

func (r *planRig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.pool.Exec(r.ctx, sql, args...); err != nil {
		r.t.Fatal(err)
	}
}

func (r *planRig) library(kind string) (id int) {
	r.t.Helper()
	if err := r.pool.QueryRow(r.ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, $2, 'remote') RETURNING id`,
		fmt.Sprintf("Planned %s %d", kind, time.Now().UnixNano()%1e9), kind).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _, _ = r.pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, id) })
	return id
}

// channel adds a live channel without catch-up that server 1 would record.
func (r *planRig) channel(name string) (id int64) {
	r.t.Helper()
	slug := fmt.Sprintf("%s-%d", name, time.Now().UnixNano()%1e9)
	if err := r.pool.QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, 'http://source.example.test/x.ts') RETURNING id`, slug).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _, _ = r.pool.Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
	return id
}

// records makes server srv the one that records channel id, and says what it reports.
func (r *planRig) records(id int64, srv uint32, now time.Time, rep uplink.Report) {
	r.e.planView[chanID(id)] = &seed.Plan{Timeshift: lbID(srv)}
	rep.LB = srv
	r.e.live[srv] = &lbLive{connected: true, repAt: now, rep: rep}
}

func goodReport(free int64, rec *uplink.RecordReport) uplink.Report {
	return uplink.Report{Protocol: planProtocol, VOD: &uplink.VODStatus{Library: true, Free: free}, Record: rec}
}

func (r *planRig) add(p plannedRec) plannedRec {
	r.t.Helper()
	id, err := r.e.d.addPlan(r.ctx, p)
	if err != nil {
		r.t.Fatal(err)
	}
	return r.plan(id)
}

func (r *planRig) plan(id int64) plannedRec {
	r.t.Helper()
	p, err := r.e.d.plan(r.ctx, id)
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

func (r *planRig) tick(now time.Time) {
	for _, l := range r.e.live { // the servers go on reporting
		if l.connected {
			l.repAt = now
		}
	}
	r.e.planTick(r.ctx, now)
}

// TestPlannedRecordingStates walks one plan through its life with a clock of
// the test's: it begins a minute before its time, says what is wrong while
// it records, goes on after the panel restarted, and becomes a file that
// says how much is missing.
func TestPlannedRecordingStates(t *testing.T) {
	r := newPlanRig(t)
	t0 := time.Date(2027, 3, 27, 18, 0, 0, 0, time.UTC)
	m := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }
	ch := r.channel("planned")
	p := r.add(plannedRec{StreamID: &ch, LibraryID: &r.films, Title: "A Film: Part 1/2", Year: 2026, Start: m(10), End: m(70), Pre: 2, Post: 10})
	if p.State != planPlanned || p.Channel == "" || !p.from().Equal(m(8)) || !p.to().Equal(m(80)) {
		t.Fatalf("new plan %+v", p)
	}

	r.tick(m(0))
	r.tick(m(6))
	if p = r.plan(p.ID); p.State != planPlanned || r.e.dirty {
		t.Fatalf("began too early: %+v", p)
	}
	r.tick(m(7)) // a minute before its time
	if p = r.plan(p.ID); p.State != planRecording || p.BeganAt == nil || !p.BeganAt.Equal(m(7)) || !r.e.dirty {
		t.Fatalf("not begun: %+v", p)
	}
	rec, err := r.e.d.recordingPlans(r.ctx)
	if now := plannedOf(rec)[ch]; err != nil || !now.on() || now.Yields {
		t.Fatalf("the channel is not asked to record: %+v %v", now, err)
	}

	// what is wrong while it records
	want := func(at time.Time, code, arg string) {
		t.Helper()
		r.tick(at)
		if p = r.plan(p.ID); p.State != planRecording || p.Error != code || p.ErrorArg != arg {
			t.Fatalf("want %q %q, got %q %q (%s)", code, arg, p.Error, p.ErrorArg, p.State)
		}
	}
	want(m(8), planErrNoServer, "")
	r.records(ch, r.srv, m(9), goodReport(1<<40, nil))
	r.e.live[r.srv].connected = false
	want(m(9), planErrServerAway, "rec-1")
	r.records(ch, r.srv, m(10), uplink.Report{Protocol: planProtocol - 1, VOD: &uplink.VODStatus{Library: true}})
	want(m(10), planErrUpdate, "rec-1")
	r.records(ch, r.srv, m(11), uplink.Report{Protocol: planProtocol})
	want(m(11), planErrLibrary, "rec-1")
	r.records(ch, r.srv, m(12), goodReport(1<<40, &uplink.RecordReport{Disk: "stop"}))
	want(m(12), planErrDiskFull, "rec-1")
	r.records(ch, r.srv, m(13), goodReport(1<<40, &uplink.RecordReport{Disk: "ok", Channels: []uplink.RecordChannel{{Channel: chanID(ch), State: "waiting: no source"}}}))
	want(m(13), planErrSource, "")
	r.records(ch, r.srv, m(14), goodReport(1<<40, &uplink.RecordReport{Disk: "ok", Channels: []uplink.RecordChannel{{Channel: chanID(ch), State: "recording"}}}))
	want(m(14), "", "")
	if p.Server == nil || *p.Server != r.srv || p.ServerName != "rec-1" {
		t.Fatalf("where it records: %+v", p)
	}

	// the panel restarts in the middle: the plan goes on, the channel is asked for again
	r.restart()
	r.tick(m(30))
	if p = r.plan(p.ID); p.State != planRecording {
		t.Fatalf("after the restart: %+v", p)
	}
	if rec, _ := r.e.d.recordingPlans(r.ctx); !plannedOf(rec)[ch].on() {
		t.Fatal("after the restart the channel is not recorded")
	}

	// its time is over: the server began 90 s late and lost five minutes in between
	ms := func(at time.Time) int64 { return at.UnixMilli() }
	r.records(ch, r.srv, m(80), goodReport(1<<40, &uplink.RecordReport{Disk: "ok", Archives: []uplink.RecordArchive{
		{Channel: chanID(ch), First: ms(m(8).Add(90 * time.Second)), Last: ms(m(40))},
		{Channel: chanID(ch), First: ms(m(45)), Last: ms(m(81)), Recording: true}}}))
	r.tick(m(79))
	if p = r.plan(p.ID); p.State != planRecording {
		t.Fatalf("ended before its time: %+v", p)
	}
	r.tick(m(80))
	if p = r.plan(p.ID); p.State != planSaving || p.FileID == nil || p.Missing != 390 || p.Error != "" {
		t.Fatalf("not saving: %+v", p)
	}
	f, err := r.e.d.vodFile(r.ctx, *p.FileID)
	if err != nil || f.Source != "record" || f.State != vodQueued || f.Home == nil || *f.Home != r.srv || f.Name != "A Film: Part 1 2 (2026).ts" ||
		*f.LibraryID != r.films || !strings.Contains(f.SourceRef, `"partial":true`) {
		t.Fatalf("file %+v %v", f, err)
	}
	if req := r.e.vodRequest(f).Record; req == nil || !req.Partial || req.From != ms(m(8)) || req.To != ms(m(80)) || req.Num != uint64(ch) {
		t.Fatalf("what the server is asked to keep: %+v", req)
	}
	if rec, _ := r.e.d.recordingPlans(r.ctx); plannedOf(rec)[ch].on() {
		t.Fatal("the channel is still recorded for the plan")
	}
	r.tick(m(81))
	if p = r.plan(p.ID); p.State != planSaving {
		t.Fatalf("done before the file: %+v", p)
	}
	r.exec(`UPDATE engine_vod_files SET state = 'ready' WHERE id = $1`, *p.FileID)
	r.tick(m(82))
	if p = r.plan(p.ID); p.State != planDone || p.FinishedAt == nil || p.Missing != 390 {
		t.Fatalf("not done: %+v", p)
	}
	if len(r.alerts.keys) != 0 {
		t.Fatalf("alerts for a recording that worked: %v", r.alerts.keys)
	}
}

// TestPlannedRecordingFails: what ends a plan without a title, each said
// once in the panel's notices; a failed one can be tried again.
func TestPlannedRecordingFails(t *testing.T) {
	r := newPlanRig(t)
	t0 := time.Date(2027, 3, 27, 18, 0, 0, 0, time.UTC)
	m := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }
	ch, other, off := r.channel("fails"), r.channel("second"), r.channel("off")
	r.exec(`UPDATE streams SET enabled = false WHERE id = $1`, off)
	plan := func(ch int64, title string, start, end int) plannedRec {
		return r.add(plannedRec{StreamID: &ch, LibraryID: &r.films, Title: title, Start: m(start), End: m(end)})
	}
	state := func(p plannedRec) string { p = r.plan(p.ID); return p.State + " " + p.Error + " " + p.ErrorArg }

	// the panel did not run while its time passed
	missed := plan(ch, "Missed", -60, -30)
	// the channel is off when it is to begin
	disabled := plan(off, "Off", 1, 30)
	// nothing was recorded: the source never played
	nothing := plan(ch, "Nothing", 1, 30)
	r.records(ch, r.srv, m(0), goodReport(1<<40, &uplink.RecordReport{Disk: "ok", Channels: []uplink.RecordChannel{{Channel: chanID(ch), State: "waiting: no source"}}}))
	r.tick(m(0))
	// a plan that cannot begin is not given up: it tries again until its end
	if got := []string{state(missed), state(disabled), state(nothing)}; got[0] != "failed missed " || got[1] != "planned channel_off " || got[2] != "recording  " {
		t.Fatalf("%q", got)
	}
	r.tick(m(5))
	r.tick(m(30))
	if got := []string{state(nothing), state(disabled)}; got[0] != "failed source " || got[1] != "failed channel_off " {
		t.Fatalf("nothing recorded: %q", got)
	}
	// one notice for the one that failed alone, one for the two that failed together
	if got := strings.Join(r.alerts.keys, ","); got != "notify.planned_failed Missed,notify.planned_failed_many 2" {
		t.Fatalf("alerts: %s", got)
	}

	// two at once on one server with a limit of one: the second says so and does not begin
	r.exec(`INSERT INTO settings (key, value) VALUES ('engine_planned_max', '1')`)
	r.e.planView[chanID(other)] = &seed.Plan{Timeshift: lbID(r.srv)}
	r.records(ch, r.srv, m(35), goodReport(1<<40, &uplink.RecordReport{Disk: "ok"}))
	first, second := plan(ch, "First", 41, 60), plan(other, "Second", 42, 60)
	check, err := r.e.planCheck(r.ctx, nil, m(35))
	if err != nil {
		t.Fatal(err)
	}
	if w := check.warnings(r.plan(second.ID)); !slices.Contains(w, planWarning{Code: planErrLimit, Arg: "1"}) {
		t.Fatalf("the limit is not said before: %+v", w)
	}
	r.tick(m(40))
	r.tick(m(41))
	if got := []string{state(first), state(second)}; got[0] != "recording  " || got[1] != "planned limit 1" {
		t.Fatalf("limit: %q", got)
	}

	// the server does not report at the end (the link is down, the panel restarted): the plans wait for it,
	// the channels are no longer asked to record, and nothing is told yet
	delete(r.e.live, r.srv)
	told := len(r.alerts.keys)
	r.tick(m(60))
	if got := []string{state(first), state(second)}; got[0] != "recording waiting rec-1" || got[1] != "recording waiting rec-1" {
		t.Fatalf("server away at the end: %q", got)
	}
	rec, err := r.e.d.recordingPlans(r.ctx)
	if now := plannedOf(rec); err != nil || now[ch].on() || now[other].on() || now[ch].Minutes == 0 {
		t.Fatalf("waiting plans: %+v %v", now, err)
	}
	r.tick(m(60).Add(planWait - time.Minute))
	if got := state(second); got != "recording waiting rec-1" || len(r.alerts.keys) != told {
		t.Fatalf("gave up too early: %q %v", got, r.alerts.keys)
	}

	// the server is back and has the first one's time: the title after all; the second it never recorded
	var out plannedRec
	at := m(60).Add(planWait - time.Minute)
	r.records(ch, r.srv, at, goodReport(1<<40, &uplink.RecordReport{Disk: "ok", Archives: []uplink.RecordArchive{{Channel: chanID(ch), First: m(0).UnixMilli(), Last: m(61).UnixMilli()}}}))
	r.e.planView[chanID(other)] = &seed.Plan{Timeshift: lbID(r.srv)}
	r.tick(at)
	if got := state(second); got != "failed missed " {
		t.Fatalf("the plan that never began: %q", got)
	}
	if out = r.plan(first.ID); out.State != planSaving || out.Missing != 0 {
		t.Fatalf("tried again: %+v", out)
	}
}

// TestPlannedRules: a rule plans what the guide lists, by the panel's clock
// over the day the clocks change; its plans follow the guide; it keeps the
// last episodes only.
func TestPlannedRules(t *testing.T) {
	r := newPlanRig(t)
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	r.loc = loc
	ch := r.channel("rule")
	guide := fmt.Sprintf("rule.%d", ch)
	var src int64
	if err := r.pool.QueryRow(r.ctx, `INSERT INTO epg_sources (name, url) VALUES ($1, 'http://guide.example.test/x.xml') RETURNING id`, guide).Scan(&src); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.pool.Exec(context.Background(), `DELETE FROM epg_sources WHERE id = $1`, src) })
	r.exec(`UPDATE streams SET epg_channel_id = $1 WHERE id = $2`, guide, ch)
	r.exec(`INSERT INTO epg_channels (source_id, channel_id, name) VALUES ($1, $2, 'x')`, src, guide)
	local := func(s string) time.Time { return at(t, loc, s) }
	// every evening at 20:15 local time, over the change to summer time (28 March 2027), and once in the afternoon
	for _, day := range []string{"2027-03-26", "2027-03-27", "2027-03-28", "2027-03-29"} {
		r.exec(`INSERT INTO epg_programmes (source_id, channel_id, start, stop, title, sub_title) VALUES ($1, $2, $3, $4, 'The Evening Show', $5)`,
			src, guide, local(day+" 20:15"), local(day+" 21:00"), "of "+day)
	}
	r.exec(`INSERT INTO epg_programmes (source_id, channel_id, start, stop, title) VALUES ($1, $2, $3, $4, 'The Evening Show')`,
		src, guide, local("2027-03-27 14:00"), local("2027-03-27 14:45"))
	now := local("2027-03-26 12:00")
	rule := recRule{StreamID: ch, GuideTitle: "the evening show", FromMinute: ptr(20 * 60), ToMinute: ptr(21 * 60), LibraryID: r.shows, Title: "Evening Show",
		Season: 3, Pre: 2, Post: 10, Keep: "last", KeepN: 1}
	if rule.ID, err = r.e.d.saveRule(r.ctx, rule); err != nil {
		t.Fatal(err)
	}
	plans := func() []plannedRec {
		t.Helper()
		list, err := r.e.d.plans(r.ctx, `WHERE p.rule_id = $1 ORDER BY p.starts_at`, rule.ID)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	r.tick(now)
	list := plans()
	if len(list) != 4 {
		t.Fatalf("%d plans: %+v", len(list), list)
	}
	for i, day := range []string{"2027-03-26", "2027-03-27", "2027-03-28", "2027-03-29"} {
		p := list[i]
		if !p.Start.Equal(local(day+" 20:15")) || p.Season != 3 || p.Episode != i+1 || p.Title != "Evening Show" || p.SubTitle != "of "+day || p.State != planPlanned {
			t.Errorf("plan %d: %+v", i, p)
		}
	}
	if d := list[2].Start.Sub(list[1].Start); d != 23*time.Hour {
		t.Errorf("over the clock change the plans are %v apart, want 23 h", d)
	}
	r.tick(now.Add(2 * time.Minute)) // the guide is read again: nothing twice
	if n := len(plans()); n != 4 {
		t.Fatalf("%d plans after the second reading", n)
	}

	// the guide moves tonight's broadcast by 25 minutes and makes it longer
	r.exec(`UPDATE epg_programmes SET start = $3, stop = $4 WHERE source_id = $1 AND channel_id = $2 AND start = $5`,
		src, guide, local("2027-03-26 20:40"), local("2027-03-26 21:50"), local("2027-03-26 20:15"))
	r.tick(now.Add(4 * time.Minute))
	if p := plans()[0]; !p.Start.Equal(local("2027-03-26 20:40")) || !p.End.Equal(local("2027-03-26 21:50")) || len(plans()) != 4 {
		t.Fatalf("the plan did not follow the guide: %v – %v (%d plans)", p.Start, p.End, len(plans()))
	}

	// the first two are recorded; the rule keeps the last one
	for _, p := range plans()[:2] {
		name, _ := keepName(p.Title, p.Year, p.Season, p.Episode, true)
		f, err := r.e.d.addVOD(r.ctx, VODFile{State: vodReady, Source: "record", SourceRef: "{}", Name: name, Kind: "series", LibraryID: &r.shows})
		if err != nil {
			t.Fatal(err)
		}
		done := p.End.Add(11 * time.Minute)
		p.State, p.FileID, p.FinishedAt = planDone, &f.ID, &done
		if err := r.e.d.savePlan(r.ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	r.tick(local("2027-03-27 22:00"))
	list = plans()
	if list[0].RemovedAt == nil || list[1].RemovedAt != nil {
		t.Fatalf("kept %v, removed %v", list[1].RemovedAt, list[0].RemovedAt)
	}
	if f, err := r.e.d.vodFile(r.ctx, *list[0].FileID); err != nil || f.State != vodDeleting {
		t.Fatalf("the older episode's file: %s %v", f.State, err)
	}
	if f, err := r.e.d.vodFile(r.ctx, *list[1].FileID); err != nil || f.State != vodReady {
		t.Fatalf("the last episode's file: %s %v", f.State, err)
	}
	var logged string
	if err := r.pool.QueryRow(r.ctx, `SELECT target_name FROM audit_log WHERE action = 'engine.recording_keep_delete' AND target_id = $1`,
		fmt.Sprint(list[0].ID)).Scan(&logged); err != nil || !strings.Contains(logged, "Evening Show") {
		t.Fatalf("the deletion is not in the audit log: %q %v", logged, err)
	}

	// the rule goes: its plans that have not begun go with it, what it recorded stays
	if err := r.e.d.deleteRule(r.ctx, rule.ID); err != nil {
		t.Fatal(err)
	}
	var left, open int
	if err := r.pool.QueryRow(r.ctx, `SELECT count(*), count(*) FILTER (WHERE state = 'planned') FROM planned_recordings WHERE stream_id = $1`, ch).Scan(&left, &open); err != nil || left != 2 || open != 0 {
		t.Fatalf("after the rule was deleted: %d plans, %d open, %v", left, open, err)
	}
}

// TestPlannedWarnings: what is said before a plan is saved.
func TestPlannedWarnings(t *testing.T) {
	r := newPlanRig(t)
	t0 := time.Date(2027, 3, 27, 18, 0, 0, 0, time.UTC)
	m := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }
	var prov int64
	if err := r.pool.QueryRow(r.ctx, `INSERT INTO providers (name, url_enc, max_connections) VALUES ($1, '', 1) RETURNING id`,
		fmt.Sprintf("plan-provider-%d", time.Now().UnixNano()%1e9)).Scan(&prov); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.pool.Exec(context.Background(), `DELETE FROM providers WHERE id = $1`, prov) })
	a, b, direct := r.channel("a"), r.channel("b"), r.channel("direct")
	r.exec(`UPDATE streams SET provider_id = $1 WHERE id = ANY($2)`, prov, []int64{a, b})
	r.exec(`UPDATE streams SET engine_options = engine_options || '{"allow_recording": false}' WHERE id = $1`, direct)
	for _, id := range []int64{a, b} {
		r.e.chanInfo[chanID(id)] = liveChannel{ID: id, Provider: prov, MaxConn: 1}
	}
	plan := func(ch int64, title string, start, end int) plannedRec {
		return plannedRec{StreamID: &ch, LibraryID: &r.films, Title: title, Start: m(start), End: m(end), Pre: 2, Post: 10, State: planPlanned}
	}
	codes := func(p plannedRec) string {
		t.Helper()
		check, err := r.e.planCheck(r.ctx, []plannedRec{p}, m(0))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, w := range check.warnings(p) {
			out = append(out, strings.TrimSpace(w.Code+" "+w.Arg))
		}
		return strings.Join(out, ", ")
	}
	if got := codes(plan(a, "x", 60, 120)); got != "no_server" {
		t.Errorf("no server: %s", got)
	}
	r.records(a, r.srv, m(0), goodReport(1<<40, nil))
	r.records(b, r.srv, m(0), goodReport(1<<40, nil))
	if got := codes(plan(a, "x", 60, 120)); got != "" {
		t.Errorf("all well: %s", got)
	}
	gone := plan(a, "x", 60, 120)
	gone.LibraryID = nil
	if got := codes(gone); got != "library_gone" {
		t.Errorf("library gone: %s", got)
	}
	if got := codes(plan(direct, "x", 60, 120)); got != "not_allowed" {
		t.Errorf("recording not allowed: %s", got)
	}
	// 72 minutes at the 8 Mbit/s a channel that does not run is estimated with: 4.0 GB
	r.records(a, r.srv, m(0), goodReport(1<<30, nil))
	if got := codes(plan(a, "x", 60, 120)); got != "disk 4.0/1.0" {
		t.Errorf("disk: %s", got)
	}
	r.records(a, r.srv, m(0), goodReport(1<<40, &uplink.RecordReport{Disk: "ok", Free: 2 << 30}))
	if got := codes(plan(a, "x", 60, 120)); got != "disk 4.0/2.0" {
		t.Errorf("recording disk: %s", got)
	}
	r.records(a, r.srv, m(0), goodReport(1<<40, nil))
	// another plan on the same channel at the same time shares the recording; one on another
	// channel of a provider with one connection cannot run beside it
	r.add(plan(a, "Earlier", 30, 90))
	if got := codes(plan(a, "x", 60, 120)); got != "overlap Earlier" {
		t.Errorf("overlap: %s", got)
	}
	if got := codes(plan(b, "x", 60, 120)); got != "provider 1" {
		t.Errorf("provider: %s", got)
	}
	if got := codes(plan(b, "x", 103, 120)); got != "" {
		t.Errorf("after the other one: %s", got)
	}
}
