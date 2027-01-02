package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestOpsIncidents runs against a throwaway database (IPTVOS_TEST_DATABASE_URL), migrated here.
func TestOpsIncidents(t *testing.T) {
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
	args := map[string]string{"server": "lb1"}
	id, created, _, err := s.RaiseOpsIncident(ctx, "health:lb1", "health", "warning", "notify.health_x", args, "/servers", -1)
	if err != nil || !created {
		t.Fatalf("open: %v %v", created, err)
	}
	id2, created, escalated, _ := s.RaiseOpsIncident(ctx, "health:lb1", "health", "warning", "notify.health_x", args, "/servers", -1)
	if id2 != id || created || escalated {
		t.Fatalf("repeat: %d %v %v", id2, created, escalated)
	}
	_, _, escalated, _ = s.RaiseOpsIncident(ctx, "health:lb1", "health", "critical", "notify.health_x", args, "/servers", -1)
	if !escalated {
		t.Fatal("not escalated")
	}
	i, err := s.OpsIncidentByID(ctx, id)
	if err != nil || i.Level != "critical" || i.Occurrences != 3 || i.State != "open" || len(i.Notes) != 2 {
		t.Fatalf("after three: %+v %v", i, err)
	}
	if list, _ := s.OpsIncidentsToRemind(ctx, 0, ""); len(list) != 1 {
		t.Fatalf("remind: %d", len(list))
	}
	if list, _ := s.OpsIncidentsToRemind(ctx, time.Hour, ""); len(list) != 0 {
		t.Fatal("reminded twice within the hour")
	}
	if err := s.AckOpsIncident(ctx, id, "alice"); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.OpsIncidentsToRemind(ctx, 0, ""); len(list) != 0 {
		t.Fatal("an acknowledged one is reminded")
	}
	if rid, err := s.ResolveOpsIncident(ctx, "health:lb1", "auto"); err != nil || rid != id {
		t.Fatal("resolve", err)
	}
	if _, err := s.ResolveOpsIncident(ctx, "health:lb1", "auto"); err == nil {
		t.Fatal("resolved twice")
	}
	id3, created, _, _ := s.RaiseOpsIncident(ctx, "health:lb1", "health", "warning", "notify.health_x", args, "/servers", -1)
	if !created || id3 == id {
		t.Fatal("a new problem after the resolve is not a new incident")
	}
	// one that closes by itself
	q, _, _, _ := s.RaiseOpsIncident(ctx, "domain_cert:a.example", "health", "warning", "notify.domain_cert", nil, "", time.Second)
	time.Sleep(1500 * time.Millisecond)
	quiet, err := s.ResolveQuietOpsIncidents(ctx)
	if err != nil || len(quiet) != 1 || quiet[0].ID != q {
		t.Fatalf("quiet: %v %v", quiet, err)
	}
	if keys, _ := s.OpenOpsIncidentKeys(ctx); len(keys) != 1 || keys[0] != "health:lb1" {
		t.Fatalf("open keys: %v", keys)
	}
	if err := s.CloseOpsIncident(ctx, id3, "bob", "restarted the server"); err != nil {
		t.Fatal(err)
	}
	open, critical, month, mttr, err := s.OpsIncidentStats(ctx)
	if err != nil || open != 0 || critical != 0 || month != 3 || mttr <= 0 {
		t.Fatalf("stats: %d %d %d %v %v", open, critical, month, mttr, err)
	}
	last, _ := s.OpsIncidentByID(ctx, id3)
	if last.ResolvedBy != "bob" || last.Notes[len(last.Notes)-1].Text != "restarted the server" {
		t.Fatalf("closed by hand: %+v", last)
	}
}
