package vod

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/tmdb"
)

type asked func(r *http.Request) string

func (f asked) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(f(r))), Request: r}, nil
}

// TestMatchRuleOnNewTitle: a new title with a matching rule is looked up
// under the rule's title, or is the rule's TMDB title without a search; a
// title that is matched already is left alone.
func TestMatchRuleOnNewTitle(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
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
	var lib int
	if err := pool.QueryRow(ctx, `INSERT INTO vod_libraries (name, kind) VALUES ('Match rule test', 'movie') RETURNING id`).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM vod_libraries WHERE id = $1`, lib) })
	item := func(folder, title string) int64 {
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, title, folder) VALUES ($1, 'movie', $2, $3) RETURNING id`, lib, title, folder).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	st := store.New(pool)
	for _, m := range []store.MatchRule{
		{Kind: "movie", Title: "hafenkante.final.cut", SearchTitle: "Harbour Edge"},
		{Kind: "movie", Title: "Club Evening 12", TMDB: 900051},
	} {
		r, err := st.SaveMatchRule(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.DeleteMatchRule(ctx, r.ID) })
	}
	var mu sync.Mutex
	var searched []string
	was := http.DefaultTransport
	http.DefaultTransport = asked(func(r *http.Request) string {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasPrefix(r.URL.Path, "/3/search/"):
			searched = append(searched, r.URL.Query().Get("query"))
			return `{"results":[{"id":900050,"title":"Harbour Edge","release_date":"2020-01-01"}]}`
		case strings.HasSuffix(r.URL.Path, "/900050"):
			return `{"id":900050,"title":"Harbour Edge"}`
		case strings.HasSuffix(r.URL.Path, "/900051"):
			return `{"id":900051,"title":"Club Evening"}`
		case strings.HasSuffix(r.URL.Path, "/900052"):
			return `{"id":900052,"title":"Matched Before"}`
		}
		return `{}`
	})
	t.Cleanup(func() { http.DefaultTransport = was })
	s := &Service{st: st}
	c := tmdb.New("k", 50)
	defer c.Close()
	byName, byID, matched := item("a", "Hafenkante Final Cut"), item("b", "Club Evening 12"), item("c", "Club Evening 12")
	for _, it := range []store.PendingItem{
		{ID: byName, Kind: "movie", Title: "Hafenkante Final Cut", Language: "en-US"},
		{ID: byID, Kind: "movie", Title: "Club Evening 12", Language: "en-US"},
		{ID: matched, Kind: "movie", Title: "Club Evening 12", TMDB: 900052, Language: "en-US"},
	} {
		if err := s.fill(ctx, c, it); err != nil {
			t.Fatal(it.Title, err)
		}
	}
	for id, want := range map[int64]int{byName: 900050, byID: 900051, matched: 900052} {
		var got int
		if err := pool.QueryRow(ctx, `SELECT COALESCE(tmdb_id, 0) FROM vod_items WHERE id = $1`, id).Scan(&got); err != nil || got != want {
			t.Errorf("title %d: TMDB %d, want %d (%v)", id, got, want, err)
		}
	}
	if len(searched) == 0 || searched[0] != "Harbour Edge" {
		t.Errorf("searched for %q", searched)
	}
	for _, q := range searched {
		if q != "Harbour Edge" {
			t.Errorf("a search for %q: the rule names the title", q)
		}
	}
}
