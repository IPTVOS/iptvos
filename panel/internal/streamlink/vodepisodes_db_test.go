package streamlink

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"testing"
	"time"

	paneldb "github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestVODTitleEpisodes (IPTVOS_TEST_DATABASE_URL): a file of two episodes is
// both of them and goes with both; {tmdb-…} in a file's name is the series.
func TestVODTitleEpisodes(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := paneldb.Connect(ctx, paneldb.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := paneldb.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	e := &Engine{o: Options{Pool: pool}, d: db{pool}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	e.vod.init()
	tag := strconv.FormatInt(time.Now().UnixNano()%1e9, 10)
	var lib int
	if err := pool.QueryRow(ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'series', 'remote') RETURNING id`, "ep-"+tag).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files WHERE source_ref = $1`, "ep-"+tag)
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib)
	})
	add := func(name string) VODFile {
		t.Helper()
		f := VODFile{Kind: "series", LibraryID: &lib, Name: name, Duration: 5400}
		if err := pool.QueryRow(ctx, `INSERT INTO engine_vod_files (kind, library_id, source, source_ref, name, state, ready_at) VALUES ('series', $1, 'upload', $2, $3, 'ready', now()) RETURNING id`,
			lib, "ep-"+tag, name).Scan(&f.ID); err != nil {
			t.Fatal(err)
		}
		if err := e.vodTitle(ctx, &f); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := pool.Exec(ctx, `UPDATE engine_vod_files SET item_id = $2, episode_id = $3 WHERE id = $1`, f.ID, f.ItemID, f.EpisodeID); err != nil {
			t.Fatal(err)
		}
		e.vod.byNum[f.Num()] = f
		return f
	}
	episodes := func(item int64) map[string]int64 {
		t.Helper()
		out := map[string]int64{}
		rows, err := pool.Query(ctx, `SELECT id, season, episode FROM vod_episodes WHERE item_id = $1`, item)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var s, n int
			if err := rows.Scan(&id, &s, &n); err != nil {
				t.Fatal(err)
			}
			out[fmt.Sprintf("%dx%d", s, n)] = id
		}
		return out
	}

	double := add("Example Show (2019) {tmdb-4711} S01E01E02.mkv")
	single := add("Example Show {tmdb-4711} T01E03.mkv")
	if *single.ItemID != *double.ItemID {
		t.Fatal("two names with one TMDB id are two series")
	}
	eps := episodes(*double.ItemID)
	if len(eps) != 3 || *double.EpisodeID != eps["1x1"] || *single.EpisodeID != eps["1x3"] {
		t.Fatalf("episodes %v", eps)
	}
	for name, want := range map[string]int64{"1x1": eps["1x1"], "1x2": eps["1x1"], "1x3": eps["1x3"]} {
		if got := e.fileEpisode(ctx, eps[name]); got != want {
			t.Errorf("%s plays episode id %d, want %d", name, got, want)
		}
	}
	names, err := e.d.vodTitles(ctx)
	if err != nil || names[double.ID] != "Example Show · S01E01–E02" || names[single.ID] != "Example Show · S01E03" {
		t.Errorf("names %q %q %v", names[double.ID], names[single.ID], err)
	}
	if err := e.d.dropVODTitle(ctx, double); err != nil {
		t.Fatal(err)
	}
	if eps := episodes(*single.ItemID); len(eps) != 1 || eps["1x3"] == 0 {
		t.Errorf("after the file was deleted: %v", eps)
	}
}
