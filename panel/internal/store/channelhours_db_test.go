package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestTopChannelsDay: the last 24 hours reach back into yesterday; a panel
// that counts by the hour only since today shows today's whole day.
func TestTopChannelsDay(t *testing.T) {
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
	s := New(pool)
	clean := func() {
		_, _ = pool.Exec(ctx, `TRUNCATE stat_channels, stat_channel_hours`)
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug = 'hours-demo'`)
	}
	clean()
	defer clean()
	if _, err := pool.Exec(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ('Demo One', 'hours-demo', 'http://example.test/1')`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 5, 6, 1, 10, 0, 0, time.UTC) // ten past one: today has 70 minutes
	add := func(at time.Time, minutes, peak int) {
		t.Helper()
		one := func(n int) map[string]int { return map[string]int{"hours-demo": n} }
		day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
		if err := s.AddChannelMinutes(ctx, day, one(minutes), one(peak), one(1)); err != nil {
			t.Fatal(err)
		}
		if err := s.AddChannelHour(ctx, at, one(minutes), one(peak)); err != nil {
			t.Fatal(err)
		}
	}
	top := func() (minutes, peak int) {
		t.Helper()
		list, err := s.TopChannelsDay(ctx, now, time.Date(2026, 5, 6, 0, 0, 0, 0, time.UTC), 15)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 0 {
			return 0, 0
		}
		return list[0].ViewerMinutes, list[0].Peak
	}
	add(now.Add(-5*time.Minute), 10, 2)
	// counted by the day alone, before the update
	if _, err := pool.Exec(ctx, `UPDATE stat_channels SET viewer_minutes = viewer_minutes + 7`); err != nil {
		t.Fatal(err)
	}
	if m, _ := top(); m != 17 {
		t.Errorf("on the day of the update: %d minutes, want today's 17", m)
	}
	add(now.Add(-26*time.Hour), 1000, 50) // too old
	add(now.Add(-5*time.Hour), 300, 9)    // yesterday evening
	if m, p := top(); m != 310 || p != 9 {
		t.Errorf("the last 24 hours: %d minutes, peak %d; want 310 and 9", m, p)
	}
	add(now.Add(30*time.Hour), 1, 1) // what is older than two days goes
	var old int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM stat_channel_hours WHERE hour < $1`, now.Add(-20*time.Hour)).Scan(&old); err != nil || old != 0 {
		t.Errorf("%d old hours stay (%v)", old, err)
	}
	for _, l := range LogTables {
		if l.Key == "stats_channels" {
			if err := s.ClearLog(ctx, l); err != nil {
				t.Fatal(err)
			}
		}
	}
	if m, _ := top(); m != 0 {
		t.Errorf("after clearing the statistics: %d minutes", m)
	}
}
