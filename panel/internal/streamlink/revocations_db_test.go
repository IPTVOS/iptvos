package streamlink

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	paneldb "github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

// TestRevocationsSurviveRestart (K-251 follow-up): a line revoked before a
// restart of the panel is the first thing a server gets on its new control
// stream after the restart (IPTVOS_TEST_DATABASE_URL); one older than an
// hour is gone.
func TestRevocationsSurviveRestart(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := paneldb.Connect(ctx, paneldb.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := paneldb.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM engine_revocations`); err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewBox("revocations test secret key")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	mk := func() *Engine {
		e, err := New(Options{Pool: pool, Box: box, DataDir: dir, Log: quiet})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	now := time.Now().Truncate(time.Microsecond)
	before := mk()
	before.revoke(map[uint64]time.Time{41: now, 42: now.Add(-time.Minute)})
	before.revoke(map[uint64]time.Time{42: now}) // the newer time wins
	// one from more than an hour ago is not sent again
	if _, err := pool.Exec(ctx, `INSERT INTO engine_revocations VALUES (43, $1)`, now.Add(-2*revokeKeep)); err != nil {
		t.Fatal(err)
	}

	after := mk() // the panel restarted: nothing in memory
	after.loadRevoked(ctx)
	after.servers[7] = Server{ID: 7, Status: StatusActive}
	hello := after.hello(7)
	if len(hello) < 2 || hello[0].Type != uplink.MsgRevoke {
		t.Fatalf("hello after the restart: %+v, want the revocations first", hello)
	}
	got := hello[0].Revoke
	if len(got) != 2 || !got[41].Equal(now) || !got[42].Equal(now) {
		t.Fatalf("revocations after the restart: %v, want lines 41 and 42 at %v", got, now)
	}
	if hello[1].Type != uplink.MsgPolicy {
		t.Fatalf("the bridge after the revocations: %+v", hello[1])
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM engine_revocations WHERE line_id = 43`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the old row before the next revocation: %d %v", n, err)
	}
	after.revoke(map[uint64]time.Time{44: now})
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM engine_revocations WHERE line_id = 43`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a revocation older than an hour is pruned: %d %v", n, err)
	}
	// a line whose devices are disconnected: the same, as of now
	after.EndLine(45)
	var at time.Time
	if err := pool.QueryRow(ctx, `SELECT revoked_at FROM engine_revocations WHERE line_id = 45`).Scan(&at); err != nil || time.Since(at) > time.Minute || time.Since(at) < 0 {
		t.Fatalf("an ended line: %v %v", at, err)
	}
}
