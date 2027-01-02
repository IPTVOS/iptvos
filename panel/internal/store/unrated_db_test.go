package store

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// What an age lock without "also titles without a rating" leaves open: the
// unrated titles of ordinary libraries, movies and series.
func TestUnratedTitles(t *testing.T) {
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
	before, err := s.UnratedTitles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `WITH l AS (INSERT INTO vod_libraries (name, kind, source, adult) VALUES ('Unrated', 'movie', 'remote', false), ('Unrated 18', 'movie', 'remote', true) RETURNING id)
		INSERT INTO vod_items (library_id, kind, folder, title, age) SELECT l.id, 'movie', a.f, a.f, a.age FROM l, (VALUES ('u-none', NULL), ('u-zero', 0), ('u-16', 16)) a(f, age)`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM vod_libraries WHERE name LIKE 'Unrated%'`) }()
	if n, err := s.UnratedTitles(ctx); err != nil || n != before+1 {
		t.Errorf("%d more, want 1 (%v)", n-before, err)
	}
}
