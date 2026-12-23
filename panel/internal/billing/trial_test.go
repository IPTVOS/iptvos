package billing

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestTrialRuntime(t *testing.T) {
	three := 3
	if got := trialRuntime(&store.Package{DurationDays: 1, TrialHours: &three}); got != 3*time.Hour {
		t.Errorf("a 3-hour trial package: %v", got)
	}
	if got := trialRuntime(&store.Package{DurationDays: 2}); got != 48*time.Hour {
		t.Errorf("no hours: the days, %v", got)
	}
}
