package store

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestNewLibraryCategories: a new library has the categories in the apps that
// were chosen with it; without a choice it has the usual ones.
func TestNewLibraryCategories(t *testing.T) {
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
	name, plain, kind, mode, smart, prefix, genres, least := "New library by year", "New library as usual", "movie", "years", []string{"uhd"}, false, 1, 9
	years := []YearRange{{From: 2000, To: 0, Label: "This century"}}
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind, CatMode: &mode, CatSmart: &smart, CatYears: &years,
		CatPrefix: &prefix, CatGenres: &genres, CatMin: &least})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, lib.ID) }()
	if lib.CatMode != mode || !slices.Equal(lib.CatSmart, smart) || !slices.Equal(lib.CatYears, years) || lib.CatPrefix || lib.CatGenres != 1 || lib.CatMin != 9 {
		t.Errorf("categories of the new library: %s %v %v prefix %v, %d genres, at least %d", lib.CatMode, lib.CatSmart, lib.CatYears, lib.CatPrefix, lib.CatGenres, lib.CatMin)
	}
	usual, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &plain, Kind: &kind})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, usual.ID) }()
	if usual.CatMode != "genre" || len(usual.CatSmart) == 0 {
		t.Errorf("without a choice: %s %v", usual.CatMode, usual.CatSmart)
	}
}
