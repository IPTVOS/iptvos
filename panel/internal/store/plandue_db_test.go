package store

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestPlanDueDay: a plan started on the 31st is due on the last day of shorter
// months and on the 31st again; one of before the stored day keeps the day it
// is paid until, and one paid after a suspension starts anew.
func TestPlanDueDay(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := New(pool)
	name := "plandue" + strconv.FormatInt(time.Now().UnixNano(), 36)
	a, err := st.CreateAdmin(ctx, NewAdmin{Username: name, Email: name + "@example.com", PasswordHash: "x", Role: RoleReseller, Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM admins WHERE id = $1`, a.ID) }()
	if _, err := st.AdjustCredits(ctx, a.ID, Grant{Amount: credit.Whole(100)}); err != nil {
		t.Fatal(err)
	}
	p, err := st.SaveUnlimitedPlan(ctx, 0, UnlimitedPlan{Name: name, MaxLines: 5, MonthlyCredits: credit.Whole(1), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	at := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 12, 0, 0, 0, time.Local) }
	due := func() string {
		t.Helper()
		ap, err := st.PlanFor(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		return ap.PaidUntil.Format("2006-01-02")
	}
	renew := func(base *time.Time) string {
		t.Helper()
		ap, err := st.PlanFor(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if base == nil {
			base = &ap.PaidUntil
		}
		if _, err := st.RenewPlan(ctx, ap, *base, nil); err != nil {
			t.Fatal(err)
		}
		return due()
	}
	if err := st.StartPlan(ctx, a.ID, p.ID, true, at(2025, 12, 31), nil); err != nil {
		t.Fatal(err)
	}
	got := []string{due(), renew(nil), renew(nil), renew(nil)}
	for i, want := range []string{"2026-01-31", "2026-02-28", "2026-03-31", "2026-04-30"} {
		if got[i] != want {
			t.Errorf("payment %d: due %s, want %s", i+1, got[i], want)
		}
	}
	restart := at(2026, 6, 15)
	if d := renew(&restart); d != "2026-07-15" {
		t.Errorf("after a suspension: due %s", d)
	}
	if d := renew(nil); d != "2026-08-15" {
		t.Errorf("the month after: due %s", d)
	}
	if _, err := pool.Exec(ctx, `UPDATE account_plans SET anchor_day = NULL WHERE account_id = $1`, a.ID); err != nil {
		t.Fatal(err)
	}
	if d := renew(nil); d != "2026-09-15" {
		t.Errorf("a plan of before: due %s", d)
	}
}
