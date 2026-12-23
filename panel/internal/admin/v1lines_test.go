package admin

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
)

func TestStatusEvent(t *testing.T) {
	for _, c := range []struct{ from, to, want string }{
		{"active", "disabled", "line.suspended"},
		{"disabled", "active", "line.unsuspended"},
		{"active", "active", ""},
		{"active", "banned", ""},
		{"banned", "active", ""},
		{"disabled", "banned", ""},
	} {
		if got := statusEvent(c.from, c.to); got != c.want {
			t.Errorf("%s → %s: %q, want %q", c.from, c.to, got, c.want)
		}
	}
}

// TestCrossedLow: credits.low fires once, on the charge that goes below the threshold.
func TestCrossedLow(t *testing.T) {
	for _, c := range []struct {
		balance, charged, threshold credit.Amount
		want                        bool
	}{
		{9, 2, 10, true},   // 11 → 9
		{9, 1, 10, true},   // 10 → 9
		{10, 2, 10, false}, // 12 → 10: not below
		{7, 2, 10, false},  // 9 → 7: was below already
		{0, 50, 10, true},
		{5, 2, 0, false}, // off
	} {
		if got := crossedLow(c.balance, c.charged, c.threshold); got != c.want {
			t.Errorf("balance %s after %s, threshold %s: %v, want %v", c.balance, c.charged, c.threshold, got, c.want)
		}
	}
}
