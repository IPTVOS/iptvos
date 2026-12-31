package store

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestReplaceSourceURLs: the texts are taken literally, a source that is no
// address any more refuses the whole replacement, and a channel's new main
// source is no longer among its backups.
func TestReplaceSourceURLs(t *testing.T) {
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
	var id int64
	if err := pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ('Replace', 'replace-test', 'http://replace-old.example/live/u/p/1.ts') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM streams WHERE id = $1`, id) }()
	if _, err := s.SetStreamSources(ctx, id, []StreamSource{{URL: "http://replace-new.example/live/u/p/1.ts"}, {URL: "http://spare.example/1.ts"}}); err != nil {
		t.Fatal(err)
	}
	main := func() (u string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT source_url FROM streams WHERE id = $1`, id).Scan(&u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	for _, apply := range []bool{false, true} {
		if _, err := s.ReplaceSourceURLs(ctx, "http://replace-old.example", "", ReplaceFilter{}, apply); !errors.Is(err, ErrInvalid) {
			t.Errorf("no address left (apply %v): %v", apply, err)
		}
	}
	if u := main(); u != "http://replace-old.example/live/u/p/1.ts" {
		t.Fatalf("a refused replacement changed %s", u)
	}
	if res, err := s.ReplaceSourceURLs(ctx, "replace-old.example", "replace-new.example", ReplaceFilter{WithBackups: true}, true); err != nil || res.Streams != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	b, err := s.StreamSources(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if main() != "http://replace-new.example/live/u/p/1.ts" || len(b) != 1 || b[0].URL != "http://spare.example/1.ts" {
		t.Errorf("main %s, backups %+v", main(), b)
	}
	if res, err := s.ReplaceSourceURLs(ctx, "/u/p/1.ts", `/u/p\1/1.ts`, ReplaceFilter{}, false); err != nil || len(res.Samples) != 1 || res.Samples[0].After != `http://replace-new.example/live/u/p\1/1.ts` {
		t.Errorf("%+v %v", res, err)
	}
	// the provider filter goes by the source's own provider, a backup's too
	var prov int64
	if err := pool.QueryRow(ctx, `INSERT INTO providers (name, url_enc) VALUES ('Replace backup', '') RETURNING id`).Scan(&prov); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM providers WHERE id = $1`, prov) }()
	if _, err := pool.Exec(ctx, `UPDATE stream_sources SET provider_id = $2 WHERE stream_id = $1`, id, prov); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		p                *int64
		streams, backups int
	}{{nil, 1, 1}, {&prov, 0, 1}, {new(int64), 1, 0}} {
		res, err := s.ReplaceSourceURLs(ctx, "/1.ts", "/2.ts", ReplaceFilter{ProviderID: c.p, WithBackups: true}, false)
		if err != nil || res.Streams != c.streams || res.Backups != c.backups {
			t.Errorf("%+v: %+v %v", c, res, err)
		}
	}
}
