package vod

import (
	"context"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/tmdb"
)

// TMDB finds series by a TVDB id, never films: no request is spent on those.
func TestTVDBAskedForSeriesOnly(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL") // the operator's matching rules are read first
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var paths []string
	was := http.DefaultTransport
	http.DefaultTransport = asked(func(r *http.Request) string {
		paths = append(paths, r.URL.Path)
		return `{"results":[]}`
	})
	t.Cleanup(func() { http.DefaultTransport = was })
	s := &Service{st: store.New(pool)}
	c := tmdb.New("k", 50)
	defer c.Close()
	for kind, want := range map[string]bool{"movie": false, "series": true} {
		paths = nil
		_ = s.fill(ctx, c, store.PendingItem{Kind: kind, Title: "Made Up", TVDB: 4321, Language: "en-US"}) // nothing is found
		if got := slices.ContainsFunc(paths, func(p string) bool { return strings.HasPrefix(p, "/3/find/4321") }); got != want || len(paths) == 0 {
			t.Errorf("%s: asked %q, want a question for the TVDB id %v", kind, paths, want)
		}
	}
}
