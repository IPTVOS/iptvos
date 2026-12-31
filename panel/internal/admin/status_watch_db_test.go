package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/statuspage"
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

// TestAutoIncidentKeepsTeamText: what the team writes on an incident the
// panel opened (a posted update, the edit form) counts in every language
// until it ends, whatever the panel changes on it meanwhile.
func TestAutoIncidentKeepsTeamText(t *testing.T) {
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
	clean := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM ticket_incidents WHERE source LIKE 'auto:%'`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM status_components WHERE key LIKE 'server:%'`)
	}
	clean()
	t.Cleanup(clean)
	open := func(source string) (*store.Incident, map[string]map[string]string) {
		t.Helper()
		inc, err := h.st.OpenIncidentBySource(ctx, source)
		if err != nil || inc == nil {
			t.Fatalf("%s: %v %v", source, inc, err)
		}
		var tr map[string]map[string]string
		if err := json.Unmarshal(inc.Translations, &tr); err != nil {
			t.Fatal(err)
		}
		return inc, tr
	}
	edit := func(inc *store.Incident, change func(*store.Incident, map[string]map[string]string)) {
		t.Helper()
		in, tr := *inc, map[string]map[string]string{}
		_ = json.Unmarshal(inc.Translations, &tr)
		change(&in, tr)
		in.Translations, _ = json.Marshal(tr)
		body, _ := json.Marshal(map[string]any{"title": in.Title, "message": in.Message, "resolution": in.Resolution, "translations": in.Translations,
			"stream_ids": in.StreamIDs, "auto_resolve": in.AutoResolve, "notify": in.Notify, "severity": in.Severity})
		r := httptest.NewRequest("PUT", "/api/admin/tickets/incidents/x", bytes.NewReader(body))
		w := httptest.NewRecorder()
		h.saveIncident(w, r.WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Role: "admin", Admin: &store.Admin{Username: "ann", Role: "admin"}})), inc.ID)
		if w.Code != http.StatusOK {
			t.Fatalf("edit: %d %s", w.Code, w.Body)
		}
	}

	// channels: a posted update, then a second channel joins
	now := time.Now()
	h.qualityIncident(ctx, map[int64]time.Time{11: now.Add(-time.Hour)}, now)
	inc, tr := open(sourceQuality)
	if len(tr) != len(h.b.Supported()) || tr["de"]["message"] == "" {
		t.Fatalf("opened without its texts: %v", tr)
	}
	const text = "The provider repairs it until 18:00."
	if _, err := h.st.AddIncidentUpdate(ctx, inc.ID, text, "team"); err != nil {
		t.Fatal(err)
	}
	inc, _ = open(sourceQuality)
	edit(inc, func(in *store.Incident, tr map[string]map[string]string) {
		in.Resolution = "Fixed."
		tr["tr"]["resolution"] = "Giderildi."
	})
	h.qualityIncident(ctx, map[int64]time.Time{11: now.Add(-time.Hour), 12: now.Add(-time.Hour)}, now)
	inc, tr = open(sourceQuality)
	if inc.Message != text || inc.Resolution != "Fixed." || len(inc.StreamIDs) != 2 || !inc.Notify {
		t.Fatalf("a second channel joined: %+v", inc)
	}
	for l, m := range tr {
		want := ""
		if l == "tr" {
			want = "Giderildi."
		}
		if m["message"] != "" || m["resolution"] != want || m["title"] != h.b.T(l, "status.auto_quality_title") {
			t.Errorf("%s: %v", l, m)
		}
	}

	// a server: the level changes, the panel's title follows, texts stay
	for _, k := range []string{"server:7", "server:8"} {
		if _, err := pool.Exec(ctx, `INSERT INTO status_components (key, position) VALUES ($1, 100)`, k); err != nil {
			t.Fatal(err)
		}
	}
	level := func(key string, st statuspage.State) {
		t.Helper()
		c, err := h.st.StatusComponent(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		if h.statusIncident(ctx, c, st) == nil {
			t.Fatal("no incident")
		}
	}
	level("server:7", statuspage.StateDegraded)
	inc, _ = open(statusSourcePref + "server:7")
	if _, err := h.st.AddIncidentUpdate(ctx, inc.ID, text, "team"); err != nil {
		t.Fatal(err)
	}
	if err := h.st.SetStatusComponent(ctx, "server:7", "Europe 1", false, 107); err != nil {
		t.Fatal(err)
	}
	level("server:7", statuspage.StateOutage)
	inc, tr = open(statusSourcePref + "server:7")
	if inc.Severity != "critical" || inc.Title != "Europe 1: outage" || inc.Message != text || tr["de"]["title"] != "Europe 1: Ausfall" {
		t.Fatalf("worse: %+v %v", inc, tr)
	}
	for l, m := range tr {
		if m["message"] != "" {
			t.Errorf("%s: the panel's text is back: %q", l, m["message"])
		}
	}
	// a title of the team stays, in every language
	level("server:8", statuspage.StateOutage)
	inc, _ = open(statusSourcePref + "server:8")
	edit(inc, func(in *store.Incident, tr map[string]map[string]string) { in.Title = "Fibre cut" })
	level("server:8", statuspage.StateDegraded)
	inc, tr = open(statusSourcePref + "server:8")
	if inc.Title != "Fibre cut" || inc.Severity != "warning" || tr["de"]["title"] != "" || tr["de"]["message"] == "" {
		t.Fatalf("the team's title: %+v %v", inc, tr)
	}
}
