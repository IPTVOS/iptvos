package store

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// vodTestStore is a migrated store on the test database.
func vodTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return New(pool), ctx
}

// vodTestLibrary is a remote library of its own, gone after the test.
func vodTestLibrary(t *testing.T, s *Store, ctx context.Context, name, kind string) *Library {
	t.Helper()
	source := "remote"
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind, Source: &source})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DeleteLibrary(ctx, lib.ID) })
	return lib
}

func vodTestProvider(t *testing.T, s *Store, ctx context.Context, name, ua string) *Provider {
	t.Helper()
	urlEnc := "x"
	p, err := s.CreateProvider(ctx, ProviderInput{Name: &name, URLEnc: &urlEnc, UserAgent: &ua})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DeleteProvider(ctx, p.ID) })
	return p
}

// TestBestFile: a source its provider still lists plays before a missing
// one, the newest of equal ones first, and it comes with how it is asked for.
func TestBestFile(t *testing.T) {
	s, ctx := vodTestStore(t)
	lib := vodTestLibrary(t, s, ctx, "Best file test", "movie")
	p := vodTestProvider(t, s, ctx, "Best file provider", "ProviderUA/1")
	add := func(url string, req SourceRequest) int64 {
		r, err := s.UpsertRemoteTitles(ctx, lib.ID, []RemoteTitle{{Key: "k", Title: "Film", URL: url, Request: req}})
		if err != nil {
			t.Fatal(err)
		}
		return r.ItemIDs["k"]
	}
	item := add("http://old.example/1.mkv", SourceRequest{UserAgent: "Own/2", Referer: "http://ref.example/", Headers: map[string]string{"X-Token": "t"}})
	if _, err := s.pool.Exec(ctx, `UPDATE vod_files SET provider_id = $1 WHERE item_id = $2`, p.ID, item); err != nil {
		t.Fatal(err)
	}
	f, err := s.BestFile(ctx, item, 0)
	if err != nil || f.UserAgent != "Own/2" || f.Referer != "http://ref.example/" || f.Headers["X-Token"] != "t" || f.ProviderID != p.ID || f.ItemID != item || f.FileID == 0 {
		t.Fatalf("own request %+v %v", f, err)
	}
	add("http://old.example/1.mkv", SourceRequest{}) // an import without headers keeps them
	if f, _ = s.BestFile(ctx, item, 0); f.UserAgent != "Own/2" || f.Headers["X-Token"] != "t" {
		t.Fatalf("headers lost %+v", f)
	}

	add("http://new.example/1.mkv", SourceRequest{})
	if f, _ = s.BestFile(ctx, item, 0); f.SourceURL != "http://new.example/1.mkv" {
		t.Fatalf("the newest source plays, got %s", f.SourceURL)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE vod_files SET provider_id = $1 WHERE item_id = $2`, p.ID, item); err != nil {
		t.Fatal(err)
	}
	if f, _ = s.BestFile(ctx, item, 0); f.UserAgent != "ProviderUA/1" {
		t.Fatalf("the provider's user agent, got %q", f.UserAgent)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE vod_files SET source_missing_at = now() WHERE source_url = 'http://new.example/1.mkv'`); err != nil {
		t.Fatal(err)
	}
	if f, _ = s.BestFile(ctx, item, 0); f.SourceURL != "http://old.example/1.mkv" || f.Missing {
		t.Fatalf("a missing source left out, got %+v", f)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE vod_files SET source_missing_at = now() WHERE item_id = $1`, item); err != nil {
		t.Fatal(err)
	}
	if f, err = s.BestFile(ctx, item, 0); err != nil || !f.Missing {
		t.Fatalf("only missing sources: still one of them, got %+v %v", f, err)
	}
}

func TestSourceRequestOf(t *testing.T) {
	s, ctx := vodTestStore(t)
	p := vodTestProvider(t, s, ctx, "Request provider", "ProviderUA/1")
	r, err := s.SourceRequestOf(ctx, &Stream{ProviderID: &p.ID, SourceReferer: "http://ref.example/", SourceHeaders: map[string]string{"X-A": "1"}})
	if err != nil || r.UserAgent != "ProviderUA/1" || r.Referer != "http://ref.example/" || r.Headers["X-A"] != "1" {
		t.Fatalf("%+v %v", r, err)
	}
	if r, _ = s.SourceRequestOf(ctx, &Stream{ProviderID: &p.ID, SourceUserAgent: "Own/2"}); r.UserAgent != "Own/2" {
		t.Fatalf("own user agent %+v", r)
	}
	gone := int64(1 << 40)
	if r, err = s.SourceRequestOf(ctx, &Stream{ProviderID: &gone}); err != nil || r.UserAgent != "" {
		t.Fatalf("no provider %+v %v", r, err)
	}
}
