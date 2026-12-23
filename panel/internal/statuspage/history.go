package statuspage

import (
	"math"
	"time"
)

// Period is a time a component was not ok on the public page (degraded or
// outage), or a maintenance window that touched it. End nil: still going.
type Period struct {
	State State
	Start time.Time
	End   *time.Time
}

// Day is one bar: the worst state of the day and the minutes of each.
type Day struct {
	Date        string `json:"date"` // YYYY-MM-DD (UTC)
	State       State  `json:"state"`
	Degraded    int    `json:"degraded,omitempty"`    // minutes
	Outage      int    `json:"outage,omitempty"`      // minutes
	Maintenance int    `json:"maintenance,omitempty"` // minutes
}

// Days lays the periods over the last n days (today last, UTC days) and
// returns the bars and the uptime in percent: the minutes of outage of the
// time that was not maintenance (a degraded minute counts as up; maintenance
// is left out of both sides). since: the component exists from then on (its
// days before are ok, and do not count either).
func Days(periods []Period, n int, now, since time.Time) ([]Day, float64) {
	now = now.UTC()
	first := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(n - 1))
	days := make([]Day, n)
	for d := range days {
		days[d] = Day{Date: first.AddDate(0, 0, d).Format("2006-01-02"), State: StateOK}
	}
	from := first
	if since.After(from) {
		from = since.UTC()
	}
	// minutes per state over the whole window, maintenance first: a minute
	// in maintenance is not an outage minute too
	var outage, maint float64
	for _, p := range periods {
		end := now
		if p.End != nil && p.End.Before(now) {
			end = p.End.UTC()
		}
		start := p.Start.UTC()
		for d := range days {
			ds := first.AddDate(0, 0, d)
			de := ds.Add(24 * time.Hour)
			a, b := later(ds, start), earlier(de, end)
			if !b.After(a) {
				continue
			}
			m := int(math.Round(b.Sub(a).Minutes()))
			if m == 0 {
				m = 1
			}
			switch p.State {
			case StateOutage:
				days[d].Outage += m
			case StateDegraded:
				days[d].Degraded += m
			case StateMaintenance:
				days[d].Maintenance += m
			}
			if Rank(p.State) > Rank(days[d].State) {
				days[d].State = p.State
			}
		}
		a, b := later(from, start), earlier(now, end)
		if b.After(a) {
			switch p.State {
			case StateOutage:
				outage += b.Sub(a).Minutes()
			case StateMaintenance:
				maint += b.Sub(a).Minutes()
			}
		}
	}
	for d := range days { // a day is never more than its minutes
		days[d].Outage, days[d].Degraded, days[d].Maintenance = min(days[d].Outage, 1440), min(days[d].Degraded, 1440), min(days[d].Maintenance, 1440)
	}
	total := now.Sub(from).Minutes() - maint
	if total <= 0 {
		return days, 100
	}
	up := 100 * (1 - outage/total)
	return days, math.Max(0, math.Min(100, up))
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// Overall is the page's headline over the shown components' states: the
// worst problem; maintenance only when nothing is broken.
func Overall(states []State) State {
	out, maint := StateOK, false
	for _, s := range states {
		switch {
		case s == StateMaintenance:
			maint = true
		case Rank(s) > Rank(out):
			out = s
		}
	}
	if out == StateOK && maint {
		return StateMaintenance
	}
	return out
}
