package store

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestPackageLinesFollow: a package's lines follow its bouquets – one added is
// given to them, one removed is taken – while a line's own extra stays, a
// line without bouquets keeps seeing everything, a line left with none takes
// the package's, and another package's lines are not touched. A new bouquet
// put into all packages reaches their lines the same way.
func TestPackageLinesFollow(t *testing.T) {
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
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE username LIKE 'follow-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM packages WHERE name LIKE 'follow-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM restream_packages WHERE name LIKE 'follow-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM bouquets WHERE name LIKE 'follow-%'`)
	}()
	bq := func(name string) int {
		return id(`INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, "follow-"+name)
	}
	a, b, c, x := bq("a"), bq("b"), bq("c"), bq("x")
	pkg := id(`INSERT INTO packages (name, duration_days) VALUES ('follow-p', 30) RETURNING id`)
	other := id(`INSERT INTO packages (name, duration_days) VALUES ('follow-q', 30) RETURNING id`)
	set := func(p int, ids ...int) {
		t.Helper()
		if _, err := s.SavePackage(ctx, p, PackageInput{BouquetIDs: &ids}); err != nil {
			t.Fatal(err)
		}
	}
	set(pkg, a, b)
	set(other, a)
	line := func(name string, p int, ids ...int) int64 {
		t.Helper()
		u := int64(id(`INSERT INTO users (username, password, package_id) VALUES ($1, 'x', $2) RETURNING id`, "follow-"+name, p))
		if err := s.SetUserBouquets(ctx, u, ids); err != nil {
			t.Fatal(err)
		}
		return u
	}
	plain, extra, all, fewer, foreign := line("plain", pkg, a, b), line("extra", pkg, a, b, x), line("all", pkg), line("fewer", pkg, a), line("foreign", other, a)
	check := func(step string, u int64, want ...int) {
		t.Helper()
		m, err := s.UserBouquets(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got := m[u]
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: line %d has %v, want %v", step, u, got, want)
		}
	}

	set(pkg, a, b, c) // one added
	check("added", plain, a, b, c)
	check("added", extra, a, b, c, x)
	check("added", all)
	check("added", fewer, a, c)
	check("added", foreign, a)

	set(pkg, b, c) // one removed
	check("removed", plain, b, c)
	check("removed", extra, b, c, x)
	check("removed", all)
	check("removed", fewer, c)
	check("removed", foreign, a)

	set(pkg, b) // the only one a line had is removed: it takes the package's
	check("left with none", fewer, b)
	check("left with none", plain, b)
	check("left with none", extra, b, x)

	set(pkg, b) // nothing changed: nothing happens
	check("unchanged", extra, b, x)

	// a new bouquet into all packages: their lines get it, the line that sees everything does not
	name := "follow-new"
	nb, err := s.SaveBouquet(ctx, 0, &name, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddBouquetToAllPackages(ctx, nb.ID); err != nil {
		t.Fatal(err)
	}
	check("into all packages", plain, b, nb.ID)
	check("into all packages", foreign, a, nb.ID)
	check("into all packages", all)

	// the package without bouquets: its lines lose them (the package gives every channel)
	set(pkg)
	check("the package emptied", plain)
	check("the package emptied", extra, x)

	// a restream package's lines follow as well
	rp, err := s.SaveRestreamPackage(ctx, 0, RestreamPackage{Name: "follow-r", MaxConnections: 1, PriceCents: 500, Kind: "live", Enabled: true, BouquetIDs: []int{a}})
	if err != nil {
		t.Fatal(err)
	}
	ru := int64(id(`INSERT INTO users (username, password, kind, restream_package_id) VALUES ('follow-restream', 'x', 'restream', $1) RETURNING id`, rp.ID))
	if err := s.SetUserBouquets(ctx, ru, []int{a}); err != nil {
		t.Fatal(err)
	}
	rp.BouquetIDs = []int{a, c}
	if _, err := s.SaveRestreamPackage(ctx, rp.ID, *rp); err != nil {
		t.Fatal(err)
	}
	check("restream", ru, a, c)
}
