package db

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"
)

// TestShopOfferMigrates (migrations 0207 … 0209, #177/#178): the shop's
// restream discounts go to every restream package, a reseller's own prices
// become the price of the package's own term, and the shop's trial package
// goes to every storefront of the operator without trials of its own (a
// reseller's and one with its own trials keep theirs).
func TestShopOfferMigrates(t *testing.T) {
	base := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx, admin := testPool(t, PoolOptions{MaxConns: 2})
	name := "mig0207_" + strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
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
	if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0206_reseller_switches_gone.sql"), "migrations"); err != nil {
		t.Fatal(err)
	}
	q := func(dst any, sql string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var month, year, week, trial, rs, res int64
	q(&month, `INSERT INTO packages (name, duration_days, max_connections, credits) VALUES ('Month', 30, 1, 1) RETURNING id`)
	q(&year, `INSERT INTO packages (name, duration_days, max_connections, credits) VALUES ('Year', 365, 1, 10) RETURNING id`)
	q(&week, `INSERT INTO packages (name, duration_days, max_connections, credits) VALUES ('Week', 7, 1, 1) RETURNING id`)
	q(&trial, `INSERT INTO packages (name, duration_days, max_connections, credits, is_trial) VALUES ('Trial', 1, 1, 0, true) RETURNING id`)
	q(&rs, `INSERT INTO restream_packages (name, max_connections, price_cents) VALUES ('Restream 50', 50, 5000) RETURNING id`)
	q(&res, `INSERT INTO admins (username, email, password, role, group_id) VALUES ('mig-res', 'mig-res@example.com', 'x', 'reseller', (SELECT min(id) FROM reseller_groups)) RETURNING id`)
	exec(`UPDATE billing_config SET restream_discounts = '{"3": 10, "6": 15}', trial_package_id = $1 WHERE id = 1`, trial)
	prices, _ := json.Marshal(map[string]map[string]int{strconv.FormatInt(month, 10): {"EUR": 1200}, strconv.FormatInt(year, 10): {"EUR": 9900, "USD": 11000},
		strconv.FormatInt(week, 10): {"EUR": 400}})
	var opA, opB, resF int64
	q(&opA, `INSERT INTO storefronts (slug, name) VALUES ('mig-a', 'A') RETURNING id`)
	q(&opB, `INSERT INTO storefronts (slug, name, trial_package_ids) VALUES ('mig-b', 'B', $1) RETURNING id`, []int64{month})
	q(&resF, `INSERT INTO storefronts (slug, name, owner_id, prices) VALUES ('mig-r', 'R', $1, $2) RETURNING id`, res, prices)

	if _, err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var disc map[string]int
	q(&disc, `SELECT period_discounts FROM restream_packages WHERE id = $1`, rs)
	if !reflect.DeepEqual(disc, map[string]int{"3": 10, "6": 15}) {
		t.Errorf("restream discounts: %v", disc)
	}
	var periods map[string]map[string]map[string]map[string]int
	q(&periods, `SELECT periods FROM storefronts WHERE id = $1`, resF)
	want := map[string]map[string]map[string]int{
		strconv.FormatInt(month, 10): {"1": {"EUR": 1200}},
		strconv.FormatInt(year, 10):  {"12": {"EUR": 9900, "USD": 11000}},
		strconv.FormatInt(week, 10):  {"0": {"EUR": 400}},
	}
	if !reflect.DeepEqual(periods["line"], want) {
		t.Errorf("reseller prices as periods: %v", periods)
	}
	var ids []int64
	q(&ids, `SELECT trial_package_ids FROM storefronts WHERE id = $1`, opA)
	if !reflect.DeepEqual(ids, []int64{trial}) {
		t.Errorf("operator storefront without trials: %v", ids)
	}
	q(&ids, `SELECT trial_package_ids FROM storefronts WHERE id = $1`, opB)
	if !reflect.DeepEqual(ids, []int64{month}) {
		t.Errorf("own trials kept: %v", ids)
	}
	q(&ids, `SELECT trial_package_ids FROM storefronts WHERE id = $1`, resF)
	if len(ids) != 0 {
		t.Errorf("a reseller's storefront takes no trial of the operator: %v", ids)
	}
	var live int
	q(&live, `SELECT count(*) FROM billing_config, jsonb_each(fx_live->'currencies') e WHERE (e.value->>'live')::boolean`)
	if live != 6 {
		t.Errorf("%d automatic currencies, want the 6 beside EUR (0228: automatic by default)", live)
	}
	for _, col := range []string{"restream_discounts", "trial_package_id"} {
		var n int
		q(&n, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'billing_config' AND column_name = $1`, col)
		if n != 0 {
			t.Errorf("billing_config.%s still there", col)
		}
	}
}
