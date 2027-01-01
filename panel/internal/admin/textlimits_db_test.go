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

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestTextLimitsCountCharacters: a limit of 80 characters is 80 letters in
// every language, not 80 bytes ("ü" and "ş" have two).
func TestTextLimitsCountCharacters(t *testing.T) {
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
	save := func(n int) int {
		w := httptest.NewRecorder()
		h.saveTicketCategory(w, httptest.NewRequest("POST", "/api/admin/tickets/categories", strings.NewReader(`{"name":"`+strings.Repeat("ş", n)+`","enabled":true}`)), 0)
		return w.Code
	}
	if code := save(80); code != http.StatusOK {
		t.Errorf("80 letters: %d", code)
	}
	if code := save(81); code != http.StatusBadRequest {
		t.Errorf("81 letters: %d", code)
	}
}

// TestWebhookLimitPerAccount: the 20 webhooks are an account's own; the hooks
// of resellers do not use up the team's.
func TestWebhookLimitPerAccount(t *testing.T) {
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
	if _, err := pool.Exec(ctx, `DELETE FROM webhooks`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM webhooks`) })
	h := testHandler(t)
	h.st = store.New(pool)
	if h.secretBox, err = secure.NewBox("webhook-test-key-0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	mk := func(name, role string) *store.Admin {
		name += strconv.FormatInt(time.Now().UnixNano(), 36)
		a, err := h.st.CreateAdmin(ctx, store.NewAdmin{Username: name, Email: name + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	team, res := mk("whl-t", "admin"), mk("whl-r", store.RoleReseller)
	add := func(a *store.Admin) int {
		r := httptest.NewRequest("POST", "/api/admin/webhooks", strings.NewReader(`{"url":"https://hooks.example.test/x"}`))
		w := httptest.NewRecorder()
		h.saveWebhook(w, r.WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Admin: a, Role: a.Role})), nil)
		return w.Code
	}
	for i := range 20 {
		if code := add(res); code >= 300 {
			t.Fatalf("reseller's hook %d: %d", i+1, code)
		}
	}
	if code := add(res); code != http.StatusBadRequest {
		t.Errorf("the reseller's hook 21: %d", code)
	}
	if code := add(team); code >= 300 {
		t.Errorf("the team's first hook: %d", code)
	}
	// The team's events: not for a reseller's hook, whoever changes it.
	hooks, err := h.st.ListWebhooks(ctx, []int64{res.ID})
	if err != nil || len(hooks) == 0 {
		t.Fatal(hooks, err)
	}
	change := func(a *store.Admin, event string) int {
		r := httptest.NewRequest("PUT", "/api/admin/webhooks/1", strings.NewReader(`{"url":"https://hooks.example.test/x","events":["`+event+`"]}`))
		w := httptest.NewRecorder()
		h.saveWebhook(w, r.WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Admin: a, Role: a.Role})), &hooks[0])
		return w.Code
	}
	for _, a := range []*store.Admin{res, team} {
		if code := change(a, "server.down"); code != http.StatusBadRequest {
			t.Errorf("%s: server.down on a reseller's hook: %d", a.Role, code)
		}
		if code := change(a, "ticket.created"); code >= 300 {
			t.Errorf("%s: ticket.created on a reseller's hook: %d", a.Role, code)
		}
	}
}
