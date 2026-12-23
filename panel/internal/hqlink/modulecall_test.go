package hqlink

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// moduleHQ: the fake HQ plus a module's own endpoint below /api/panel/v1/m/.
type moduleHQ struct {
	*fakeHQ
	mu     sync.Mutex
	paths  []string
	bodies []string
	status int
	body   string
}

func (e *moduleHQ) handler(t *testing.T) http.Handler {
	base := e.fakeHQ.handler(t)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/panel/v1/m/") {
			base.ServeHTTP(w, r)
			return
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		b, _ := io.ReadAll(r.Body)
		e.paths, e.bodies = append(e.paths, r.URL.Path), append(e.bodies, string(b))
		if r.Header.Get("Authorization") != "Bearer ipl_secret_token_value" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":{"code":"unlinked"}}`))
			return
		}
		w.WriteHeader(e.status)
		_, _ = w.Write([]byte(e.body))
	})
}

// TestModuleCall (WP6): a module's call goes to /api/panel/v1/m/<key>/<path>
// with the link token, only while the entitlement lists the module; IPTV OS's
// refusal comes back as a ModuleError with its code; a revoked link unlinks.
func TestModuleCall(t *testing.T) {
	e := &moduleHQ{fakeHQ: &fakeHQ{approve: 1}, status: 200, body: `{"ok":true}`}
	hq := httptest.NewServer(e.handler(t))
	t.Cleanup(hq.Close)
	e.origin = hq.URL
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	s := New(hq.URL, true, t.TempDir(), newBox(t), "2.0.0", usage)
	clk := &testClock{t: time.Now().UTC().Truncate(time.Second)}
	s.now = clk.now
	if err := s.SetEntitlementKey(base64.StdEncoding.EncodeToString(pub)); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if s.PanelID() != "" {
		t.Fatal("a panel ID before the first link")
	}
	if err := s.ModuleCall(ctx, "apps", "document", nil, nil); !errors.Is(err, ErrModuleOff) {
		t.Fatalf("unlinked: %v", err)
	}
	if err := s.ModuleCall(ctx, "Apps", "x", nil, nil); err == nil || errors.Is(err, ErrModuleOff) {
		t.Fatalf("a bad key passed: %v", err)
	}
	if err := s.ModuleCall(ctx, "apps", "../entitlement", nil, nil); err == nil || errors.Is(err, ErrModuleOff) {
		t.Fatalf("a bad path passed: %v", err)
	}
	if _, err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the link", s.Linked)
	if len(s.PanelID()) != 32 {
		t.Fatalf("panel ID %q", s.PanelID())
	}
	modules := []EntitledModule{{Key: "epg", Until: clk.now().Add(30 * day), Sub: 1}}
	e.fakeHQ.mu.Lock()
	e.entDoc = func() string { return signDoc(key, docFor(s, hq.URL, clk.now(), modules...)) }
	e.fakeHQ.mu.Unlock()
	if err := s.RefreshEntitlement(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.ModuleCall(ctx, "apps", "document", nil, nil); !errors.Is(err, ErrModuleOff) || len(e.paths) != 0 {
		t.Fatalf("not entitled: %v, %d sent", err, len(e.paths))
	}
	modules = append(modules, EntitledModule{Key: "apps", Until: clk.now().Add(30 * day), Quota: map[string]int{"apps": 5}, Sub: 2, Package: true})
	if err := s.RefreshEntitlement(ctx); err != nil {
		t.Fatal(err)
	}
	var out struct{ OK bool }
	if err := s.ModuleCall(ctx, "apps", "apps/create", map[string]any{"name": "A"}, &out); err != nil || !out.OK {
		t.Fatalf("call: %v %+v", err, out)
	}
	if e.paths[0] != "/api/panel/v1/m/apps/apps/create" || e.bodies[0] != `{"name":"A"}` {
		t.Fatalf("sent %v %v", e.paths, e.bodies)
	}
	e.mu.Lock()
	e.status, e.body = 201, `{"ok":true}` // a create answers 201
	e.mu.Unlock()
	out.OK = false
	if err := s.ModuleCall(ctx, "apps", "apps/create", nil, &out); err != nil || !out.OK {
		t.Fatalf("201: %v %+v", err, out)
	}
	e.mu.Lock()
	e.status, e.body = 409, `{"error":{"code":"quota_full"}}`
	e.mu.Unlock()
	var me *ModuleError
	if err := s.ModuleCall(ctx, "apps", "apps/create", nil, nil); !errors.As(err, &me) || me.Code != "quota_full" || me.Status != 409 {
		t.Fatalf("refusal: %v", err)
	}
	s.mu.Lock()
	s.link.Token = s.box.Seal("ipl_other")
	s.mu.Unlock()
	if err := s.ModuleCall(ctx, "apps", "document", nil, nil); !errors.Is(err, ErrNotLinked) || s.Linked() {
		t.Fatalf("revoked: %v, linked %v", err, s.Linked())
	}
}
