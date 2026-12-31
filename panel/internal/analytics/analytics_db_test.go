package analytics

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// The tests below run against a throwaway database (IPTVOS_TEST_DATABASE_URL)
// with the panel's schema; the vendor's has the same tables (its own test:
// internal/vendor/analytics_db_test.go). Every test uses a site of its own.

func testService(t *testing.T, site string) (*Service, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DELETE FROM hits WHERE site LIKE $1`, `DELETE FROM hit_sessions WHERE site LIKE $1`} {
		if _, err := pool.Exec(ctx, q, site+"%"); err != nil {
			t.Fatal(err)
		}
	}
	return New(pool, site, nil), pool
}

// session reads a session's row.
type sessionRow struct {
	Views, Events                                   int
	Entry, Exit, Referrer, Source, Campaign, Device string
	Seconds                                         float64
	Bounced                                         bool
}

func readSession(t *testing.T, pool *pgxpool.Pool, id int64) sessionRow {
	t.Helper()
	var r sessionRow
	if err := pool.QueryRow(context.Background(), `SELECT views, events, entry_path, exit_path, referrer, source, campaign, device,
		EXTRACT(epoch FROM last_at - started_at)::float8, bounced FROM hit_sessions WHERE id = $1`, id).
		Scan(&r.Views, &r.Events, &r.Entry, &r.Exit, &r.Referrer, &r.Source, &r.Campaign, &r.Device, &r.Seconds, &r.Bounced); err != nil {
		t.Fatalf("session %d: %v", id, err)
	}
	return r
}

// A session is the hits of a visitor with no gap longer than 30 minutes; its
// row follows every hit: views, events, entry and exit page, the first page
// view's referrer, the first tagged page view's campaign.
func TestSessions(t *testing.T) {
	s, pool := testService(t, "t-sessions")
	ctx := context.Background()
	t0 := time.Now().Add(-6 * time.Hour).Truncate(time.Second)
	rec := func(h Hit) int64 {
		t.Helper()
		if h.Visitor == "" {
			h.Visitor = "v1"
		}
		id, err := s.Record(ctx, h)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a := rec(Hit{At: t0, Path: "/", Ref: "search.example", Device: "mobile"})
	if got := readSession(t, pool, a); got.Views != 1 || !got.Bounced || got.Entry != "/" || got.Exit != "/" || got.Referrer != "search.example" || got.Seconds != 0 {
		t.Errorf("one page view is a bounce without a duration: %+v", got)
	}
	// the second page of a single-page app repeats no referrer; a later referrer does not replace the first
	if id := rec(Hit{At: t0.Add(5 * time.Minute), Path: "/plans", Ref: "other.example", Source: "news", Campaign: "launch"}); id != a {
		t.Fatalf("a hit 5 minutes later opened a new session")
	}
	if id := rec(Hit{At: t0.Add(34 * time.Minute), Path: "/signup", Event: "signup", Source: "other", Campaign: "later"}); id != a {
		t.Fatalf("a hit 29 minutes after the last one opened a new session")
	}
	got := readSession(t, pool, a)
	if got.Views != 2 || got.Events != 1 || got.Bounced || got.Entry != "/" || got.Exit != "/plans" || got.Referrer != "search.example" || got.Source != "news" || got.Campaign != "launch" || got.Seconds != 34*60 {
		t.Errorf("after three hits: %+v", got)
	}
	// the hit carries what its session knows
	var ref, source, device string
	if err := pool.QueryRow(ctx, `SELECT ref, source, device FROM hits WHERE session = $1 AND event = 'signup'`, a).Scan(&ref, &source, &device); err != nil || ref != "search.example" || source != "news" || device != "mobile" {
		t.Errorf("the event's hit: ref %q source %q device %q %v", ref, source, device, err)
	}
	// 31 minutes of silence: a new session
	b := rec(Hit{At: t0.Add(65*time.Minute + time.Second), Path: "/tech"})
	if b == a {
		t.Fatal("a hit 31 minutes after the last one joined the old session")
	}
	// another visitor and another site are sessions of their own
	if c := rec(Hit{At: t0.Add(66 * time.Minute), Path: "/", Visitor: "v2"}); c == b {
		t.Error("two visitors share a session")
	}
	if c := rec(Hit{At: t0.Add(66 * time.Minute), Path: "/", Site: "t-sessions-2"}); c == b {
		t.Error("two sites share a session")
	}
	// a page view after an event that opened the session is its entry page
	e := rec(Hit{At: t0.Add(2 * time.Hour), Path: "/shop/checkout", Event: "checkout", Visitor: "v3"})
	rec(Hit{At: t0.Add(2*time.Hour + time.Minute), Path: "/shop", Visitor: "v3", Ref: "example.org"})
	if got := readSession(t, pool, e); got.Entry != "/shop" || got.Referrer != "example.org" || got.Views != 1 || got.Events != 1 || got.Bounced {
		t.Errorf("a session opened by an event: %+v", got)
	}
	// a 404 is no page view: the session has none and is no bounce
	n := rec(Hit{At: t0.Add(3 * time.Hour), Path: "/nope", Event: "notfound", Visitor: "v4"})
	if got := readSession(t, pool, n); got.Views != 0 || got.Events != 1 || got.Bounced || got.Entry != "" {
		t.Errorf("a 404: %+v", got)
	}
	// no width on the first hit, one on the second: the device is known then
	d := rec(Hit{At: t0.Add(4 * time.Hour), Path: "/", Visitor: "v5"})
	rec(Hit{At: t0.Add(4*time.Hour + time.Minute), Path: "/plans", Visitor: "v5", Device: "desktop"})
	if got := readSession(t, pool, d); got.Device != "desktop" {
		t.Errorf("device: %+v", got)
	}
}

// leave gives a one-page session its duration: it moves the session's end
// by the visible seconds, at most 30 minutes, never past now, and stores no
// hit; one that belongs to no session is dropped.
func TestLeave(t *testing.T) {
	s, pool := testService(t, "t-leave")
	ctx := context.Background()
	t0 := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	id, err := s.Record(ctx, Hit{At: t0, Path: "/", Visitor: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Record(ctx, Hit{At: t0.Add(50 * time.Second), Path: "/", Event: "leave", Seconds: 48, Visitor: "v1"}); err != nil || got != id {
		t.Fatalf("leave: %d %v", got, err)
	}
	got := readSession(t, pool, id)
	if got.Seconds != 48 || got.Views != 1 || got.Events != 0 || !got.Bounced {
		t.Errorf("a bounce with a duration: %+v", got)
	}
	var hits int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM hits WHERE session = $1`, id).Scan(&hits); err != nil || hits != 1 {
		t.Errorf("leave stored a hit: %d %v", hits, err)
	}
	// the tab was visible again for 10 seconds, but leave arrives 4 seconds later: never past now
	if _, err := s.Record(ctx, Hit{At: t0.Add(52 * time.Second), Path: "/", Event: "leave", Seconds: 10, Visitor: "v1"}); err != nil {
		t.Fatal(err)
	}
	if got := readSession(t, pool, id); got.Seconds != 52 {
		t.Errorf("leave moved the end past its own time: %+v", got)
	}
	// a long read: at most 30 minutes, and it still finds its session 40 minutes later
	if got, err := s.Record(ctx, Hit{At: t0.Add(40 * time.Minute), Path: "/", Event: "leave", Seconds: 3 * 3600, Visitor: "v1"}); err != nil || got != id {
		t.Fatalf("a late leave: %d %v", got, err)
	}
	if got := readSession(t, pool, id); got.Seconds != 52+30*60 {
		t.Errorf("leave moved the end by more than 30 minutes: %+v", got)
	}
	// nobody's leave
	if got, err := s.Record(ctx, Hit{At: t0, Path: "/", Event: "leave", Seconds: 5, Visitor: "nobody"}); err != nil || got != 0 {
		t.Errorf("a leave without a session: %d %v", got, err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM hit_sessions WHERE site = 't-leave'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("sessions: %d %v", n, err)
	}
}

// A mark (a hero test's version shown) is reported once per session.
func TestMarksOncePerSession(t *testing.T) {
	s, _ := testService(t, "t-marks")
	ctx := context.Background()
	var seen []string
	s.OnMark = func(site, mark string) { seen = append(seen, site+" "+mark) }
	t0 := time.Now().Add(-2 * time.Hour)
	for i, h := range []Hit{
		{At: t0, Path: "/", Marks: []string{"ab:hero-1:a"}},
		{At: t0.Add(time.Minute), Path: "/", Marks: []string{"ab:hero-1:a"}},                           // a reload
		{At: t0.Add(2 * time.Minute), Path: "/pricing", Marks: []string{"ab:hero-1:a", "ab:hero-2:b"}}, // another test on another page
		{At: t0.Add(40 * time.Minute), Path: "/", Marks: []string{"ab:hero-1:a"}},                      // a new session
	} {
		h.Visitor = "v1"
		if _, err := s.Record(ctx, h); err != nil {
			t.Fatalf("hit %d: %v", i, err)
		}
	}
	if got := strings.Join(seen, ", "); got != "t-marks ab:hero-1:a, t-marks ab:hero-2:b, t-marks ab:hero-1:a" {
		t.Errorf("marks: %s", got)
	}
}

// seed files hits through Record, so the sessions are the engine's own.
func seed(t *testing.T, s *Service, hits []Hit) {
	t.Helper()
	for i, h := range hits {
		if _, err := s.Record(context.Background(), h); err != nil {
			t.Fatalf("hit %d: %v", i, err)
		}
	}
}

func f64(v *float64) float64 {
	if v == nil {
		return -1
	}
	return *v
}

func rowOf(rows []Row, key string) Row {
	for _, r := range rows {
		if r.Key == key {
			return r
		}
	}
	return Row{Key: "(missing)"}
}

// The report of a period: totals with bounce rate and duration, the period
// before, a series without gaps, the breakdowns, the events; days are cut in
// the report's time zone; filters narrow all of it.
func TestReport(t *testing.T) {
	s, pool := testService(t, "t-report")
	ctx := context.Background()
	berlin := mustLoc(t, "Europe/Berlin")
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, berlin)
	at := func(day, hour, min int) time.Time { return time.Date(2026, 6, day, hour, min, 0, 0, berlin) }
	de := Hit{Country: "DE", Device: "desktop", Browser: "Chrome", OS: "Windows", Lang: "de"}
	fr := Hit{Country: "FR", Device: "mobile", Browser: "Safari", OS: "iOS", Lang: "fr"}
	hit := func(base Hit, visitor string, t time.Time, path, event string) Hit {
		base.Visitor, base.At, base.Path, base.Event = visitor, t, path, event
		return base
	}
	with := func(h Hit, f func(*Hit)) Hit { f(&h); return h }
	seed(t, s, []Hit{
		// 9 June: a visitor from Germany reads three pages and starts a checkout (a campaign visit)
		with(hit(de, "a", at(9, 10, 0), "/", "view"), func(h *Hit) {
			h.Ref, h.Source, h.Medium, h.Campaign, h.Term = "search.example", "google", "cpc", "summer", "iptv panel"
		}),
		hit(de, "a", at(9, 10, 2), "/plans", "view"),
		with(hit(de, "a", at(9, 10, 4), "/plans", "package"), func(h *Hit) { h.Item = "Standard" }),
		hit(de, "a", at(9, 10, 10), "/signup", "view"),
		// 9 June: a visitor from France bounces after 40 seconds
		hit(fr, "b", at(9, 20, 0), "/plans", "view"),
		with(hit(fr, "b", at(9, 20, 1), "/plans", "leave"), func(h *Hit) { h.Seconds = 40 }),
		// 10 June 00:30 in Berlin (still 9 June in UTC): one page, no leave
		hit(de, "c", at(10, 0, 30), "/", "view"),
		// 10 June: a 404
		hit(fr, "d", at(10, 9, 0), "/nope", "notfound"),
		// 10 June: a visit from a data-centre network
		with(hit(de, "bot", at(10, 9, 30), "/", "view"), func(h *Hit) { h.DC = true }),
		// 2 June (the period before): one bounce
		hit(de, "old", at(2, 10, 0), "/", "view"),
	})
	// a hit of before the sessions: counted as a visitor and a page view, in no session
	if _, err := pool.Exec(ctx, `INSERT INTO hits (at, site, visitor, path, event, country, device) VALUES ($1, 't-report', 'legacy', '/', 'view', 'DE', 'desktop')`, at(8, 12, 0)); err != nil {
		t.Fatal(err)
	}

	q := Query{Range: "7d", Loc: berlin, Now: now}
	r, err := s.Report(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if r.From != "2026-06-04" || r.To != "2026-06-10" || r.TZ != "Europe/Berlin" || r.Granularity != "day" {
		t.Errorf("head: %+v", r)
	}
	// visitors a, b, c, d, legacy; sessions a, b, c, d; views 3 + 1 + 1 + legacy 1
	tt := r.Totals
	if tt.Visitors != 5 || tt.Sessions != 4 || tt.Views != 6 {
		t.Errorf("totals: %+v", tt)
	}
	// bounces: b and c of four sessions; durations 600 + 40 + 0 + 0; page views of the sessions 5
	if f64(tt.BounceRate) != 0.5 || f64(tt.DurationAvgS) != 160 || f64(tt.ViewsPerSession) != 1.25 {
		t.Errorf("rates: bounce %v duration %v views/session %v", f64(tt.BounceRate), f64(tt.DurationAvgS), f64(tt.ViewsPerSession))
	}
	if r.Previous == nil || r.Previous.Visitors != 1 || r.Previous.Sessions != 1 || f64(r.Previous.BounceRate) != 1 {
		t.Errorf("the period before: %+v", r.Previous)
	}
	if r.DCSessions != 1 || r.IncludeDC {
		t.Errorf("data-centre sessions left out: %d", r.DCSessions)
	}
	if r.SessionsSince == nil || *r.SessionsSince != "2026-06-02" {
		t.Errorf("sessions since: %v", r.SessionsSince)
	}
	// the series: seven days, the empty ones as zeros; the 00:30 visit belongs to 10 June
	if len(r.Series) != 7 || r.Series[0].T != "2026-06-04" || r.Series[6].T != "2026-06-10" {
		t.Fatalf("series: %+v", r.Series)
	}
	for _, p := range r.Series[:4] {
		if p.Visitors != 0 || p.Sessions != 0 || p.Views != 0 || p.BounceRate != nil || p.DurationAvgS != nil {
			t.Errorf("an empty day has numbers: %+v", p)
		}
	}
	if p := r.Series[4]; p.T != "2026-06-08" || p.Visitors != 1 || p.Views != 1 || p.Sessions != 0 {
		t.Errorf("8 June (the hit without a session): %+v", p)
	}
	if p := r.Series[5]; p.Visitors != 2 || p.Sessions != 2 || p.Views != 4 || f64(p.BounceRate) != 0.5 || f64(p.DurationAvgS) != 320 {
		t.Errorf("9 June: %+v", p)
	}
	if p := r.Series[6]; p.Visitors != 2 || p.Sessions != 2 || p.Views != 1 || f64(p.BounceRate) != 0.5 {
		t.Errorf("10 June: %+v", p)
	}
	// pages, entry and exit pages, 404s
	if got := rowOf(r.Pages["page"], "/"); got.Visitors != 3 || got.Views != 3 || got.Sessions != 2 {
		t.Errorf("page /: %+v", got)
	}
	if got := rowOf(r.Pages["page"], "/plans"); got.Visitors != 2 || got.Views != 2 {
		t.Errorf("page /plans: %+v", got)
	}
	if got := rowOf(r.Pages["entry"], "/"); got.Sessions != 2 || got.Views != 4 {
		t.Errorf("entry /: %+v", got)
	}
	if got := rowOf(r.Pages["exit"], "/signup"); got.Sessions != 1 {
		t.Errorf("exit /signup: %+v", got)
	}
	if got := rowOf(r.Pages["notfound"], "/nope"); got.Visitors != 1 || got.Views != 1 {
		t.Errorf("404 /nope: %+v", got)
	}
	// sources: the referrer and the tags are the session's; no referrer is a row, no campaign is none
	if got := rowOf(r.Sources["referrer"], "search.example"); got.Visitors != 1 || got.Views != 3 {
		t.Errorf("referrer search.example: %+v", got)
	}
	if got := rowOf(r.Sources["referrer"], ""); got.Visitors != 3 {
		t.Errorf("no referrer: %+v", got)
	}
	if len(r.Sources["campaign"]) != 1 || r.Sources["campaign"][0].Key != "summer" || rowOf(r.Sources["source"], "google").Visitors != 1 ||
		rowOf(r.Sources["medium"], "cpc").Visitors != 1 || rowOf(r.Sources["term"], "iptv panel").Visitors != 1 {
		t.Errorf("campaigns: %+v", r.Sources)
	}
	// location and technology; the hit of before the sessions has no browser: unknown, not dropped
	if got := rowOf(r.Location["country"], "DE"); got.Visitors != 3 {
		t.Errorf("country DE: %+v", got)
	}
	if rowOf(r.Location["lang"], "fr").Visitors != 2 || rowOf(r.Tech["device"], "mobile").Visitors != 2 || rowOf(r.Tech["os"], "iOS").Visitors != 2 {
		t.Errorf("fr / mobile / iOS: %+v %+v", r.Location, r.Tech)
	}
	if rowOf(r.Tech["browser"], "Chrome").Visitors != 2 || rowOf(r.Tech["browser"], "").Visitors != 1 {
		t.Errorf("browsers: %+v", r.Tech["browser"])
	}
	// events: no page views, no leave
	if len(r.Events) != 2 || rowOf(r.Items, "Standard").Visitors != 1 {
		t.Errorf("events %+v items %+v", r.Events, r.Items)
	}
	for _, e := range r.Events {
		if (e.Kind != "package" && e.Kind != "notfound") || e.Count != 1 || e.Visitors != 1 {
			t.Errorf("event: %+v", e)
		}
	}

	// the same days in UTC: the 00:30 visit is 9 June's
	utc, err := s.Report(ctx, Query{From: "2026-06-09", To: "2026-06-09", Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if utc.Totals.Sessions != 3 || utc.Granularity != "hour" || len(utc.Series) != 24 || utc.Range != "custom" {
		t.Errorf("9 June in UTC: %+v", utc.Totals)
	}
	local, err := s.Report(ctx, Query{From: "2026-06-09", To: "2026-06-09", Loc: berlin, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if local.Totals.Sessions != 2 || local.Series[10].T != "2026-06-09T10:00" || local.Series[10].Views != 3 || local.Series[20].Sessions != 1 {
		t.Errorf("9 June in Berlin: %+v %+v", local.Totals, local.Series[10])
	}

	// with the data-centre visits
	q.IncludeDC = true
	if r, err := s.Report(ctx, q); err != nil || r.Totals.Sessions != 5 || r.Totals.Visitors != 6 || r.DCSessions != 0 || !r.IncludeDC {
		t.Errorf("with data-centre visits: %+v %v", r.Totals, err)
	}
	q.IncludeDC = false

	// filters: by country, by page (the sessions that saw it), by entry page, combined; the unknown value has a name
	for _, c := range []struct {
		filters                   map[string]string
		visitors, sessions, views int
	}{
		{map[string]string{"country": "FR"}, 2, 2, 1},
		{map[string]string{"page": "/plans"}, 2, 2, 2},
		{map[string]string{"entry": "/"}, 2, 2, 4},
		{map[string]string{"exit": "/signup"}, 1, 1, 3},
		{map[string]string{"referrer": "search.example"}, 1, 1, 3},
		{map[string]string{"referrer": NoValue, "country": "DE"}, 2, 1, 2},
		{map[string]string{"campaign": "summer", "device": "desktop", "browser": "Chrome", "os": "Windows", "lang": "de", "source": "google", "medium": "cpc", "term": "iptv panel"}, 1, 1, 3},
		{map[string]string{"country": "FR", "device": "desktop"}, 0, 0, 0},
	} {
		q.Filters = c.filters
		r, err := s.Report(ctx, q)
		if err != nil {
			t.Fatalf("%v: %v", c.filters, err)
		}
		if r.Totals.Visitors != c.visitors || r.Totals.Sessions != c.sessions || r.Totals.Views != c.views {
			t.Errorf("filter %v: %+v, want %d visitors %d sessions %d views", c.filters, r.Totals, c.visitors, c.sessions, c.views)
		}
		if c.sessions == 0 && (r.Totals.BounceRate != nil || r.Totals.DurationAvgS != nil) {
			t.Errorf("filter %v: a rate without sessions", c.filters)
		}
		if len(r.Filters) != len(c.filters) {
			t.Errorf("filter %v: the report says %v", c.filters, r.Filters)
		}
	}
	q.Filters = map[string]string{"colour": "red"}
	if _, err := s.Report(ctx, q); !errors.Is(err, ErrBadQuery) {
		t.Errorf("an unknown filter: %v", err)
	}
	q.Filters = nil

	// the full list, paged, and the export
	list, err := s.List(ctx, q, "page", 1, 2)
	if err != nil || list.Total != 3 || len(list.Rows) != 2 || list.Rows[0].Key != "/plans" || list.Offset != 1 {
		t.Errorf("list: %+v %v", list, err)
	}
	if list, err := s.List(ctx, q, "page", 50, 10); err != nil || list.Total != 3 || len(list.Rows) != 0 {
		t.Errorf("a page past the end: %+v %v", list, err)
	}
	if _, err := s.List(ctx, q, "shoe-size", 0, 10); !errors.Is(err, ErrBadQuery) {
		t.Errorf("an unknown list: %v", err)
	}
	var b strings.Builder
	if err := s.CSV(ctx, &b, q, ""); err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(b.String()), "\n"); len(lines) != 8 || lines[0] != "day,visitors,sessions,page_views,bounce_rate,session_duration_s" ||
		lines[6] != "2026-06-09,2,2,4,0.5000,320" || lines[1] != "2026-06-04,0,0,0,," {
		t.Errorf("series as CSV:\n%s", b.String())
	}
	b.Reset()
	if err := s.CSV(ctx, &b, q, "country"); err != nil || !strings.HasPrefix(b.String(), "country,visitors,sessions,page_views\nDE,3,2,5\n") {
		t.Errorf("countries as CSV: %v\n%s", err, b.String())
	}
}

// What the application counts beside the traffic: the query's extras or the
// service's hook for the sites, with the period before; campaigns carry
// their conversions.
func TestReportExtras(t *testing.T) {
	s, _ := testService(t, "t-extras")
	ctx := context.Background()
	now := time.Now()
	seed(t, s, []Hit{{At: now.Add(-time.Hour), Path: "/", Visitor: "a", Source: "news", Medium: "email", Campaign: "launch"}})
	var asked []string
	s.Extras = func(_ context.Context, sites []string, from, to time.Time) ([]Extra, error) {
		asked = sites
		return []Extra{
			{Key: "orders", Query: `SELECT now() - interval '1 hour' AS at, 0 AS cents WHERE now() - interval '1 hour' >= $1 AND now() - interval '1 hour' < $2`},
			{Key: "revenue", Currency: "EUR", Query: `SELECT x AS at, 1250 AS cents FROM (VALUES (now() - interval '1 hour'), (now() - interval '2 hours'), (now() - interval '40 days')) v(x) WHERE x >= $1 AND x < $2 AND $3 = 'EUR'`, Args: []any{"EUR"}},
		}, nil
	}
	s.CampaignExtras = []CampaignExtra{{Key: "signups", Query: `SELECT 'news', 'email', 'launch', 2, 0::bigint WHERE $1::timestamptz < $2::timestamptz UNION ALL SELECT 'ads', 'cpc', 'ghost', 1, 500::bigint`}}
	r, err := s.Report(ctx, Query{Range: "30d", Sites: []string{"t-extras", "t-extras-b"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(asked, ",") != "t-extras,t-extras-b" {
		t.Errorf("the extras were asked for %v", asked)
	}
	if len(r.Conversions) != 2 || r.Conversions[0].Key != "orders" || r.Conversions[0].Count != 1 || r.Conversions[0].Prev == nil || r.Conversions[0].Prev.Count != 0 {
		t.Fatalf("conversions: %+v", r.Conversions)
	}
	if c := r.Conversions[1]; c.Key != "revenue" || c.Currency != "EUR" || c.Count != 2 || c.Cents != 2500 || c.Prev == nil || c.Prev.Cents != 1250 {
		t.Errorf("revenue: %+v", c)
	}
	if got := rowOf(r.Sources["campaign"], "launch"); got.Visitors != 1 || got.Conv["signups"].Count != 2 {
		t.Errorf("campaign launch: %+v", got)
	}
	if got := rowOf(r.Sources["campaign"], "ghost"); got.Visitors != 0 || got.Conv["signups"].Cents != 500 {
		t.Errorf("a campaign with a conversion and no visit: %+v", got)
	}
	if got := rowOf(r.Sources["medium"], "email"); got.Conv["signups"].Count != 2 {
		t.Errorf("medium email: %+v", got)
	}
	// a query's own extras win; a broken one is an error, not a zero
	r, err = s.Report(ctx, Query{Range: "30d", Extras: []Extra{{Key: "signups", Query: `SELECT now() AS at, 0 AS cents WHERE $1::timestamptz < $2::timestamptz`}}})
	if err != nil || len(r.Conversions) != 1 || r.Conversions[0].Key != "signups" {
		t.Errorf("the query's extras: %+v %v", r.Conversions, err)
	}
	if _, err := s.Report(ctx, Query{Range: "30d", Extras: []Extra{{Key: "broken", Query: `SELECT at, cents FROM no_such_table WHERE at >= $1 AND at < $2`}}}); err == nil {
		t.Error("a failing extra gave a report")
	}
}

// The beacon: a person's page view is stored in a session with the names of
// browser and system; machines, navigations and floods are not counted; the
// referrer and the tags are taken from page views only.
func TestHandler(t *testing.T) {
	s, pool := testService(t, "t-handler")
	ctx := context.Background()
	s.OwnHosts = func(*http.Request) []string { return []string{".example.net"} }
	s.Hosting = func(ip string) bool { return ip == "203.0.113.9" }
	h := s.Handler()
	const chrome = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	post := func(body, ua, ip string, hdr map[string]string) int {
		t.Helper()
		r := httptest.NewRequest("POST", "http://shop.example.com/api/a", strings.NewReader(body))
		r.Header.Set("User-Agent", ua)
		r.Header.Set("Accept-Language", "de-DE,de;q=0.9")
		r.RemoteAddr = ip + ":40000"
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h(w, r)
		return w.Code
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if code := post(`{"p":"/plans?x=1","r":"https://www.search.example/search","s":"news","c":"launch","w":1440,"x":["ab:hero-1:b"]}`, chrome, "198.51.100.7", nil); code != 204 {
		t.Fatalf("a page view: %d", code)
	}
	var path, ref, source, device, browser, osName, lang string
	var dc bool
	if err := pool.QueryRow(ctx, `SELECT s.entry_path, s.referrer, s.source, s.device, s.browser, s.os, s.lang, s.dc FROM hit_sessions s WHERE s.site = 't-handler'`).
		Scan(&path, &ref, &source, &device, &browser, &osName, &lang, &dc); err != nil {
		t.Fatal(err)
	}
	if path != "/plans" || ref != "search.example" || source != "news" || device != "desktop" || browser != "Chrome" || osName != "Windows" || lang != "de" || dc {
		t.Errorf("the session: %s %s %s %s %s %s %s %v", path, ref, source, device, browser, osName, lang, dc)
	}
	// an event brings no referrer and no tags of its own; a referrer from one of our hosts is none
	if code := post(`{"p":"/shop/checkout","e":"checkout","i":"Standard","r":"https://evil.example.org/","s":"other"}`, chrome, "198.51.100.7", nil); code != 204 {
		t.Fatalf("an event: %d", code)
	}
	if n := count(`SELECT count(*) FROM hits WHERE site = 't-handler' AND event = 'checkout' AND ref = 'search.example' AND source = 'news' AND item = 'Standard'`); n != 1 {
		t.Errorf("the event's hit does not carry the session's referrer and tags")
	}
	if code := post(`{"p":"/","r":"https://panel-3.example.net/admin"}`, chrome, "198.51.100.8", nil); code != 204 {
		t.Fatal(code)
	}
	if n := count(`SELECT count(*) FROM hit_sessions WHERE site = 't-handler' AND referrer = '' AND device = ''`); n != 1 {
		t.Errorf("a referrer from an own host was kept, or a device was guessed without a width")
	}
	// leave: no hit, the session's end moves
	if code := post(`{"p":"/","e":"leave","d":30}`, chrome, "198.51.100.8", nil); code != 204 {
		t.Fatal(code)
	}
	// a visit from a data-centre network is stored with its flag
	if code := post(`{"p":"/","w":800}`, chrome, "203.0.113.9", nil); code != 204 {
		t.Fatal(code)
	}
	if n := count(`SELECT count(*) FROM hit_sessions WHERE site = 't-handler' AND dc AND device = 'tablet'`); n != 1 {
		t.Errorf("the data-centre flag is missing")
	}
	before := count(`SELECT count(*) FROM hits WHERE site = 't-handler'`)
	if before != 4 {
		t.Errorf("hits so far: %d, want 4", before)
	}
	// not counted: no user agent, a machine, a navigation to the address, nonsense
	for name, code := range map[string]int{
		"no user agent": post(`{"p":"/"}`, "", "198.51.100.20", nil),
		"a crawler":     post(`{"p":"/"}`, "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.search.example/bot.html)", "198.51.100.21", nil),
		"headless":      post(`{"p":"/"}`, strings.Replace(chrome, "Chrome/", "HeadlessChrome/", 1), "198.51.100.22", nil),
		"a navigation":  post(`{"p":"/"}`, chrome, "198.51.100.23", map[string]string{"Sec-Fetch-Mode": "navigate"}),
	} {
		if code != 204 {
			t.Errorf("%s: %d", name, code)
		}
	}
	for name, body := range map[string]string{"an unknown event": `{"p":"/","e":"purchase"}`, "no path": `{"p":"plans"}`, "no JSON": `p=/`, "too many marks": `{"p":"/","x":["1","2","3","4","5","6","7","8","9"]}`} {
		if code := post(body, chrome, "198.51.100.24", nil); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if after := count(`SELECT count(*) FROM hits WHERE site = 't-handler'`); after != before {
		t.Errorf("uncounted requests stored %d hits", after-before)
	}
	// more than 120 beacons a minute from one address
	last := 0
	for i := 0; i < 121; i++ {
		last = post(`{"p":"/","e":"leave","d":1}`, chrome, "198.51.100.30", nil)
	}
	if last != 429 {
		t.Errorf("the 121st beacon of a minute: %d", last)
	}
	// a long campaign name is cut between characters, not inside one
	if code := post(`{"p":"/long","c":"a`+strings.Repeat("ü", 60)+`","x":["m`+strings.Repeat("ş", 60)+`"]}`, chrome, "198.51.100.77", nil); code != 204 {
		t.Errorf("a long campaign name: %d", code)
	}
}

// Hits of one moment that arrive out of order are one session, and it
// starts with the earliest of them.
func TestFirstHitsOutOfOrder(t *testing.T) {
	s, pool := testService(t, "t-order")
	ctx := context.Background()
	t0 := time.Now().Add(-time.Hour).Truncate(time.Second)
	later, err := s.Record(ctx, Hit{At: t0.Add(2 * time.Second), Path: "/plans", Event: "checkout", Visitor: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.Record(ctx, Hit{At: t0, Path: "/", Visitor: "v1"})
	if err != nil || first != later {
		t.Fatalf("the earlier hit opened a session of its own: %d %d %v", first, later, err)
	}
	if got := readSession(t, pool, later); got.Views != 1 || got.Events != 1 || got.Seconds != 2 {
		t.Errorf("the session: %+v", got)
	}
	// but a hit of long before is no part of it
	if old, err := s.Record(ctx, Hit{At: t0.Add(-2 * time.Hour), Path: "/", Visitor: "v1"}); err != nil || old == later {
		t.Errorf("a hit of two hours before joined the session: %v", err)
	}
}

// A mark alone (a hero's button clicked) adds to the session's marks once
// and is no hit: the session's numbers stay, and without a session it is dropped.
func TestMarkEvent(t *testing.T) {
	s, pool := testService(t, "t-markev")
	ctx := context.Background()
	var seen []string
	s.OnMark = func(_, mark string) { seen = append(seen, mark) }
	t0 := time.Now().Add(-time.Hour)
	id, err := s.Record(ctx, Hit{At: t0, Path: "/", Visitor: "v1", Marks: []string{"ab:hero-1:a"}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // two clicks: one count
		if got, err := s.Record(ctx, Hit{At: t0.Add(time.Minute), Path: "/", Event: "mark", Visitor: "v1", Marks: []string{"abc:hero-1:a"}}); err != nil || got != id {
			t.Fatalf("mark: %d %v", got, err)
		}
	}
	if got, err := s.Record(ctx, Hit{At: t0, Path: "/", Event: "mark", Visitor: "nobody", Marks: []string{"abc:hero-1:a"}}); err != nil || got != 0 {
		t.Errorf("a mark without a session: %d %v", got, err)
	}
	if strings.Join(seen, " ") != "ab:hero-1:a abc:hero-1:a" {
		t.Errorf("marks: %v", seen)
	}
	if got := readSession(t, pool, id); got.Views != 1 || got.Events != 0 || !got.Bounced || got.Seconds != 0 {
		t.Errorf("a mark changed the session's numbers: %+v", got)
	}
	var hits int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM hits WHERE site = 't-markev'`).Scan(&hits); err != nil || hits != 1 {
		t.Errorf("a mark stored a hit: %d %v", hits, err)
	}
}

// Two first hits of a visitor at the same moment open one session.
func TestConcurrentFirstHits(t *testing.T) {
	s, pool := testService(t, "t-race")
	ctx := context.Background()
	now := time.Now()
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() {
			_, err := s.Record(ctx, Hit{At: now, Path: "/", Visitor: "same"})
			errs <- err
		}()
	}
	for i := 0; i < 8; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	var sessions, views int
	if err := pool.QueryRow(ctx, `SELECT count(*), COALESCE(sum(views), 0) FROM hit_sessions WHERE site = 't-race'`).Scan(&sessions, &views); err != nil || sessions != 1 || views != 8 {
		t.Errorf("sessions %d views %d %v", sessions, views, err)
	}
}

// The salt of the day is kept in the database: another process (a restart)
// gives the same visitor the same hash.
func TestSaltSurvivesRestart(t *testing.T) {
	s, pool := testService(t, "t-salt")
	again := New(pool, "t-salt", nil)
	if a, b := s.visitor("198.51.100.4", "ua", "t-salt"), again.visitor("198.51.100.4", "ua", "t-salt"); a != b || len(a) != 32 {
		t.Errorf("two services disagree about a visitor: %s %s", a, b)
	}
	// the next UTC day: another salt, another hash
	next := New(pool, "t-salt", nil)
	next.now = func() time.Time { return time.Now().Add(24 * time.Hour) }
	if s.visitor("198.51.100.4", "ua", "t-salt") == next.visitor("198.51.100.4", "ua", "t-salt") {
		t.Error("the visitor's hash is the same on two days")
	}
	if _, err := pool.Exec(context.Background(), `DELETE FROM hit_salts WHERE day > current_date`); err != nil {
		t.Fatal(err)
	}
}
