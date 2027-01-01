package stats

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// What a line watches becomes one entry per stretch: it grows while it goes
// on, a pause begins a new one; no previews, no adult channels, no deleted
// lines; a deleted channel stays without its name.
func TestLineHistory(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	tag := fmt.Sprint(time.Now().UnixNano())
	id := func(sql string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := pool.QueryRow(ctx, sql+" RETURNING id", args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	line := id(`INSERT INTO users (username, password, status) VALUES ($1, 'x', 'active')`, "hist-"+tag)
	stream := func(name string) int64 {
		return id(`INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, 'https://src.example.com/x.ts')`, name+tag)
	}
	one, two, adult := stream("one"), stream("two"), stream("adult")
	cat := id(`INSERT INTO categories (name, category_type, is_adult) VALUES ($1, 'live', true)`, "hist-"+tag)
	if _, err := pool.Exec(ctx, `INSERT INTO stream_categories (stream_id, category_id) VALUES ($1, $2)`, adult, cat); err != nil {
		t.Fatal(err)
	}
	lib := id(`INSERT INTO vod_libraries (name, kind) VALUES ($1, 'series')`, "/hist-"+tag)
	series := id(`INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'series', $2, 'Muster')`, lib, tag)
	episode := id(`INSERT INTO vod_episodes (item_id, season, episode) VALUES ($1, 2, 5)`, series)

	hidden := id(`INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'series', $2, 'Hidden')`, lib, "hidden-"+tag)
	if _, err := pool.Exec(ctx, `INSERT INTO vod_item_categories (item_id, category_id) VALUES ($1, $2)`, hidden, cat); err != nil {
		t.Fatal(err)
	}

	byGenre := id(`INSERT INTO vod_items (library_id, kind, folder, title, genre_ids) VALUES ($1, 'series', $2, 'Hidden too', '{7,9}')`, lib, "genre-"+tag)
	id(`INSERT INTO categories (name, category_type, is_adult, auto_rule) VALUES ($1, 'series', true, jsonb_build_object('library', $2::int, 'type', 'genre', 'genre', 9))`, "hist-genre-"+tag, lib)

	start := time.Now().Add(-time.Hour).Truncate(time.Second)
	minute := func(n int, vod []cache.VODSession, channels ...int64) {
		t.Helper()
		m := map[int64]streamlink.StatChannel{}
		for _, c := range channels {
			m[c] = streamlink.StatChannel{Lines: []int64{line, 0, 1 << 60}} // a preview and a line deleted meanwhile
		}
		if err := st.AddLineHistory(ctx, start.Add(time.Duration(n)*time.Minute), watchedNow(m, vod)); err != nil {
			t.Fatal(err)
		}
	}
	for n := 1; n <= 10; n++ {
		minute(n, nil, one, adult)
	}
	minute(12, nil, one) // a missed minute is no pause
	minute(13, []cache.VODSession{{UserID: line, ItemID: series, EpisodeID: episode}, {UserID: line, ItemID: hidden}, {UserID: line, ItemID: byGenre}}, two)
	minute(30, nil, one)
	if _, err := pool.Exec(ctx, `DELETE FROM streams WHERE id = $1`, two); err != nil {
		t.Fatal(err)
	}
	list, err := st.LineHistory(ctx, line, 50)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, e := range list {
		got[fmt.Sprintf("%s %s S%dE%d %d", e.Kind, e.Name, e.Season, e.Episode, e.Minutes)]++
	}
	want := map[string]int{"live one" + tag + " S0E0 12": 1, "live one" + tag + " S0E0 1": 1, "live  S0E0 1": 1, "episode Muster S2E5 1": 1}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%v\nwant %v", got, want)
	}
	if len(list) > 0 && !list[0].StartedAt.Equal(start.Add(29*time.Minute)) {
		t.Errorf("newest first: %v", list[0])
	}
	// a channel marked adult later is no longer shown
	if _, err := pool.Exec(ctx, `INSERT INTO stream_categories (stream_id, category_id) VALUES ($1, $2)`, one, cat); err != nil {
		t.Fatal(err)
	}
	if now, _ := st.LineHistory(ctx, line, 50); len(now) != len(list)-2 {
		t.Errorf("%d entries after a channel was marked adult, %d before", len(now), len(list))
	}
	if _, err := pool.Exec(ctx, `DELETE FROM stream_categories WHERE stream_id = $1`, one); err != nil {
		t.Fatal(err)
	}
	for _, lt := range store.LogTables {
		if lt.Key == "watch_history" {
			if _, err := st.PruneLog(ctx, lt, start.Add(20*time.Minute)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if left, _ := st.LineHistory(ctx, line, 50); len(left) != 1 {
		t.Errorf("%d entries after the cleanup", len(left))
	}
}
