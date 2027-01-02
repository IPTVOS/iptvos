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

// TestBusinessDays: the daily bars are the raw rows by the panel's calendar day.
func TestBusinessDays(t *testing.T) {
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
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM users WHERE username LIKE 'bizday-%'`) }
	clean()
	defer clean()
	loc, _ := time.LoadLocation("Europe/Berlin")
	now := time.Now().In(loc)
	day := time.Date(now.Year(), now.Month(), now.Day()-3, 0, 0, 0, 0, loc)
	// a quarter past midnight in Berlin: the day before in UTC
	if _, err := pool.Exec(ctx, `INSERT INTO users (username, password, created_at) SELECT 'bizday-' || g, 'x', $1 FROM generate_series(1, 3) g`, day.Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// credits go through the ledger, so they are booked today
	st := New(pool)
	res, err := st.CreateAdmin(ctx, NewAdmin{Username: "bizday-res", Email: "bizday@example.com", PasswordHash: "x", Role: RoleReseller, Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM admins WHERE id = $1`, res.ID) }()
	if _, err := st.AdjustCredits(ctx, res.ID, Grant{Amount: 100}); err != nil {
		t.Fatal(err)
	}
	for i, n := range []credit.Amount{20, 5} {
		if _, err := st.CreateUser(ctx, NewUser{Username: "bizday-paid" + strconv.Itoa(i), PasswordHash: "x", Status: "active", MaxConnections: 1, OwnerID: &res.ID},
			&LineCharge{AccountID: res.ID, Credits: n, Reason: "line_create"}); err != nil {
			t.Fatal(err)
		}
	}
	since := day.AddDate(0, 0, -6)
	list, err := st.BusinessDays(ctx, since, "Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 10 || list[0].Day != since.Format("2006-01-02") || list[9].Day != now.Format("2006-01-02") {
		t.Fatalf("days: %+v", list)
	}
	for _, d := range list {
		var lines int
		var spent int64
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM users WHERE to_char(created_at AT TIME ZONE 'Europe/Berlin', 'YYYY-MM-DD') = $1),
			(SELECT COALESCE(-sum(delta), 0)::bigint FROM credit_log WHERE account_id IS NOT NULL AND (reason LIKE 'line\_%' OR reason IN ('plan_fee', 'sub_fee')) AND to_char(created_at AT TIME ZONE 'Europe/Berlin', 'YYYY-MM-DD') = $1)`, d.Day).Scan(&lines, &spent); err != nil {
			t.Fatal(err)
		}
		if d.Lines != lines || int64(d.Spent) != spent {
			t.Errorf("%s: %d lines, %d credits; the rows say %d and %d", d.Day, d.Lines, int64(d.Spent), lines, spent)
		}
		if d.Day == day.Format("2006-01-02") && d.Lines < 3 {
			t.Errorf("%+v", d)
		}
		if d.Day == now.Format("2006-01-02") && (d.Lines < 2 || d.Spent < 25) {
			t.Errorf("today: %+v", d)
		}
	}
}
