package admin

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/statuspage"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestStatusPageChecks (#187) against a throwaway database: a server that
// fails is noted at once on the incident something earlier opened for it
// (not a second one), is public after 10 minutes and three checks (a public
// incident and a period), a maintenance window takes it over (the incident
// ends, the checks do not count), and two good checks end everything. The
// public name is the operator's or "Playback n", never the server's.
func TestStatusPageChecks(t *testing.T) {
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
	clean := func() {
		for _, q := range []string{`DELETE FROM status_components`, `DELETE FROM status_periods`, `DELETE FROM status_maintenance`,
			`DELETE FROM ticket_incidents WHERE source LIKE 'auto:status:%'`, `DELETE FROM ops_incidents WHERE key LIKE 'test-status-%'`} {
			_, _ = pool.Exec(context.Background(), q)
		}
	}
	clean()
	t.Cleanup(clean)
	h := testHandler(t)
	h.st = store.New(pool)
	h.set = settings.New(h.st)
	if err := h.set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h.status = statusRun{kick: make(chan struct{}, 1)}
	server := statuspage.ResultDown
	h.status.probes = func(context.Context) []statusProbe {
		return []statusProbe{
			{key: "panel", pos: 10, result: statuspage.ResultOK, team: "Panel", link: "/settings#system"},
			{key: "server:7", pos: 107, result: server, why: "away", team: "lb-fra-1.example.com", link: "/servers/7"},
		}
	}
	// the health watcher opened an incident for the server already
	opsID, _, _, err := h.st.RaiseOpsIncident(ctx, "test-status-away", "health", "critical", "notify.health_srv_away", map[string]string{"server": "lb-fra-1"}, "/servers/7", -1)
	if err != nil {
		t.Fatal(err)
	}
	comp := func() store.StatusComponent {
		t.Helper()
		c, err := h.st.StatusComponent(ctx, "server:7")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	notes := func() map[string]int {
		i, err := h.st.OpsIncidentByID(ctx, opsID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, n := range i.Notes {
			out[n.Kind]++
		}
		return out
	}
	t0 := time.Now().Add(-time.Hour)
	at := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }

	h.statusChecks(ctx, at(0))
	c := comp()
	if c.State != "ok" || c.Fails != 1 || c.OpsKey != "test-status-away" || c.OpsOwn || notes()["status"] != 1 {
		t.Fatalf("first failed check: linked to the open incident, not public: %+v %v", c, notes())
	}
	h.statusChecks(ctx, at(5))
	if c = comp(); c.State != "ok" || notes()["status"] != 1 {
		t.Fatalf("second check: %+v %v", c, notes())
	}
	h.statusChecks(ctx, at(10))
	c = comp()
	if c.State != "outage" || c.IncidentID == nil || notes()["public"] != 1 {
		t.Fatalf("third check after 10 min: public: %+v %v", c, notes())
	}
	inc, err := h.st.IncidentByID(ctx, *c.IncidentID)
	if err != nil || inc.Severity != "critical" || inc.Source != "auto:status:server:7" || inc.Title != "Playback 7: outage" {
		t.Fatalf("public incident %+v %v", inc, err)
	}
	periods, _ := h.st.StatusPeriodsSince(ctx, t0.Add(-time.Hour))
	if len(periods) != 1 || periods[0].State != "outage" || periods[0].EndedAt != nil {
		t.Fatalf("periods %+v", periods)
	}
	// the operator's public name and a public update
	if err := h.st.SetStatusComponent(ctx, "server:7", "Europe 1", false, 107); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.AddIncidentUpdate(ctx, inc.ID, "A network problem at the data centre.", "tester"); err != nil {
		t.Fatal(err)
	}
	comps, _ := h.st.StatusComponents(ctx, false)
	views, _ := statuspage.Page(statuspage.PageInput{Components: comps, Periods: periods, Now: at(15),
		Name: func(c store.StatusComponent) string { return statuspage.Name(h.b.T, c, "en") }})
	if len(views) != 2 || views[1].Name != "Europe 1" || views[1].State != statuspage.StateOutage {
		t.Fatalf("public components %+v", views)
	}

	// maintenance: the checks do not count, the incident ends
	start := at(15)
	if _, err := h.st.SaveMaintenance(ctx, store.Maintenance{Title: "Network work", StartsAt: start, EndsAt: at(45), Components: []string{"servers"},
		State: "running", StartedAt: &start}); err != nil {
		t.Fatal(err)
	}
	h.statusChecks(ctx, at(20))
	if c = comp(); c.State != "maintenance" || c.IncidentID != nil || c.Fails != 0 || c.OpsKey != "" || notes()["public_end"] != 1 || notes()["status_maint"] != 1 {
		t.Fatalf("in maintenance: %+v %v", c, notes())
	}
	if inc, _ = h.st.IncidentByID(ctx, inc.ID); inc.Status != "resolved" {
		t.Fatalf("public incident after the window began: %s", inc.Status)
	}
	if _, err := pool.Exec(ctx, `UPDATE status_maintenance SET state = 'done', ended_at = $1`, at(45)); err != nil {
		t.Fatal(err)
	}
	server = statuspage.ResultOK
	h.statusChecks(ctx, at(50))
	h.statusChecks(ctx, at(55))
	if c = comp(); c.State != "ok" || c.OpsKey != "" || c.IncidentID != nil {
		t.Fatalf("back: %+v", c)
	}
	if notes()["status_ok"] != 0 {
		// the window ended the link when it began; the incident's own trigger resolves it
		t.Fatalf("notes %v", notes())
	}
	periods, _ = h.st.StatusPeriodsSince(ctx, t0.Add(-time.Hour))
	if len(periods) != 1 || periods[0].EndedAt == nil {
		t.Fatalf("period not ended: %+v", periods)
	}
}
