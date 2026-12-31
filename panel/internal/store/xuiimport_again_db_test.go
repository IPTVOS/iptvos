package store

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

func xuiTestStore(t *testing.T, source string) (*Store, context.Context) {
	t.Helper()
	dsn := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dsn, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, k := range []struct{ kind, table string }{{"stream", "streams"}, {"bouquet", "bouquets"}, {"library", "vod_libraries"}, {"category", "categories"}} {
			_, _ = pool.Exec(ctx, `DELETE FROM `+k.table+` WHERE id IN (SELECT local_id FROM xui_import_map WHERE source = $1 AND kind = $2)`, source, k.kind)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM xui_import_map WHERE source = $1`, source)
		_, _ = pool.Exec(ctx, `DELETE FROM xui_imports WHERE source = $1`, source)
	})
	return New(pool), ctx
}

// TestImportXUIChannelOrder: the channels of a category stand in XUI's order,
// not in the one their ids have in the backup.
func TestImportXUIChannelOrder(t *testing.T) {
	const source = "xui.one:order"
	s, ctx := xuiTestStore(t, source)
	src := func(n string) []string { return []string{"https://up.example.com/order/" + n + ".ts"} }
	res, err := s.ImportXUICatalog(ctx, XUICatalog{Source: source, Sections: []string{"live"},
		Categories: []XUICategory{{XUIID: 1, Name: "XUI Order", Type: "live"}},
		Channels: []XUIChannel{
			{XUIID: 920001, Name: "Order Third", Sources: src("3"), Categories: []int{1}, Order: 30},
			{XUIID: 920002, Name: "Order First", Sources: src("1"), Categories: []int{1}, Order: 10},
			{XUIID: 920003, Name: "Order Second", Sources: src("2"), Categories: []int{1}, Order: 20},
		}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts["live"]["kept_id"] != 3 {
		t.Fatalf("%+v", res.Counts)
	}
	var cat int
	if err := s.pool.QueryRow(ctx, `SELECT id FROM categories WHERE name = 'XUI Order'`).Scan(&cat); err != nil {
		t.Fatal(err)
	}
	list, err := s.CategoryChannels(ctx, cat)
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, c := range list {
		got = append(got, c.ID)
	}
	if !slices.Equal(got, []int64{920002, 920003, 920001}) {
		t.Fatalf("order %v", got)
	}
}
