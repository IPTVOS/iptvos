package admin

import (
	"fmt"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestTrialDayLimitCounts: a test line that was deleted or became a paying
// line counts towards the limit per day; it no longer counts as running.
func TestTrialDayLimitCounts(t *testing.T) {
	e := newLineEnv(t)
	res := e.account("trialday", store.RoleReseller, 10)
	trial, paying := e.pkg("trialday", 1, 0), e.pkg("trialpay", 1, 1)
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET is_trial = true, duration_days = 1 WHERE id = $1`, trial); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE admins SET rights_override = jsonb_build_object('trials_per_day', 2, 'delete_lines', true) WHERE id = $1`, res.ID); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	create := func(n int) (int, errReply) {
		var out struct {
			errReply
			ID int64 `json:"id"`
		}
		c := e.call(e.h.createLine, res, "POST", 0, fmt.Sprintf(`{"username":"td%d%s","password":"secret12","package_id":%d}`, n, e.sfx, trial), &out)
		ids = append(ids, out.ID)
		return c, out.errReply
	}
	for n := 0; n < 2; n++ {
		if c, r := create(n); c != 201 {
			t.Fatalf("test line %d: %d %+v", n+1, c, r)
		}
	}
	if c := e.call(e.h.deleteLine, res, "DELETE", ids[0], "", nil); c >= 300 {
		t.Fatalf("delete: %d", c)
	}
	if c := e.call(e.h.extendLine, res, "POST", ids[1], fmt.Sprintf(`{"package_id":%d}`, paying), nil); c != 200 {
		t.Fatalf("convert: %d", c)
	}
	if created, active, err := e.st.TrialUsage(e.ctx, res.ID, e.h.dayStart()); err != nil || created != 2 || active != 0 {
		t.Errorf("created today %d, running %d, %v; want 2, 0", created, active, err)
	}
	if c, r := create(2); c != 409 || r.Error.Code != "error.trial_day_limit" {
		t.Errorf("a third test line: %d %+v", c, r)
	}
}
