package db

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestCreditsTenthsMigration (migration 0216, the owner's decision of 19 Dec
// 2026: credits with one decimal place): every credit amount becomes tenths
// (×10), the ledger's hash chain stays valid for the old rows without being
// re-chained, a new booking of 2.5 credits chains after them, a reseller
// price of 0 becomes the smallest price and the new limits hold. A chain that
// was broken before stays broken at the same row (the migration does not
// mend or hide it).
func TestCreditsTenthsMigration(t *testing.T) {
	base := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx, admin := testPool(t, PoolOptions{MaxConns: 2})
	for _, broken := range []bool{false, true} {
		t.Run("broken="+strconv.FormatBool(broken), func(t *testing.T) {
			name := "mig0216_" + strconv.FormatBool(broken) + "_" + strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
			if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`) })
			u, err := url.Parse(base)
			if err != nil {
				t.Fatal(err)
			}
			u.Path = "/" + name
			pool, err := Connect(ctx, PoolOptions{URL: u.String(), MaxConns: 2})
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0215_lb_host_key_first_use.sql"), "migrations"); err != nil {
				t.Fatal(err)
			}
			// whole credits as before: an account with 7 (10 granted, 3 spent),
			// a package of 3, a price of 0 and one of 2, a pack, a plan, an order
			var acc, pkg int64
			if err := pool.QueryRow(ctx, `INSERT INTO admins (username, email, password, role, group_id, credits_low_at)
				VALUES ('mig-res', 'mig-res@example.com', 'x', 'reseller', (SELECT id FROM reseller_groups ORDER BY id LIMIT 1), 4) RETURNING id`).Scan(&acc); err != nil {
				t.Fatal(err)
			}
			if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, credits) VALUES ('Month', 30, 3) RETURNING id`).Scan(&pkg); err != nil {
				t.Fatal(err)
			}
			var pkg2 int64
			if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, credits) VALUES ('Year', 365, 20) RETURNING id`).Scan(&pkg2); err != nil {
				t.Fatal(err)
			}
			exec(t, pool, `INSERT INTO reseller_prices (account_id, package_id, credits) VALUES ($1, $2, 0), ($1, $3, 2)`, acc, pkg, pkg2)
			exec(t, pool, `INSERT INTO credit_packs (name, credits, price_cents) VALUES ('Pack', 50, 4000)`)
			exec(t, pool, `INSERT INTO unlimited_plans (name, max_lines, included_subs, extra_sub_credits, monthly_credits) VALUES ('P', 10, 1, 5, 100)`)
			book := func(tx, delta, balance int, reason string) {
				t.Helper()
				exec(t, pool, `UPDATE admins SET credits = credits + $2 WHERE id = $1`, acc, delta)
				exec(t, pool, `INSERT INTO credit_log (tx_id, account_id, account_name, delta, balance, reason) VALUES ($1, $2, 'mig-res', $3, $4, $5)`, tx, acc, delta, balance, reason)
				exec(t, pool, `INSERT INTO credit_log (tx_id, system, delta, balance, reason) VALUES ($1, 'issue', $2, 0, $3)`, tx, -delta, reason)
			}
			book(1, 10, 10, "topup")
			book(2, -3, 7, "line_create")
			if broken { // a row changed behind the ledger's back (the triggers off, as an attacker with the database would)
				exec(t, pool, `ALTER TABLE credit_log DISABLE TRIGGER credit_log_no_update`)
				exec(t, pool, `UPDATE credit_log SET note = 'changed' WHERE id = (SELECT min(id) FROM credit_log)`)
				exec(t, pool, `ALTER TABLE credit_log ENABLE TRIGGER credit_log_no_update`)
			}
			var before *int64
			if err := pool.QueryRow(ctx, `SELECT credit_ledger_verify()`).Scan(&before); err != nil {
				t.Fatal(err)
			}
			if (before != nil) != broken {
				t.Fatalf("chain before: %v", before)
			}
			var hashes []string
			rows, err := pool.Query(ctx, `SELECT hash FROM credit_log ORDER BY id`)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var h string
				_ = rows.Scan(&h)
				hashes = append(hashes, h)
			}
			rows.Close()

			if _, err := Migrate(ctx, pool); err != nil {
				t.Fatal(err)
			}
			var after *int64
			if err := pool.QueryRow(ctx, `SELECT credit_ledger_verify()`).Scan(&after); err != nil {
				t.Fatal(err)
			}
			if (before == nil) != (after == nil) || before != nil && *before != *after {
				t.Fatalf("chain: %v before, %v after", before, after)
			}
			// the rows were not re-chained: the same hashes
			i := 0
			rows, err = pool.Query(ctx, `SELECT hash FROM credit_log ORDER BY id`)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var h string
				_ = rows.Scan(&h)
				if i >= len(hashes) || h != hashes[i] {
					t.Fatalf("row %d re-chained", i)
				}
				i++
			}
			rows.Close()
			// everything ×10
			var credits, lowAt, pc, pkc, ppr, pk2, mon, extra int64
			if err := pool.QueryRow(ctx, `SELECT a.credits, a.credits_low_at, (SELECT credits FROM packages WHERE id = $2),
				(SELECT credits FROM credit_packs LIMIT 1), (SELECT credits FROM reseller_prices WHERE package_id = $2),
				(SELECT credits FROM reseller_prices WHERE package_id = $3), (SELECT monthly_credits FROM unlimited_plans LIMIT 1),
				(SELECT extra_sub_credits FROM unlimited_plans LIMIT 1) FROM admins a WHERE a.id = $1`, acc, pkg, pkg2).Scan(
				&credits, &lowAt, &pc, &pkc, &ppr, &pk2, &mon, &extra); err != nil {
				t.Fatal(err)
			}
			if credits != 70 || lowAt != 40 || pc != 30 || pkc != 500 || ppr != 1 || pk2 != 20 || mon != 1000 || extra != 50 {
				t.Fatalf("tenths: credits %d low %d package %d pack %d price 0→%d price %d plan %d/%d", credits, lowAt, pc, pkc, ppr, pk2, mon, extra)
			}
			var sum, mismatch int64
			if err := pool.QueryRow(ctx, `SELECT COALESCE(sum(delta), 0), (SELECT count(*) FROM admins a WHERE a.credits <>
				COALESCE((SELECT sum(delta) FROM credit_log WHERE account_id = a.id), 0)) FROM credit_log`).Scan(&sum, &mismatch); err != nil || sum != 0 || mismatch != 0 {
				t.Fatalf("double entry: sum %d, accounts off %d, %v", sum, mismatch, err)
			}
			// a new booking of 2.5 credits chains after the old rows
			exec(t, pool, `UPDATE admins SET credits = credits - 25 WHERE id = $1`, acc)
			exec(t, pool, `INSERT INTO credit_log (tx_id, account_id, account_name, delta, balance, reason) VALUES (3, $1, 'mig-res', -25, 45, 'line_create')`, acc)
			exec(t, pool, `INSERT INTO credit_log (tx_id, system, delta, balance, reason) VALUES (3, 'consumption', 25, 0, 'line_create')`)
			var again *int64
			if err := pool.QueryRow(ctx, `SELECT credit_ledger_verify()`).Scan(&again); err != nil {
				t.Fatal(err)
			}
			if (again == nil) != !broken {
				t.Fatalf("chain after a new booking: %v", again)
			}
			// the new limits: a price below 0.1 is refused, 0.1 is fine
			if _, err := pool.Exec(ctx, `UPDATE reseller_prices SET credits = 0 WHERE package_id = $1`, pkg); err == nil {
				t.Fatal("a price of 0 was taken")
			}
			if _, err := pool.Exec(ctx, `UPDATE admins SET credits = -1 WHERE id = $1`, acc); err == nil {
				t.Fatal("a negative balance was taken")
			}
		})
	}
}
