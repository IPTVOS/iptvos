package modules

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// TestPublicAndAccounts (WP6): public routes answer below /api/m/<key>/ with
// the entitlement check only; a module with Accounts uses ProtectAny (and
// mounts nothing without it).
func TestPublicAndAccounts(t *testing.T) {
	t.Cleanup(func() { mu.Lock(); delete(registry, "pub-test"); mu.Unlock() })
	Register(Module{Key: "pub-test", Accounts: true,
		Routes: func(h Host, mux *http.ServeMux) {
			mux.HandleFunc("POST /x", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("admin")) })
		},
		Public: func(h Host, mux *http.ServeMux) {
			mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("public")) })
		},
	})
	entitled, anyCalls := false, 0
	h := Host{
		Entitled: func(k string) bool { return entitled },
		Protect: func(role string, next http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) { http.Error(w, "team only", http.StatusForbidden) }
		},
	}
	mux := http.NewServeMux()
	Mount(mux, h) // no ProtectAny: the Accounts module's admin routes are not mounted at all
	MountPublic(mux, h)
	do := func(method, path string) (int, string) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec.Code, rec.Body.String()
	}
	if c, _ := do("POST", "/api/admin/m/pub-test/x"); c != http.StatusNotFound {
		t.Fatalf("Accounts without ProtectAny: %d", c)
	}
	if c, b := do("GET", "/api/m/pub-test/v1/config"); c != http.StatusForbidden || !strings.Contains(b, "module_not_entitled") {
		t.Fatalf("public, not entitled: %d %s", c, b)
	}
	entitled = true
	if c, b := do("GET", "/api/m/pub-test/v1/config"); c != 200 || b != "public" {
		t.Fatalf("public: %d %s", c, b)
	}
	h.ProtectAny = func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { anyCalls++; next(w, r) }
	}
	mux2 := http.NewServeMux()
	Mount(mux2, h)
	rec := httptest.NewRecorder()
	mux2.ServeHTTP(rec, httptest.NewRequest("POST", "/api/admin/m/pub-test/x", nil))
	if rec.Code != 200 || anyCalls != 1 {
		t.Fatalf("Accounts with ProtectAny: %d, %d calls", rec.Code, anyCalls)
	}
}

type fakeLocalizer map[string]fs.FS

func (f fakeLocalizer) AddModule(key string, fsys fs.FS) error { f[key] = fsys; return nil }

func TestMigrateAndLocales(t *testing.T) {
	t.Cleanup(func() { mu.Lock(); delete(registry, "mig-test"); mu.Unlock() })
	good := fstest.MapFS{"mig-test_0001_a.sql": {Data: []byte("SELECT 1")}}
	Register(Module{Key: "mig-test", Migrations: good, Locales: fstest.MapFS{"en.json": {Data: []byte(`{}`)}}})
	var ran []fs.FS
	run := func(ctx context.Context, fsys fs.FS) (int, error) { ran = append(ran, fsys); return 1, nil }
	if n, err := Migrate(context.Background(), run); err != nil || n != 1 || len(ran) != 1 {
		t.Fatalf("migrate: %d %v", n, err)
	}
	mu.Lock()
	m := registry["mig-test"]
	m.Migrations = fstest.MapFS{"0204_x.sql": {Data: []byte("SELECT 1")}}
	registry["mig-test"] = m
	mu.Unlock()
	if _, err := Migrate(context.Background(), run); err == nil || len(ran) != 1 {
		t.Fatalf("a migration without the key's prefix ran: %v", err)
	}
	l := fakeLocalizer{}
	if err := AddLocales(l); err != nil || l["mig-test"] == nil {
		t.Fatalf("locales: %v %v", err, l)
	}
}
