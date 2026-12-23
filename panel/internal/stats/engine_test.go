package stats

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
	"github.com/IPTVOS/iptvos/panel/internal/sysmon"
)

// fakeEngine hands out made-up minutes.
type fakeEngine struct {
	minute func() streamlink.StatMinute
	taken  int
}

func (f *fakeEngine) StatMinute() streamlink.StatMinute {
	f.taken++
	return f.minute()
}

// TestEngineMinutesStored (#82): on 2.0 the statistics store the engine's
// minutes (made from the servers' 5 s reports) in the usual rows: "main"
// with every viewer and line, a row per other stream server with its rates,
// the channel's viewer minutes, peak and starts per day, the restream
// check's minutes. Five minutes make one 5-minute row: the peaks stay
// peaks, the rates are averaged. Runs against a throwaway database.
func TestEngineMinutesStored(t *testing.T) {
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	clean := func() {
		exec(`TRUNCATE stat_samples, stat_channels`)
		exec(`DELETE FROM streams WHERE stream_slug = 'engstat-news'`)
	}
	clean()
	defer clean()
	var ch int64
	if err := pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ('News', 'engstat-news', 'http://example.test/news') RETURNING id`).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute, ConnWindow: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := i18n.Load("en")
	s := New(st, c, sysmon.New(sysmon.Options{}), i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil))), nil)

	n := 0
	eng := &fakeEngine{minute: func() streamlink.StatMinute {
		n++
		return streamlink.StatMinute{Samples: 12, Viewers: 2 + n%2, Lines: 2, VOD: 1,
			Servers: []streamlink.StatServer{
				{ID: 6, Name: "Main", Main: true, Viewers: 1, OutKbps: 900},
				{ID: 7, Name: "lb-one", Viewers: 2, OutKbps: 1000 * n, InKbps: 500},
			},
			Channels: map[int64]streamlink.StatChannel{ch: {ViewerMinutes: 1, Peak: 1 + n%2, Starts: 1, Lines: []int64{41}},
				999_999_999: {ViewerMinutes: 5, Peak: 5}}, // a channel deleted meanwhile
			Watching: []streamlink.StatVOD{{Line: 42, ItemID: 8, EpisodeID: 9}}}
	}}
	s.SetEngine(eng)
	servers := map[string]*acc{}
	minutes, peaks, starts := map[string]int{}, map[string]int{}, map[string]int{}
	for range flushEvery {
		s.sample(ctx, servers, minutes, peaks, starts)
	}
	s.flush(ctx, servers, minutes, peaks, starts)

	var viewers, lines, vod int
	if err := pool.QueryRow(ctx, `SELECT viewers, lines, vod FROM stat_samples WHERE server = 'main'`).Scan(&viewers, &lines, &vod); err != nil {
		t.Fatal(err)
	}
	if viewers != 3 || lines != 2 || vod != 1 {
		t.Errorf("main: %d viewers, %d lines, %d vod; want the peaks 3, 2, 1", viewers, lines, vod)
	}
	var name string
	var lbViewers, tx, rx int
	if err := pool.QueryRow(ctx, `SELECT name, viewers, tx_kbps, rx_kbps FROM stat_samples WHERE server = 'engine-7'`).Scan(&name, &lbViewers, &tx, &rx); err != nil {
		t.Fatal(err)
	}
	if name != "lb-one" || lbViewers != 2 || tx != 3000 || rx != 500 {
		t.Errorf("engine-7: %s %d viewers, %d/%d kbit/s; want lb-one, 2, the average 3000 out, 500 in", name, lbViewers, tx, rx)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM stat_samples WHERE server = 'engine-6'`).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("the panel's own server has a row of its own (%d, %v): its traffic is main's", rows, err)
	}
	var mins, peak, st5 int
	if err := pool.QueryRow(ctx, `SELECT viewer_minutes, peak, starts FROM stat_channels WHERE stream_id = $1`, ch).Scan(&mins, &peak, &st5); err != nil {
		t.Fatal(err)
	}
	if mins != 5 || peak != 2 || st5 != 5 {
		t.Errorf("channel: %d minutes, peak %d, %d starts; want 5, 2, 5", mins, peak, st5)
	}
	wm, err := c.WatchMinutes(ctx, time.Now().UTC().Format("20060102"))
	if err != nil {
		t.Fatal(err)
	}
	if wm[41] != 5 || wm[42] != 5 {
		t.Errorf("watch minutes %v; want lines 41 and 42 five each", wm)
	}
	if s.vodMinutes[8] != 5 || len(s.vodMinutes) != 1 {
		t.Errorf("VOD ranking minutes %v; want the series 8 five times", s.vodMinutes)
	}
}
