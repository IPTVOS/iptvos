package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestSecurityRuleExpiry: an expired entry added again works again, and a new
// note leaves the expiry alone.
func TestSecurityRuleExpiry(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st = store.New(pool)
	h.set = settings.New(h.st)
	const ip = "203.0.113.199"
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM net_rules WHERE value = $1`, ip) }
	clean()
	t.Cleanup(clean)
	do := func(f http.HandlerFunc, id, body string) (out struct{ Added, Skipped int }) {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/admin/security/rules", strings.NewReader(body))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		f(w, r.WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Role: "owner", APIKey: true})))
		if w.Code >= 300 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	rule := func() store.NetRule {
		t.Helper()
		list, err := h.st.ActiveNetRules(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range list {
			if x.Value == ip {
				return x
			}
		}
		return store.NetRule{}
	}
	const add = `{"kind":"block_ip","values":["` + ip + `"],"note":"scraper","expires_hours":24}`
	if out := do(h.addRules, "", add); out.Added != 1 {
		t.Fatalf("first: %+v", out)
	}
	if out := do(h.addRules, "", add); out.Added != 0 || out.Skipped != 1 {
		t.Errorf("listed already: %+v", out)
	}
	if _, err := pool.Exec(ctx, `UPDATE net_rules SET expires_at = now() - interval '1 minute' WHERE value = $1`, ip); err != nil {
		t.Fatal(err)
	}
	if out := do(h.addRules, "", add); out.Added != 1 || rule().ID == 0 {
		t.Errorf("an expired entry added again is not in force: %+v", out)
	}
	was := rule()
	do(h.updateRule, strconv.FormatInt(was.ID, 10), `{"note":"abuse report"}`)
	if now := rule(); now.Note != "abuse report" || now.ExpiresAt == nil || !now.ExpiresAt.Equal(*was.ExpiresAt) {
		t.Errorf("a new note changed the expiry: %v -> %v", was.ExpiresAt, now.ExpiresAt)
	}
	do(h.updateRule, strconv.FormatInt(was.ID, 10), `{"note":"","expires_hours":0}`)
	if now := rule(); now.ExpiresAt != nil {
		t.Errorf("never: %v", now.ExpiresAt)
	}
}
