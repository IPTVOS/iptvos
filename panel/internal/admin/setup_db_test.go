package admin

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/backup"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/provider"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/sysmon"
)

// TestSetupAndBackupHealth: the checklist ticks domain, mail, two-factor and
// backup off from what is set up, and a backup that failed is one of the
// panel's problems until one works.
func TestSetupAndBackupHealth(t *testing.T) {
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
	box, err := secure.NewBox("a key of this test only")
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	b, _ := i18n.Load("en")
	log := i18n.NewLogger(b, "en", slog.New(slog.DiscardHandler))
	h.st = store.New(pool)
	h.cfg = &config.Config{}
	h.sys = sysmon.New(sysmon.Options{})
	h.prov = provider.New(h.st, box, nil, log)
	h.doms = domains.New(h.st, "https://192.0.2.1")
	h.mail = mailer.New(mailer.Config{})
	h.SetBackups(backup.New(h.st, box, t.TempDir(), backup.Source{}, nil, log))
	me := &store.Admin{ID: 1}
	steps := func() map[string]bool {
		t.Helper()
		rr := httptest.NewRecorder()
		h.setupState(rr, httptest.NewRequest(http.MethodGet, "/api/admin/setup", nil).WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Admin: me})))
		var out map[string]any
		if json.Unmarshal(rr.Body.Bytes(), &out) != nil {
			t.Fatal(rr.Body)
		}
		got := map[string]bool{}
		for _, k := range []string{"domain", "mail", "two_factor", "backup"} {
			v, ok := out[k].(bool)
			if !ok {
				t.Fatalf("no %s: %v", k, out)
			}
			got[k] = v
		}
		return got
	}
	for k, done := range steps() {
		if done {
			t.Errorf("%s is done on a new panel", k)
		}
	}
	h.doms = domains.New(h.st, "https://panel.example.com")
	h.mail = mailer.New(mailer.Config{Host: "smtp.example.com", From: "a@example.com"})
	me.TOTPEnabled = true
	daily, pass := "daily", "twelve chars"
	if _, err := h.backups.SetSettings(ctx, backup.Update{Schedule: &daily, Passphrase: &pass}); err != nil {
		t.Fatal(err)
	}
	for k, done := range steps() {
		if !done {
			t.Errorf("%s is set up", k)
		}
	}

	problem := func() *notify.Issue {
		for _, i := range h.HealthIssues(ctx) {
			if i.Key == "admin.issue_backup" {
				return &i
			}
		}
		return nil
	}
	if problem() != nil {
		t.Fatal("no backup yet is no failed one")
	}
	if err := h.st.SetSetting(ctx, "backup_last", `{"ok":false,"auto":true,"error":"no space left"}`); err != nil {
		t.Fatal(err)
	}
	if p := problem(); p == nil || p.Level != "warning" || p.Args["error"] != "no space left" {
		t.Fatalf("a failed backup: %+v", p)
	}
	if err := h.st.SetSetting(ctx, "backup_last", `{"ok":true,"auto":true}`); err != nil {
		t.Fatal(err)
	}
	if problem() != nil {
		t.Fatal("a backup worked again")
	}
	for _, k := range []string{"notify.health_backup", "notify.resolved_backup", "admin.issue_backup"} {
		if b.T("en", k) == k {
			t.Errorf("no text for %s", k)
		}
	}
}
