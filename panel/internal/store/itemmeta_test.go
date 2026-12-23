package store

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestSaveItemMetadata: genre ids (or none) are stored with the metadata.
func TestSaveItemMetadata(t *testing.T) {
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
	s := &Store{pool: pool}
	name, kind := "Metadata test", "series"
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, lib.ID) }()
	var id int64
	if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'series', 'v', 'V') RETURNING id`, lib.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for _, ids := range [][]int{{18, 10765}, nil} {
		if err := s.SaveItemMetadata(ctx, id, ItemMetadata{TMDB: 213375, Title: "VisionQuest", Genres: []string{"Drama"}, GenreIDs: ids}); err != nil {
			t.Fatal(err)
		}
		var got []int32
		if err := pool.QueryRow(ctx, `SELECT genre_ids FROM vod_items WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if len(got) != len(ids) {
			t.Fatalf("genre_ids %v, want %v", got, ids)
		}
	}
}
