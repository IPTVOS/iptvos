package store

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
)

func TestPlanFee(t *testing.T) {
	p := &UnlimitedPlan{MonthlyCredits: 100, IncludedSubs: 2, ExtraSubCredits: 15} // 10 and 1.5 credits
	for subs, want := range map[int]credit.Amount{0: 100, 2: 100, 3: 115, 5: 145} {
		if got := PlanFee(p, subs); got != want {
			t.Errorf("PlanFee(%d) = %s, want %s", subs, got, want)
		}
	}
}
