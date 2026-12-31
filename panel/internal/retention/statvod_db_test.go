package retention

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestRetentionOfFilmStatistics: the plays per film and day are kept as long
// as the other statistics, not forever.
func TestRetentionOfFilmStatistics(t *testing.T) {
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
	var lib, item int64
	if err := pool.QueryRow(ctx, `INSERT INTO vod_libraries (name, kind) VALUES ('Retention test', 'movie') RETURNING id`).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM vod_libraries WHERE id = $1`, lib) }()
	if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, title, folder) VALUES ($1, 'movie', 'Sample Movie', 'sample') RETURNING id`, lib).Scan(&item); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO stat_vod (day, item_id, plays) SELECT current_date - d, $1, 1 FROM unnest('{1,200,500}'::int[]) d`, item); err != nil {
		t.Fatal(err)
	}
	s, v := store.New(pool), settings.Values{RetainStatsDays: 400}
	for _, l := range store.LogTables {
		if d := v.RetainDays(l.Key); d > 0 {
			if _, err := s.PruneLog(ctx, l, time.Now().AddDate(0, 0, -d)); err != nil {
				t.Fatal(err)
			}
		}
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM stat_vod WHERE item_id = $1`, item).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("%d days are kept, want the 2 of the last 400 days", n)
	}
	if _, err := s.LogStats(ctx); err != nil {
		t.Fatal(err)
	}
}
