package db

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestMainServesViewersMigration (migration 0210, #188, undone by 0213 on
// the owner's correction of 19 Dec 2026): existing installs
// keep working. Main keeps serving viewers without an active load balancer,
// or while a channel's list, a timeshift pin or a VOD file names it; with
// load balancers and none of that, the switch goes off and the channels
// without a list move to the load balancers.
func TestMainServesViewersMigration(t *testing.T) {
	base := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx, admin := testPool(t, PoolOptions{MaxConns: 2})
	cases := []struct {
		name string
		prep func(t *testing.T, pool *pgxpool.Pool, mainID, lbID int64)
		lb   string // the load balancer's status ("": none)
		want bool
	}{
		{"one server", nil, "", true},
		{"a load balancer still pending", nil, "pending", true},
		{"a load balancer, Main unused", nil, "active", false},
		{"Main in a channel's list", func(t *testing.T, pool *pgxpool.Pool, mainID, _ int64) {
			exec(t, pool, `INSERT INTO streams (name, stream_slug, source_url) VALUES ('m', 'mig-m', 'http://example.com/1') `)
			exec(t, pool, `INSERT INTO engine_channels (stream_id) SELECT id FROM streams WHERE stream_slug = 'mig-m'`)
			exec(t, pool, `INSERT INTO engine_channel_servers (stream_id, server_id, position) SELECT id, $1, 0 FROM streams WHERE stream_slug = 'mig-m'`, mainID)
		}, "active", true},
		{"Main records a channel", func(t *testing.T, pool *pgxpool.Pool, mainID, _ int64) {
			exec(t, pool, `INSERT INTO streams (name, stream_slug, source_url) VALUES ('r', 'mig-r', 'http://example.com/2') `)
			exec(t, pool, `INSERT INTO engine_channels (stream_id, timeshift_server) SELECT id, $1 FROM streams WHERE stream_slug = 'mig-r'`, mainID)
		}, "active", true},
		{"a VOD file on Main", func(t *testing.T, pool *pgxpool.Pool, mainID, _ int64) {
			exec(t, pool, `INSERT INTO engine_vod_files (kind, home_lb, state) VALUES ('movie', $1, 'ready')`, mainID)
		}, "active", true},
		{"only a deleted VOD file on Main", func(t *testing.T, pool *pgxpool.Pool, mainID, _ int64) {
			exec(t, pool, `INSERT INTO engine_vod_files (kind, home_lb, state) VALUES ('movie', $1, 'deleted')`, mainID)
		}, "active", false},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			name := "mig0210_" + strconv.Itoa(i) + "_" + strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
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
			if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0209_storefront_periods.sql"), "migrations"); err != nil {
				t.Fatal(err)
			}
			var mainID, lbID int64
			if err := pool.QueryRow(ctx, `INSERT INTO engine_servers (name, role, status) VALUES ('Main', 'main', 'active') RETURNING id`).Scan(&mainID); err != nil {
				t.Fatal(err)
			}
			if c.lb != "" {
				if err := pool.QueryRow(ctx, `INSERT INTO engine_servers (name, role, status, play_url) VALUES ('lb', 'lb', $1, 'http://192.0.2.1') RETURNING id`,
					c.lb).Scan(&lbID); err != nil {
					t.Fatal(err)
				}
			}
			if c.prep != nil {
				c.prep(t, pool, mainID, lbID)
			}
			if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0210_main_serves_viewers.sql"), "migrations"); err != nil {
				t.Fatal(err)
			}
			var got, lbServes bool
			if err := pool.QueryRow(ctx, `SELECT serves_viewers FROM engine_servers WHERE id = $1`, mainID).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Fatalf("Main serves viewers: %v, want %v", got, c.want)
			}
			if lbID != 0 {
				if err := pool.QueryRow(ctx, `SELECT serves_viewers FROM engine_servers WHERE id = $1`, lbID).Scan(&lbServes); err != nil || !lbServes {
					t.Fatalf("the load balancer: %v %v", lbServes, err)
				}
			}
			// 0213 undoes it (#188 corrected): no switch, no pending switch-off
			exec(t, pool, `INSERT INTO settings (key, value) VALUES ('engine_main_off_on_enroll', '7') ON CONFLICT (key) DO UPDATE SET value = '7'`)
			if _, err := Migrate(ctx, pool); err != nil {
				t.Fatal(err)
			}
			var cols, keys int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'engine_servers' AND column_name = 'serves_viewers'`).Scan(&cols); err != nil || cols != 0 {
				t.Fatalf("serves_viewers after 0213: %d %v", cols, err)
			}
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM settings WHERE key = 'engine_main_off_on_enroll'`).Scan(&keys); err != nil || keys != 0 {
				t.Fatalf("the pending switch-off after 0213: %d %v", keys, err)
			}
		})
	}
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}
