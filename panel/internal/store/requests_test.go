package store

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestRequestAvailable: an approved request becomes available once its title
// is in a library of its kind and language with a file (K-262: nothing is
// downloaded any more, the operator adds the title); a title only in an adult
// library does not count, in MediaState either.
func TestRequestAvailable(t *testing.T) {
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
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	lang, kind, name, adultName, on, source := "de-DE", "movie", "Requests available test", "Requests adult test", true, "remote"
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind, Language: &lang, Source: &source})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, lib.ID) }()
	adult, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &adultName, Kind: &kind, Language: &lang, Adult: &on})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, adult.ID) }()
	const tm, tmAdult = 990001, 990002
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM requests WHERE tmdb_id IN ($1, $2)`, tm, tmAdult) }()

	req, err := s.CreateRequest(ctx, NewRequest{RequesterKind: "line", RequesterID: 1, RequesterName: "l1", Kind: "movie", TMDB: tm, Title: "Wished", Language: "de"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateRequest(ctx, NewRequest{RequesterKind: "line", RequesterID: 2, RequesterName: "l2", Kind: "movie", TMDB: tm, Title: "Wished", Language: "de"})
	if err != nil {
		t.Fatal(err)
	}
	adultReq, err := s.CreateRequest(ctx, NewRequest{RequesterKind: "line", RequesterID: 1, RequesterName: "l1", Kind: "movie", TMDB: tmAdult, Title: "Adult", Language: "de"})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.DecideRequest(ctx, req.ID, "approved", "", "owner"); err != nil || n != 2 {
		t.Fatalf("approve: %d %v (the other open request for the title too)", n, err)
	}
	if _, err := s.DecideRequest(ctx, adultReq.ID, "approved", "", "owner"); err != nil {
		t.Fatal(err)
	}
	// not in a library yet: stays approved
	if _, err := s.MarkRequestsAvailable(ctx); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.RequestByID(ctx, other.ID); r == nil || r.Status != "approved" {
		t.Fatalf("before the title is there: %+v", r)
	}
	// the operator adds the files: the plain title to the library, the other one to the adult library only
	var item, adultItem int64
	if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title, tmdb_id) VALUES ($1, 'movie', 'w', 'Wished', $2) RETURNING id`, lib.ID, tm).Scan(&item); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title, tmdb_id) VALUES ($1, 'movie', 'a', 'Adult', $2) RETURNING id`, adult.ID, tmAdult).Scan(&adultItem); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO vod_files (item_id, rel_path, size, mtime, source_url) VALUES ($1, '', 0, 0, 'http://203.0.113.5/movie/w.mp4'), ($2, '', 0, 0, 'http://203.0.113.5/movie/a.mp4')`, item, adultItem)
	if n, err := s.MarkRequestsAvailable(ctx); err != nil || n != 2 {
		t.Fatalf("available: %d %v", n, err)
	}
	for _, id := range []int64{req.ID, other.ID} {
		if r, _ := s.RequestByID(ctx, id); r == nil || r.Status != "available" {
			t.Fatalf("request %d: %+v", id, r)
		}
	}
	if r, _ := s.RequestByID(ctx, adultReq.ID); r == nil || r.Status != "approved" {
		t.Fatalf("a title in an adult library only: %+v", r)
	}
	st, err := s.MediaState(ctx, "movie", "de", []int{tm, tmAdult})
	if err != nil || st[tm].ItemID != item || st[tmAdult].ItemID != 0 {
		t.Fatalf("media state: %+v %v", st, err)
	}

	// an English title in the German library is an English one
	if ok, err := s.HasLibraryIn(ctx, "movie", "en"); err != nil || ok {
		t.Fatalf("no English title yet: %v %v", ok, err)
	}
	exec(`UPDATE vod_items SET language = 'en-US' WHERE id = $1`, item)
	for lang, want := range map[string]int64{"de": 0, "en": item} {
		if st, err := s.MediaState(ctx, "movie", lang, []int{tm}); err != nil || st[tm].ItemID != want {
			t.Fatalf("%s: %+v %v", lang, st, err)
		}
		if ok, err := s.HasLibraryIn(ctx, "movie", lang); err != nil || !ok {
			t.Fatalf("library for %s: %v %v", lang, ok, err)
		}
	}
	exec(`UPDATE requests SET status = 'approved' WHERE tmdb_id = $1`, tm)
	if n, err := s.MarkRequestsAvailable(ctx); err != nil || n != 0 {
		t.Fatalf("a German wish and an English title: %d %v", n, err)
	}
}
