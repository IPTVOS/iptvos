package store

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestAdultLibrary: the setting is stored, its automatic categories follow it,
// its titles wait for no TMDB look-up, a line without bouquets does not see
// it, and DisableAdultLibraries switches it off (Adult Content is no longer
// part of the panel).
func TestAdultLibrary(t *testing.T) {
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
	s := New(pool)
	name, kind, on := "XXX test", "movie", true
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind, Adult: &on})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, lib.ID) }()
	if !lib.Adult {
		t.Fatal("not stored as adult")
	}
	var item int64
	if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'movie', 'x', 'X') RETURNING id`, lib.ID).Scan(&item); err != nil {
		t.Fatal(err)
	}
	pending, err := s.PendingMetadata(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pending {
		if p.ID == item {
			t.Fatal("a title of an XXX library waits for TMDB")
		}
	}
	scName, scKind := "XXX scenes test", "series"
	sc, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &scName, Kind: &scKind, Adult: &on})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, sc.ID) }()
	// a line without bouquets sees every library but these
	var uid int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password, status) VALUES ('adultlibtest', 'x', 'active') RETURNING id`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, uid) }()
	seen, err := s.LibrariesForUser(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range seen {
		if l.Adult {
			t.Fatalf("a line without a bouquet sees %s", l.Name)
		}
	}
	// they leave the players; the files and titles stay
	if err := s.DisableAdultLibraries(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{sc.ID, lib.ID} {
		if a, err := s.LibraryByID(ctx, id); err != nil || a.Enabled {
			t.Fatalf("still on: %+v %v", a, err)
		}
	}
	var items int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM vod_items WHERE id = $1`, item).Scan(&items)
	if items != 1 {
		t.Fatal("the title of an adult library went with it")
	}

	id, err := s.CreateAutoCategory(ctx, "XXX test cat", "vod", "test", AutoRule{Library: lib.ID, Type: "smart"}, name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id = $1`, id) }()
	if err := s.MarkLibraryCategoriesAdult(ctx, lib.ID, true); err != nil {
		t.Fatal(err)
	}
	var adult bool
	_ = pool.QueryRow(ctx, `SELECT is_adult FROM categories WHERE id = $1`, id).Scan(&adult)
	if !adult {
		t.Fatal("the automatic category is not adult")
	}
}
