package db

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestPlayAddressFixesMigration (migration 0221): Main loses the list
// entry 0217 gave it, the load balancers keep theirs; direct viewers past
// the proxies are off (K-252) for existing servers and by default.
func TestPlayAddressFixesMigration(t *testing.T) {
	base := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx, admin := testPool(t, PoolOptions{MaxConns: 2})
	name := "mig0221_" + strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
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
	if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0216_credits_tenths.sql"), "migrations"); err != nil {
		t.Fatal(err)
	}
	var mainID, lbID int64
	if err := pool.QueryRow(ctx, `INSERT INTO engine_servers (name, role, status, play_url) VALUES ('Main', 'main', 'active', 'https://panel.example.test')
		RETURNING id`).Scan(&mainID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO engine_servers (name, role, status, play_url) VALUES ('lb', 'lb', 'active', 'http://192.0.2.1')
		RETURNING id`).Scan(&lbID); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0220_line_play_scheme.sql"), "migrations"); err != nil {
		t.Fatal(err)
	}
	count := func(id int64) int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM engine_play_addresses WHERE server_id = $1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count(mainID) != 1 || count(lbID) != 1 {
		t.Fatalf("before 0221: main %d, lb %d", count(mainID), count(lbID))
	}
	if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0221_play_addresses_fixes.sql"), "migrations"); err != nil {
		t.Fatal(err)
	}
	if count(mainID) != 0 || count(lbID) != 1 {
		t.Fatalf("after 0221: main %d, lb %d", count(mainID), count(lbID))
	}
	var direct bool
	if err := pool.QueryRow(ctx, `SELECT proxy_direct FROM engine_servers WHERE id = $1`, lbID).Scan(&direct); err != nil || direct {
		t.Fatalf("existing server: direct %v %v", direct, err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO engine_servers (name, role, status) VALUES ('new', 'lb', 'pending') RETURNING proxy_direct`).Scan(&direct); err != nil || direct {
		t.Fatalf("new server: direct %v %v", direct, err)
	}
}
