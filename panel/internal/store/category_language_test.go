package store

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestCategoryLanguage (#516): a category's content language decides the TMDB
// language of its titles (else the library's); a new language queues them
// again; an import gives a new category the tag of its group name, else the
// default. Runs against a throwaway database (IPTVOS_TEST_DATABASE_URL).
func TestCategoryLanguage(t *testing.T) {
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
	name, kind, lang := "Lang test", "movie", "en-US"
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind, Language: &lang})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, lib.ID) }()
	cat, err := s.CreateCategory(ctx, "Lang test TR", "vod", nil, false, "tr-TR")
	if err != nil || cat.ContentLanguage != "tr-TR" {
		t.Fatalf("create: %+v %v", cat, err)
	}
	defer func() { _ = s.DeleteCategory(ctx, cat.ID) }()
	if live, err := s.CreateCategory(ctx, "Lang test live", "live", nil, false, "de-DE"); err != nil || live.ContentLanguage != "" {
		t.Fatalf("a live category has no content language: %+v %v", live, err)
	} else {
		defer func() { _ = s.DeleteCategory(ctx, live.ID) }()
	}

	var inCat, plain int64
	for _, x := range []struct {
		title string
		id    *int64
	}{{"Lang test one", &inCat}, {"Lang test two", &plain}} {
		if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, title, folder) VALUES ($1, 'movie', $2, $2) RETURNING id`, lib.ID, x.title).Scan(x.id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SetItemsCategory(ctx, []int64{inCat}, cat.ID); err != nil {
		t.Fatal(err)
	}
	langs := func() map[int64]string {
		t.Helper()
		list, err := s.PendingMetadata(ctx, 1000)
		if err != nil {
			t.Fatal(err)
		}
		out := map[int64]string{}
		for _, p := range list {
			out[p.ID] = p.Language
		}
		return out
	}
	if l := langs(); l[inCat] != "tr-TR" || l[plain] != "en-US" {
		t.Fatalf("pending languages: %v", l)
	}

	// fetched; a new language queues the category's titles again, the others stay
	if _, err := pool.Exec(ctx, `UPDATE vod_items SET metadata_at = now() WHERE id IN ($1, $2)`, inCat, plain); err != nil {
		t.Fatal(err)
	}
	same := "tr-TR"
	if _, n, err := s.UpdateCategory(ctx, cat.ID, nil, nil, nil, &same); err != nil || n != 0 {
		t.Fatalf("same language: %d %v", n, err)
	}
	de := "de-DE"
	c, n, err := s.UpdateCategory(ctx, cat.ID, nil, nil, nil, &de)
	if err != nil || n != 1 || c.ContentLanguage != "de-DE" {
		t.Fatalf("new language: %+v %d %v", c, n, err)
	}
	if l := langs(); l[inCat] != "de-DE" || l[plain] != "" {
		t.Fatalf("after the change: %v", l)
	}

	// import: the group's tag, a forced language, else the default; live none
	o := ImportOptions{DefaultLanguage: "fr-FR"}
	for ref, want := range map[CategoryRef]string{
		{Name: "TR | Filmler", Type: "vod"}: "tr-TR", {Name: "Action", Type: "vod"}: "fr-FR",
		{Name: "DE | Sport", Type: "live"}: "", {Name: "EN Series", Type: "series"}: "en-US",
	} {
		if got := o.CategoryLanguage(ref); got != want {
			t.Errorf("CategoryLanguage(%v) = %q, want %q", ref, got, want)
		}
	}
	if got := (ImportOptions{Language: "it-IT", DefaultLanguage: "fr-FR"}).CategoryLanguage(CategoryRef{Name: "TR | Filmler", Type: "vod"}); got != "it-IT" {
		t.Errorf("forced language: %q", got)
	}
	res, err := s.Import(ctx, []ImportEntry{
		{Name: "Lang import one", Group: "TR | Lang test", Type: "vod", URL: "http://lang-test.example/1.mp4"},
		{Name: "Lang import two", Group: "Lang test plain", Type: "vod", URL: "http://lang-test.example/2.mp4"},
	}, o)
	if err != nil || res.Created != 2 {
		t.Fatalf("import: %+v %v", res, err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE source_url LIKE 'http://lang-test.example/%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE name IN ('TR | Lang test', 'Lang test plain')`)
	}()
	got := map[string]string{}
	rows, err := pool.Query(ctx, `SELECT name, content_language FROM categories WHERE name IN ('TR | Lang test', 'Lang test plain')`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n, l string
		if err := rows.Scan(&n, &l); err != nil {
			t.Fatal(err)
		}
		got[n] = l
	}
	rows.Close()
	if got["TR | Lang test"] != "tr-TR" || got["Lang test plain"] != "fr-FR" {
		t.Fatalf("imported categories: %v", got)
	}
	if list, _ := s.ListCategories(ctx); !hasLang(list, cat.ID, "de-DE") {
		t.Fatal("ListCategories leaves out the content language")
	}
}

func hasLang(list []Category, id int, lang string) bool {
	for _, c := range list {
		if c.ID == id {
			return c.ContentLanguage == lang
		}
	}
	return false
}

// TestMetadataQueue (#516): scans by hand queue titles behind new ones, show
// their progress, and stop without touching new titles.
func TestMetadataQueue(t *testing.T) {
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
	name, kind := "Queue test", "series"
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, lib.ID) }()
	// done: matched with poster; nomatch: fetched, no match; fresh: never fetched; old: fetched 40 days ago
	ids := map[string]int64{}
	for _, x := range []struct{ name, set string }{
		{"done", `tmdb_id = 1, poster = '/p.jpg', overview = 'x', metadata_at = now()`},
		{"nomatch", `metadata_at = now(), metadata_error = 'no match'`},
		{"fresh", `metadata_at = NULL`},
		{"old", `tmdb_id = 2, poster = '/q.jpg', overview = 'y', metadata_at = now() - interval '40 days'`},
	} {
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, title, folder) VALUES ($1, 'series', $2, $2) RETURNING id`, lib.ID, "Queue "+x.name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE vod_items SET `+x.set+` WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		ids[x.name] = id
	}
	queue := func() MetadataQueue {
		t.Helper()
		q, err := s.MetadataQueueOf(ctx, "series")
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	if q := queue(); q.Queued != 0 || q.New != 1 {
		t.Fatalf("before: %+v", q)
	}
	if n, err := s.QueueMetadata(ctx, "series", MetadataMissing); err != nil || n != 1 {
		t.Fatalf("missing: %d %v", n, err) // only "nomatch": "fresh" waits already
	}
	if n, err := s.QueueMetadata(ctx, "series", "bogus"); err == nil || n != 0 {
		t.Fatal("unknown scope")
	}
	list, err := s.PendingMetadata(ctx, 100)
	if err != nil || len(list) != 2 || list[0].ID != ids["fresh"] || list[1].ID != ids["nomatch"] {
		t.Fatalf("new titles first: %+v %v", list, err)
	}
	if n, err := s.QueueStaleMetadata(ctx, 30); err != nil || n != 1 {
		t.Fatalf("stale: %d %v", n, err) // "old"
	}
	if q := queue(); q.Queued != 2 || q.New != 1 {
		t.Fatalf("queued: %+v", q)
	}
	if err := s.SaveItemMetadata(ctx, ids["old"], ItemMetadata{TMDB: 2, Title: "Queue old", Genres: []string{}}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.StopMetadataQueue(ctx, "series"); err != nil || n != 1 {
		t.Fatalf("stop: %d %v", n, err)
	}
	if q := queue(); q.Queued != 0 || q.New != 1 {
		t.Fatalf("after stop the new title still waits: %+v", q)
	}
	if n, err := s.QueueMetadata(ctx, "series", MetadataAll); err != nil || n != 3 {
		t.Fatalf("all: %d %v", n, err)
	}
}
