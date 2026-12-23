package store

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestCategoryBouquetCount: a category counts the bouquets that contain it,
// and deleting it takes it out of them (the bouquets stay). Runs against a
// throwaway database (IPTVOS_TEST_DATABASE_URL), migrated here.
func TestCategoryBouquetCount(t *testing.T) {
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
	s := New(pool) // the category and bouquet writes drop the list caches
	cat, err := s.CreateCategory(ctx, "Bouquet count test", "live", nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteCategory(ctx, cat.ID) }()
	var bqs []int
	for _, name := range []string{"Count test A", "Count test B"} {
		b, err := s.SaveBouquet(ctx, 0, &name, nil, []int{cat.ID}, nil)
		if err != nil {
			t.Fatal(err)
		}
		bqs = append(bqs, b.ID)
	}
	defer func() {
		for _, id := range bqs {
			_ = s.DeleteBouquet(ctx, id)
		}
	}()
	count := func() int {
		list, err := s.ListCategories(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range list {
			if c.ID == cat.ID {
				return c.BouquetCount
			}
		}
		t.Fatal("category not listed")
		return 0
	}
	if n := count(); n != 2 {
		t.Fatalf("bouquet_count = %d, want 2", n)
	}
	if err := s.DeleteCategory(ctx, cat.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range bqs {
		b, err := s.GetBouquet(ctx, id)
		if err != nil {
			t.Fatalf("bouquet %d after the category was deleted: %v", id, err)
		}
		if b.CategoryCount != 0 {
			t.Fatalf("bouquet %d still has %d categories", id, b.CategoryCount)
		}
	}
}
