package admin

import (
	"fmt"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/plans"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestPlanLimitOfOldLines: an expired line that is extended and a disabled
// one that is switched on count towards the plan's line limit like a new one;
// a line that runs already is extended on a full plan too.
func TestPlanLimitOfOldLines(t *testing.T) {
	e := newLineEnv(t)
	res := e.account("planold", store.RoleReseller, 100)
	pkg := e.pkg("plan-old", 1, 1)
	svc := plans.New(e.st, e.set, nil)
	e.h.SetPlans(svc)
	up, err := e.st.SaveUnlimitedPlan(e.ctx, 0, store.UnlimitedPlan{Name: "P" + e.sfx, MaxLines: 2, MonthlyCredits: credit.Whole(1), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Start(e.ctx, res.ID, up.ID, false, nil); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := 0; i < 3; i++ {
		ids = append(ids, e.line(fmt.Sprintf("old%d", i), res, pkg, 1, 1))
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET exp_date = now() - interval '1 hour' WHERE id = ANY($1)`, ids); err != nil {
		t.Fatal(err)
	}
	off := e.line("off", res, pkg, 1, 5)
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET status = 'disabled' WHERE id = $1`, off); err != nil {
		t.Fatal(err)
	}
	extend := fmt.Sprintf(`{"package_id":%d}`, pkg)
	for i, want := range []int{200, 200, 409} {
		if c := e.call(e.h.extendLine, res, "POST", ids[i], extend, nil); c != want {
			t.Errorf("extend expired line %d on a plan for 2: %d, want %d", i+1, c, want)
		}
	}
	if c := e.call(e.h.updateLine, res, "PATCH", off, `{"status":"active"}`, nil); c != 409 {
		t.Errorf("switch a line on with the plan full: %d, want 409", c)
	}
	if c := e.call(e.h.extendLine, res, "POST", ids[0], extend, nil); c != 200 {
		t.Errorf("extend a running line with the plan full: %d", c)
	}
	if ap, err := e.st.PlanFor(e.ctx, res.ID); err != nil || ap.LinesActive != 2 {
		t.Errorf("active lines %+v, %v", ap, err)
	}
}
