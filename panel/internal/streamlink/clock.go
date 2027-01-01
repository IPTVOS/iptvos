package streamlink

import (
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
)

// IssueClock: a server's clock differs from the panel's. A viewer's token
// lives for seconds and both clocks judge it, so a wrong clock turns viewers
// away although the channel, the line and the link are all well.
const IssueClock = "clock_off"

const (
	// clockReports: how many of a server's last reports are compared. A
	// report's way only ever makes the server look behind, so the smallest
	// difference is the closest one.
	clockReports = 10
	// A server behind refuses tokens as issued in the future from
	// access.ClockSkew on; one ahead calls them expired near access.TokenTTL.
	clockBehindWarn = access.ClockSkew * 3 / 4
	clockAheadWarn  = 5 * time.Second
	clockAheadCrit  = access.TokenTTL * 2 / 3
)

// clockWatch is the clock of one server against the panel's (e.mu held).
type clockWatch struct {
	diffs []time.Duration // panel's time at arrival − the report's time, newest last
	since time.Time       // when it was first seen to be wrong
}

// seen takes a report written at `at` that arrived at now.
func (c *clockWatch) seen(at, now time.Time) {
	if at.IsZero() {
		return
	}
	// wall clocks: now carries a monotonic reading, which must not count
	c.diffs = append(c.diffs, now.Round(0).Sub(at))
	if n := len(c.diffs) - clockReports; n > 0 {
		c.diffs = append(c.diffs[:0], c.diffs[n:]...)
	}
	if c.level() == "" {
		c.since = time.Time{}
	} else if c.since.IsZero() {
		c.since = now
	}
}

// behind is how far the server's clock is behind (negative: ahead); ok is
// false until enough reports came.
func (c *clockWatch) behind() (d time.Duration, ok bool) {
	if len(c.diffs) < clockReports {
		return 0, false
	}
	d = c.diffs[0]
	for _, v := range c.diffs[1:] {
		d = min(d, v)
	}
	return d, true
}

func (c *clockWatch) level() string {
	d, ok := c.behind()
	switch {
	case !ok:
	case d >= access.ClockSkew, d <= -clockAheadCrit:
		return "critical"
	case d >= clockBehindWarn, d <= -clockAheadWarn:
		return "warning"
	}
	return ""
}

func (c *clockWatch) issue() *ServerIssue {
	lvl := c.level()
	if lvl == "" {
		return nil
	}
	d, _ := c.behind()
	since := c.since
	return &ServerIssue{Kind: IssueClock, Level: lvl, Since: &since, Alarm: true,
		Args: map[string]string{"value": strconv.FormatFloat(d.Abs().Seconds(), 'f', 1, 64)}}
}
