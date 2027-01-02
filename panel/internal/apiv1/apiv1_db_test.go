package apiv1

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Database tests of the v1 foundation (IPTVOS_TEST_DATABASE_URL): key
// scopes, the IP allow-list, the API switches and Idempotency-Key.

type env struct {
	t       *testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	st      *store.Store
	set     *settings.Service
	mux     *http.ServeMux
	h       http.Handler // mux behind the v1 not_found, as in server.Public
	creates atomic.Int32 // runs of the test create handler
	bigs    atomic.Int32 // runs of the test handler with a large answer
	guard   *adminauth.Service
	c       *cache.Cache
	b       *i18n.Bundle
	log     *i18n.Logger
	api     *API
}

// prepare: a migrated, emptied database and the guard; no routes yet.
func prepare(t *testing.T) *env {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		time.Sleep(100 * time.Millisecond) // audit entries are written in the background
		pool.Close()
	})
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	// No RESTART IDENTITY: the credit ledger cannot be emptied, so ids of
	// accounts and lines must not come round again.
	if _, err := pool.Exec(ctx, `TRUNCATE admins, users, packages, webhooks, api_keys, api_idempotency, audit_log CASCADE`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM settings WHERE key IN ('reseller_api', 'panel_url')`); err != nil {
		t.Fatal(err)
	}
	// a window a broken run left running must not keep this run's resellers read only
	if _, err := pool.Exec(ctx, `DELETE FROM status_maintenance`); err != nil {
		t.Fatal(err)
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	guard, err := adminauth.New(&config.Config{SecretKey: "apiv1-test-secret-key", SessionTTL: time.Hour}, st, c, b, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	guard.SetSettings(set)
	return &env{t: t, ctx: ctx, pool: pool, st: st, set: set, mux: http.NewServeMux(), guard: guard, c: c, b: b, log: log}
}

// setup: the v1 API without the panel's line handlers, plus test writes.
func setup(t *testing.T) *env {
	e := prepare(t)
	st, guard := e.st, e.guard
	a := New(guard, st, e.b, e.log, "v1.2.3")
	a.Register(e.mux)
	e.h = a.NotFound(e.mux, e.mux)
	// A create that charges 5 credits, like the real one (task B): the
	// Idempotency-Key must keep a retry from charging twice.
	e.mux.HandleFunc("POST /api/v1/lines", a.write(func(w http.ResponseWriter, r *http.Request) {
		e.creates.Add(1)
		var in struct {
			Username string `json:"username"`
		}
		if !a.Decode(w, r, &in) {
			return
		}
		p := adminauth.PrincipalFrom(r.Context())
		id := p.ID()
		u, err := st.CreateUser(r.Context(), store.NewUser{Username: in.Username, PasswordHash: "x", Status: "active", MaxConnections: 1, OwnerID: &id},
			&store.LineCharge{AccountID: id, Credits: credit.Whole(5), Reason: "line_create", ActorID: &id})
		switch {
		case errors.Is(err, store.ErrInsufficientCredits):
			a.fail(w, r, http.StatusConflict, "error.insufficient_credits")
		case errors.Is(err, store.ErrConflict):
			a.fail(w, r, http.StatusConflict, "error.username_taken")
		case err != nil:
			a.internal(w, r, err)
		default:
			httpx.JSON(w, http.StatusCreated, map[string]any{"id": u.ID, "username": u.Username})
		}
	}))
	// A write whose answer is larger than what the store keeps.
	e.mux.HandleFunc("POST /api/v1/test/big", a.write(func(w http.ResponseWriter, r *http.Request) {
		e.bigs.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(strings.Repeat("x", maxKeptBody+1)))
	}))
	ok := guard.ProtectAny(func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	e.mux.HandleFunc("GET /api/admin/lines", ok)
	e.mux.HandleFunc("POST /api/admin/lines", ok)
	e.mux.HandleFunc("GET /api/admin/webhooks", ok)
	e.mux.HandleFunc("GET /api/admin/packages", ok)
	return e
}

func (e *env) account(name, role string, parent *int64, credits int) *store.Admin {
	e.t.Helper()
	a, err := e.st.CreateAdmin(e.ctx, store.NewAdmin{Username: name, Email: name + "@example.com", PasswordHash: "x", Role: role, Lang: "en", ParentID: parent})
	if err != nil {
		e.t.Fatal(err)
	}
	if credits > 0 {
		if _, err := e.st.AdjustCredits(e.ctx, a.ID, store.Grant{Amount: credit.Whole(int64(credits))}); err != nil {
			e.t.Fatal(err)
		}
	}
	return a
}

// key creates an API key of the account and returns it.
func (e *env) key(a *store.Admin, scopes []string, ips ...string) string {
	e.t.Helper()
	k := "ipk_" + secure.RandomToken(24)
	if _, err := e.st.CreateAPIKey(e.ctx, store.APIKey{AdminID: a.ID, Name: "test", Prefix: k[:12], Hash: secure.HashToken(k), Scopes: scopes, AllowedIPs: ips}); err != nil {
		e.t.Fatal(err)
	}
	return k
}

type call struct {
	method, path, key, body, idem, ip string
}

func (e *env) do(c call) (int, map[string]any, http.Header) {
	e.t.Helper()
	r := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
	r.RemoteAddr = "192.0.2.10:40000"
	if c.ip != "" {
		r.RemoteAddr = c.ip + ":40000"
		if strings.Contains(c.ip, ":") {
			r.RemoteAddr = "[" + c.ip + "]:40000"
		}
	}
	if c.key != "" {
		r.Header.Set("Authorization", "Bearer "+c.key)
	}
	if c.body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if c.idem != "" {
		r.Header.Set("Idempotency-Key", c.idem)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out, w.Header()
}

func errCode(body map[string]any) string {
	m, _ := body["error"].(map[string]any)
	s, _ := m["code"].(string)
	return s
}

// credits is an account's balance in credits.
func (e *env) credits(id int64) float64 {
	e.t.Helper()
	a, err := e.st.AdminByID(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return a.Credits.Float()
}

var whmcs = []string{adminauth.ScopeLinesRead, adminauth.ScopeLinesWrite, adminauth.ScopePackagesRead, adminauth.ScopeCreditsRead}

func TestKeyScopes(t *testing.T) {
	e := setup(t)
	r := e.account("shop", store.RoleReseller, nil, 100)
	full := e.key(r, adminauth.AllScopes)
	prov := e.key(r, whmcs)
	read := e.key(r, adminauth.ReadScopes)

	// ping: every key, with its own scopes and the account's credits
	code, body, _ := e.do(call{method: "GET", path: "/api/v1/ping", key: prov})
	if code != 200 || body["api_version"] != float64(Version) || body["role"] != store.RoleReseller || body["credits"] != float64(100) || body["panel_version"] != "1.2.3" {
		t.Fatalf("ping = %d %v", code, body)
	}
	if got, _ := json.Marshal(body["scopes"]); string(got) != `["lines:read","lines:write","packages:read","credits:read"]` {
		t.Fatalf("ping scopes = %s", got)
	}

	for _, c := range []struct {
		name, key, method, path string
		want                    int
		code                    string
	}{
		{"full: webhooks", full, "GET", "/api/admin/webhooks", 200, ""},
		{"provisioning: lines", prov, "GET", "/api/admin/lines", 200, ""},
		{"provisioning: packages", prov, "GET", "/api/admin/packages", 200, ""},
		{"provisioning: change lines", prov, "POST", "/api/admin/lines", 200, ""},
		{"provisioning: webhooks need account:read", prov, "GET", "/api/admin/webhooks", 403, "error.api_key_scope"},
		{"read: lines", read, "GET", "/api/admin/lines", 200, ""},
		{"read: webhooks (as before scopes)", read, "GET", "/api/admin/webhooks", 200, ""},
		{"read: no line changes", read, "POST", "/api/admin/lines", 403, "error.api_key_scope"},
		{"read: no line changes (v1 code)", read, "POST", "/api/v1/lines", 403, httpx.CodeScopeMissing},
		{"unknown v1 path", full, "GET", "/api/v1/nothing", 404, httpx.CodeNotFound},
		{"no key (v1 code)", "", "GET", "/api/v1/ping", 401, httpx.CodeUnauthorized},
	} {
		code, body, _ := e.do(call{method: c.method, path: c.path, key: c.key, body: `{"username":"scope-line"}`})
		if code != c.want || errCode(body) != c.code {
			t.Errorf("%s: %d %q, want %d %q", c.name, code, errCode(body), c.want, c.code)
		}
	}
}

func TestKeyAllowList(t *testing.T) {
	e := setup(t)
	r := e.account("shop", store.RoleReseller, nil, 0)
	k := e.key(r, adminauth.AllScopes, "198.51.100.0/24", "2001:db8::7")

	for _, ip := range []string{"198.51.100.7", "2001:db8::7", "::ffff:198.51.100.200"} {
		if code, body, _ := e.do(call{method: "GET", path: "/api/v1/ping", key: k, ip: ip}); code != 200 {
			t.Fatalf("from %s: %d %v, want 200", ip, code, body)
		}
	}
	for i := 0; i < 3; i++ {
		code, body, _ := e.do(call{method: "GET", path: "/api/v1/ping", key: k, ip: "203.0.113.5"})
		if code != 403 || errCode(body) != httpx.CodeIPNotAllowed {
			t.Fatalf("from 203.0.113.5: %d %v, want 403 %s", code, body, httpx.CodeIPNotAllowed)
		}
	}
	if code, body, _ := e.do(call{method: "GET", path: "/api/admin/lines", key: k, ip: "203.0.113.5"}); code != 403 || errCode(body) != "error.api_key_ip_denied" {
		t.Fatalf("panel API from 203.0.113.5: %d %v", code, body)
	}
	// Refusals are audited – once per key, address and minute.
	var n int
	for try := 0; try < 50; try++ {
		if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM audit_log WHERE action = 'api_keys.ip_denied' AND ip = '203.0.113.5' AND status = 403 AND actor = 'shop (API: test)'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	_ = e.pool.QueryRow(e.ctx, `SELECT count(*) FROM audit_log WHERE action = 'api_keys.ip_denied'`).Scan(&n)
	if n != 1 {
		t.Fatalf("audit entries for the refused address = %d, want 1", n)
	}
}

func TestAPISwitches(t *testing.T) {
	e := setup(t)
	top := e.account("top", store.RoleReseller, nil, 0)
	sub := e.account("sub", store.RoleReseller, &top.ID, 0)
	staff := e.account("ops", "admin", nil, 0)
	subKey, staffKey := e.key(sub, adminauth.AllScopes), e.key(staff, adminauth.AllScopes)
	ping := func(k string) (int, string) {
		code, body, _ := e.do(call{method: "GET", path: "/api/v1/ping", key: k})
		return code, errCode(body)
	}
	if code, c := ping(subKey); code != 200 {
		t.Fatalf("default: %d %s, want 200 (resellers may use the API unless switched off)", code, c)
	}
	perm := func(a *store.Admin, o string) {
		t.Helper()
		if err := e.st.SetRightsOverride(e.ctx, a.ID, map[string]json.RawMessage{"api": json.RawMessage(o)}, true); err != nil {
			t.Fatal(err)
		}
	}
	perm(top, "false")
	if code, c := ping(subKey); code != 403 || c != httpx.CodeAPIDisabled {
		t.Fatalf("account above switched off: %d %s, want 403 %s", code, c, httpx.CodeAPIDisabled)
	}
	perm(top, "true")
	perm(sub, "false")
	if code, _ := ping(subKey); code != 403 {
		t.Fatalf("own switch off: %d, want 403", code)
	}
	perm(sub, "true")
	if _, err := e.set.Update(e.ctx, map[string]any{"reseller_api": false}); err != nil {
		t.Fatal(err)
	}
	if code, c := ping(subKey); code != 403 || c != httpx.CodeAPIDisabled {
		t.Fatalf("panel setting off: %d %s, want 403", code, c)
	}
	if code, c := ping(staffKey); code != 200 {
		t.Fatalf("team key with the reseller setting off: %d %s, want 200", code, c)
	}
}

func TestIdempotencyKey(t *testing.T) {
	e := setup(t)
	r := e.account("shop", store.RoleReseller, nil, 12)
	k := e.key(r, whmcs)
	create := func(idem, body string) (int, map[string]any, http.Header) {
		return e.do(call{method: "POST", path: "/api/v1/lines", key: k, idem: idem, body: body})
	}

	code, first, h := create("whmcs:41:create:1001", `{"username":"idem-a"}`)
	if code != 201 || h.Get(replayHeader) != "" || e.credits(r.ID) != 7 {
		t.Fatalf("first call: %d %v, credits %v", code, first, e.credits(r.ID))
	}
	// the retry after a timeout: the same answer, no second line, no second charge
	code, again, h := create("whmcs:41:create:1001", `{"username":"idem-a"}`)
	if code != 201 || h.Get(replayHeader) != "true" || again["id"] != first["id"] || e.creates.Load() != 1 || e.credits(r.ID) != 7 {
		t.Fatalf("retry: %d %v replayed=%q runs=%d credits=%v", code, again, h.Get(replayHeader), e.creates.Load(), e.credits(r.ID))
	}
	// the same key for another request
	if code, body, _ := create("whmcs:41:create:1001", `{"username":"idem-b"}`); code != 422 || errCode(body) != httpx.CodeIdempotencyKeyReused {
		t.Fatalf("other body: %d %v, want 422 %s", code, body, httpx.CodeIdempotencyKeyReused)
	}
	if e.creates.Load() != 1 {
		t.Fatal("a reused key ran the request")
	}
	// a failure is not kept: after a top-up the same key runs again
	if code, body, _ := create("whmcs:42:create:1002", `{"username":"idem-c"}`); code != 201 {
		t.Fatalf("second line: %d %v", code, body)
	}
	if code, body, _ := create("whmcs:43:create:1003", `{"username":"idem-d"}`); code != 409 || errCode(body) != httpx.CodeInsufficientCredits {
		t.Fatalf("too few credits: %d %v, want 409 %s", code, body, httpx.CodeInsufficientCredits)
	}
	if _, err := e.st.AdjustCredits(e.ctx, r.ID, store.Grant{Amount: credit.Whole(5)}); err != nil {
		t.Fatal(err)
	}
	if code, body, h := create("whmcs:43:create:1003", `{"username":"idem-d"}`); code != 201 || h.Get(replayHeader) != "" || e.credits(r.ID) != 2 {
		t.Fatalf("after the top-up: %d %v replayed=%q credits=%v", code, body, h.Get(replayHeader), e.credits(r.ID))
	}
	// keys belong to the account: another reseller's identical key runs on its own
	other := e.account("other", store.RoleReseller, nil, 5)
	ok := e.key(other, whmcs)
	if code, body, h := e.do(call{method: "POST", path: "/api/v1/lines", key: ok, idem: "whmcs:41:create:1001", body: `{"username":"idem-e"}`}); code != 201 || h.Get(replayHeader) != "" {
		t.Fatalf("other account, same key: %d %v", code, body)
	}
	// a bad key and a key still running
	if code, body, _ := create("has space", `{"username":"idem-f"}`); code != 400 || errCode(body) != httpx.CodeIdempotencyKeyInvalid {
		t.Fatalf("bad key: %d %v", code, body)
	}
	body := `{"username":"idem-g"}`
	if _, claimed, err := e.st.ClaimIdempotency(e.ctx, r.ID, 0, "whmcs:44:create:1", requestHash(httptest.NewRequest("POST", "/api/v1/lines", nil), []byte(body))); err != nil || !claimed {
		t.Fatal(claimed, err)
	}
	if code, body, h := create("whmcs:44:create:1", body); code != 409 || errCode(body) != httpx.CodeIdempotencyInProgress || h.Get("Retry-After") == "" {
		t.Fatalf("still running: %d %v", code, body)
	}
	// an expired key counts as new
	if _, err := e.pool.Exec(e.ctx, `UPDATE api_idempotency SET created_at = now() - interval '49 hours' WHERE key = 'whmcs:41:create:1001' AND account_id = $1`, r.ID); err != nil {
		t.Fatal(err)
	}
	if code, body, _ := create("whmcs:41:create:1001", `{"username":"idem-a"}`); code != 409 || errCode(body) != httpx.CodeUsernameTaken || e.creates.Load() != 6 {
		t.Fatalf("expired key: %d %v runs=%d, want it to run again (and find the line taken)", code, body, e.creates.Load())
	}
	if n, err := e.st.PurgeIdempotency(e.ctx); err != nil || n != 0 {
		t.Fatalf("purge = %d, %v (the failed rerun released its key)", n, err)
	}
}

// TestIdempotencyLargeAnswer: a successful write whose answer is too large
// to keep still holds its key – the retry gets the status and a marker, the
// write does not run again.
func TestIdempotencyLargeAnswer(t *testing.T) {
	e := setup(t)
	r := e.account("shop", store.RoleReseller, nil, 0)
	k := e.key(r, adminauth.AllScopes)
	big := call{method: "POST", path: "/api/v1/test/big", key: k, idem: "whmcs:9:big:1", body: `{}`}
	if code, _, h := e.do(big); code != 201 || h.Get(replayHeader) != "" {
		t.Fatalf("first call: %d", code)
	}
	code, body, h := e.do(big)
	if code != 201 || h.Get(replayHeader) != "true" || body["idempotent_replay"] != "truncated" || !strings.HasPrefix(h.Get("Content-Type"), "application/json") {
		t.Fatalf("retry: %d %v %v", code, body, h)
	}
	if n := e.bigs.Load(); n != 1 {
		t.Fatalf("the write ran %d times, want 1", n)
	}
}

// TestIdempotencyConcurrent: the same key sent several times at once runs once.
func TestIdempotencyConcurrent(t *testing.T) {
	e := setup(t)
	r := e.account("shop", store.RoleReseller, nil, 100)
	k := e.key(r, whmcs)
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _, _ = e.do(call{method: "POST", path: "/api/v1/lines", key: k, idem: "whmcs:7:create:1", body: `{"username":"idem-par"}`})
		}()
	}
	wg.Wait()
	if e.creates.Load() != 1 || e.credits(r.ID) != 95 {
		t.Fatalf("runs = %d, credits = %v (codes %v), want 1 run and one charge", e.creates.Load(), e.credits(r.ID), codes)
	}
	for _, c := range codes {
		if c != 201 && c != 409 {
			t.Fatalf("codes %v: want 201 (run or replay) or 409 (in progress)", codes)
		}
	}
}
