package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestVODOSQueries: the overview's queries run (an empty database is enough
// for the SQL; IPTVOS_TEST_DATABASE_URL).
func TestVODOSQueries(t *testing.T) {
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
	days, err := s.VODAddedPerDay(ctx, 30, "UTC")
	if err != nil || len(days) != 30 {
		t.Fatalf("added per day: %d %v", len(days), err)
	}
	if _, err := s.VODActivity(ctx); err != nil {
		t.Fatal(err)
	}
	s.DuplicateMovies(ctx)
	if _, err := s.TitleStats(ctx, TitleQuery{Kind: "series"}); err != nil {
		t.Fatal(err)
	}
}

// TestVODAddedByPanelDay: the titles of the chart are counted by the panel's
// calendar day.
func TestVODAddedByPanelDay(t *testing.T) {
	ctx, pool, st := figuresDB(t)
	loc, _ := time.LoadLocation("Pacific/Auckland")
	now := time.Now().In(loc)
	// a quarter past midnight there: the day before in UTC
	at := time.Date(now.Year(), now.Month(), now.Day()-2, 0, 15, 0, 0, loc)
	var lib int
	if err := pool.QueryRow(ctx, `INSERT INTO vod_libraries (name, kind) VALUES ('added-day', 'movie') RETURNING id`).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM vod_libraries WHERE id = $1`, lib) })
	if _, err := pool.Exec(ctx, `INSERT INTO vod_items (library_id, kind, folder, title, added_at) VALUES ($1, 'movie', 'a', 'A', $2)`, lib, at); err != nil {
		t.Fatal(err)
	}
	days, err := st.VODAddedPerDay(ctx, 30, loc.String())
	if err != nil || len(days) != 30 || days[29].Day != now.Format("2006-01-02") {
		t.Fatalf("days %+v: %v", days, err)
	}
	for _, d := range days {
		if want := d.Day == at.Format("2006-01-02"); (d.Movies > 0) != want {
			t.Errorf("%s: %d movies", d.Day, d.Movies)
		}
	}
}
