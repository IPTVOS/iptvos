package store

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestVODOSQueries: the overview's queries run (an empty database is enough
// for the SQL; IPTVOS_TEST_DATABASE_URL).
func TestVODOSQueries(t *testing.T) {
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
	days, err := s.VODAddedPerDay(ctx, 30)
	if err != nil || len(days) != 30 {
		t.Fatalf("added per day: %d %v", len(days), err)
	}
	if _, err := s.VODActivity(ctx); err != nil {
		t.Fatal(err)
	}
	s.DuplicateMovies(ctx)
	if _, err := s.TitleStats(ctx, TitleQuery{Kind: "series"}); err != nil {
		t.Fatal(err)
	}
}
