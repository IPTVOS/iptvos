package store

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestAgeRating: a fetch writes the age rating; one typed by hand stays over
// the next fetch and can be given back; a fetch without a rating keeps what
// the title had. Runs against a throwaway database (IPTVOS_TEST_DATABASE_URL).
func TestAgeRating(t *testing.T) {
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
	name, kind, remote := "Age test", "movie", "remote"
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind, Source: &remote})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, lib.ID) }()
	film := RemoteTitle{Key: "age:1", Title: "Quiet Harbour", Year: 2020, URL: "http://files.test/a.mkv"}
	res, err := s.UpsertRemoteTitles(ctx, lib.ID, []RemoteTitle{film})
	if err != nil {
		t.Fatal(err)
	}
	id := res.ItemIDs[film.Ref()]
	want := func(step string, age int, text string, own bool) {
		t.Helper()
		it, err := s.ItemByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if (age < 0) != (it.Age == nil) || (it.Age != nil && *it.Age != age) || it.AgeText != text || slices.Contains(it.OwnFields, "age") != own {
			t.Fatalf("%s: age %v %q own %v, want %d %q own %v", step, it.Age, it.AgeText, it.OwnFields, age, text, own)
		}
	}
	want("new", -1, "", false)
	fetch := func(age *int, text string) {
		t.Helper()
		if err := s.SaveItemMetadata(ctx, id, ItemMetadata{TMDB: 900101, Title: "Quiet Harbour", Age: age, AgeText: text}); err != nil {
			t.Fatal(err)
		}
	}
	fetch(ptr(0), "0 (DE)") // released for all ages: a rating, not "none"
	want("fetched", 0, "0 (DE)", false)
	fetch(nil, "")
	want("a fetch without a rating", 0, "0 (DE)", false)
	if err := s.EditItem(ctx, id, ItemEdit{Age: ptr("16")}); err != nil {
		t.Fatal(err)
	}
	want("typed", 16, "", true)
	fetch(ptr(12), "12 (DE)")
	want("a fetch after the edit", 16, "", true)
	if own, err := s.ItemOwn(ctx, id); err != nil || own.Found["age"] != "12" {
		t.Fatalf("found: %v %v", own.Found, err)
	}
	if err := s.EditItem(ctx, id, ItemEdit{Release: []string{"age"}}); err != nil {
		t.Fatal(err)
	}
	want("given back", 12, "12 (DE)", false)
	// typed as "not rated"
	if err := s.EditItem(ctx, id, ItemEdit{Age: ptr("")}); err != nil {
		t.Fatal(err)
	}
	want("typed none", -1, "", true)
	fetch(ptr(12), "12 (DE)")
	want("none stays", -1, "", true)
}
