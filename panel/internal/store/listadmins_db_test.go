package store

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestListAdminsBrand: the account list works out the permission "brand" of
// every account in one walk down the tree, and gives what reseller_right
// (and so AdminByID) gives each account: its override, else its group's
// value, and never more than the accounts above.
func TestListAdminsBrand(t *testing.T) {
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
	cleanup := func() {
		for range 5 { // the leaves first: an account with accounts below it cannot go
			_, _ = pool.Exec(ctx, `DELETE FROM admins a WHERE a.username LIKE 'lab-%' AND NOT EXISTS (SELECT 1 FROM admins c WHERE c.parent_id = a.id)`)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM reseller_groups WHERE name LIKE 'lab %'`)
	}
	cleanup()
	defer cleanup()

	var withBrand, without int
	if err := pool.QueryRow(ctx, `INSERT INTO reseller_groups (name, rights) VALUES ('lab brand', '{"brand": true}') RETURNING id`).Scan(&withBrand); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO reseller_groups (name, rights) VALUES ('lab plain', '{"brand": false}') RETURNING id`).Scan(&without); err != nil {
		t.Fatal(err)
	}
	add := func(name string, parent *int64, group int, override string) int64 {
		t.Helper()
		a, err := s.CreateAdmin(ctx, NewAdmin{Username: name, Email: name + "@example.com", PasswordHash: "x", Role: RoleReseller, ParentID: parent, GroupID: &group})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if override != "" {
			if _, err := pool.Exec(ctx, `UPDATE admins SET rights_override = $2::jsonb WHERE id = $1`, a.ID, override); err != nil {
				t.Fatal(err)
			}
		}
		return a.ID
	}
	// top (brand) → mid (no brand by group, yes by override) → low (brand) → deep (brand, off by override)
	// top2 (no brand) → under2 (brand by group, but not above)
	top := add("lab-top", nil, withBrand, "")
	mid := add("lab-mid", &top, without, `{"brand": true}`)
	low := add("lab-low", &mid, withBrand, "")
	deep := add("lab-deep", &low, withBrand, `{"brand": false}`)
	top2 := add("lab-top2", nil, without, "")
	under2 := add("lab-under2", &top2, withBrand, "")
	want := map[int64]bool{top: true, mid: true, low: true, deep: false, top2: false, under2: false}

	check := func(root *int64, ids ...int64) {
		t.Helper()
		list, err := s.ListAdmins(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		got := map[int64]bool{}
		for _, a := range list {
			one, err := s.AdminByID(ctx, a.ID)
			if err != nil {
				t.Fatal(err)
			}
			if a.MayBrand() != one.MayBrand() {
				t.Errorf("%s: list %v, alone %v", a.Username, a.MayBrand(), one.MayBrand())
			}
			got[a.ID] = a.MayBrand()
		}
		for _, id := range ids {
			b, ok := got[id]
			if !ok {
				t.Errorf("account %d not listed", id)
			} else if b != want[id] {
				t.Errorf("account %d brand %v, want %v", id, b, want[id])
			}
		}
		if root != nil && len(list) != len(ids) {
			t.Errorf("below %d: %d accounts, want %d", *root, len(list), len(ids))
		}
	}
	check(nil, top, mid, low, deep, top2, under2)
	check(&top, mid, low, deep)
	check(&mid, low, deep)
	check(&top2, under2)
	check(&deep)
	// root without the permission: nothing below has it
	if _, err := pool.Exec(ctx, `UPDATE admins SET rights_override = '{"brand": false}' WHERE id = $1`, top); err != nil {
		t.Fatal(err)
	}
	want[top], want[mid], want[low] = false, false, false
	check(&top, mid, low, deep)
	check(nil, top, mid, low, deep, top2, under2)
}
