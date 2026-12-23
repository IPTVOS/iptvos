package admin

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestStatusWatch (#131): incidents on the status page from the channels'
// quality (frozen or no sound for three minutes, kept over a panel restart;
// the list follows the channels; closed when none is left). The stream
// servers' are the status page's checks (statuspage_db_test.go). Runs
// against a throwaway database.
func TestStatusWatch(t *testing.T) {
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
	h := testHandler(t)
	h.st = store.New(pool)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM ticket_incidents WHERE source = $1`, sourceQuality)
	})
	open := func(source string) *store.Incident {
		t.Helper()
		inc, err := h.st.OpenIncidentBySource(ctx, source)
		if err != nil {
			t.Fatal(err)
		}
		return inc
	}
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	// a short freeze opens nothing
	h.qualityIncident(ctx, map[int64]time.Time{11: ago(time.Minute)}, now)
	if open(sourceQuality) != nil {
		t.Fatal("opened for a short freeze")
	}
	h.qualityIncident(ctx, map[int64]time.Time{11: ago(4 * time.Minute), 13: ago(time.Hour), 14: ago(time.Minute)}, now)
	inc := open(sourceQuality)
	if inc == nil || inc.Severity != "minor" || inc.Title != "Picture or sound problems on some channels" || !sameIDs(inc.StreamIDs, []int64{11, 13}) {
		t.Fatalf("quality incident %+v", inc)
	}
	first := inc.ID
	// a panel restart: the problems seem to begin now; the channels listed stay
	h.qualityIncident(ctx, map[int64]time.Time{11: now, 13: now, 14: now}, now)
	if inc = open(sourceQuality); inc == nil || inc.ID != first || !sameIDs(inc.StreamIDs, []int64{11, 13}) {
		t.Fatalf("after a restart: %+v", inc)
	}
	h.qualityIncident(ctx, map[int64]time.Time{13: ago(time.Hour)}, now)
	if inc = open(sourceQuality); inc == nil || inc.ID != first || !sameIDs(inc.StreamIDs, []int64{13}) {
		t.Fatalf("updated: %+v", inc)
	}
	h.qualityIncident(ctx, nil, now)
	if open(sourceQuality) != nil {
		t.Fatal("quality incident still open")
	}
	got, err := h.st.IncidentByID(ctx, first)
	if err != nil || got.Status != "resolved" {
		t.Fatalf("resolved: %+v %v", got, err)
	}
}
