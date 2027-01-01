package streamhealth

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// idleEngine answers checks by the channel's id.
type idleEngine struct {
	mu   sync.Mutex
	res  map[int64]streamlink.IdleCheck
	asks []int64
}

func (e *idleEngine) CheckIdle(_ context.Context, id int64) (streamlink.IdleCheck, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asks = append(e.asks, id)
	r, ok := e.res[id]
	return r, ok
}

// TestCheckIdle: which channels are due, what a check leaves, that a full
// provider is left alone and that only newly broken channels are named.
func TestCheckIdle(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UnixNano() % 1e9
	id := func(q string, args ...any) (id int64) {
		t.Helper()
		if err := pool.QueryRow(ctx, q, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	free := id(`INSERT INTO providers (name, url_enc) VALUES ($1, '') RETURNING id`, fmt.Sprintf("free%d", stamp))
	full := id(`INSERT INTO providers (name, url_enc) VALUES ($1, '') RETURNING id`, fmt.Sprintf("full%d", stamp))
	var mine []int64
	ch := func(name, source string, prov int64) int64 {
		c := id(`INSERT INTO streams (name, stream_slug, source_url, provider_id) VALUES ($1, $2, $3, $4) RETURNING id`, name, fmt.Sprintf("%s-%d", name, stamp), source, prov)
		mine = append(mine, c)
		return c
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE id = ANY($1)`, mine)
		_, _ = pool.Exec(ctx, `DELETE FROM providers WHERE id = ANY($1)`, []int64{free, full})
	})
	const u = "http://source.example.test/1"
	ok, backup, broke, stillDead, busy, played, files, unknown := ch("ok", u, free), ch("backup", u, free), ch("broke", u, free), ch("still-dead", u, free),
		ch("busy", u, full), ch("played", u, free), ch("files", "playout:", free), ch("unknown", u, free)
	off := ch("off", u, free)
	if _, err := pool.Exec(ctx, `UPDATE streams SET enabled = false WHERE id = $1`, off); err != nil {
		t.Fatal(err)
	}
	var alerts sent
	set := settings.New(st)
	if _, err := set.Update(ctx, map[string]any{"health_check_hours": float64(24)}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = set.Update(ctx, map[string]any{"health_check_hours": float64(0)}) })
	s := New(st, set, i18n.NewLogger(b, "en", slog.Default()))
	s.notify, s.idlePause = &alerts, time.Millisecond
	s.Record(ctx, stillDead, false, "x")
	if _, err := pool.Exec(ctx, `UPDATE stream_health SET checked_at = now() - interval '2 days' WHERE stream_id = $1`, stillDead); err != nil {
		t.Fatal(err)
	}
	s.markRunningIDs(ctx, map[int64]int{played: 0})
	e := &idleEngine{res: map[int64]streamlink.IdleCheck{ok: {OK: true}, backup: {OK: true, Source: 1}, broke: {Error: "status 404"}, stillDead: {Error: "status 404"}}}
	room := func(_ context.Context, p int64) (int, bool, error) {
		if p == full {
			return 1, true, nil
		}
		return 2, true, nil
	}
	failed := s.checkIdle(ctx, e, room, 24*time.Hour)
	if !slices.Equal(failed, []string{"broke"}) {
		t.Errorf("newly broken: %v", failed)
	}
	for _, c := range []int64{busy, played, files, off} {
		if slices.Contains(e.asks, c) {
			t.Errorf("channel %d was checked", c)
		}
	}
	for c, want := range map[int64]string{ok: "ok", backup: "backup", broke: "dead", stillDead: "dead"} {
		if h, err := st.StreamHealthOf(ctx, c); err != nil || h == nil || h.Status != want || h.CheckedAt == nil || time.Since(*h.CheckedAt) > time.Minute {
			t.Errorf("channel %d: %+v, %v (want %s)", c, h, err, want)
		}
	}
	if h, _ := st.StreamHealthOf(ctx, unknown); h != nil {
		t.Errorf("a check that says nothing left %+v", h)
	}
	if len(alerts) != 0 {
		t.Errorf("alarms of single channels: %v", alerts)
	}
	e.asks = nil
	s.checkIdle(ctx, e, room, 24*time.Hour)
	for _, c := range []int64{ok, backup, broke, stillDead} {
		if slices.Contains(e.asks, c) {
			t.Errorf("channel %d was checked again at once", c)
		}
	}
	s.notifyIdle([]string{"a", "b", "c", "d", "e", "f"})
	if !slices.Equal(alerts, sent{"_checks_failed"}) {
		t.Errorf("message: %v", alerts)
	}
}
