package xtream

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
)

// TestPlaylistLibraryDB runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL): get.php lists the library's movies and episodes
// after the channels (numbered after the highest channel number), never an
// adult title for a line that hides them, and nothing of the library with
// Settings › playlist_library off (#450).
func TestPlaylistLibraryDB(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	st := store.New(pool)
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	old := set.Get()
	t.Cleanup(func() {
		_, _ = set.Update(context.Background(), map[string]any{"playlist_library": old.PlaylistLibrary, "playlist_links": old.PlaylistLinks, "playlist_per_hour": float64(old.PlaylistPerHour)})
	})
	if _, err := set.Update(ctx, map[string]any{"playlist_library": true, "playlist_links": "legacy", "playlist_per_hour": float64(0)}); err != nil {
		t.Fatal(err)
	}

	// a channel numbered 500, a movie library with a movie and an adult one, a series library with an episode
	var movies, shows, adultCat int
	var movie, hidden, show, ep int64
	exec(`DELETE FROM users WHERE username = 'pl450'`)
	exec(`DELETE FROM streams WHERE stream_slug = 'pl450-live'`)
	exec(`INSERT INTO streams (name, stream_slug, source_url, stream_type, sort_order) VALUES ('PL Live', 'pl450-live', 'http://203.0.113.20/live/a.ts', 'live', 0)`)
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE stream_slug = 'pl450-live'`) })
	q := func(dst any, sql string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	q(&movies, `INSERT INTO vod_libraries (name, kind, source) VALUES ('PL Films', 'movie', 'remote') RETURNING id`)
	q(&shows, `INSERT INTO vod_libraries (name, kind, source) VALUES ('PL Shows', 'series', 'remote') RETURNING id`)
	t.Cleanup(func() {
		_ = st.DeleteLibrary(context.Background(), movies)
		_ = st.DeleteLibrary(context.Background(), shows)
	})
	q(&movie, `INSERT INTO vod_items (library_id, kind, folder, title, year) VALUES ($1, 'movie', 'm', 'PL Example Movie', 2020) RETURNING id`, movies)
	q(&hidden, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'movie', 'h', 'PL Hidden Adult') RETURNING id`, movies)
	q(&show, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'series', 's', 'PL Example Show') RETURNING id`, shows)
	q(&ep, `INSERT INTO vod_episodes (item_id, season, episode) VALUES ($1, 1, 3) RETURNING id`, show)
	q(&adultCat, `INSERT INTO categories (name, category_type, is_adult) VALUES ('PL adult', 'vod', true) RETURNING id`)
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM categories WHERE id = $1`, adultCat) })
	exec(`INSERT INTO vod_item_categories (item_id, category_id) VALUES ($1, $2)`, hidden, adultCat)
	exec(`INSERT INTO vod_files (item_id, rel_path, size, mtime, source_url, container) VALUES ($1, '', 0, 0, 'http://203.0.113.20/movie/m.mkv', 'mkv'),
		($2, '', 0, 0, 'http://203.0.113.20/movie/h.mp4', 'mp4')`, movie, hidden)
	exec(`INSERT INTO vod_files (item_id, episode_id, rel_path, size, mtime, source_url, container) VALUES ($1, $2, '', 0, 0, 'http://203.0.113.20/series/e.mp4', 'mp4')`, show, ep)

	hash, err := auth.HashPassword("pl-secret")
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(ctx, store.NewUser{Username: "pl450", PasswordHash: hash, Status: "active", MaxConnections: 1, AdultMode: "hide"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = st.DeleteUser(context.Background(), u.ID) })
	var liveNum int
	ord, _ := st.OrderingFor(ctx, u.ID)
	cats, _ := st.CachedCategories(ctx)
	streams, err := st.StreamsForUser(ctx, u.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range place(streams, cats, ord) {
		liveNum = max(liveNum, p.num)
	}

	h := New(&config.Config{}, b, log, auth.NewService(st, c), st, c, set, catalog.New(st), nil)
	mux := http.NewServeMux()
	h.Register(mux)
	get := func() string {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "http://tv.example/get.php?username=pl450&password=pl-secret&type=m3u_plus", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("get.php: %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	body := get()
	packed := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "http://tv.example/get.php?username=pl450&password=pl-secret&type=m3u_plus", nil)
	req.Header.Set("Accept-Encoding", "gzip, deflate")
	mux.ServeHTTP(packed, req)
	gz, err := gzip.NewReader(packed.Body)
	if err != nil || packed.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("not packed: %v %v", err, packed.Header())
	}
	if plain, err := io.ReadAll(gz); err != nil || string(plain) != body {
		t.Fatalf("the packed playlist is another one (%d and %d bytes): %v", len(plain), len(body), err)
	}
	for _, want := range []string{
		fmt.Sprintf(`tvg-chno="%d" tvg-id="" tvg-name="PL Example Movie (2020)"`, liveNum+1),
		fmt.Sprintf("/movie/pl450/pl-secret/%d.mkv", movieOffset+movie),
		"PL Example Show S01 E03",
		fmt.Sprintf("/series/pl450/pl-secret/%d.mp4", episodeOffset+ep),
		"PL Live",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("playlist lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "PL Hidden Adult") {
		t.Fatalf("an adult title for a line that hides them:\n%s", body)
	}
	if _, err := set.Update(ctx, map[string]any{"playlist_library": false}); err != nil {
		t.Fatal(err)
	}
	if body := get(); strings.Contains(body, "PL Example") || !strings.Contains(body, "PL Live") {
		t.Fatalf("playlist_library off:\n%s", body)
	}
}
