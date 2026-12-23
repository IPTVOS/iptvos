package store

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestStreamStopped: a channel stopped from the panel is no restart candidate
// until it is started again; marking twice changes nothing.
// Runs against IPTVOS_TEST_DATABASE_URL.
func TestStreamStopped(t *testing.T) {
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
	s := New(pool)
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE source_url LIKE 'http://stopped-test.example/%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE name = 'Stopped test'`)
	}
	clean()
	defer clean()

	live, err := s.CreateStream(ctx, NewStream{Name: "Channel One", Slug: "stopped-test-1", SourceURL: "http://stopped-test.example/1.ts", StreamType: "live", Category: "Stopped test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE streams SET restart_schedule = '{"mode":"interval","every_hours":6}' WHERE id = $1`, live.ID); err != nil {
		t.Fatal(err)
	}
	candidate := func() bool {
		list, err := s.RestartCandidates(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(list, func(x RestartCandidate) bool { return x.ID == live.ID })
	}
	if !candidate() {
		t.Fatal("a running channel with a schedule: a restart candidate")
	}

	changed, err := s.SetStreamStopped(ctx, []int64{live.ID}, 0, true)
	if err != nil || !slices.Equal(changed, []int64{live.ID}) {
		t.Fatalf("stop: %v %v", changed, err)
	}
	if again, err := s.SetStreamStopped(ctx, []int64{live.ID}, 0, true); err != nil || len(again) != 0 {
		t.Errorf("stopping a stopped channel changes nothing: %v %v", again, err)
	}
	got, err := s.StreamByID(ctx, live.ID)
	if err != nil || got.StoppedAt == nil {
		t.Fatalf("stopped_at after stop: %+v %v", got, err)
	}
	if candidate() {
		t.Error("a stopped channel must not be restarted by its schedule")
	}

	if changed, err := s.SetStreamStopped(ctx, []int64{live.ID}, 0, false); err != nil || len(changed) != 1 {
		t.Fatalf("start: %v %v", changed, err)
	}
	if got, _ := s.StreamByID(ctx, live.ID); got.StoppedAt != nil {
		t.Error("start must clear stopped_at")
	}
	if !candidate() {
		t.Error("a started channel is a restart candidate again")
	}
}
