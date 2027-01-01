package store

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestTitles: library items and VOD streams in one list. Runs against a
// throwaway database (IPTVOS_TEST_DATABASE_URL), migrated here.
func TestTitles(t *testing.T) {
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
	name, kind := "Titles test", "movie"
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, lib.ID) }()
	exec := func(q string, args ...any) {
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	// two in the library; one not matched
	exec(`INSERT INTO vod_items (library_id, kind, folder, title, year, tmdb_id) VALUES ($1, 'movie', 'a', 'Alpha', 2001, 11), ($1, 'movie', 'c', 'Gamma', 2003, 33)`, lib.ID)
	exec(`INSERT INTO vod_items (library_id, kind, folder, title, metadata_error, metadata_at) VALUES ($1, 'movie', 'x', 'Xyz', 'no TMDB match', now())`, lib.ID) // a final failure (ItemMetadataFailed)

	q := TitleQuery{Kind: "movie", LibraryID: lib.ID, Sort: "title", Limit: 50}
	list, total, err := s.Titles(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(list) != 3 {
		t.Fatalf("total %d: %+v", total, list)
	}
	if a := list[0]; a.Title != "Alpha" || a.ItemID == nil || a.Key != "item:"+itoa64(*a.ItemID) {
		t.Fatalf("alpha: %+v", a)
	}
	if x := list[2]; x.Title != "Xyz" || !x.NoMatch || x.TMDB != 0 || x.Key == "" {
		t.Fatalf("xyz: %+v", x)
	}
	counts, err := s.TitleCounts(ctx, q)
	if err != nil || counts["all"] != 3 || counts["library"] != 3 || counts["nomatch"] != 1 || counts["empty"] != 3 {
		t.Fatalf("counts %v %v", counts, err)
	}
	q.State = "nomatch"
	if list, total, _ := s.Titles(ctx, q); total != 1 || list[0].Title != "Xyz" {
		t.Fatalf("nomatch: %d %+v", total, list)
	}
	st, err := s.TitleStats(ctx, q)
	if err != nil || st.Titles != 3 || st.InLibrary != 3 {
		t.Fatalf("stats %+v %v", st, err)
	}
	q.State, q.Sort, q.Res = "", "size", "1080"
	if _, total, err := s.Titles(ctx, q); err != nil || total != 0 {
		t.Fatalf("res filter: %d %v", total, err)
	}

	// every movie in one place, with its source (#450): a remote title (its
	// URL is a file), one of them brought by the XUI importer, VOD streams
	// of a one-off playlist (M3U), a provider and the XUI importer; an adult
	// VOD stream stays out
	var remote int
	if err := pool.QueryRow(ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ('Unify remote', 'movie', 'remote') RETURNING id`).Scan(&remote); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, remote) }()
	var rItem, xItem int64
	if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title, tmdb_id) VALUES ($1, 'movie', 'r', 'Unify Remote', 44) RETURNING id`, remote).Scan(&rItem); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title, tmdb_id) VALUES ($1, 'movie', 'x', 'Unify XUI', 55) RETURNING id`, remote).Scan(&xItem); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO vod_files (item_id, rel_path, size, mtime, source_url) VALUES ($1, '', 0, 0, 'http://203.0.113.5/movie/a.mp4'), ($2, '', 0, 0, 'http://203.0.113.5/movie/b.mp4')`, rItem, xItem)
	exec(`INSERT INTO xui_import_map (source, kind, xui_id, local_id) VALUES ('unify-test', 'movie', 9001, $1)`, xItem)
	exec(`INSERT INTO streams (name, stream_slug, source_url, stream_type) VALUES ('Unify Stream', 'unify-stream', 'http://203.0.113.5/movie/c.mp4', 'vod'),
		('Unify Adult', 'unify-adult', 'http://203.0.113.5/movie/d.mp4', 'vod'), ('Unify Live', 'unify-live', 'http://203.0.113.5/live/e.ts', 'live'),
		('Unify XStream', 'unify-xstream', 'http://203.0.113.5/movie/f.mp4', 'vod')`)
	var prov int64
	if err := pool.QueryRow(ctx, `INSERT INTO providers (name, url_enc) VALUES ('Unify provider', 'x') RETURNING id`).Scan(&prov); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO streams (name, stream_slug, source_url, stream_type, provider_id) VALUES ('Unify Prov', 'unify-prov', 'http://203.0.113.5/movie/g.mp4', 'vod', $1)`, prov)
	exec(`INSERT INTO xui_import_map (source, kind, xui_id, local_id) SELECT 'unify-test', 'stream', 9002, id FROM streams WHERE stream_slug = 'unify-xstream'`)
	var adultCat int
	if err := pool.QueryRow(ctx, `INSERT INTO categories (name, category_type, is_adult) VALUES ('Unify adult', 'vod', true) RETURNING id`).Scan(&adultCat); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO stream_categories (stream_id, category_id) SELECT id, $1 FROM streams WHERE stream_slug = 'unify-adult'`, adultCat)
	u := TitleQuery{Kind: "movie", Q: "Unify", Sort: "title", Limit: 50}
	list, total, err = s.Titles(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || len(list) != 5 {
		t.Fatalf("unified: %d %+v", total, list)
	}
	if p := list[0]; p.Title != "Unify Prov" || p.Source != SourceProvider || p.Provider != "Unify provider" || p.StreamID == nil {
		t.Fatalf("provider stream: %+v", p)
	}
	if r := list[1]; r.Title != "Unify Remote" || r.Source != SourceRemote || r.Files != 1 || r.LibraryName != "Unify remote" {
		t.Fatalf("remote title: %+v", r)
	}
	if st := list[2]; st.Title != "Unify Stream" || st.Source != SourceM3U || st.StreamID == nil || st.Key != "stream:"+itoa64(*st.StreamID) || st.ItemID != nil || st.Provider != "" {
		t.Fatalf("stream: %+v", st)
	}
	if x := list[3]; x.Title != "Unify XStream" || x.Source != SourceXUI || x.StreamID == nil {
		t.Fatalf("xui stream: %+v", x)
	}
	if x := list[4]; x.Title != "Unify XUI" || x.Source != SourceXUI {
		t.Fatalf("xui title: %+v", x)
	}
	counts, err = s.TitleCounts(ctx, u)
	if err != nil || counts["source:stream"] != 3 || counts["source:m3u"] != 1 || counts["source:provider"] != 1 || counts["source:xui"] != 2 || counts["source:remote"] != 1 ||
		counts["source:external"] != 5 || counts["library"] != 5 || counts["empty"] != 0 {
		t.Fatalf("unified counts %v %v", counts, err)
	}
	// the counts are what each choice shows with the other filters as they are
	exec(`UPDATE vod_files SET resolution = 1080 WHERE item_id = $1`, rItem)
	for _, f := range []TitleQuery{{Res: "1080"}, {Res: "unknown"}, {Res: "1080", State: "nomatch"}, {Source: SourceStream, Res: "unknown"}} {
		f.Kind, f.Q, f.Limit = u.Kind, u.Q, u.Limit
		counts, err := s.TitleCounts(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		shown := func(what string, f TitleQuery) {
			t.Helper()
			if _, total, err := s.Titles(ctx, f); err != nil || total != counts[what] {
				t.Errorf("%+v: %s says %d, the list has %d (%v)", f, what, counts[what], total, err)
			}
		}
		for _, state := range []string{"all", "empty", "nomatch", "missing", "faulty"} {
			g := f
			g.State = state
			shown(state, g)
		}
		for _, src := range []string{SourceFiles, SourceRemote, SourceStream, SourceExternal} {
			g := f
			g.Source = src
			shown("source:"+src, g)
		}
	}
	// one number everywhere: the library titles and the VOD streams (not the adult one)
	if st, err := s.TitleStats(ctx, TitleQuery{Kind: "movie", Q: "Unify"}); err != nil || st.InLibrary != 5 || st.Files != 2 {
		t.Fatalf("stats with the streams: %+v %v", st, err)
	}
	u.Source = SourceStream
	if _, total, _ := s.Titles(ctx, u); total != 3 {
		t.Fatalf("every VOD stream: %d", total)
	}
	u.Source = SourceM3U
	if list, total, _ := s.Titles(ctx, u); total != 1 || list[0].Title != "Unify Stream" {
		t.Fatalf("source filter: %d %+v", total, list)
	}
	u.Source = SourceExternal // the "M3U" badge: every source but the servers' files
	if list, total, _ := s.Titles(ctx, u); total != 5 || slices.ContainsFunc(list, func(t Title) bool { return t.Source == SourceFiles }) {
		t.Fatalf("external: %d %+v", total, list)
	}
	u.Source, u.Res = "", "sd"
	if _, total, _ := s.Titles(ctx, u); total != 0 {
		t.Fatalf("a URL is not SD: %d", total)
	}
	u.Res, u.LibraryID = "", remote
	if _, total, _ := s.Titles(ctx, u); total != 2 {
		t.Fatalf("one library: no streams, %d", total)
	}
	if _, total, _ := s.Titles(ctx, TitleQuery{Kind: "series", Q: "Unify", Limit: 50}); total != 0 {
		t.Fatalf("series hold no VOD streams: %d", total)
	}

	// the M3U playlist's episodes: only those with a file, in order, with the container
	var sLib int
	if err := pool.QueryRow(ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ('Unify shows', 'series', 'remote') RETURNING id`).Scan(&sLib); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, sLib) }()
	var show, e1, e2, e3 int64
	if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'series', 's', 'Unify Show') RETURNING id`, sLib).Scan(&show); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		se, ep int
		id     *int64
	}{{1, 2, &e2}, {1, 1, &e1}, {2, 1, &e3}} {
		if err := pool.QueryRow(ctx, `INSERT INTO vod_episodes (item_id, season, episode) VALUES ($1, $2, $3) RETURNING id`, show, x.se, x.ep).Scan(x.id); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO vod_files (item_id, episode_id, rel_path, size, mtime, source_url, container) VALUES ($1, $2, '', 0, 0, 'http://203.0.113.5/series/1.mkv', 'mkv'),
		($1, $3, '', 0, 0, 'http://203.0.113.5/series/2.mp4', 'mp4')`, show, e2, e1)
	eps, err := s.PlaylistEpisodes(ctx, []int64{show, 0})
	if err != nil || len(eps[show]) != 2 || eps[show][0].ID != e1 || eps[show][1].ID != e2 || eps[show][1].Container != "mkv" || eps[show][0].Container != "mp4" {
		t.Fatalf("playlist episodes: %+v %v (e3 %d has no file)", eps, err, e3)
	}
}
