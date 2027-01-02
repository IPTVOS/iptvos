package events

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func dbStore(t *testing.T) (*store.Store, context.Context) {
	t.Helper()
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`TRUNCATE stream_events RESTART IDENTITY`, `DELETE FROM streams WHERE stream_slug LIKE 'evt-%'`,
		`DELETE FROM engine_servers WHERE name LIKE 'evt-%'`, `DELETE FROM providers WHERE name LIKE 'evt-%'`} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	return store.New(pool), ctx
}

// The recorder against the database: rows, the flap count, the list with
// its names and filters, "now", the restart, the restored backup, the limit.
func TestEventsInDatabase(t *testing.T) {
	st, ctx := dbStore(t)
	pool := st.Pool()
	var stream, stream2, prov int64
	var server int64
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ('Evt One', 'evt-one', '') RETURNING id`).Scan(&stream))
	must(pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ('Evt Two', 'evt-two', '') RETURNING id`).Scan(&stream2))
	must(pool.QueryRow(ctx, `INSERT INTO providers (name, url_enc) VALUES ('evt-feed', '') RETURNING id`).Scan(&prov))
	must(pool.QueryRow(ctx, `INSERT INTO engine_servers (name) VALUES ('evt-edge') RETURNING id`).Scan(&server))

	now := time.Now().Truncate(time.Second)
	r := New(st, nil)
	r.now = func() time.Time { return now }
	k := Key{Kind: Down, Stream: stream, Server: uint32(server)}
	for i := 0; i < 3; i++ { // flaps three times
		r.Begin(Event{Key: k, Provider: prov, Detail: "HTTP 403"})
		r.Flush(ctx)
		now = now.Add(time.Minute)
		r.End(k, time.Time{})
		r.Flush(ctx)
		now = now.Add(time.Minute)
	}
	r.Begin(Event{Key: Key{Kind: Backup, Stream: stream2, Server: uint32(server)}, Provider: prov})
	r.Begin(Event{Key: Key{Kind: ServerAway, Server: uint32(server)}})
	r.Flush(ctx)

	all, err := st.StreamEvents(ctx, store.StreamEventFilter{}, 50)
	must(err)
	if len(all) != 3 {
		t.Fatalf("%d rows, want 3", len(all))
	}
	var flap store.StreamEvent
	for _, e := range all {
		if e.Kind == Down {
			flap = e
		}
	}
	if flap.Hits != 3 || flap.Open || flap.StreamName != "Evt One" || flap.ServerName != "evt-edge" || flap.ProviderName != "evt-feed" || flap.Detail != "HTTP 403" {
		t.Fatalf("flapping row: %+v", flap)
	}
	for name, c := range map[string]struct {
		f    store.StreamEventFilter
		want int
	}{
		"now":      {store.StreamEventFilter{Open: true}, 2},
		"kind":     {store.StreamEventFilter{Kind: Backup}, 1},
		"severity": {store.StreamEventFilter{Severity: Critical}, 2},
		"server":   {store.StreamEventFilter{Server: server}, 3},
		"provider": {store.StreamEventFilter{Provider: prov}, 2},
		"stream":   {store.StreamEventFilter{Stream: stream2}, 1},
		"name":     {store.StreamEventFilter{Text: "evt tw"}, 1},
		"detail":   {store.StreamEventFilter{Text: "403"}, 1},
		"like":     {store.StreamEventFilter{Text: "%"}, 0},
		"since":    {store.StreamEventFilter{Since: now.Add(time.Hour)}, 2}, // the two open ones
	} {
		got, err := st.StreamEvents(ctx, c.f, 50)
		must(err)
		if len(got) != c.want {
			t.Errorf("filter %s: %d rows, want %d", name, len(got), c.want)
		}
	}
	// a problem that lasts is there in every time asked for, however long ago
	// it began, and stands before what is over
	old := New(st, nil)
	old.now = func() time.Time { return now.Add(-30 * time.Hour) }
	old.Begin(Event{Key: Key{Kind: Frozen, Stream: stream2, Server: uint32(server)}})
	old.Flush(ctx)
	day := store.StreamEventFilter{Since: now.Add(-24 * time.Hour)}
	got, err := st.StreamEvents(ctx, day, 50)
	must(err)
	if len(got) != 4 || !got[2].Open || got[2].Kind != Frozen || got[3].Open {
		t.Fatalf("the last 24 hours without the outage of 30 hours, or not first: %+v", got)
	}
	if _, kinds, err := st.StreamEventCounts(ctx, day); err != nil || kinds[Frozen] != 1 {
		t.Fatalf("counts of the last 24 hours: %v %v", kinds, err)
	}
	old.End(Key{Kind: Frozen, Stream: stream2, Server: uint32(server)}, now.Add(-29*time.Hour))
	old.Flush(ctx)
	if got, err = st.StreamEvents(ctx, day, 50); err != nil || len(got) != 3 {
		t.Fatalf("one that ended 29 hours ago is in the last 24: %d rows, %v", len(got), err)
	}
	_, err = pool.Exec(ctx, `DELETE FROM stream_events WHERE kind = 'frozen'`)
	must(err)

	sev, kinds, err := st.StreamEventCounts(ctx, store.StreamEventFilter{Kind: Backup})
	must(err)
	if sev[Warning] != 1 || sev[Critical] != 0 || kinds[Down] != 1 || kinds[Backup] != 1 || kinds[ServerAway] != 1 {
		t.Fatalf("counts: %v %v", sev, kinds)
	}

	// the panel restarts: the backup is confirmed, the server is back
	r2 := New(st, nil)
	r2.now = func() time.Time { return now }
	r2.adopt(ctx)
	now = now.Add(10 * time.Second)
	r2.Begin(Event{Key: Key{Kind: Backup, Stream: stream2, Server: uint32(server)}})
	now = now.Add(adoptGrace)
	r2.Flush(ctx)
	open, err := st.OpenStreamEvents(ctx)
	must(err)
	if len(open) != 1 || open[0].Kind != Backup || open[0].Hits != 1 {
		t.Fatalf("open after the restart: %+v", open)
	}

	// a backup was restored under the running panel: the id of the open row is
	// another problem's now. It is left alone and the open problem gets its own row.
	must2 := func(_ any, err error) { t.Helper(); must(err) }
	must2(pool.Exec(ctx, `UPDATE stream_events SET kind = 'frozen', stream_id = $2, open = false WHERE id = $1`, open[0].ID, stream))
	now = now.Add(time.Minute)
	r2.End(Key{Kind: Backup, Stream: stream2, Server: uint32(server)}, time.Time{})
	r2.Begin(Event{Key: Key{Kind: Backup, Stream: stream2, Server: uint32(server)}})
	r2.Flush(ctx)
	r2.Flush(ctx)
	var kind string
	must(pool.QueryRow(ctx, `SELECT kind FROM stream_events WHERE id = $1`, open[0].ID).Scan(&kind))
	if kind != "frozen" {
		t.Fatalf("another problem's row was overwritten: %s", kind)
	}
	open, err = st.OpenStreamEvents(ctx)
	must(err)
	if len(open) != 1 || open[0].Kind != Backup || open[0].Stream != stream2 {
		t.Fatalf("after the restore: %+v", open)
	}

	// the hard limit deletes the oldest closed rows and never an open one
	n, err := st.TrimStreamEvents(ctx, 1)
	must(err)
	left, err := st.StreamEvents(ctx, store.StreamEventFilter{}, 50)
	must(err)
	if n == 0 || len(left) != 1 || !left[0].Open {
		t.Fatalf("trim deleted %d, left %+v", n, left)
	}
	// the retention takes closed rows only
	must2(pool.Exec(ctx, `UPDATE stream_events SET last_at = now() - interval '30 days', first_at = now() - interval '30 days'`))
	for _, lt := range store.LogTables {
		if lt.Key == "events" {
			must2(pool.Exec(ctx, `DELETE FROM `+lt.Table+` WHERE `+lt.Where, time.Now().Add(-14*24*time.Hour)))
		}
	}
	if left, _ := st.StreamEvents(ctx, store.StreamEventFilter{}, 50); len(left) != 1 {
		t.Fatalf("the retention deleted an open problem")
	}
}

// TestEventsWriteCost measures what the events cost with 20,000 channels on
// 20 servers: the worst moment (a provider fails and every channel goes down
// on every server), an hour of flapping, and the page over a full table.
// IPTVOS_EVENTS_MEASURE=1 runs it; it prints the numbers.
func TestEventsWriteCost(t *testing.T) {
	if os.Getenv("IPTVOS_EVENTS_MEASURE") == "" {
		t.Skip("IPTVOS_EVENTS_MEASURE is not set")
	}
	st, ctx := dbStore(t)
	pool := st.Pool()
	const channels, servers = 20_000, 20
	if _, err := pool.Exec(ctx, `INSERT INTO streams (name, stream_slug, source_url) SELECT 'Evt ' || g, 'evt-' || g, '' FROM generate_series(1, $1) g`, channels); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO engine_servers (name) SELECT 'evt-' || g FROM generate_series(1, $1) g`, servers); err != nil {
		t.Fatal(err)
	}
	var first int64
	if err := pool.QueryRow(ctx, `SELECT min(id) FROM streams WHERE stream_slug LIKE 'evt-%'`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	r := New(st, nil)
	r.now = func() time.Time { return now }

	// 1. every channel down on every server at once: 400,000 would pass the
	// memory's bound, so the recorder holds 100,000 and says how many it left
	t0 := time.Now()
	for s := uint32(1); s <= servers; s++ {
		for c := int64(0); c < channels; c++ {
			r.Begin(Event{Key: Key{Kind: Down, Stream: first + c, Server: s}, Provider: 1, Detail: "connection refused", At: now})
		}
	}
	noted := time.Since(t0)
	t0 = time.Now()
	r.Flush(ctx)
	t.Logf("burst: %d Begin calls in %v (%.0f ns each), %d held, %d left out; first flush wrote %d rows in %v",
		channels*servers, noted, float64(noted.Nanoseconds())/float64(channels*servers), r.tracked(), channels*servers-r.tracked(), r.tracked(), time.Since(t0))

	// 2. the same reports again and again: nothing is written
	t0 = time.Now()
	for s := uint32(1); s <= servers; s++ {
		for c := int64(0); c < channels; c++ {
			r.Begin(Event{Key: Key{Kind: Down, Stream: first + c, Server: s}, At: now})
		}
	}
	r.Flush(ctx)
	t.Logf("a round of reports without change (%d calls) and its flush: %v", channels*servers, time.Since(t0))

	// 3. an hour in which 2,000 channels flap every minute on one server
	var flushes time.Duration
	for m := 0; m < 60; m++ {
		now = now.Add(time.Minute)
		for c := int64(0); c < 2000; c++ {
			k := Key{Kind: Down, Stream: first + c, Server: 1}
			if m%2 == 0 {
				r.End(k, now)
			} else {
				r.Begin(Event{Key: k, At: now})
			}
		}
		t0 = time.Now()
		r.Flush(ctx)
		flushes += time.Since(t0)
	}
	var rows, maxHits int64
	if err := pool.QueryRow(ctx, `SELECT count(*), max(hits) FROM stream_events`).Scan(&rows, &maxHits); err != nil {
		t.Fatal(err)
	}
	t.Logf("an hour of 2,000 flapping channels: 60 flushes of 2,000 rows took %v in all (%v each); the table has %d rows, a flapping row counts %d",
		flushes, flushes/60, rows, maxHits)

	// 4. the page over a full table (the hard limit, 500,000 rows)
	if _, err := pool.Exec(ctx, `INSERT INTO stream_events (kind, severity, stream_id, server_id, provider_id, detail, hits, first_at, last_at, ended_at, open)
		SELECT (ARRAY['down','backup','frozen','restart','damaged'])[1 + g % 5], (ARRAY['critical','warning','warning','info','warning'])[1 + g % 5],
			$2 + g % $3, 1 + g % 20, 1 + g % 40, 'HTTP 502', 1 + g % 7, now() - (g || ' seconds')::interval, now() - (g || ' seconds')::interval, now(), false
		FROM generate_series(1, $1) g`, MaxRows-int(rows), first, channels); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ANALYZE stream_events`); err != nil {
		t.Fatal(err)
	}
	timeIt := func(name string, f store.StreamEventFilter) {
		best := time.Hour
		var n int
		for i := 0; i < 5; i++ {
			t0 := time.Now()
			list, err := st.StreamEvents(ctx, f, 200)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := st.StreamEventCounts(ctx, f); err != nil {
				t.Fatal(err)
			}
			n = len(list)
			best = min(best, time.Since(t0))
		}
		t.Logf("page %-28s %d rows and both counts in %v", name+":", n, best)
	}
	day := time.Now().Add(-24 * time.Hour)
	timeIt("now", store.StreamEventFilter{Open: true})
	timeIt("last 24 hours", store.StreamEventFilter{Since: day})
	timeIt("last 24 hours, one kind", store.StreamEventFilter{Since: day, Kind: Frozen})
	timeIt("last 24 hours, one channel", store.StreamEventFilter{Since: day, Stream: first + 5})
	timeIt("last 24 hours, search", store.StreamEventFilter{Since: day, Text: "evt 19999"})
	timeIt("14 days", store.StreamEventFilter{Since: time.Now().Add(-14 * 24 * time.Hour)})
	t0 = time.Now()
	n, err := st.TrimStreamEvents(ctx, MaxRows-150_000) // the oldest 100,000 are open and stay
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("the limit: deleting %d rows beyond it took %v", n, time.Since(t0))
	fmt.Fprintln(os.Stderr)
	for _, q := range []string{`TRUNCATE stream_events RESTART IDENTITY`, `DELETE FROM streams WHERE stream_slug LIKE 'evt-%'`, `DELETE FROM engine_servers WHERE name LIKE 'evt-%'`} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
}
