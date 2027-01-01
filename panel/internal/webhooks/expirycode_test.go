package webhooks

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestExpiringCode: of an activation code the half of its time counts from
// its first use, and before that it has no end to tell of.
func TestExpiringCode(t *testing.T) {
	now := time.Now()
	w := expiryWatch{event: "line.expiring", days: 7}
	end, hours := now.Add(7*day-time.Hour), 7*24
	began := now.Add(-time.Hour)
	u := &store.User{Status: "active", CreatedAt: now.Add(-30 * day), ExpDate: &end, StartedAt: &began}
	if _, ok := w.due(u, now); ok {
		t.Error("told right after the first use")
	}
	began = now.Add(-10 * day)
	if left, ok := w.due(u, now); !ok || left != 7 {
		t.Errorf("a 17 days' code: %d days left, %v", left, ok)
	}
	u.StartedAt, u.StartHours = nil, &hours
	if _, ok := w.due(u, now); ok {
		t.Error("told of a code nobody has played")
	}
}
