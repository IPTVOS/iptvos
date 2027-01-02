package store

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestTitleCategories: a title in several manual categories, one the main
// one; the ways a mass edit changes them; a main one that goes (taken out, or
// its category deleted) is followed by the next in the panel's order. Runs
// against a throwaway database (IPTVOS_TEST_DATABASE_URL).
func TestTitleCategories(t *testing.T) {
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
	name, kind, lang := "Cats test", "movie", "en-US"
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind, Language: &lang})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, lib.ID) }()
	var cats [3]int
	for i, n := range []string{"Cats test A", "Cats test B", "Cats test C"} {
		c, err := s.CreateCategory(ctx, n, "vod", nil, false, "")
		if err != nil {
			t.Fatal(err)
		}
		cats[i] = c.ID
		defer func() { _ = s.DeleteCategory(ctx, c.ID) }()
	}
	a, b, c := cats[0], cats[1], cats[2]
	series, err := s.CreateCategory(ctx, "Cats test series", "series", nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteCategory(ctx, series.ID) }()
	var one, two int64
	for _, x := range []struct {
		title string
		id    *int64
	}{{"Cats test one", &one}, {"Cats test two", &two}} {
		if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, title, folder) VALUES ($1, 'movie', $2, $2) RETURNING id`, lib.ID, x.title).Scan(x.id); err != nil {
			t.Fatal(err)
		}
	}
	both := []int64{one, two}
	want := func(id int64, ids ...int) {
		t.Helper()
		got, err := s.ItemCategories(ctx, id)
		if err != nil || !slices.Equal(got, ids) {
			t.Fatalf("title %d in %v (%v), want %v", id, got, err, ids)
		}
		main, _ := s.ItemCategory(ctx, id)
		if (len(ids) == 0) != (main == nil) || (main != nil && *main != ids[0]) {
			t.Fatalf("title %d main %v, want the first of %v", id, main, ids)
		}
	}
	change := func(ids []int64, cat int, how string, n int64) {
		t.Helper()
		if got, err := s.ChangeItemsCategory(ctx, ids, cat, how); err != nil || got != n {
			t.Fatalf("%s %d: %d %v, want %d", how, cat, got, err, n)
		}
	}
	// the first category of a title is its main one; adding keeps it
	change(both, b, CategoryAdd, 2)
	change(both, a, CategoryAdd, 2)
	change([]int64{one}, a, CategoryAdd, 0) // in it already
	want(one, b, a)
	// a series category takes no movie
	change(both, series.ID, CategoryAdd, 0)
	// another main one: added where it was missing
	change(both, c, CategoryMain, 2)
	want(one, c, a, b)
	change([]int64{one}, a, CategoryMain, 1)
	want(one, a, b, c)
	// the main one taken out: the next in the panel's order follows
	change([]int64{one}, a, CategoryRemove, 1)
	want(one, b, c)
	// an import leaves a title with categories alone
	if n, err := s.GiveItemsCategory(ctx, both, a); err != nil || n != 0 {
		t.Fatalf("give: %d %v", n, err)
	}
	// every title in a category is listed there, and the list names each title once
	for _, cat := range []int{b, c} {
		if list, err := s.CategoryTitles(ctx, cat); err != nil || len(list) != 2 {
			t.Fatalf("category %d: %d titles %v, want 2", cat, len(list), err)
		}
	}
	if list, err := s.SearchTitles(ctx, "movie", "Cats test", 50); err != nil || len(list) != 2 || !slices.Equal(list[0].CategoryIDs, []int{b, c}) || *list[0].CategoryID != b {
		t.Fatalf("search: %+v %v", list, err)
	}
	all, err := s.ItemCategoryAssignments(ctx)
	if err != nil || !slices.Equal(all[one], []int{b, c}) || !slices.Equal(all[two], []int{c, a, b}) {
		t.Fatalf("assignments: %v %v %v", all[one], all[two], err)
	}
	// exactly these, with the main one named
	if err := s.SetItemCategories(ctx, two, nil, []int{a, b}, b); err != nil {
		t.Fatal(err)
	}
	want(two, b, a)
	if err := s.SetItemCategories(ctx, two, nil, []int{a, series.ID}, 0); err != ErrInvalid {
		t.Fatalf("a series category for a movie: %v", err)
	}
	if err := s.SetItemCategories(ctx, two, nil, []int{a}, b); err != ErrInvalid {
		t.Fatalf("a main one that is not among them: %v", err)
	}
	want(two, b, a)
	// the same page open twice: who saves on what is gone changes nothing
	if err := s.SetItemCategories(ctx, two, []int{b}, []int{b, c}, 0); !errors.Is(err, ErrChangedMeanwhile) {
		t.Fatalf("saved over another's change: %v", err)
	}
	if err := s.SetItemCategories(ctx, two, []int{}, []int{c}, 0); !errors.Is(err, ErrChangedMeanwhile) {
		t.Fatalf("saved over another's change, none seen: %v", err)
	}
	want(two, b, a)
	if err := s.SetItemCategories(ctx, two, []int{b, a}, []int{}, 0); err != nil {
		t.Fatal(err)
	}
	want(two)
	if err := s.SetItemCategories(ctx, two, []int{}, []int{b, a}, 0); err != nil {
		t.Fatal(err)
	}
	want(two, b, a)
	// many at once, each with another main one: they wait for each other, and one main one is left
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.ChangeItemsCategory(ctx, []int64{two}, []int{a, b}[i%2], CategoryMain); err != nil {
				t.Errorf("at once: %v", err)
			}
		}()
	}
	wg.Wait()
	change([]int64{two}, b, CategoryMain, 1)
	want(two, b, a)
	// its main category is deleted: the title stays in the other one, now its main one
	mark, _ := s.ItemCategoryMark(ctx)
	if err := s.DeleteCategory(ctx, b); err != nil {
		t.Fatal(err)
	}
	want(two, a)
	want(one, c)
	if m, _ := s.ItemCategoryMark(ctx); m == mark {
		t.Fatal("the mark did not change with the assignments")
	}
	// replace: in this one alone; 0: in none
	change(both, a, CategoryReplace, 2)
	want(one, a)
	want(two, a)
	change(both, 0, CategoryReplace, 2)
	want(one)
	if n, err := s.GiveItemsCategory(ctx, both, c); err != nil || n != 2 {
		t.Fatalf("give: %d %v", n, err)
	}
	want(two, c)
}
