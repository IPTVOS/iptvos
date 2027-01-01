package admin

import (
	"fmt"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestReportsCountFreeLines: lines created and extended on an unlimited plan
// or with a package at 0 credits are in the reseller reports like charged
// ones; the team's own work on a reseller's lines is not.
func TestReportsCountFreeLines(t *testing.T) {
	e := newLineEnv(t)
	paid, free, onPlan, owner := e.account("fpaid", store.RoleReseller, 100), e.account("ffree", store.RoleReseller, 0), e.account("fplan", store.RoleReseller, 100), e.account("fowner", "owner", 0)
	costs, nothing := e.pkg("f-costs", 1, 2), e.pkg("f-nothing", 1, 0)
	plan, err := e.st.SaveUnlimitedPlan(e.ctx, 0, store.UnlimitedPlan{Name: "f" + e.sfx, MaxLines: 10, MonthlyCredits: 1, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.st.EndPlan(e.ctx, onPlan.ID); _ = e.st.DeleteUnlimitedPlan(e.ctx, plan.ID) })
	if err := e.st.StartPlan(e.ctx, onPlan.ID, plan.ID, false, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		a   *store.Admin
		pkg int
	}{{paid, costs}, {free, nothing}, {onPlan, costs}} {
		var v lineView
		if code := e.call(e.h.createLine, c.a, "POST", 0, fmt.Sprintf(`{"username":"l%s","password":"demo-pass-1","package_id":%d}`, c.a.Username, c.pkg), &v); code != 201 {
			t.Fatalf("%s creates: %d", c.a.Username, code)
		}
		for _, by := range []*store.Admin{c.a, c.a, owner} {
			if code := e.call(e.h.extendLine, by, "POST", v.ID, fmt.Sprintf(`{"package_id":%d}`, c.pkg), nil); code != 200 {
				t.Fatalf("%s extends: %d", by.Username, code)
			}
		}
		rep, err := e.st.ResellerReports(e.ctx, []int64{c.a.ID}, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
		if err != nil || len(rep) != 1 || rep[0].LinesCreated != 1 || rep[0].LinesExtended != 2 {
			t.Errorf("%s: %+v %v; want 1 created, 2 extended", c.a.Username, rep, err)
		}
		months, err := e.st.CreditMonths(e.ctx, []int64{c.a.ID}, 2, "UTC")
		if err != nil || len(months) != 2 || months[1].Lines != 1 {
			t.Errorf("%s, by month: %+v %v", c.a.Username, months, err)
		}
	}
}
