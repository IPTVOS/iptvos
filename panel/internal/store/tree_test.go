package store

import (
	"testing"
	"time"
)

func TestJudge(t *testing.T) {
	now := time.Now()
	recent := now.Add(-time.Hour)
	for _, c := range []struct {
		name     string
		h        AccountHealth
		disabled bool
		want     string
	}{
		{"healthy", AccountHealth{Credits: 300, Used30: 300, LastLogin: &recent, LinesActive: 10}, false, "green"},
		{"low: 10 days", AccountHealth{Credits: 100, Used30: 300, LastLogin: &recent}, false, "yellow"},
		{"out: 2 days", AccountHealth{Credits: 20, Used30: 300, LastLogin: &recent}, false, "red"},
		{"selling counts as use", AccountHealth{Credits: 20, Passed30: 300, LastLogin: &recent}, false, "red"},
		{"no use, no login", AccountHealth{Credits: 50}, false, "yellow"},
		{"disabled", AccountHealth{Credits: 500, LastLogin: &recent}, true, "red"},
		{"zero with lines", AccountHealth{Credits: 0, LinesActive: 5, LastLogin: &recent}, false, "yellow"},
		{"many expiring", AccountHealth{Credits: 500, LinesActive: 8, Expiring7: 4, LastLogin: &recent}, false, "yellow"},
	} {
		h := c.h
		h.Reasons = []string{}
		judge(&h, c.disabled)
		if h.Light != c.want {
			t.Errorf("%s: %s %v, want %s", c.name, h.Light, h.Reasons, c.want)
		}
	}
}
