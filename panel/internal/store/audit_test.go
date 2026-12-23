package store

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestAuditSummaryPrune: the audit log's numbers (matching, total, the page a
// cursor is on), names for entries that only carry an id, the request detail,
// and deleting old entries. Runs against a throwaway database.
func TestAuditSummaryPrune(t *testing.T) {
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
	s := &Store{pool: pool}
	if _, err := pool.Exec(ctx, `TRUNCATE audit_log`); err != nil {
		t.Fatal(err)
	}
	var sid int64
	if err := pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ('Audit Test Channel', 'audit-test-ch', 'http://203.0.113.9/a.ts') RETURNING id`).Scan(&sid); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, sid) })
	for i := 0; i < 5; i++ {
		e := AuditEntry{Actor: "auditor", Action: "streams.update", TargetType: "streams", TargetID: strconv.FormatInt(sid, 10), Status: 200,
			Method: "PATCH", Path: "/api/admin/streams/" + strconv.FormatInt(sid, 10), UserAgent: "TestAgent/1"}
		if i == 4 {
			e.Actor, e.Action, e.TargetType, e.TargetID = "other", "auth.login", "auth", ""
		}
		if err := s.InsertAudit(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	// two of them are old
	if _, err := pool.Exec(ctx, `UPDATE audit_log SET at = now() - interval '100 days' WHERE id IN (SELECT id FROM audit_log ORDER BY id LIMIT 2)`); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListAudit(ctx, AuditFilter{Actor: "auditor"})
	if err != nil || len(list) != 4 || list[0].Method != "PATCH" || list[0].UserAgent != "TestAgent/1" {
		t.Fatalf("list: %+v %v", list, err)
	}
	s.FillAuditNames(ctx, list)
	if list[0].TargetName != "Audit Test Channel" {
		t.Fatalf("name of #%d: %q", sid, list[0].TargetName)
	}
	sum, err := s.AuditSummary(ctx, AuditFilter{Actor: "auditor", Before: list[1].ID})
	if err != nil || sum.Total != 5 || sum.Matching != 4 || sum.Newer != 2 || sum.Oldest == nil {
		t.Fatalf("summary: %+v %v", sum, err)
	}
	n, err := s.PruneAudit(ctx, 90)
	if err != nil || n != 2 {
		t.Fatalf("prune 90 days: %d %v", n, err)
	}
	if n, err := s.PruneAudit(ctx, 0); err != nil || n != 3 {
		t.Fatalf("prune all: %d %v", n, err)
	}
}

// TestCutUTF8: a long User-Agent is cut on a character boundary (a broken
// byte sequence would make Postgres refuse the entry).
func TestCutUTF8(t *testing.T) {
	s := strings.Repeat("a", 299) + "ü" + "rest"
	got := cutUTF8(s, 300)
	if !utf8.ValidString(got) || len(got) > 300 || got != strings.Repeat("a", 299) {
		t.Fatalf("cut: %q (%d)", got, len(got))
	}
	if cutUTF8("short", 300) != "short" {
		t.Fatal("short changed")
	}
}
