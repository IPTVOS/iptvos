package admin

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestImportMoviesToLibrary (#516): the films of a playlist import become
// library titles right after it (moveToMovies on the created streams) – in
// their category, the old ids mapped, the streams gone – while a film the
// move would not keep whole stays a stream, and a second run moves nothing.
func TestImportMoviesToLibrary(t *testing.T) {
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
	st := store.New(pool)
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st, h.c = st, c
	tag := words.Digits(8)
	group := "DE | Import films " + tag
	t.Cleanup(func() {
		c := context.Background()
		_, _ = pool.Exec(c, `DELETE FROM streams WHERE source_url LIKE $1`, "http://films-"+tag+".example/%")
		_, _ = pool.Exec(c, `DELETE FROM vod_libraries WHERE kind = 'movie' AND source = 'remote' AND id IN (SELECT DISTINCT i.library_id FROM vod_items i JOIN vod_files f ON f.item_id = i.id WHERE f.source_url LIKE $1)`, "http://films-"+tag+".example/%")
		_, _ = pool.Exec(c, `DELETE FROM categories WHERE name = $1`, group)
	})
	res, err := st.Import(ctx, []store.ImportEntry{
		{Name: "DE | Quiet Valley (2018)", Group: group, Type: "vod", URL: "http://films-" + tag + ".example/movie/u/p/1.mkv"},
		{Name: "Harbour Lights", Group: group, Type: "vod", URL: "http://films-" + tag + ".example/movie/u/p/2.mp4", UserAgent: "Agent/1"},
	}, store.ImportOptions{DefaultLanguage: "en-US"})
	if err != nil || res.Created != 2 {
		t.Fatalf("import: %+v %v", res, err)
	}
	want := map[int64]bool{}
	for _, id := range res.CreatedIDs {
		want[id] = true
	}
	plan, err := h.moveToMovies(ctx, want, true)
	if err != nil || plan.Movies != 1 || plan.KeptBy["headers"] != 1 || plan.Moved != 0 {
		t.Fatalf("dry run: %+v %v", plan, err)
	}
	mv, err := h.moveToMovies(ctx, want, false)
	if err != nil || mv.Moved != 1 || len(mv.Libraries) != 1 {
		t.Fatalf("move: %+v %v", mv, err)
	}
	item, _, err := st.MovedStream(ctx, res.CreatedIDs[0])
	if err != nil {
		t.Fatalf("old id: %v", err)
	}
	var title, lang string
	var year int
	if err := pool.QueryRow(ctx, `SELECT i.title, i.year, c.content_language FROM vod_items i
		JOIN vod_item_categories ic ON ic.item_id = i.id JOIN categories c ON c.id = ic.category_id WHERE i.id = $1`, item).Scan(&title, &year, &lang); err != nil {
		t.Fatal(err)
	}
	if title != "Quiet Valley" || year != 2018 || lang != "de-DE" {
		t.Fatalf("title %q %d in a %q category", title, year, lang)
	}
	// it plays where the stream did: the main server (#523)
	var servers []int32
	if err := pool.QueryRow(ctx, `SELECT server_ids FROM vod_files WHERE item_id = $1`, item).Scan(&servers); err != nil || len(servers) != 1 || servers[0] != 0 {
		t.Fatalf("title servers: %v %v", servers, err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM streams WHERE source_url LIKE $1`, "http://films-"+tag+".example/%").Scan(&left); err != nil || left != 1 {
		t.Fatalf("streams left: %d %v", left, err)
	}
	// the playlist again: the film already in the library is skipped, not added twice
	re, err := st.Import(ctx, []store.ImportEntry{
		{Name: "DE | Quiet Valley (2018)", Group: group, Type: "vod", URL: "http://films-" + tag + ".example/movie/u/p/1.mkv"},
	}, store.ImportOptions{})
	if err != nil || re.Created != 0 || re.Skipped != 1 {
		t.Fatalf("imported again: %+v %v", re, err)
	}
	again, err := h.moveToMovies(ctx, want, false)
	if err != nil || again.Moved != 0 || again.Movies != 0 {
		t.Fatalf("second run: %+v %v", again, err)
	}
	// a stream of a film that is in the library already joins its title
	dup, err := st.Import(ctx, []store.ImportEntry{
		{Name: "Quiet Valley copy", Group: group, Type: "vod", URL: "http://films-" + tag + ".example/movie/u/p/1.mkv"},
	}, store.ImportOptions{})
	if err != nil || dup.Created != 0 {
		t.Fatalf("a library film is not imported as a stream: %+v %v", dup, err)
	}
	var sid int64
	if err := pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url, stream_type, category_id) VALUES ('Quiet Valley copy', $1, $2, 'vod', (SELECT id FROM categories WHERE name = $3)) RETURNING id`,
		"qv-copy-"+tag, "http://films-"+tag+".example/movie/u/p/1.mkv", group).Scan(&sid); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO stream_categories (stream_id, category_id) SELECT $1, id FROM categories WHERE name = $2`, sid, group); err != nil {
		t.Fatal(err)
	}
	joined, err := h.moveToMovies(ctx, map[int64]bool{sid: true}, false)
	if err != nil || joined.Moved != 1 {
		t.Fatalf("join: %+v %v", joined, err)
	}
	if got, _, err := st.MovedStream(ctx, sid); err != nil || got != item {
		t.Fatalf("the copy joined %d, want %d (%v)", got, item, err)
	}
	var titles int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM vod_files WHERE source_url = $1`, "http://films-"+tag+".example/movie/u/p/1.mkv").Scan(&titles); err != nil || titles != 1 {
		t.Fatalf("files of the film: %d %v", titles, err)
	}
}

// TestVODStreamsToLibrary: whichever way VOD streams came in, they become
// library titles without anyone moving them (RunVODLibrary → vodToLibrary):
// the episodes a series of Series, the film a title of Movies – and the mark
// RunVODLibrary watches changes with them.
func TestVODStreamsToLibrary(t *testing.T) {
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
	st := store.New(pool)
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st, h.c = st, c
	tag := words.Digits(8)
	group := "Auto library " + tag
	host := "http://auto-" + tag + ".example/"
	var libsBefore []int
	if rows, err := pool.Query(ctx, `SELECT id FROM vod_libraries`); err == nil {
		for rows.Next() {
			var id int
			_ = rows.Scan(&id)
			libsBefore = append(libsBefore, id)
		}
		rows.Close()
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = pool.Exec(c, `DELETE FROM streams WHERE source_url LIKE $1`, host+"%")
		_, _ = pool.Exec(c, `DELETE FROM vod_items WHERE id IN (SELECT item_id FROM vod_files WHERE source_url LIKE $1)`, host+"%")
		_, _ = pool.Exec(c, `DELETE FROM vod_libraries WHERE NOT (id = ANY($1))`, libsBefore)
		_, _ = pool.Exec(c, `DELETE FROM categories WHERE name = $1`, group)
	})
	before, err := st.VODStreamMark(ctx)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.Import(ctx, []store.ImportEntry{
		{Name: "Lantern Coast (2019)", Group: group, Type: "vod", URL: host + "movie/u/p/1.mp4"},
		{Name: "Paper Harbour S01 E01", Group: group, Type: "vod", URL: host + "series/u/p/2.mp4"},
		{Name: "Paper Harbour S01 E02", Group: group, Type: "vod", URL: host + "series/u/p/3.mp4"},
	}, store.ImportOptions{DefaultLanguage: "en-US"})
	if err != nil || res.Created != 3 {
		t.Fatalf("import: %+v %v", res, err)
	}
	if after, err := st.VODStreamMark(ctx); err != nil || after == before {
		t.Fatalf("the mark did not change: %q %q %v", before, after, err)
	}
	want := map[int64]bool{}
	for _, id := range res.CreatedIDs {
		want[id] = true
	}
	ser, err := h.moveToSeries(ctx, want, false)
	if err != nil || ser.Moved != 2 || ser.Series != 1 || ser.Episodes != 2 {
		t.Fatalf("series: %+v %v", ser, err)
	}
	// the old episode ids keep playing their episode
	var eps int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM stream_moved m JOIN vod_files f ON f.episode_id = m.episode_id AND f.item_id = m.item_id
		WHERE m.stream_id = ANY($1) AND f.source_url LIKE $2`, res.CreatedIDs, host+"series/%").Scan(&eps); err != nil || eps != 2 {
		t.Fatalf("episode moves recorded: %d %v", eps, err)
	}
	mov, err := h.moveToMovies(ctx, want, false)
	if err != nil || mov.Moved != 1 {
		t.Fatalf("movies: %+v %v", mov, err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM streams WHERE source_url LIKE $1`, host+"%").Scan(&left); err != nil || left != 0 {
		t.Fatalf("streams left: %d %v", left, err)
	}
	// one number everywhere: Movies counts the moved film, Series the series
	for kind, n := range map[string]int{"movie": 1, "series": 1} {
		if s, err := st.TitleStats(ctx, store.TitleQuery{Kind: kind, Q: map[string]string{"movie": "Lantern Coast", "series": "Paper Harbour"}[kind]}); err != nil || s.InLibrary != n {
			t.Fatalf("%s stats: %+v %v", kind, s, err)
		}
	}
	// a title TMDB found nothing for is counted for the sidebar, a temporary error is not
	nm0, err := st.NoMatchCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var item int64
	if err := pool.QueryRow(ctx, `SELECT item_id FROM vod_files WHERE source_url = $1`, host+"movie/u/p/1.mp4").Scan(&item); err != nil {
		t.Fatal(err)
	}
	if err := st.ItemMetadataRetry(ctx, item, "timeout"); err != nil {
		t.Fatal(err)
	}
	if nm, _ := st.NoMatchCounts(ctx); nm.Movies != nm0.Movies {
		t.Fatalf("a temporary error counted: %+v", nm)
	}
	if err := st.ItemMetadataFailed(ctx, item, "no match"); err != nil {
		t.Fatal(err)
	}
	if nm, _ := st.NoMatchCounts(ctx); nm.Movies != nm0.Movies+1 {
		t.Fatalf("not matched: %+v (before %+v)", nm, nm0)
	}
}
