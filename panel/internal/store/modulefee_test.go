package store

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/jackc/pgx/v5"
)

// TestBookFees (docs/modules.md): a module's fees are booked together or not
// at all, the payee's row says "_in", the module's own write runs in the same
// transaction, and the ledger chain stays whole.
func TestBookFees(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	run := strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
	mk := func(name, role string, parent *int64) int64 {
		name += run
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO admins (username, email, password, role, parent_id, group_id) VALUES ($1, $1 || '@example.com', 'x', $2, $3,
			CASE WHEN $2::text = 'reseller' THEN (SELECT min(id) FROM reseller_groups) END) RETURNING id`, name, role, parent).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM admins WHERE id = $1`, id) })
		return id
	}
	res := mk("feetest-res", RoleReseller, nil)
	sub := mk("feetest-sub", RoleReseller, &res)
	for id, n := range map[int64]credit.Amount{res: 5, sub: 10} {
		if _, err := s.AdjustCredits(ctx, id, Grant{Amount: n}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.BookFees(ctx, []Fee{{From: sub, To: &res, Amount: 1, Reason: "plan_fee"}}, nil); err == nil {
		t.Fatal("a reason outside module_ passed")
	}
	ran := false
	// the sub pays the reseller 4, the reseller pays the operator 6: it has 5+4 = 9
	err = s.BookFees(ctx, []Fee{{From: sub, To: &res, Amount: 4, Reason: "module_apps_fee"}, {From: res, Amount: 6, Reason: "module_apps_fee"}},
		func(pgx.Tx) error { ran = true; return nil })
	if err != nil || !ran {
		t.Fatalf("fees: %v ran %v", err, ran)
	}
	bal := func(id int64) (n int) {
		_ = pool.QueryRow(ctx, `SELECT credits FROM admins WHERE id = $1`, id).Scan(&n)
		return
	}
	if bal(sub) != 6 || bal(res) != 3 {
		t.Fatalf("balances sub %d res %d", bal(sub), bal(res))
	}
	var in string
	if err := pool.QueryRow(ctx, `SELECT reason FROM credit_log WHERE account_id = $1 ORDER BY id DESC LIMIT 1 OFFSET 1`, res).Scan(&in); err != nil || in != "module_apps_fee_in" {
		t.Fatalf("payee row %q %v", in, err)
	}
	// the reseller cannot pay 6 again: nothing moves, the module's write is not made
	ran = false
	err = s.BookFees(ctx, []Fee{{From: sub, To: &res, Amount: 4, Reason: "module_apps_fee"}, {From: res, Amount: 8, Reason: "module_apps_fee"}},
		func(pgx.Tx) error { ran = true; return nil })
	if !errors.Is(err, ErrInsufficientCredits) || ran || bal(sub) != 6 || bal(res) != 3 {
		t.Fatalf("all or none: %v ran %v sub %d res %d", err, ran, bal(sub), bal(res))
	}
	// the module's own error rolls the charge back
	if err := s.BookFees(ctx, []Fee{{From: sub, Amount: 1, Reason: "module_apps_fee"}}, func(pgx.Tx) error { return errors.New("x") }); err == nil || bal(sub) != 6 {
		t.Fatal("the charge stayed without the module's write")
	}
	if c, err := s.CheckLedger(ctx); err != nil || !c.OK {
		t.Fatalf("ledger: %+v %v", c, err)
	}
}
