package vod

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/tmdb"
)

type answers func(path string) (int, string)

func (f answers) RoundTrip(r *http.Request) (*http.Response, error) {
	code, body := f(r.URL.Path)
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

// TestSeriesWithAMissedSeason: a season TMDB did not answer for is asked for
// again later; one it does not have is not.
func TestSeriesWithAMissedSeason(t *testing.T) {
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
	var item int64
	if err := pool.QueryRow(ctx, `INSERT INTO vod_libraries (name, kind) VALUES ('Seasons test', 'series') RETURNING id`).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM vod_libraries WHERE id = $1`, lib) })
	if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, title, folder, tmdb_id) VALUES ($1, 'series', 'Sample Show', 'sample', 77) RETURNING id`, lib).Scan(&item); err != nil {
		t.Fatal(err)
	}
	for _, season := range []int{1, 2, 3} {
		if _, err := pool.Exec(ctx, `INSERT INTO vod_episodes (item_id, season, episode, title) VALUES ($1, $2, 1, '')`, item, season); err != nil {
			t.Fatal(err)
		}
	}
	second := http.StatusBadRequest
	was := http.DefaultTransport
	http.DefaultTransport = answers(func(path string) (int, string) {
		switch {
		case strings.HasSuffix(path, "/season/1"):
			return 200, `{"episodes":[{"episode_number":1,"season_number":1,"name":"Pilot"}]}`
		case strings.HasSuffix(path, "/season/2"):
			return second, `{"episodes":[{"episode_number":1,"season_number":2,"name":"Return"}]}`
		case strings.HasSuffix(path, "/season/3"):
			return 404, `{}`
		}
		return 200, `{"id":77,"name":"Sample Show"}`
	})
	t.Cleanup(func() { http.DefaultTransport = was })
	st := store.New(pool)
	s := &Service{st: st}
	c := tmdb.New("k", 50)
	it := store.PendingItem{ID: item, Kind: "series", Title: "Sample Show", TMDB: 77, Language: "en-US"}
	err = s.fill(ctx, c, it)
	if err == nil {
		t.Fatal("the season that did not come is forgotten")
	}
	if err := st.ItemMetadataRetry(ctx, item, err.Error()); err != nil {
		t.Fatal(err)
	}
	var pending bool
	var first string
	if err := pool.QueryRow(ctx, `SELECT i.metadata_at IS NULL, e.title FROM vod_items i JOIN vod_episodes e ON e.item_id = i.id AND e.season = 1 WHERE i.id = $1`, item).Scan(&pending, &first); err != nil {
		t.Fatal(err)
	}
	if !pending || first != "Pilot" {
		t.Errorf("pending %v, first episode %q", pending, first)
	}
	second = 200
	if err := s.fill(ctx, c, it); err != nil {
		t.Errorf("a season TMDB does not have: %v", err)
	}
}
