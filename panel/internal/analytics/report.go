package analytics

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The report of a site and a period (analytics-spec.md, section 5): totals
// with the period before, a zero-filled series, the top rows of every
// breakdown, the events and what the application counts beside them.

// ErrBadQuery: the request names a range, a date, a filter or a list that
// does not exist.
var ErrBadQuery = errors.New("analytics: bad query")

// HTTPStatus is the answer's status for an error of Report, List or CSV.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrBadQuery):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// Ranges a report can cover by name.
var Ranges = []string{"today", "yesterday", "7d", "30d", "90d", "12m", "month", "lastmonth", "year", "all"}

// DefaultRange is the range of a request that names none.
const DefaultRange = "30d"

// NoValue is how a filter names the empty value ("country=(none)": unknown
// country; "referrer=(none)": no referrer).
const NoValue = "(none)"

// TopRows is the length of a breakdown in the report; List gives the rest.
const TopRows = 10

// Query is what a report is asked for.
type Query struct {
	Range    string // one of Ranges; "" = DefaultRange, or From/To
	From, To string // YYYY-MM-DD, both days included; they win over Range
	// Sites to add up; none = the service's own site.
	Sites   []string
	Filters map[string]string // dimension → exact value (NoValue = empty); combined with AND
	// IncludeDC: count the hits from data-centre networks too.
	IncludeDC bool
	Loc       *time.Location // days are cut here; nil = UTC
	// Extras: what the application counts in the same period (orders, sign-ups).
	Extras []Extra
	// Now is the moment "today" is read from (zero: the clock).
	Now time.Time
}

// Extra is a conversion the application contributes: a query returning
// (at, cents) rows for a window ($1, $2) – orders paid, sign-ups (cents 0).
// Args are bound from $3 on.
type Extra struct {
	Key      string
	Query    string
	Args     []any
	Currency string // of the cents; "" = the report's
}

// CampaignExtra is a conversion by campaign: the query returns rows of
// (source, medium, campaign, count, cents) for a window ($1, $2) – how many
// sign-ups or paid orders a tagged link brought.
type CampaignExtra struct {
	Key   string
	Query string
}

// Report of one period.
type Report struct {
	Range         string            `json:"range"` // the range's name, "custom" for From/To
	From          string            `json:"from"`  // first day
	To            string            `json:"to"`    // last day (included)
	TZ            string            `json:"tz"`
	Granularity   string            `json:"granularity"`    // hour | day | week | month
	SessionsSince *string           `json:"sessions_since"` // the day of the first session; null = none yet
	Totals        Totals            `json:"totals"`
	Previous      *Totals           `json:"previous"`      // the period compared with (see period); null for all time
	PreviousSpan  *Span             `json:"previous_span"` // its days
	Series        []Point           `json:"series"`
	Pages         map[string][]Row  `json:"pages"`    // page, entry, exit, notfound
	Sources       map[string][]Row  `json:"sources"`  // referrer, campaign, source, medium, term
	Location      map[string][]Row  `json:"location"` // country, lang
	Tech          map[string][]Row  `json:"tech"`     // device, browser, os
	Events        []Event           `json:"events"`
	Items         []Row             `json:"items"` // what the package and checkout events were about
	Live          int               `json:"live"`  // sessions with a hit in the last LiveWindow
	Filters       map[string]string `json:"filters"`
	IncludeDC     bool              `json:"include_dc"`
	DCSessions    int               `json:"dc_sessions"` // sessions from data-centre networks left out of this report
	// Conversions: the application's own counts for the period. They are the
	// whole site's: a filter does not narrow them (ConversionsFiltered says so).
	Conversions []Conversion `json:"conversions"`
	Currency    string       `json:"currency,omitempty"`
	// Sites: what a site switcher offers; Site: what this report is about.
	Sites []SiteOption `json:"sites,omitempty"`
	Site  string       `json:"site,omitempty"`
}

// Span is a stretch of days, both included.
type Span struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// SiteOption is one entry of a site switcher.
type SiteOption struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// Totals of a period. The rates are null while there is no session to
// compute them from.
type Totals struct {
	Visitors        int      `json:"visitors"` // daily unique visitors, added up over the days
	Sessions        int      `json:"sessions"`
	Views           int      `json:"views"`
	BounceRate      *float64 `json:"bounce_rate"`       // 0..1
	DurationAvgS    *float64 `json:"duration_avg_s"`    // seconds
	ViewsPerSession *float64 `json:"views_per_session"` // page views of the sessions / sessions
}

// Point is one slot of the series.
type Point struct {
	T            string   `json:"t"` // the slot's start in the report's time zone: YYYY-MM-DD, with THH:MM for hours
	Visitors     int      `json:"visitors"`
	Sessions     int      `json:"sessions"`
	Views        int      `json:"views"`
	BounceRate   *float64 `json:"bounce_rate"`
	DurationAvgS *float64 `json:"duration_avg_s"`
}

// Row of a breakdown.
type Row struct {
	Key      string          `json:"key"`
	Visitors int             `json:"visitors"`
	Sessions int             `json:"sessions"`
	Views    int             `json:"views"`
	Conv     map[string]Conv `json:"conv,omitempty"` // the campaign's conversions (CampaignExtras)
}

// Conv is a count with its money.
type Conv struct {
	Count int   `json:"count"`
	Cents int64 `json:"cents"`
}

// Conversion is one of the application's counts with the period before.
type Conversion struct {
	Key      string `json:"key"`
	Currency string `json:"currency,omitempty"` // of the cents; "" = the report's
	Count    int    `json:"count"`
	Cents    int64  `json:"cents"`
	Prev     *Conv  `json:"prev"`
	order    int
}

// Event is a kind of hit that is no page view.
type Event struct {
	Kind     string `json:"kind"`
	Count    int    `json:"count"`
	Visitors int    `json:"visitors"`
}

// dimension of a breakdown or a filter.
type dimension struct {
	hit, sess string // the column in hits (h) and in hit_sessions (s); "" = not in that table
	where     string // which hits the breakdown reads
	count     string // the breakdown's third number (default: page views)
	skipEmpty bool   // the empty value is no row (no campaign is no campaign)
	group     string // where the report lists it
}

var dimensions = map[string]dimension{
	"page":     {hit: "h.path", where: "h.event = 'view'", group: "pages"},
	"entry":    {sess: "s.entry_path", skipEmpty: true, group: "pages"},
	"exit":     {sess: "s.exit_path", skipEmpty: true, group: "pages"},
	"notfound": {hit: "h.path", where: "h.event = 'notfound'", count: "count(*)", group: "pages"},
	"referrer": {hit: "h.ref", sess: "s.referrer", where: "h.event = 'view'", group: "sources"},
	"campaign": {hit: "h.campaign", sess: "s.campaign", skipEmpty: true, group: "sources"},
	"source":   {hit: "h.source", sess: "s.source", skipEmpty: true, group: "sources"},
	"medium":   {hit: "h.medium", sess: "s.medium", skipEmpty: true, group: "sources"},
	"term":     {hit: "h.term", sess: "s.term", skipEmpty: true, group: "sources"},
	"country":  {hit: "h.country", sess: "s.country", group: "location"},
	"lang":     {hit: "h.lang", sess: "s.lang", group: "location"},
	"device":   {hit: "h.device", sess: "s.device", group: "tech"},
	"browser":  {hit: "h.browser", sess: "s.browser", group: "tech"},
	"os":       {hit: "h.os", sess: "s.os", group: "tech"},
	"item":     {hit: "h.item", where: "h.event IN ('package', 'checkout') AND h.item <> ''", count: "count(*)", skipEmpty: true},
}

// filterParam is the request parameter of a filter: its own name, except the
// visitors' language, which is "language" – "lang" is the language of the
// interface, which the panel's API client puts on every request (a report
// read in English must not turn into "visitors whose browser is English").
func filterParam(name string) string {
	if name == "lang" {
		return "language"
	}
	return name
}

// FilterNames are the filters a report takes (the request's parameters, see filterParam).
var FilterNames = []string{"page", "entry", "exit", "referrer", "source", "medium", "campaign", "term", "country", "device", "browser", "os", "lang"}

// scope is a resolved query: which hits and sessions a number is counted from.
type scope struct {
	sites   []string
	from    time.Time
	to      time.Time
	filters map[string]string
	dc      bool
}

// hits is the WHERE of a query on hits h; the arguments are appended to args.
func (c scope) hits(args *[]any) string {
	arg := func(v any) string { *args = append(*args, v); return "$" + strconv.Itoa(len(*args)) }
	w := []string{"h.site = ANY(" + arg(c.sites) + ")", "h.at >= " + arg(c.from), "h.at < " + arg(c.to)}
	if !c.dc {
		w = append(w, "NOT h.dc")
	}
	for _, name := range FilterNames {
		v, ok := c.filters[name]
		if !ok {
			continue
		}
		switch name {
		case "page":
			w = append(w, "h.path = "+arg(v))
		case "entry", "exit":
			w = append(w, "EXISTS (SELECT 1 FROM hit_sessions e WHERE e.id = h.session AND e."+name+"_path = "+arg(v)+")")
		default:
			w = append(w, dimensions[name].hit+" = "+arg(v))
		}
	}
	return strings.Join(w, " AND ")
}

// sessions is the WHERE of a query on hit_sessions s (the sessions that
// started in the period).
func (c scope) sessions(args *[]any) string {
	arg := func(v any) string { *args = append(*args, v); return "$" + strconv.Itoa(len(*args)) }
	w := []string{"s.site = ANY(" + arg(c.sites) + ")", "s.started_at >= " + arg(c.from), "s.started_at < " + arg(c.to)}
	if !c.dc {
		w = append(w, "NOT s.dc")
	}
	for _, name := range FilterNames {
		v, ok := c.filters[name]
		if !ok {
			continue
		}
		if name == "page" {
			w = append(w, "EXISTS (SELECT 1 FROM hits x WHERE x.site = s.site AND x.session = s.id AND x.event = 'view' AND x.path = "+arg(v)+")")
			continue
		}
		w = append(w, dimensions[name].sess+" = "+arg(v))
	}
	return strings.Join(w, " AND ")
}

// period is a query's time: [from, to) in the location's days, the period
// it is compared with, [prev, prevTo) (zero: none), and the size of a slot
// of the series.
//
// The comparison: a calendar range that is still running (today, month,
// year) is compared with the same span of the calendar period before, up to
// the same time of day – 1–3 December up to now with 1–3 November up to the
// same time, never with the whole of November. Where the earlier month is
// shorter, the span ends with it. A finished calendar range (yesterday,
// lastmonth) is compared with the whole period before, a rolling range and
// dates with the equally long stretch right before.
type period struct {
	name         string
	from, to     time.Time
	prev, prevTo time.Time
	granularity  string
	loc          *time.Location
}

func day(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// days between two midnights (a day of 23 or 25 hours is one day).
func daysBetween(a, b time.Time) int { return int(math.Round(b.Sub(a).Hours() / 24)) }

// resolve reads the query's period. first is asked for the first hit's
// moment when the range is all time.
func resolve(q Query, first func() (*time.Time, error)) (period, error) {
	loc := q.Loc
	if loc == nil {
		loc = time.UTC
	}
	now := q.Now
	if now.IsZero() {
		now = time.Now()
	}
	today := day(now, loc)
	tomorrow := today.AddDate(0, 0, 1)
	month := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, loc)
	p := period{name: q.Range, loc: loc}
	if p.name == "" {
		p.name = DefaultRange
	}
	noPrev := false
	switch {
	case q.From != "" || q.To != "":
		f, err1 := time.ParseInLocation("2006-01-02", q.From, loc)
		t, err2 := time.ParseInLocation("2006-01-02", q.To, loc)
		if err1 != nil || err2 != nil || t.Before(f) {
			return p, fmt.Errorf("%w: from and to must be days (YYYY-MM-DD), from not after to", ErrBadQuery)
		}
		if f.After(today) {
			return p, fmt.Errorf("%w: from is in the future", ErrBadQuery)
		}
		p.name, p.from, p.to = "custom", f, min1(t.AddDate(0, 0, 1), tomorrow)
	case p.name == "today":
		p.from, p.to = today, tomorrow
	case p.name == "yesterday":
		p.from, p.to = today.AddDate(0, 0, -1), today
	case p.name == "7d":
		p.from, p.to = tomorrow.AddDate(0, 0, -7), tomorrow
	case p.name == "30d":
		p.from, p.to = tomorrow.AddDate(0, 0, -30), tomorrow
	case p.name == "90d":
		p.from, p.to = tomorrow.AddDate(0, 0, -90), tomorrow
	case p.name == "12m":
		p.from, p.to = tomorrow.AddDate(-1, 0, 0), tomorrow
	case p.name == "month":
		p.from, p.to = month, tomorrow
	case p.name == "lastmonth":
		p.from, p.to = month.AddDate(0, -1, 0), month
	case p.name == "year":
		p.from, p.to = time.Date(today.Year(), 1, 1, 0, 0, 0, 0, loc), tomorrow
	case p.name == "all":
		p.from, p.to, noPrev = today, tomorrow, true
		at, err := first()
		if err != nil {
			return p, err
		}
		if at != nil && at.Before(p.from) {
			p.from = day(*at, loc)
		}
	default:
		return p, fmt.Errorf("%w: unknown range %q", ErrBadQuery, q.Range)
	}
	n := daysBetween(p.from, p.to)
	clock := func(y int, m time.Month, d int) time.Time { // that day at now's time of day
		l := now.In(loc)
		return time.Date(y, m, d, l.Hour(), l.Minute(), l.Second(), l.Nanosecond(), loc)
	}
	switch {
	case noPrev:
	case q.From != "" || q.To != "":
		p.prev, p.prevTo = p.from.AddDate(0, 0, -n), p.from
	case p.name == "today":
		y := today.AddDate(0, 0, -1)
		p.prev, p.prevTo = y, clock(y.Year(), y.Month(), y.Day())
	case p.name == "month":
		before := month.AddDate(0, -1, 0)
		p.prev, p.prevTo = before, clock(before.Year(), before.Month(), today.Day())
		if today.Day() > month.AddDate(0, 0, -1).Day() { // the month before has no such day: all of it
			p.prevTo = month
		}
	case p.name == "year":
		// on 29 February the year before has 1 March in its place
		p.prev, p.prevTo = p.from.AddDate(-1, 0, 0), clock(today.Year()-1, today.Month(), today.Day())
	case p.name == "lastmonth":
		p.prev, p.prevTo = p.from.AddDate(0, -1, 0), p.from
	default: // yesterday and the rolling ranges: the stretch right before
		p.prev, p.prevTo = p.from.AddDate(0, 0, -n), p.from
	}
	switch {
	case n <= 2:
		p.granularity = "hour"
	case n <= 92:
		p.granularity = "day"
	case n <= 400:
		p.granularity = "week"
	default:
		p.granularity = "month"
	}
	return p, nil
}

func min1(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

const slotLayout = "2006-01-02T15:04"

// slots are the series' slots of a period, in order: every hour, day, week
// (from Monday) or month that touches it, as the database names them
// (date_trunc in the report's time zone).
func (p period) slots() []string {
	var out []string
	add := func(t time.Time) {
		k := t.Format(slotLayout)
		if len(out) == 0 || out[len(out)-1] != k {
			out = append(out, k)
		}
	}
	if p.granularity == "hour" {
		// by the clock: the hour a day repeats in autumn is one slot, the one it skips in spring is none
		for t := p.from; t.Before(p.to); t = t.Add(time.Hour) {
			l := t.In(p.loc)
			add(time.Date(l.Year(), l.Month(), l.Day(), l.Hour(), 0, 0, 0, time.UTC))
		}
		return out
	}
	for d := p.from; d.Before(p.to); d = d.AddDate(0, 0, 1) {
		switch p.granularity {
		case "week":
			back := (int(d.Weekday()) + 6) % 7 // Monday = 0
			m := d.AddDate(0, 0, -back)
			add(time.Date(m.Year(), m.Month(), m.Day(), 0, 0, 0, 0, time.UTC))
		case "month":
			add(time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC))
		default:
			add(time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC))
		}
	}
	return out
}

// plan checks a query and turns it into what the SQL needs.
func (s *Service) plan(ctx context.Context, q Query) (period, scope, error) {
	sites := q.Sites
	if len(sites) == 0 {
		sites = []string{s.site}
	}
	filters := map[string]string{}
	for k, v := range q.Filters {
		if _, ok := dimensions[k]; !ok || !slices.Contains(FilterNames, k) {
			return period{}, scope{}, fmt.Errorf("%w: unknown filter %q", ErrBadQuery, k)
		}
		if v == NoValue {
			v = ""
		}
		filters[k] = v
	}
	p, err := resolve(q, func() (*time.Time, error) {
		var first *time.Time
		err := s.pool.QueryRow(ctx, `SELECT min(at) FROM hits WHERE site = ANY($1)`, sites).Scan(&first)
		return first, err
	})
	if err != nil {
		return p, scope{}, err
	}
	return p, scope{sites: sites, from: p.from, to: p.to, filters: filters, dc: q.IncludeDC}, nil
}

// Bounds is the period of a query as Report cuts it: [from, to).
func (s *Service) Bounds(ctx context.Context, q Query) (from, to time.Time, err error) {
	p, _, err := s.plan(ctx, q)
	return p.from, p.to, err
}

// Report builds the report of a query.
func (s *Service) Report(ctx context.Context, q Query) (*Report, error) {
	p, sc, err := s.plan(ctx, q)
	if err != nil {
		return nil, err
	}
	r := &Report{Range: p.name, From: p.from.Format("2006-01-02"), To: p.to.AddDate(0, 0, -1).Format("2006-01-02"), TZ: p.loc.String(),
		Granularity: p.granularity, Filters: map[string]string{}, IncludeDC: q.IncludeDC,
		Pages: map[string][]Row{}, Sources: map[string][]Row{}, Events: []Event{}, Items: []Row{}, Conversions: []Conversion{}}
	for k, v := range sc.filters {
		if v == "" {
			v = NoValue
		}
		r.Filters[k] = v
	}
	r.Location, r.Tech = map[string][]Row{}, map[string][]Row{}

	// the parts are independent: a few at a time, the first error is the answer
	var mu sync.Mutex
	var jobs []func() error
	job := func(f func() error) { jobs = append(jobs, f) }

	job(func() (err error) { r.Totals, err = s.totals(ctx, sc); return })
	if !p.prev.IsZero() {
		job(func() error {
			before := sc
			before.from, before.to = p.prev, p.prevTo
			t, err := s.totals(ctx, before)
			r.Previous = &t
			r.PreviousSpan = &Span{From: p.prev.Format("2006-01-02"), To: p.prevTo.Add(-time.Nanosecond).In(p.loc).Format("2006-01-02")}
			return err
		})
	}
	job(func() (err error) { r.Series, err = s.series(ctx, sc, p); return })
	for name, d := range dimensions {
		job(func() error {
			rows, _, err := s.breakdown(ctx, sc, name, 0, TopRows)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			mu.Lock()
			defer mu.Unlock()
			switch d.group {
			case "pages":
				r.Pages[name] = rows
			case "sources":
				r.Sources[name] = rows
			case "location":
				r.Location[name] = rows
			case "tech":
				r.Tech[name] = rows
			default:
				r.Items = rows
			}
			return nil
		})
	}
	job(func() error {
		args := []any{}
		rows, err := s.pool.Query(ctx, `SELECT h.event, count(*), count(DISTINCT h.visitor) FROM hits h WHERE `+sc.hits(&args)+` AND h.event <> 'view'
			GROUP BY 1 ORDER BY 2 DESC, 1`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e Event
			if err := rows.Scan(&e.Kind, &e.Count, &e.Visitors); err != nil {
				return err
			}
			r.Events = append(r.Events, e)
		}
		return rows.Err()
	})
	job(func() error {
		var since *time.Time
		if err := s.pool.QueryRow(ctx, `SELECT min(started_at) FROM hit_sessions WHERE site = ANY($1)`, sc.sites).Scan(&since); err != nil {
			return err
		}
		if since != nil {
			d := since.In(p.loc).Format("2006-01-02")
			r.SessionsSince = &d
		}
		now := q.Now
		if now.IsZero() {
			now = time.Now()
		}
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM hit_sessions WHERE site = ANY($1) AND last_at > $2 AND (NOT dc OR $3)`,
			sc.sites, now.Add(-LiveWindow), sc.dc).Scan(&r.Live); err != nil {
			return err
		}
		if sc.dc {
			return nil
		}
		return s.pool.QueryRow(ctx, `SELECT count(*) FROM hit_sessions WHERE site = ANY($1) AND started_at >= $2 AND started_at < $3 AND dc`,
			sc.sites, sc.from, sc.to).Scan(&r.DCSessions)
	})
	extras := q.Extras
	if extras == nil && s.Extras != nil {
		since := p.from
		if !p.prev.IsZero() {
			since = p.prev
		}
		if extras, err = s.Extras(ctx, sc.sites, since, p.to); err != nil {
			return nil, err
		}
	}
	for i, x := range extras {
		job(func() error {
			c := Conversion{Key: x.Key, Currency: x.Currency, order: i}
			var err error
			if c.Count, c.Cents, err = s.extra(ctx, x, p.from, p.to); err != nil {
				return fmt.Errorf("%s: %w", x.Key, err)
			}
			if !p.prev.IsZero() {
				var b Conv
				if b.Count, b.Cents, err = s.extra(ctx, x, p.prev, p.prevTo); err != nil {
					return fmt.Errorf("%s: %w", x.Key, err)
				}
				c.Prev = &b
			}
			mu.Lock()
			r.Conversions = append(r.Conversions, c)
			mu.Unlock()
			return nil
		})
	}
	if err := runAll(jobs, 4); err != nil {
		return nil, err
	}
	sort.Slice(r.Conversions, func(i, j int) bool { return r.Conversions[i].order < r.Conversions[j].order })
	if len(s.CampaignExtras) > 0 {
		by, err := s.campaignConv(ctx, p.from, p.to)
		if err != nil {
			return nil, err
		}
		for _, name := range []string{"campaign", "source", "medium"} {
			r.Sources[name] = withConv(r.Sources[name], by[name], TopRows)
		}
	}
	return r, nil
}

// runAll runs the jobs, at most n at a time, and returns the first error.
func runAll(jobs []func() error, n int) error {
	sem := make(chan struct{}, n)
	errs := make([]error, len(jobs))
	var wg sync.WaitGroup
	for i, f := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			errs[i] = f()
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

func ratio(a, b float64, digits int) *float64 {
	if b <= 0 {
		return nil
	}
	m := math.Pow(10, float64(digits))
	v := math.Round(a/b*m) / m
	return &v
}

func (s *Service) totals(ctx context.Context, sc scope) (Totals, error) {
	var t Totals
	args := []any{}
	if err := s.pool.QueryRow(ctx, `SELECT count(DISTINCT h.visitor), count(*) FILTER (WHERE h.event = 'view') FROM hits h WHERE `+sc.hits(&args),
		args...).Scan(&t.Visitors, &t.Views); err != nil {
		return t, err
	}
	args = []any{}
	var bounced, sessViews int
	var seconds float64
	if err := s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE s.bounced), COALESCE(sum(EXTRACT(epoch FROM s.last_at - s.started_at)), 0)::float8, COALESCE(sum(s.views), 0)
		FROM hit_sessions s WHERE `+sc.sessions(&args), args...).Scan(&t.Sessions, &bounced, &seconds, &sessViews); err != nil {
		return t, err
	}
	n := float64(t.Sessions)
	t.BounceRate, t.DurationAvgS, t.ViewsPerSession = ratio(float64(bounced), n, 4), ratio(seconds, n, 0), ratio(float64(sessViews), n, 2)
	return t, nil
}

// series: one grouped query on the hits and one on the sessions, filled
// into the period's slots (a slot without data is a row of zeros).
func (s *Service) series(ctx context.Context, sc scope, p period) ([]Point, error) {
	keys := p.slots()
	out := make([]Point, len(keys))
	at := map[string]*Point{}
	for i, k := range keys {
		out[i].T = strings.TrimSuffix(k, "T00:00")
		if p.granularity == "hour" {
			out[i].T = k
		}
		at[k] = &out[i]
	}
	slot := func(col string, args *[]any) string {
		*args = append(*args, p.granularity, p.loc.String())
		return fmt.Sprintf(`to_char(date_trunc($%d, %s AT TIME ZONE $%d), 'YYYY-MM-DD"T"HH24:MI')`, len(*args)-1, col, len(*args))
	}
	args := []any{}
	where := sc.hits(&args)
	rows, err := s.pool.Query(ctx, `SELECT `+slot("h.at", &args)+`, count(DISTINCT h.visitor), count(*) FILTER (WHERE h.event = 'view')
		FROM hits h WHERE `+where+` GROUP BY 1`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k string
		var visitors, views int
		if err := rows.Scan(&k, &visitors, &views); err != nil {
			rows.Close()
			return nil, err
		}
		if pt := at[k]; pt != nil {
			pt.Visitors, pt.Views = visitors, views
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	args = []any{}
	where = sc.sessions(&args)
	rows, err = s.pool.Query(ctx, `SELECT `+slot("s.started_at", &args)+`, count(*), count(*) FILTER (WHERE s.bounced),
			COALESCE(sum(EXTRACT(epoch FROM s.last_at - s.started_at)), 0)::float8
		FROM hit_sessions s WHERE `+where+` GROUP BY 1`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var n, bounced int
		var seconds float64
		if err := rows.Scan(&k, &n, &bounced, &seconds); err != nil {
			return nil, err
		}
		if pt := at[k]; pt != nil {
			pt.Sessions = n
			pt.BounceRate, pt.DurationAvgS = ratio(float64(bounced), float64(n), 4), ratio(seconds, float64(n), 0)
		}
	}
	return out, rows.Err()
}

// breakdown: the rows of a dimension, the most visitors first, and how many
// rows there are in all.
func (s *Service) breakdown(ctx context.Context, sc scope, name string, offset, limit int) ([]Row, int, error) {
	d, ok := dimensions[name]
	if !ok {
		return nil, 0, fmt.Errorf("%w: unknown list %q", ErrBadQuery, name)
	}
	args := []any{}
	var q, from string
	if d.hit != "" {
		from = `FROM hits h WHERE ` + sc.hits(&args)
		if d.where != "" {
			from += " AND " + d.where
		}
		if d.skipEmpty {
			from += " AND " + d.hit + " <> ''"
		}
		count := d.count
		if count == "" {
			count = "count(*) FILTER (WHERE h.event = 'view')"
		}
		q = `SELECT ` + d.hit + `, count(DISTINCT h.visitor), count(DISTINCT h.session), ` + count + `, count(*) OVER () ` + from
	} else {
		from = `FROM hit_sessions s WHERE ` + sc.sessions(&args) + ` AND ` + d.sess + ` <> ''`
		q = `SELECT ` + d.sess + `, count(DISTINCT s.visitor), count(*), COALESCE(sum(s.views), 0), count(*) OVER () ` + from
	}
	args = append(args, limit, offset)
	rows, err := s.pool.Query(ctx, q+fmt.Sprintf(` GROUP BY 1 ORDER BY 2 DESC, 4 DESC, 1 LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out, total := []Row{}, 0
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.Key, &r.Visitors, &r.Sessions, &r.Views, &total); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

func (s *Service) extra(ctx context.Context, x Extra, from, to time.Time) (int, int64, error) {
	var n int
	var cents int64
	err := s.pool.QueryRow(ctx, fmt.Sprintf(`SELECT count(*), COALESCE(sum(cents), 0)::bigint FROM (%s) x`, x.Query), append([]any{from, to}, x.Args...)...).Scan(&n, &cents)
	return n, cents, err
}

// campaignConv: the CampaignExtras of a window by campaign, by source and by medium.
func (s *Service) campaignConv(ctx context.Context, from, to time.Time) (map[string]map[string]map[string]Conv, error) {
	by := map[string]map[string]map[string]Conv{"campaign": {}, "source": {}, "medium": {}}
	add := func(dim, key, extra string, n int, cents int64) {
		if key == "" {
			return
		}
		if by[dim][key] == nil {
			by[dim][key] = map[string]Conv{}
		}
		c := by[dim][key][extra]
		by[dim][key][extra] = Conv{Count: c.Count + n, Cents: c.Cents + cents}
	}
	for _, x := range s.CampaignExtras {
		rows, err := s.pool.Query(ctx, x.Query, from, to)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", x.Key, err)
		}
		for rows.Next() {
			var src, med, camp string
			var n int
			var cents int64
			if err := rows.Scan(&src, &med, &camp, &n, &cents); err != nil {
				rows.Close()
				return nil, fmt.Errorf("%s: %w", x.Key, err)
			}
			add("source", src, x.Key, n, cents)
			add("medium", med, x.Key, n, cents)
			add("campaign", camp, x.Key, n, cents)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", x.Key, err)
		}
	}
	return by, nil
}

// withConv puts the conversions on the rows; a campaign that brought a
// sign-up or an order without a visit in the window gets a row of its own
// while there is room (limit 0: always).
func withConv(rows []Row, conv map[string]map[string]Conv, limit int) []Row {
	seen := map[string]bool{}
	for i := range rows {
		seen[rows[i].Key] = true
		if c := conv[rows[i].Key]; c != nil {
			rows[i].Conv = c
		}
	}
	var rest []string
	for k := range conv {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		if limit > 0 && len(rows) >= limit {
			break
		}
		rows = append(rows, Row{Key: k, Conv: conv[k]})
	}
	return rows
}

// List is a page of a breakdown's full list.
type List struct {
	Dim    string `json:"dim"`
	Total  int    `json:"total"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
	Rows   []Row  `json:"rows"`
}

// ListMax is the longest page List answers.
const ListMax = 200

// List answers the full list of a breakdown, paged.
func (s *Service) List(ctx context.Context, q Query, dim string, offset, limit int) (*List, error) {
	if _, ok := dimensions[dim]; !ok {
		return nil, fmt.Errorf("%w: unknown list %q", ErrBadQuery, dim)
	}
	if limit <= 0 || limit > ListMax {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	p, sc, err := s.plan(ctx, q)
	if err != nil {
		return nil, err
	}
	rows, total, err := s.breakdown(ctx, sc, dim, offset, limit)
	if err != nil {
		return nil, err
	}
	if len(s.CampaignExtras) > 0 && (dim == "campaign" || dim == "source" || dim == "medium") {
		by, err := s.campaignConv(ctx, p.from, p.to)
		if err != nil {
			return nil, err
		}
		before := len(rows)
		if offset+len(rows) >= total { // the last page takes the campaigns without a visit
			rows = withConv(rows, by[dim], 0)
		} else {
			rows = withConv(rows, by[dim], len(rows))
		}
		total += len(rows) - before
	}
	if len(rows) == 0 && offset > 0 {
		// past the end: the total is not known from an empty page
		_, total, err = s.breakdown(ctx, sc, dim, 0, 1)
		if err != nil {
			return nil, err
		}
	}
	return &List{Dim: dim, Total: total, Offset: offset, Limit: limit, Rows: rows}, nil
}

// csvMax is the most rows an export writes.
const csvMax = 10000

// CSV writes the series (dim "" or "series") or a breakdown's full list as
// comma-separated values with a head row.
func (s *Service) CSV(ctx context.Context, w io.Writer, q Query, dim string) error {
	out := csv.NewWriter(w)
	num := func(v *float64, digits int) string {
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'f', digits, 64)
	}
	if dim == "" || dim == "series" {
		p, sc, err := s.plan(ctx, q)
		if err != nil {
			return err
		}
		pts, err := s.series(ctx, sc, p)
		if err != nil {
			return err
		}
		_ = out.Write([]string{p.granularity, "visitors", "sessions", "page_views", "bounce_rate", "session_duration_s"})
		for _, pt := range pts {
			_ = out.Write([]string{pt.T, strconv.Itoa(pt.Visitors), strconv.Itoa(pt.Sessions), strconv.Itoa(pt.Views), num(pt.BounceRate, 4), num(pt.DurationAvgS, 0)})
		}
		out.Flush()
		return out.Error()
	}
	d, ok := dimensions[dim]
	if !ok {
		return fmt.Errorf("%w: unknown list %q", ErrBadQuery, dim)
	}
	_, sc, err := s.plan(ctx, q)
	if err != nil {
		return err
	}
	rows, _, err := s.breakdown(ctx, sc, dim, 0, csvMax)
	if err != nil {
		return err
	}
	third := "page_views"
	if d.count != "" {
		third = "events"
	}
	_ = out.Write([]string{dim, "visitors", "sessions", third})
	for _, r := range rows {
		_ = out.Write([]string{csvSafe(r.Key), strconv.Itoa(r.Visitors), strconv.Itoa(r.Sessions), strconv.Itoa(r.Views)})
	}
	out.Flush()
	return out.Error()
}

// csvSafe keeps a value from being read as a formula by a spreadsheet (a
// referrer or a campaign tag is whatever a stranger sent).
func csvSafe(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

// RequestQuery is a request's query for these sites, with the days cut in
// loc.
func (s *Service) RequestQuery(r *http.Request, sites []string, loc *time.Location) Query {
	q := QueryOf(r)
	q.Sites, q.Loc = sites, loc
	return q
}

// QueryOf reads a report's query from a request: range, from, to, dc and
// the filters. The caller sets the sites, the time zone, the gate and the
// extras.
func QueryOf(r *http.Request) Query {
	v := r.URL.Query()
	q := Query{Range: v.Get("range"), From: v.Get("from"), To: v.Get("to"), IncludeDC: v.Get("dc") == "1", Filters: map[string]string{}}
	for _, name := range FilterNames {
		if p := filterParam(name); v.Has(p) && v.Get(p) != "" {
			q.Filters[name] = v.Get(p)
		}
	}
	return q
}

// ServeCSV answers an export as a download.
func (s *Service) ServeCSV(w http.ResponseWriter, r *http.Request, q Query, name string) error {
	dim := r.URL.Query().Get("dim")
	var b strings.Builder
	if err := s.CSV(r.Context(), &b, q, dim); err != nil {
		return err
	}
	if dim == "" {
		dim = "series"
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.csv"`, name, dim))
	w.Header().Set("Cache-Control", "no-store")
	_, err := io.WriteString(w, b.String())
	return err
}
