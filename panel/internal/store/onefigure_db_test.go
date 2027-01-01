package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

func figuresDB(t *testing.T) (context.Context, *pgxpool.Pool, *Store) {
	t.Helper()
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return ctx, pool, New(pool)
}

// TestCreditsUsedEverywhere: the statistics, the reseller reports, the account
// tree and the margin calculator show one figure for the credits used, the
// fee of an unlimited plan included.
func TestCreditsUsedEverywhere(t *testing.T) {
	ctx, pool, st := figuresDB(t)
	a, err := st.CreateAdmin(ctx, NewAdmin{Username: "used-res", Email: "used@example.com", PasswordHash: "x", Role: RoleReseller, Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM admins WHERE id = $1`, a.ID) })
	today := func() int64 {
		t.Helper()
		days, err := st.BusinessDays(ctx, time.Now().UTC().Truncate(24*time.Hour), "UTC")
		if err != nil || len(days) != 1 {
			t.Fatalf("days %+v: %v", days, err)
		}
		return int64(days[0].Spent)
	}
	before := today()
	if _, err := st.AdjustCredits(ctx, a.ID, Grant{Amount: 1000}); err != nil {
		t.Fatal(err)
	}
	if err := st.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := changeCredits(ctx, tx, a.ID, -70, "line_create", "", nil, nil); err != nil {
			return err
		}
		_, err := changeCredits(ctx, tx, a.ID, -300, "plan_fee", "", nil, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	m, err := st.SellerMarginOf(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := st.ResellerReports(ctx, []int64{a.ID}, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil || len(rep) != 1 {
		t.Fatalf("report %+v: %v", rep, err)
	}
	if d := today() - before; d != 370 || m.Used30 != 370 || rep[0].CreditsUsed != 370 {
		t.Errorf("credits used: statistics %d, margin %d, report %d; want 370 everywhere", d, int64(m.Used30), int64(rep[0].CreditsUsed))
	}
}
