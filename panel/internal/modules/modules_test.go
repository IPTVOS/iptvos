package modules

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenEditionHasNoModules(t *testing.T) {
	// the open tree registers nothing: this test binary only sees what the tests below add
	if len(Built()) != 0 || Edition() != EditionOpen || len(Keys()) != 0 {
		t.Fatalf("open build: built %v, edition %s", Keys(), Edition())
	}
}

func TestMountGate(t *testing.T) {
	t.Cleanup(func() { mu.Lock(); delete(registry, "gate-test"); mu.Unlock() })
	started := make(chan struct{}, 1)
	Register(Module{Key: "gate-test", Title: "Gate test",
		Routes: func(h Host, mux *http.ServeMux) {
			mux.HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("hi")) })
		},
		Start: func(Host) { started <- struct{}{} },
	})
	if Edition() != EditionModules || strings.Join(Keys(), ",") != "gate-test" {
		t.Fatalf("edition %s keys %v", Edition(), Keys())
	}
	entitled, signedIn, admin := false, false, false
	h := Host{
		Entitled: func(k string) bool { return k == "gate-test" && entitled },
		Protect: func(role string, next http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				if !signedIn || (role != "viewer" && !admin) {
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				next(w, r)
			}
		},
	}
	mux := http.NewServeMux()
	Mount(mux, h)
	<-started
	get := func() (int, string) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/admin/m/gate-test/hello", nil))
		return rec.Code, rec.Body.String()
	}
	if c, _ := get(); c != http.StatusUnauthorized {
		t.Fatalf("not signed in: %d, want 401 (before the entitlement)", c)
	}
	signedIn = true
	if c, b := get(); c != http.StatusForbidden || !strings.Contains(b, "module_not_entitled") {
		t.Fatalf("not entitled: %d %s", c, b)
	}
	entitled = true
	if c, b := get(); c != http.StatusOK || b != "hi" {
		t.Fatalf("entitled: %d %s", c, b)
	}
	// any other method needs an admin
	post := func() int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/admin/m/gate-test/hello", nil))
		return rec.Code
	}
	if c := post(); c != http.StatusUnauthorized {
		t.Fatalf("POST as a viewer: %d", c)
	}
	admin = true
	if c := post(); c != http.StatusMethodNotAllowed {
		t.Fatalf("POST as an admin reaches the module: %d", c)
	}
	entitled = false // the document ran out: the next request is refused
	if c, _ := get(); c != http.StatusForbidden {
		t.Fatalf("entitlement gone: %d", c)
	}
	// without a sign-in check nothing is mounted
	bare := http.NewServeMux()
	Mount(bare, Host{Entitled: func(string) bool { return true }})
	rec := httptest.NewRecorder()
	bare.ServeHTTP(rec, httptest.NewRequest("GET", "/api/admin/m/gate-test/hello", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("mounted without Protect: %d", rec.Code)
	}
}

func TestRegisterRefusesBadKeys(t *testing.T) {
	for _, k := range []string{"", "A", "../x", "x y", strings.Repeat("a", 40)} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("key %q was taken", k)
				}
			}()
			Register(Module{Key: k})
		}()
	}
}
