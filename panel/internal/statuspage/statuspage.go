// Package statuspage is the logic of the public status page (#187): the
// state of each component from its checks, the 90 days of bars and the
// uptime, and the feeds. It holds no I/O; the panel (internal/admin) runs the
// checks and keeps the state in the database (internal/store).
//
// A component is checked every few minutes (status_check_minutes, 1–15,
// default 5). The team hears of a problem at its first failed check (an
// operations incident and its notifications); the public page shows it only
// when it lasted: at least MinFails failed checks in a row and at least the
// outage time (status_outage_minutes, 5–60, default 10). It is over after
// Recover good checks in a row, so the page does not flap. Checks inside a
// maintenance window do not count: the component shows "maintenance".
package statuspage

import "time"

// Result is one check of a component.
type Result string

const (
	ResultOK       Result = "ok"
	ResultDegraded Result = "degraded" // a part does not work (some channels, one of several servers, slow)
	ResultDown     Result = "down"
)

// State is what the public page shows.
type State string

const (
	StateOK          State = "ok"
	StateDegraded    State = "degraded"
	StateOutage      State = "outage"
	StateMaintenance State = "maintenance"
)

// Rank orders states and results by how bad they are (maintenance between
// degraded and outage on a day's bar: planned, not a failure).
func Rank(s State) int {
	switch s {
	case StateDegraded:
		return 1
	case StateMaintenance:
		return 2
	case StateOutage:
		return 3
	}
	return 0
}

// Rules are the thresholds (the settings, with the fixed counts).
type Rules struct {
	OutageAfter time.Duration // how long a problem lasts before it is public (status_outage_minutes)
	MinFails    int           // failed checks in a row before it is public (3)
	Recover     int           // good checks in a row before it is over (2)
}

// DefaultRules: 10 minutes, 3 checks, 2 to recover.
func DefaultRules() Rules { return Rules{OutageAfter: 10 * time.Minute, MinFails: 3, Recover: 2} }

// Comp is a component's check state between two checks.
type Comp struct {
	State     State      // public
	Last      Result     // the last check
	Fails     int        // failed checks in a row
	Goods     int        // good checks in a row since the last failure
	FailSince *time.Time // the first failed check of the current run
	Alerted   bool       // the team was told (an operations incident is open or linked)
}

// Change is what one check changed.
type Change struct {
	Alert   bool  // the first failed check: tell the team now
	Clear   bool  // the team's incident is over (Recover good checks)
	From    State // public state before
	To      State // public state after (From == To: no change)
	Maint   bool  // the check fell in a maintenance window
	Started bool  // a public problem began (degraded or outage from ok)
	Ended   bool  // a public problem ended
}

// Public reports whether the public state changed.
func (c Change) Public() bool { return c.From != c.To }

// Step applies one check to c (maint: the component is in a maintenance
// window now) and says what changed.
func Step(c *Comp, r Result, maint bool, now time.Time, rules Rules) Change {
	if rules.MinFails <= 0 {
		rules = DefaultRules()
	}
	if c.State == "" {
		c.State = StateOK
	}
	ch := Change{From: c.State, Maint: maint}
	c.Last = r
	if maint {
		// planned: the checks do not count, and a problem from before the
		// window is not carried into it (it starts afresh afterwards)
		c.Fails, c.Goods, c.FailSince = 0, 0, nil
		if c.Alerted {
			c.Alerted, ch.Clear = false, true
		}
		c.State, ch.To = StateMaintenance, StateMaintenance
		return ch
	}
	if c.State == StateMaintenance {
		c.State = StateOK // the window ended
	}
	if r == ResultOK {
		c.Goods++
		if c.State == StateOK {
			// a short problem that never was public: over at once for the
			// page; the team's incident ends after Recover good checks
			c.Fails, c.FailSince = 0, nil
		}
		if c.Goods >= rules.Recover {
			c.Fails, c.FailSince = 0, nil
			if c.State != StateOK {
				c.State = StateOK
			}
			if c.Alerted {
				c.Alerted, ch.Clear = false, true
			}
		}
		ch.To = c.State
		ch.Ended = ch.From != StateOK && ch.From != StateMaintenance && ch.To == StateOK
		return ch
	}
	// a failed check
	c.Goods = 0
	c.Fails++
	if c.FailSince == nil {
		t := now
		c.FailSince = &t
	}
	if !c.Alerted {
		c.Alerted, ch.Alert = true, true
	}
	lasted := now.Sub(*c.FailSince) >= rules.OutageAfter
	if c.State != StateOK || (c.Fails >= rules.MinFails && lasted) {
		if r == ResultDown {
			c.State = StateOutage
		} else {
			c.State = StateDegraded
		}
	}
	ch.To = c.State
	ch.Started = (ch.From == StateOK || ch.From == StateMaintenance) && ch.To != StateOK
	return ch
}
