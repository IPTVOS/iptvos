package vod

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestYearCategoriesNewYear: in a new year the categories of the ready-made
// year ranges go on with the new years: same category, same place, same
// bouquets; a name of its own stays.
func TestYearCategoriesNewYear(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	box, _ := secure.NewBox("test-secret-test-secret-test-secret")
	b, _ := i18n.Load("en")
	s := New(st, box, i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil))))
	name, kind, mode, smart := "New year test", "movie", "years", []string{}
	lib, err := st.SaveLibrary(ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, CatMode: &mode, CatSmart: &smart})
	if err != nil {
		t.Fatal(err)
	}
	var bouquet int
	if err := pool.QueryRow(ctx, `INSERT INTO bouquets (name) VALUES ('new-year-test') RETURNING id`).Scan(&bouquet); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM bouquets WHERE id = $1`, bouquet)
		_ = st.DeleteLibrary(ctx, lib.ID)
		_ = st.DeleteAutoCategoriesOf(ctx, lib.ID)
	}()
	sync := func(year int) map[string]store.AutoCategory {
		t.Helper()
		if _, err := s.syncLibrary(ctx, *lib, time.Date(year, 1, 1, 0, 5, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
		have, err := st.AutoCategoriesOf(ctx, lib.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(have) != 6 {
			t.Fatalf("%d: %d categories, want 6", year, len(have))
		}
		return have
	}
	key := func(from, to int) string {
		return AutoKey(store.AutoRule{Library: lib.ID, Type: "years", From: from, To: to})
	}
	old := sync(2026)
	newest, before := old[key(2026, 0)].ID, old[key(2021, 2025)].ID
	for _, id := range []int{newest, before} {
		if _, err := pool.Exec(ctx, `INSERT INTO bouquet_categories (bouquet_id, category_id) VALUES ($1, $2)`, bouquet, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE categories SET name = 'New year test: the last years', sort_order = 7 WHERE id = $1`, before); err != nil {
		t.Fatal(err)
	}
	for _, year := range []int{2027, 2029} { // the panel may have been off over a new year
		have := sync(year)
		if a, b := have[key(year, 0)], have[key(2021, year-1)]; a.ID != newest || b.ID != before || a.Rule.From != year || b.Rule.To != year-1 {
			t.Errorf("%d: categories %+v and %+v, want ids %d and %d", year, a, b, newest, before)
		}
		var names []string
		var n int
		if err := pool.QueryRow(ctx, `SELECT array_agg(c.name ORDER BY c.id), count(*) FROM categories c JOIN bouquet_categories bc ON bc.category_id = c.id
			WHERE bc.bouquet_id = $1`, bouquet).Scan(&names, &n); err != nil {
			t.Fatal(err)
		}
		if n != 2 || names[0] != time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).Format("2006") || names[1] != "New year test: the last years" {
			t.Errorf("%d: in the bouquet: %v", year, names)
		}
	}
}
