package store

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
)

// TestUpgradeCredits: the pro-rated price of a package change (IPT-359 §6.2).
func TestUpgradeCredits(t *testing.T) {
	day := 24 * time.Hour
	// amounts in tenths of a credit (credit.Amount): 20 = 2 credits
	for _, c := range []struct {
		name       string
		oldCredits credit.Amount
		oldDays    int
		newCred    credit.Amount
		newDay     int
		left       time.Duration
		want       credit.Amount
	}{
		{"upgrade, half the time left", 20, 30, 60, 30, 15 * day, 20},
		{"upgrade, rounded up", 20, 30, 60, 30, 10 * day, 14},      // 4 × 10/30 = 1.33 → 1.4
		{"upgrade, a minute left", 20, 30, 60, 30, time.Minute, 1}, // never less than 0.1 credit
		{"upgrade, the whole period", 20, 30, 60, 30, 30 * day, 40},
		{"upgrade, just under the whole period", 20, 30, 60, 30, 30*day - time.Second, 40},
		{"downgrade", 60, 30, 20, 30, 15 * day, 0},
		{"same price", 30, 30, 30, 30, 15 * day, 0},
		{"expired line", 20, 30, 60, 30, -day, 0},
		{"no old package", 0, 0, 60, 30, 15 * day, 30},
		{"free new package", 20, 30, 0, 30, 15 * day, 0},
		// other lengths: the credits per day count (12/360 → 3/30 per day)
		{"yearly to a dearer monthly", 120, 360, 30, 30, 30 * day, 20}, // (0.1 − 0.0333) × 30 = 2
		{"monthly to the same rate yearly", 10, 30, 120, 360, 30 * day, 0},
		// decimal prices: 0.5 → 2.5 credits, 10 of 30 days left: 2 × 10/30 = 0.67 → 0.7
		{"decimal prices", 5, 30, 25, 30, 10 * day, 7},
		{"the smallest price, a third left", 0, 0, 1, 30, 10 * day, 1}, // 0.033 → 0.1
	} {
		if got := UpgradeCredits(c.oldCredits, c.oldDays, c.newCred, c.newDay, c.left); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
