package db

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"testing"
	"testing/fstest"
	"time"
)

// migrationsUpTo is the embedded migrations up to and including last.
func migrationsUpTo(t *testing.T, last string) fs.FS {
	t.Helper()
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	out := fstest.MapFS{}
	for _, e := range entries {
		if e.Name() > last {
			continue
		}
		b, err := fs.ReadFile(migrationsFS, "migrations/"+e.Name())
		if err != nil {
			t.Fatal(err)
		}
		out["migrations/"+e.Name()] = &fstest.MapFile{Data: b}
	}
	return out
}

// TestResellerTiersBecomeGroups (migrations 0205 and 0206, K-243 … K-247): the three
// tiers of a panel before it become one role in three groups, the tree
// keeps its shape, the test line rules of an account become overrides of its
// permissions, a sub-reseller allowed its own brand keeps it, the brand and
// API switches become overrides (0206), and afterwards
// the database refuses cycles and team accounts below others. In a database
// of its own (the migrations stop before 0205 first).
func TestResellerTiersBecomeGroups(t *testing.T) {
	base := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx, admin := testPool(t, PoolOptions{MaxConns: 2})
	name := "mig0205_" + strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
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
	if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0203_server_order.sql"), "migrations"); err != nil {
		t.Fatal(err)
	}

	var super, res, sub, staff int64
	q := func(dst any, sql string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	q(&staff, `INSERT INTO admins (username, email, password, role) VALUES ('mig-team', 'mig-team@example.com', 'x', 'admin') RETURNING id`)
	q(&super, `INSERT INTO admins (username, email, password, role) VALUES ('mig-super', 'mig-super@example.com', 'x', 'super_reseller') RETURNING id`)
	q(&res, `INSERT INTO admins (username, email, password, role, parent_id) VALUES ('mig-res', 'mig-res@example.com', 'x', 'reseller', $1) RETURNING id`, super)
	q(&sub, `INSERT INTO admins (username, email, password, role, parent_id, brand_allowed) VALUES ('mig-sub', 'mig-sub@example.com', 'x', 'subreseller', $1, true) RETURNING id`, res)
	if _, err := pool.Exec(ctx, `INSERT INTO account_trials (admin_id, enabled, per_day, max_active) VALUES ($1, false, NULL, NULL), ($2, true, 3, 7)`, res, sub); err != nil {
		t.Fatal(err)
	}

	if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0205_reseller_groups.sql"), "migrations"); err != nil {
		t.Fatal(err)
	}

	type row struct {
		role, group string
		parent      *int64
		override    map[string]any
	}
	get := func(id int64) row {
		t.Helper()
		var r row
		var o []byte
		if err := pool.QueryRow(ctx, `SELECT a.role, COALESCE(g.name, ''), a.parent_id, a.rights_override
			FROM admins a LEFT JOIN reseller_groups g ON g.id = a.group_id WHERE a.id = $1`, id).Scan(&r.role, &r.group, &r.parent, &o); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(o, &r.override); err != nil {
			t.Fatal(err)
		}
		return r
	}
	for id, want := range map[int64]row{
		staff: {role: "admin", override: map[string]any{}},
		super: {role: "reseller", group: "Master Reseller", override: map[string]any{}},
		res:   {role: "reseller", group: "Reseller", parent: &super, override: map[string]any{"trials_per_day": float64(0)}},
		sub: {role: "reseller", group: "Subreseller", parent: &res,
			override: map[string]any{"brand": true, "trials_per_day": float64(3), "trials_max_active": float64(7)}},
	} {
		if got := get(id); !reflect.DeepEqual(got, want) {
			t.Errorf("account %d: %+v, want %+v", id, got, want)
		}
	}
	// the presets: who creates in which group
	var subGroups map[string]string
	q(&subGroups, `SELECT jsonb_object_agg(g.name, COALESCE((SELECT s.name FROM reseller_groups s WHERE s.id = (g.rights->'sub_groups'->>0)::int), ''))
		FROM reseller_groups g`)
	if want := map[string]string{"Master Reseller": "Reseller", "Reseller": "Subreseller", "Subreseller": ""}; !reflect.DeepEqual(subGroups, want) {
		t.Errorf("sub_groups %v", subGroups)
	}
	var gone bool
	q(&gone, `SELECT to_regclass('account_trials') IS NULL`)
	if !gone {
		t.Error("account_trials is still there")
	}
	// the right "brand" in SQL: the sub-reseller's override, but not above a parent without it
	var brand bool
	q(&brand, `SELECT reseller_right($1, 'brand')`, sub)
	if !brand {
		t.Error("the sub-reseller lost its brand")
	}

	// 0206: the switches become overrides (res had no brand of its own and the API off)
	if _, err := pool.Exec(ctx, `UPDATE admins SET api_allowed = false WHERE id = $1`, res); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0206_reseller_switches_gone.sql"), "migrations"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]map[string]any{
		super: {},
		res:   {"trials_per_day": float64(0), "brand": false, "api": false},
		sub:   {"brand": true, "trials_per_day": float64(3), "trials_max_active": float64(7)},
	} {
		if got := get(id).override; !reflect.DeepEqual(got, want) {
			t.Errorf("0206: account %d overrides %v, want %v", id, got, want)
		}
	}
	var cols int
	q(&cols, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'admins' AND column_name IN ('brand_allowed', 'api_allowed')`)
	if cols != 0 {
		t.Error("the switch columns are still there")
	}
	q(&brand, `SELECT reseller_right($1, 'brand')`, sub)
	if brand {
		t.Error("the sub-reseller brands itself below an account without the permission")
	}

	// the tree: a cycle, a team account below a reseller, a reseller below the team, a reseller without a group
	for _, bad := range []string{
		`UPDATE admins SET parent_id = ` + strconv.FormatInt(sub, 10) + ` WHERE id = ` + strconv.FormatInt(super, 10),
		`UPDATE admins SET parent_id = ` + strconv.FormatInt(super, 10) + ` WHERE id = ` + strconv.FormatInt(super, 10),
		`UPDATE admins SET parent_id = ` + strconv.FormatInt(super, 10) + ` WHERE id = ` + strconv.FormatInt(staff, 10),
		`UPDATE admins SET parent_id = ` + strconv.FormatInt(staff, 10) + ` WHERE id = ` + strconv.FormatInt(sub, 10),
		`UPDATE admins SET group_id = NULL WHERE id = ` + strconv.FormatInt(sub, 10),
		`UPDATE admins SET role = 'admin', group_id = NULL WHERE id = ` + strconv.FormatInt(res, 10),
		`UPDATE admins SET role = 'super_reseller' WHERE id = ` + strconv.FormatInt(super, 10),
	} {
		if _, err := pool.Exec(ctx, bad); err == nil {
			t.Errorf("accepted: %s", bad)
		}
	}
	// any depth: a fourth and fifth level
	var l4, l5 int64
	q(&l4, `INSERT INTO admins (username, email, password, role, parent_id, group_id)
		VALUES ('mig-l4', 'mig-l4@example.com', 'x', 'reseller', $1, (SELECT id FROM reseller_groups WHERE name = 'Subreseller')) RETURNING id`, sub)
	q(&l5, `INSERT INTO admins (username, email, password, role, parent_id, group_id)
		VALUES ('mig-l5', 'mig-l5@example.com', 'x', 'reseller', $1, (SELECT id FROM reseller_groups WHERE name = 'Subreseller')) RETURNING id`, l4)
	// moving a branch elsewhere in the tree is fine, below itself is not
	if _, err := pool.Exec(ctx, `UPDATE admins SET parent_id = $1 WHERE id = $2`, super, l4); err != nil {
		t.Errorf("move: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE admins SET parent_id = $1 WHERE id = $2`, l5, l4); err == nil {
		t.Error("a cycle through the moved branch was accepted")
	}
}
