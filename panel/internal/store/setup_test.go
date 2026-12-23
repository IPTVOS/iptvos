package store

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestSetupCountsPlayed: the checklist's test play is ticked once the
// statistics hold a sample with a viewer – not by samples without one.
func TestSetupCountsPlayed(t *testing.T) {
	dsn := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dsn, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`DELETE FROM stat_samples`)
	exec(`DELETE FROM stat_channels`)
	defer exec(`DELETE FROM stat_samples WHERE server = 'setup-test'`)
	played := func() bool {
		t.Helper()
		c, err := s.SetupCounts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return c.Played
	}
	if played() {
		t.Fatal("played without a sample")
	}
	exec(`INSERT INTO stat_samples (t, server, cpu, tx_kbps) VALUES (now(), 'setup-test', 3.5, 120)`) // the server runs, nobody watches
	if played() {
		t.Fatal("played by a sample without a viewer")
	}
	exec(`INSERT INTO stat_samples (t, server, viewers, lines) VALUES (now() - interval '5 minutes', 'setup-test', 1, 1)`)
	if !played() {
		t.Fatal("a sample with a viewer: not played")
	}
}

// TestAddBouquetToAllPackages: a new bouquet goes into every package, lines'
// and restream, once; the lines that exist keep their bouquets.
func TestAddBouquetToAllPackages(t *testing.T) {
	dsn := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dsn, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	id := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM packages WHERE name LIKE 'allpkg-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM restream_packages WHERE name LIKE 'allpkg-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM bouquets WHERE name LIKE 'allpkg-%'`)
	}()
	p1 := id(`INSERT INTO packages (name, duration_days) VALUES ('allpkg-a', 30) RETURNING id`)
	p2 := id(`INSERT INTO packages (name, duration_days) VALUES ('allpkg-b', 365) RETURNING id`)
	old := id(`INSERT INTO bouquets (name) VALUES ('allpkg-old') RETURNING id`)
	if _, err := pool.Exec(ctx, `INSERT INTO package_bouquets (package_id, bouquet_id) VALUES ($1, $2)`, p1, old); err != nil {
		t.Fatal(err)
	}
	before := id(`SELECT count(*) FROM packages`) + id(`SELECT count(*) FROM restream_packages`)
	name := "allpkg-new"
	b, err := s.SaveBouquet(ctx, 0, &name, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.AddBouquetToAllPackages(ctx, b.ID)
	if err != nil || n != before {
		t.Fatalf("added to %d packages, want %d: %v", n, before, err)
	}
	for _, p := range []int{p1, p2} {
		if id(`SELECT count(*) FROM package_bouquets WHERE package_id = $1 AND bouquet_id = $2`, p, b.ID) != 1 {
			t.Errorf("package %d has not got the new bouquet", p)
		}
	}
	if id(`SELECT count(*) FROM package_bouquets WHERE package_id = $1`, p1) != 2 {
		t.Error("the package lost the bouquet it had")
	}
	if n, err := s.AddBouquetToAllPackages(ctx, b.ID); err != nil || n != 0 {
		t.Errorf("a second time: %d added, %v", n, err)
	}
	c, err := s.SetupCounts(ctx)
	if err != nil || c.Bouquets < 2 || c.Packages < 2 {
		t.Errorf("the counts: %+v %v", c, err)
	}
}
