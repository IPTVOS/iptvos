package db

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestMainAddressesMigration (migration 0222): Main's play address becomes
// the first row of its list in the form of Main's rows (http://name, lower
// case, no trailing slash), to be checked again (pending); an address with
// a port, or none, gives no row.
func TestMainAddressesMigration(t *testing.T) {
	base := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx, admin := testPool(t, PoolOptions{MaxConns: 2})
	for i, c := range []struct{ playURL, want string }{
		{"HTTPS://Panel.Example.Test/", "http://panel.example.test"},
		{"http://tv.example.test", "http://tv.example.test"},
		{"http://[2001:DB8::1]/", "http://[2001:db8::1]"},
		{"http://panel.example.test:8080", ""},
		{"https://[2001:db8::1]:8443", ""},
		{"", ""},
	} {
		name := "mig0222_" + strconv.Itoa(i) + "_" + strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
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
		if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0221_play_addresses_fixes.sql"), "migrations"); err != nil {
			t.Fatal(err)
		}
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO engine_servers (name, role, status, play_url) VALUES ('Main', 'main', 'active', $1)
			RETURNING id`, c.playURL).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0222_main_addresses.sql"), "migrations"); err != nil {
			t.Fatal(err)
		}
		var got, state string
		var tls, panel bool
		err = pool.QueryRow(ctx, `SELECT url, state, tls, panel FROM engine_play_addresses WHERE server_id = $1`, id).Scan(&got, &state, &tls, &panel)
		switch {
		case c.want == "" && errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			t.Errorf("%q: %v", c.playURL, err)
		case got != c.want || state != "pending" || !tls || panel:
			t.Errorf("%q: %s %s tls %v panel %v, want %s pending, tls on, panel off", c.playURL, got, state, tls, panel, c.want)
		}
		pool.Close()
	}
}
