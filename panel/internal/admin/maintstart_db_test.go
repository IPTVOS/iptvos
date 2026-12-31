package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestMaintenanceStartedEarly: a window that starts ahead of its time keeps
// its length and can be edited while it runs, whatever announce time the form
// sends back.
func TestMaintenanceStartedEarly(t *testing.T) {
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
	h.status = statusRun{kick: make(chan struct{}, 1)}
	call := func(f http.HandlerFunc, id int64, action, body string) store.Maintenance {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		r.SetPathValue("id", strconv.FormatInt(id, 10))
		r.SetPathValue("action", action)
		w := httptest.NewRecorder()
		f(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", action, body, w.Code, w.Body)
		}
		m, err := h.st.MaintenanceByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	save := func(start time.Time) (int64, time.Time) {
		t.Helper()
		announce := start.Add(-3 * 24 * time.Hour)
		id, err := h.st.SaveMaintenance(ctx, store.Maintenance{Title: "Network work", StartsAt: start, EndsAt: start.Add(2 * time.Hour), AnnounceFrom: &announce})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM status_maintenance WHERE id = $1`, id) })
		return id, announce
	}
	now := time.Now().UTC().Truncate(time.Minute)

	// three weeks ahead: with its old end it would be longer than allowed
	id, announce := save(now.Add(21 * 24 * time.Hour))
	m := call(h.maintAction, id, "start", "")
	if m.State != "running" || m.StartedAt == nil || !m.StartsAt.Equal(*m.StartedAt) || m.EndsAt.Sub(m.StartsAt) != 2*time.Hour || m.AnnounceFrom != nil || !m.Announced(time.Now()) {
		t.Fatalf("started early: %+v", m)
	}
	end := now.Add(3 * time.Hour)
	body := `{"title":"Network work, part 2","components":[],"starts_at":"` + now.Add(time.Hour).Format(time.RFC3339) + `","ends_at":"` + end.Format(time.RFC3339) +
		`","announce_from":"` + announce.Format(time.RFC3339) + `"}`
	if e := call(h.maintEdit, id, "", body); e.Title != "Network work, part 2" || !e.EndsAt.Equal(end) || !e.StartsAt.Equal(m.StartsAt) || e.AnnounceFrom != nil {
		t.Fatalf("edited while running: %+v", e)
	}

	// its time has come, the minute's step has not run yet: as planned
	id, _ = save(now.Add(-time.Second))
	if m := call(h.maintAction, id, "start", ""); m.State != "running" || !m.StartsAt.Equal(now.Add(-time.Second)) || !m.EndsAt.Equal(now.Add(2*time.Hour-time.Second)) {
		t.Fatalf("started on time: %+v", m)
	}
}
