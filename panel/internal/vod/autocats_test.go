package vod

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestAutoCategories: a library gets its smart rows and genre categories, in
// its bouquets; switching to years swaps them; deleting the library drops
// them. Runs against a throwaway database (IPTVOS_TEST_DATABASE_URL).
func TestAutoCategories(t *testing.T) {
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
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	name, kind, lang, prefix := "Autocat test", "movie", "en-US", "EN"
	lib, err := st.SaveLibrary(ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Language: &lang, Prefix: &prefix})
	if err != nil {
		t.Fatal(err)
	}
	nodeName, api, sec := "lb-autocat", "http://127.0.0.1:1", box.Seal("s")
	n, _ := st.CreateNode(ctx, store.NodeInput{Name: &nodeName, APIURL: &api, SecretEnc: &sec})
	root, err := st.AddRoot(ctx, lib.ID, n.ID, "m")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM nodes WHERE id = $1`, n.ID) }()
	var bouquet int
	if err := pool.QueryRow(ctx, `INSERT INTO bouquets (name) VALUES ('autocat-test') RETURNING id`).Scan(&bouquet); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM bouquets WHERE id = $1`, bouquet) }()
	exec(`INSERT INTO bouquet_libraries (bouquet_id, library_id) VALUES ($1, $2)`, bouquet, lib.ID)
	// two titles with files: an action thriller and a comedy
	for i, g := range []struct {
		names []string
		ids   []int
	}{{[]string{"Action", "Thriller"}, []int{28, 53}}, {[]string{"Comedy"}, []int{35}}} {
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title, year, genres, genre_ids, rating)
			VALUES ($1, 'movie', $2, $2, 2024, $3, $4, 8.1) RETURNING id`, lib.ID, "t"+string(rune('a'+i)), g.names, g.ids).Scan(&id); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO vod_files (root_id, rel_path, size, mtime, item_id) VALUES ($1, $2, 1, 1, $3)`, root.ID, "f"+string(rune('a'+i))+".mkv", id)
	}

	if err := s.SyncAutoCategories(ctx); err != nil {
		t.Fatal(err)
	}
	have, _ := st.AutoCategoriesOf(ctx, lib.ID)
	for _, key := range []string{"lib:%d:smart:recent", "lib:%d:smart:top_rated", "lib:%d:genre:28", "lib:%d:genre:53", "lib:%d:genre:35"} {
		k := sprintf(key, lib.ID)
		if _, ok := have[k]; !ok {
			t.Fatalf("missing %s in %v", k, have)
		}
	}
	var name28 string
	_ = pool.QueryRow(ctx, `SELECT name FROM categories WHERE id = $1`, have[sprintf("lib:%d:genre:28", lib.ID)].ID).Scan(&name28)
	if name28 != "EN | Action" {
		t.Fatalf("genre name %q", name28)
	}
	var inBouquet int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM bouquet_categories WHERE bouquet_id = $1`, bouquet).Scan(&inBouquet)
	if inBouquet != 5 {
		t.Fatalf("categories in the library's bouquet: %d, want 5", inBouquet)
	}
	// a second sync changes nothing
	_ = s.SyncAutoCategories(ctx)
	if again, _ := st.AutoCategoriesOf(ctx, lib.ID); len(again) != len(have) {
		t.Fatalf("second sync: %d, want %d", len(again), len(have))
	}

	// years only, no smart rows: genres and rows go, the default ranges come
	mode, smart := "years", []string{}
	if _, err := st.SaveLibrary(ctx, lib.ID, store.LibraryInput{CatMode: &mode, CatSmart: &smart}); err != nil {
		t.Fatal(err)
	}
	_ = s.SyncAutoCategories(ctx)
	have, _ = st.AutoCategoriesOf(ctx, lib.ID)
	if _, ok := have[sprintf("lib:%d:genre:28", lib.ID)]; ok || len(have) != 6 {
		t.Fatalf("after years: %v", have)
	}

	if err := st.DeleteLibrary(ctx, lib.ID); err != nil {
		t.Fatal(err)
	}
	_ = st.DeleteAutoCategoriesOf(ctx, lib.ID)
	if left, _ := st.AutoCategoriesOf(ctx, lib.ID); len(left) != 0 {
		t.Fatalf("left after delete: %v", left)
	}
}

func sprintf(f string, id int) string { return fmt.Sprintf(f, id) }
