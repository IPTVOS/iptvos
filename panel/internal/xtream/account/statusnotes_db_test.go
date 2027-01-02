package account

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A visitor of the status page sees the notes for everybody and those for
// the own network, in the own language, and no cache keeps the answer.
func TestStatusNotesOfVisitor(t *testing.T) {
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
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	h := &Handler{st: st, b: b, set: settings.New(st)}
	h.SetNetworks(func(ip string) (int64, string) {
		if ip == "192.0.2.1" {
			return 64500, "ES"
		}
		return 64501, "DE"
	})
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM status_notes`) }
	clean()
	defer clean()
	for _, n := range []store.StatusNote{
		{Texts: map[string]string{"en": "For all", "de": "Für alle"}, Audience: "all", EndsAt: time.Now().Add(time.Hour)},
		{Texts: map[string]string{"es": "Solo para ellos"}, ASN: 64500, Country: "ES", Audience: "network", EndsAt: time.Now().Add(time.Hour)},
		{Texts: map[string]string{"en": "Over"}, Audience: "all", EndsAt: time.Now().Add(-time.Hour)},
	} {
		if _, err := st.SaveStatusNote(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		ip, lang string
		want     []string
	}{
		{"192.0.2.1:1", "de", []string{"Solo para ellos", "Für alle"}},
		{"192.0.2.2:1", "fr", []string{"For all"}},
	} {
		r := httptest.NewRequest("GET", "/api/status/notes?lang="+c.lang, nil)
		r.RemoteAddr = c.ip
		w := httptest.NewRecorder()
		h.statusNotes(w, r)
		var got []struct{ Text string }
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got) != len(c.want) {
			t.Fatalf("%s: %s %v", c.ip, w.Body, err)
		}
		for i := range got {
			if got[i].Text != c.want[i] {
				t.Errorf("%s: %q, want %q", c.ip, got[i].Text, c.want[i])
			}
		}
		if cc := w.Header().Get("Cache-Control"); cc != "private, no-store" {
			t.Errorf("cache: %q", cc)
		}
	}
}
