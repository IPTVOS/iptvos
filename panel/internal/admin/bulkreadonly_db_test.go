package admin

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestBulkReadOnlyWindow: a mass edit of a reseller that is already running
// when a maintenance window makes the reseller panel read only changes
// nothing more: every further line is refused and named, a background job
// ends there with all lines it did not change. The team's mass edits go on.
func TestBulkReadOnlyWindow(t *testing.T) {
	e := newLineEnv(t)
	clear := func() {
		_, _ = e.pool.Exec(context.Background(), `DELETE FROM status_maintenance WHERE title = 'bulk read only'`)
		e.h.kickStatus()
	}
	clear()
	t.Cleanup(clear)
	res, owner := e.account("bro", store.RoleReseller, 100), e.account("broowner", "owner", 0)
	pkg := e.pkg("bro", 1, 1)
	ids := []int64{e.line("bro-a", res, pkg, 1, 5), e.line("bro-b", res, pkg, 1, 5), e.line("bro-c", res, pkg, 1, 5)}
	body := fmt.Sprintf(`{"action":"disable","ids":[%d,%d,%d]}`, ids[0], ids[1], ids[2])
	status := func(id int64) string {
		u, err := e.st.UserByID(e.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return u.Status
	}

	// the window opens after the guard let the request in: here, before the first line
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO status_maintenance (title, starts_at, ends_at, state, started_at, reseller_read_only)
		VALUES ('bulk read only', now(), now() + interval '1 hour', 'running', now(), true)`); err != nil {
		t.Fatal(err)
	}
	e.h.kickStatus()

	var r bulkResult
	if c := e.call(e.h.bulkLines, res, "POST", 0, body, &r); c != 200 || r.OK != 0 || len(r.Failed) != 3 {
		t.Fatalf("reseller during the window: %d %+v", c, r)
	}
	for _, f := range r.Failed {
		if f.Status != http.StatusServiceUnavailable || f.Message == "" {
			t.Errorf("refused line: %+v", f)
		}
	}
	for _, id := range ids {
		if s := status(id); s != "active" {
			t.Errorf("line %d changed during the window: %s", id, s)
		}
	}

	// a background job ends with the window's answer and names every line as not changed
	var started struct {
		ID    string `json:"id"`
		Total int    `json:"total"`
	}
	if c := e.call(e.h.bulkJob("lines", e.h.bulkLines), res, "POST", 0, body, &started); c != http.StatusAccepted || started.Total != 3 {
		t.Fatalf("job: %d %+v", c, started)
	}
	var v bulkJobView
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if v = bulkJobList.get(started.ID).view(); v.State == "done" {
			break
		}
	}
	if v.State != "done" || v.OK != 0 || len(v.FailedIDs) != 3 || len(v.Error) == 0 {
		t.Fatalf("job after the window opened: %+v", v)
	}
	for _, id := range ids {
		if s := status(id); s != "active" {
			t.Errorf("line %d changed by the job: %s", id, s)
		}
	}

	// the team is not held up
	if c := e.call(e.h.bulkLines, owner, "POST", 0, body, &r); c != 200 || r.OK != 3 {
		t.Fatalf("team during the window: %d %+v", c, r)
	}
	// and once the window is over the reseller's mass edits run again
	clear()
	if c := e.call(e.h.bulkLines, res, "POST", 0, fmt.Sprintf(`{"action":"enable","ids":[%d,%d,%d]}`, ids[0], ids[1], ids[2]), &r); c != 200 || r.OK != 3 {
		t.Fatalf("reseller after the window: %d %+v", c, r)
	}
}
