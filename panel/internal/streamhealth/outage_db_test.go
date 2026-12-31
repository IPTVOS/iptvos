package streamhealth

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// sent records the alerts by their keys.
type sent []string

func (s *sent) Notify(ev notify.Event) {
	if !ev.Repeat {
		*s = append(*s, strings.TrimPrefix(ev.Key, "notify.stream"))
	}
}

func testStore(t *testing.T) (*store.Store, *pgxpool.Pool) {
	t.Helper()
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
	return store.New(pool), pool
}

// TestOneAlarmPerOutage: whatever was checked or failed before, an outage
// is alarmed once, and the channel working again sends one all-clear.
func TestOneAlarmPerOutage(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	const dead, back = "s_dead", "_back"
	for name, c := range map[string]struct {
		do   func(s *Service, id int64)
		want []string
	}{
		"down, still down, plays": {func(s *Service, id int64) {
			s.SourceFailures(id, 0, 1, false, true)
			s.SourceFailures(id, 0, 1, false, true)
			s.SourceFailures(id, 0, 3, false, true)
			s.ChannelPlays(id, 0)
			s.markRunningIDs(ctx, map[int64]int{id: 0})
		}, []string{dead, back}},
		"a failed check first": {func(s *Service, id int64) {
			s.Record(ctx, id, false, "HTTP 404")
			s.SourceFailures(id, 0, 1, false, true)
			s.Record(ctx, id, false, "HTTP 404")
			s.SourceFailures(id, 0, 1, false, true)
			s.ChannelPlays(id, 1)
		}, []string{dead, back}},
		"failures left over": {func(s *Service, id int64) {
			s.SourceFailures(id, 0, 1, false, false)
			s.SourceFailures(id, 0, 1, false, false)
			s.SourceFailures(id, 0, 1, false, true)
		}, []string{dead}},
		"down without a new failure in the report": {func(s *Service, id int64) {
			s.SourceFailures(id, 0, 1, false, false)
			s.SourceFailures(id, 0, 0, false, true)
		}, []string{dead}},
		"three failures in a row": {func(s *Service, id int64) {
			s.SourceFailures(id, 0, 2, false, false)
			s.SourceFailures(id, 0, 1, false, false)
			s.SourceFailures(id, 0, 9, false, false)
		}, []string{dead}},
		"failures while it plays": {func(s *Service, id int64) {
			for range 5 {
				s.SourceFailures(id, 0, 3, true, false)
			}
			s.SourceFailures(id, 0, 1, false, false)
			s.ChannelPlays(id, 0)
		}, nil},
		"a check that works ends it": {func(s *Service, id int64) {
			s.SourceFailures(id, 0, 1, false, true)
			s.Record(ctx, id, true, "")
			s.ChannelPlays(id, 0)
		}, []string{dead, back}},
		"two outages": {func(s *Service, id int64) {
			for range 2 {
				s.SourceFailures(id, 0, 1, false, true)
				s.ChannelPlays(id, 0)
			}
		}, []string{dead, back, dead, back}},
		"stopped by hand": {func(s *Service, id int64) {
			s.SourceFailures(id, 0, 1, false, true)
			if _, err := pool.Exec(ctx, `UPDATE streams SET stopped_at = now() WHERE id = $1`, id); err != nil {
				t.Fatal(err)
			}
			s.endIdle(ctx)
			s.endIdle(ctx)
		}, []string{dead, "_off"}},
		"its last enabled provider disabled": {func(s *Service, id int64) {
			var prov [2]int64
			for i := range prov {
				if err := pool.QueryRow(ctx, `INSERT INTO providers (name, url_enc) VALUES ($1, '') RETURNING id`, "outage-"+words.Digits(8)).Scan(&prov[i]); err != nil {
					t.Fatal(err)
				}
			}
			defer pool.Exec(ctx, `DELETE FROM providers WHERE id = ANY($1)`, prov[:])
			exec := func(sql string, args ...any) {
				if _, err := pool.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`UPDATE streams SET provider_id = $2 WHERE id = $1`, id, prov[0])
			exec(`INSERT INTO stream_sources (stream_id, source_url, provider_id) VALUES ($1, 'http://b.example/1.ts', $2)`, id, prov[1])
			s.SourceFailures(id, 0, 1, false, true)
			exec(`UPDATE providers SET enabled = false WHERE id = $1`, prov[0])
			s.endIdle(ctx) // the backup can still play
			exec(`UPDATE providers SET enabled = false WHERE id = $1`, prov[1])
			s.endIdle(ctx)
			s.SourceFailures(id, 0, 1, false, true) // a report on its way: no new alarm
			s.endIdle(ctx)
		}, []string{dead, "_off"}},
		"nobody watched it for a day": {func(s *Service, id int64) {
			s.SourceFailures(id, 0, 1, false, true)
			s.endIdle(ctx)
			s.SourceFailures(id, 0, 1, false, true)
			if _, err := pool.Exec(ctx, `UPDATE stream_health SET fail_at = now() - interval '25 hours' WHERE stream_id = $1`, id); err != nil {
				t.Fatal(err)
			}
			s.endIdle(ctx)
			s.SourceFailures(id, 0, 1, false, true)
		}, []string{dead, dead}},
		"a restart of the panel in between": {func(s *Service, id int64) {
			s.SourceFailures(id, 0, 1, false, true)
			next := New(st, nil, s.log)
			next.notify = s.notify
			next.SourceFailures(id, 0, 1, false, true)
			next.ChannelPlays(id, 0)
		}, []string{dead, back}},
	} {
		slug := "outage-" + words.Digits(8)
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, 'http://a.example/1.ts') RETURNING id`, slug).Scan(&id); err != nil {
			t.Fatal(err)
		}
		var got sent
		s := New(st, nil, i18n.NewLogger(b, "en", slog.Default()))
		s.notify = &got
		c.do(s, id)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, []string(got), c.want)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM streams WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
}

// TestOutagesFromBefore: a channel's incident that is open when the panel is
// updated belongs to an outage, so it gets its all-clear; one of a channel
// that was deleted meanwhile is closed.
func TestOutagesFromBefore(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var ids [2]int64
	for i := range ids {
		slug := "before-" + words.Digits(8)
		if err := pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, 'http://a.example/1.ts') RETURNING id`, slug).Scan(&ids[i]); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO stream_health (stream_id, status, fails) VALUES ($1, 'dead', 5)`, ids[i])
		exec(`INSERT INTO ops_incidents (key, type, level, title_key, args, opened_at) VALUES ($1, 'stream', 'critical', 'notify.streams_dead', $2, now() - interval '2 hours')`,
			outageKey(ids[i]), map[string]string{"n": "1", "streams": slug})
	}
	defer exec(`DELETE FROM ops_incidents WHERE key = ANY($1)`, []string{outageKey(ids[0]), outageKey(ids[1])})
	defer exec(`DELETE FROM streams WHERE id = ANY($1)`, ids[:])
	sql, err := os.ReadFile("../db/migrations/0235_stream_outage.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(sql))
	var got sent
	s := New(st, nil, i18n.NewLogger(b, "en", slog.Default()))
	s.notify = &got
	s.ChannelPlays(ids[0], 0)
	if !slices.Equal(got, []string{"_back"}) {
		t.Errorf("an incident from before the update: %v", []string(got))
	}
	exec(`DELETE FROM streams WHERE id = $1`, ids[1])
	got = nil
	exec(`UPDATE ops_incidents SET state = 'resolved' WHERE key = $1`, outageKey(ids[0]))
	s.endIdle(ctx)
	if !slices.Equal(got, []string{"_off"}) {
		t.Errorf("a deleted channel's incident: %v", []string(got))
	}
}

// TestHealthOfDeletedChannel: a channel deleted while it is still in the
// servers' reports does not keep the others from being recorded.
func TestHealthOfDeletedChannel(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	var ids [2]int64
	for i := range ids {
		slug := "gone-" + words.Digits(8)
		if err := pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, 'http://a.example/1.ts') RETURNING id`, slug).Scan(&ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	defer pool.Exec(ctx, `DELETE FROM streams WHERE id = ANY($1)`, ids[:])
	if _, err := pool.Exec(ctx, `DELETE FROM streams WHERE id = $1`, ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := st.HealthOK(ctx, ids[:], "ok", false); err != nil {
		t.Errorf("recorded with a deleted channel: %v", err)
	}
	if h, err := st.StreamHealthOf(ctx, ids[1]); err != nil || h == nil || h.Status != "ok" {
		t.Errorf("the other channel: %+v %v", h, err)
	}
}
