package account

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// "Post the update" replaces the incident's text in the customer area
// (manual, status-page.md 3.2) – also on an incident the panel opened, which
// has its automatic text in every language.
func TestPostedUpdateReachesCustomerArea(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	id, err := st.SaveIncident(ctx, store.Incident{Title: "Playback 1: outage", Message: "We know about it.", CreatedBy: "IPTVOS", Severity: "critical", Source: "auto:status:posted-test",
		Translations: []byte(`{"en":{"title":"Playback 1: outage","message":"We know about it."},"de":{"title":"Playback 1: Ausfall","message":"Wir wissen davon."}}`)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM ticket_incidents WHERE id = $1`, id) }()
	const text = "The data centre repairs its network until 18:00."
	if _, err := st.AddIncidentUpdate(ctx, id, text, "team"); err != nil {
		t.Fatal(err)
	}
	inc, err := st.IncidentByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "de"} {
		if got := incidentFor(inc, lang).Message; got != text {
			t.Errorf("%s: the customer area still says %q", lang, got)
		}
	}
}
