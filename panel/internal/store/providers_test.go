package store

import (
	"context"
	"os"
	"strconv"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestProvidersUnlimited runs against a throwaway database (IPTVOS_TEST_DATABASE_URL):
// the number of providers has no cap – well over 20 are created and all listed.
func TestProvidersUnlimited(t *testing.T) {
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

	// Clear leftovers from an interrupted run, and clean up with defer so it runs
	// before pool.Close (t.Cleanup would run after it, on a closed pool).
	cleanup := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM providers WHERE name LIKE 'unlimited-test-%'`)
	}
	cleanup()
	defer cleanup()

	const n = 45
	ids := map[int64]bool{}
	for i := range n {
		name, host := "unlimited-test-"+strconv.Itoa(i), "p"+strconv.Itoa(i)+".example.invalid"
		maxConn := i % 3 // 0 = no connection limit
		p, err := s.CreateProvider(ctx, ProviderInput{Name: &name, Host: &host, MaxConnections: &maxConn})
		if err != nil {
			t.Fatalf("provider %d: %v", i+1, err)
		}
		ids[p.ID] = true
	}
	list, err := s.ListProviders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, p := range list {
		if ids[p.ID] {
			seen++
		}
	}
	if seen != n {
		t.Fatalf("listed %d of %d providers", seen, n)
	}
}

// TestProviderFetchedCounts: a good download stores the playlist by kind and
// the total; a failed one records the error and keeps the last counts.
func TestProviderFetchedCounts(t *testing.T) {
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
	cleanup := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM providers WHERE name = 'counts-test'`)
	}
	cleanup()
	defer cleanup()

	name, host := "counts-test", "counts.example.invalid"
	p, err := s.CreateProvider(ctx, ProviderInput{Name: &name, Host: &host})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ProviderFetched(ctx, p.ID, EntryCounts{Live: 500, Movies: 200, Series: 300}, ""); err != nil {
		t.Fatal(err)
	}
	got, err := s.ProviderByID(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.EntryCount != 1000 || got.EntryLive != 500 || got.EntryMovies != 200 || got.EntrySeries != 300 {
		t.Fatalf("after download: total %d live %d movies %d series %d", got.EntryCount, got.EntryLive, got.EntryMovies, got.EntrySeries)
	}
	if err := s.ProviderFetched(ctx, p.ID, EntryCounts{}, "timeout"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ProviderByID(ctx, p.ID)
	if got.EntryCount != 1000 || got.EntryLive != 500 || got.LastError != "timeout" {
		t.Fatalf("after failure: total %d live %d error %q", got.EntryCount, got.EntryLive, got.LastError)
	}
}
