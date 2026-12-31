package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestEPGOpenEnds: a programme the guide gives no end runs until the
// channel's next one, also when that comes in a later part of the guide; one
// with an end keeps it, and so does the last one or one before a long gap.
func TestEPGOpenEnds(t *testing.T) {
	dsn := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dsn, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	var id int
	if err := pool.QueryRow(ctx, `INSERT INTO epg_sources (name, url) VALUES ('Open ends', '') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE id = $1`, id) }()
	t0 := time.Now().UTC().Truncate(time.Hour)
	at := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }
	p := func(ch string, start int, open bool) EPGProgramme {
		return EPGProgramme{ChannelID: ch, Start: at(start), Stop: at(start + 30), Title: "x", Open: open}
	}
	if _, _, err := s.ReplaceEPGParts(ctx, id, func(e *EPGParts) error {
		if err := e.Add([]EPGChannel{{ChannelID: "a"}, {ChannelID: "b"}}, []EPGProgramme{p("a", 0, true), p("b", 0, false), p("a", 90, true)}); err != nil {
			return err
		}
		return e.Add(nil, []EPGProgramme{p("a", 100, true), p("b", 90, false), p("a", 1000, true)})
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		ch          string
		start, stop int
	}{{"a", 0, 90}, {"a", 90, 100}, {"a", 100, 130}, {"a", 1000, 1030}, {"b", 0, 30}} {
		var stop time.Time
		if err := pool.QueryRow(ctx, `SELECT stop FROM epg_programmes WHERE source_id = $1 AND channel_id = $2 AND start = $3`, id, c.ch, at(c.start)).Scan(&stop); err != nil || !stop.Equal(at(c.stop)) {
			t.Errorf("%+v: ends at %v (%v)", c, stop.Sub(t0), err)
		}
	}
}
