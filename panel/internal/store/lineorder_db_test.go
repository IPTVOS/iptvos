package store

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestLineOrderKept: the order a line gave its bouquets holds when it is
// saved, extended or gets another bouquet; the new one comes last.
func TestLineOrderKept(t *testing.T) {
	dsn := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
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
	var b [4]int
	for i, n := range []string{"Line Order A", "Line Order B", "Line Order C", "Line Order D"} {
		if err := pool.QueryRow(ctx, `INSERT INTO bouquets (name, sort_order) VALUES ($1, $2) RETURNING id`, n, 9000+i).Scan(&b[i]); err != nil {
			t.Fatal(err)
		}
	}
	var line int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password) VALUES ('line-order-test', 'x') RETURNING id`).Scan(&line); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, line)
		_, _ = pool.Exec(ctx, `DELETE FROM bouquets WHERE id = ANY($1)`, b[:])
	}()
	set := func(what string, ids, want []int, own bool) {
		t.Helper()
		if err := s.SetUserBouquets(ctx, line, ids); err != nil {
			t.Fatal(err)
		}
		got, err := s.LineBouquetOrder(ctx, line)
		if err != nil {
			t.Fatal(err)
		}
		is, err := s.LineHasOwnOrder(ctx, line)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) || is != own {
			t.Errorf("%s: %v (own %v), want %v (own %v)", what, got, is, want, own)
		}
	}
	set("without an own order", []int{b[2], b[0], b[1]}, []int{b[0], b[1], b[2]}, false)
	if err := s.SetLineBouquetOrder(ctx, line, []int{b[2], b[0], b[1]}); err != nil {
		t.Fatal(err)
	}
	set("saved again", []int{b[0], b[1], b[2]}, []int{b[2], b[0], b[1]}, true)
	set("one more", []int{b[0], b[1], b[2], b[3]}, []int{b[2], b[0], b[1], b[3]}, true)
	set("one less", []int{b[1], b[2]}, []int{b[2], b[1]}, true)
	set("none", nil, []int{}, false)
}
