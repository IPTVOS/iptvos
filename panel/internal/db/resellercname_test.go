package db

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestResellerCNAMEOnlyMigration (migration 0223): a reseller's own play
// domain becomes the operator's row for the same reseller (kept, still
// working); the play_domains right leaves the groups and the overrides,
// the other rights stay.
func TestResellerCNAMEOnlyMigration(t *testing.T) {
	base := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx, admin := testPool(t, PoolOptions{MaxConns: 2})
	name := "mig0223_" + strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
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
	if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0222_main_addresses.sql"), "migrations"); err != nil {
		t.Fatal(err)
	}
	var res, lb, group int64
	if err := pool.QueryRow(ctx, `INSERT INTO reseller_groups (name, rights) VALUES ('Mig', '{"brand": true, "play_domains": true}')
		RETURNING id`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO admins (username, email, password, role, group_id, rights_override)
		VALUES ('mig-res', 'mig-res@example.com', 'x', 'reseller', $1, '{"api": true, "play_domains": false}') RETURNING id`, group).Scan(&res); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO engine_servers (name, role, status, play_url) VALUES ('LB', 'lb', 'active', 'http://192.0.2.1')
		RETURNING id`).Scan(&lb); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `INSERT INTO engine_play_addresses (server_id, position, url, reseller_id, added_by, state)
		VALUES ($1, 2, 'https://own.example.test', $2, 'reseller', 'ok')`, lb, res)
	exec(t, pool, `INSERT INTO engine_play_domain_log (account_id) VALUES ($1)`, res)
	if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0223_reseller_cname_only.sql"), "migrations"); err != nil {
		t.Fatal(err)
	}
	var owner int64
	var state string
	if err := pool.QueryRow(ctx, `SELECT reseller_id, state FROM engine_play_addresses WHERE url = 'https://own.example.test'`).Scan(&owner, &state); err != nil ||
		owner != res || state != "ok" {
		t.Fatalf("the reseller's row: %d %s %v", owner, state, err)
	}
	var col, tbl bool
	if err := pool.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'engine_play_addresses' AND column_name = 'added_by'),
		to_regclass('engine_play_domain_log') IS NOT NULL`).Scan(&col, &tbl); err != nil || col || tbl {
		t.Fatalf("added_by %v, the log %v (%v)", col, tbl, err)
	}
	var rights, override string
	if err := pool.QueryRow(ctx, `SELECT g.rights::text, a.rights_override::text FROM admins a JOIN reseller_groups g ON g.id = a.group_id
		WHERE a.id = $1`, res).Scan(&rights, &override); err != nil {
		t.Fatal(err)
	}
	if rights != `{"brand": true}` || override != `{"api": true}` {
		t.Fatalf("rights %s, override %s", rights, override)
	}
}
