package admin

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/backup"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mainmove"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

type memSettings struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memSettings) Setting(_ context.Context, k, def string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.m[k]; ok {
		return v, nil
	}
	return def, nil
}

func (s *memSettings) SetSetting(_ context.Context, k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = v
	return nil
}

// TestMoveMainAPI (#147): only the owner; the passphrase must be the
// backups' one and the address a public one; the code comes once (no-store)
// and never in a later answer; a panel marked moved takes no new move and
// says where it went.
func TestMoveMainAPI(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	cfg := &config.Config{Version: "2.0.0", AdminToken: "owner-api-token", SecretKey: strings.Repeat("k", 32), PublicURL: "https://old.example.com"}
	guard, err := adminauth.New(cfg, nil, nil, b, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewBox(cfg.SecretKey)
	if err != nil {
		t.Fatal(err)
	}
	st := &memSettings{m: map[string]string{}}
	data := t.TempDir()
	bk := backup.New(st, box, data+"/backups", backup.Source{DatabaseURL: "postgres://nobody@127.0.0.1:1/none"}, time.UTC, log)
	pass := "a long backup passphrase"
	if _, err := bk.SetSettings(context.Background(), backup.Update{Passphrase: &pass}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{cfg: cfg, b: b, log: log, guard: guard, backups: bk}
	h.SetMainMove(mainmove.New(st, data), nil)
	mux := http.NewServeMux()
	h.registerMainMove(mux)
	call := func(role, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if role != "" {
			r = r.WithContext(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Role: role, APIKey: true}))
		}
		w := httptest.NewRecorder()
		switch {
		case role == "":
			mux.ServeHTTP(w, r)
		case method == "GET" && path == "/api/admin/move":
			h.moveGet(w, r)
		case path == "/api/admin/move":
			h.movePrepare(w, r)
		case path == "/api/admin/move/finish":
			h.moveFinish(w, r)
		case path == "/api/admin/move/state":
			h.moveState(w, r)
		case path == "/api/admin/move/claim":
			h.moveClaim(w, r)
		}
		return w
	}
	if w := call("", "POST", "/api/admin/move", `{}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("not signed in: %d", w.Code)
	}
	if w := call("owner", "POST", "/api/admin/move", `{"new_address":"203.0.113.5","passphrase":"not it at all"}`); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "error.move_passphrase_wrong") {
		t.Fatalf("wrong passphrase: %d %s", w.Code, w.Body)
	}
	if w := call("owner", "POST", "/api/admin/move", `{"new_address":"127.0.0.1","passphrase":"`+pass+`"}`); !strings.Contains(w.Body.String(), "error.move_bad_address") {
		t.Fatalf("loopback: %d %s", w.Code, w.Body)
	}
	w := call("owner", "POST", "/api/admin/move", `{"new_address":"203.0.113.5","passphrase":"`+pass+`"}`)
	var out struct {
		Code string `json:"code"`
		Move struct {
			Backup string `json:"backup"`
			State  string `json:"state"`
		} `json:"move"`
	}
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(mainmove.NormalizeCode(out.Code)) != 24 ||
		!backup.ValidName(out.Move.Backup) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("prepare: %d %s", w.Code, w.Body)
	}
	waitFor := time.Now().Add(5 * time.Second)
	for bk.Running() && time.Now().Before(waitFor) {
		time.Sleep(20 * time.Millisecond)
	}
	g := call("owner", "GET", "/api/admin/move", "")
	if g.Code != http.StatusOK || strings.Contains(g.Body.String(), out.Code) || strings.Contains(g.Body.String(), "code_hash") ||
		!strings.Contains(g.Body.String(), `"source":true`) {
		t.Fatalf("get: %d %s", g.Code, g.Body)
	}
	// the new server's claim needs the engine
	if w := call("owner", "POST", "/api/admin/move/claim", `{"code":"x"}`); !strings.Contains(w.Body.String(), "error.move_engine_off") {
		t.Fatalf("claim without engine: %s", w.Body)
	}
	if w := call("owner", "POST", "/api/admin/move/finish", `{"panel_url":"ftp://x"}`); !strings.Contains(w.Body.String(), "error.move_bad_panel_url") {
		t.Fatalf("bad panel url: %s", w.Body)
	}
	if w := call("owner", "POST", "/api/admin/move/finish", `{"panel_url":"https://new.example.com/admin"}`); w.Code != http.StatusOK {
		t.Fatalf("finish: %d %s", w.Code, w.Body)
	}
	if w := call("viewer", "GET", "/api/admin/move/state", ""); !strings.Contains(w.Body.String(), `"moved":true`) || !strings.Contains(w.Body.String(), `"url":"https://new.example.com"`) {
		t.Fatalf("state: %s", w.Body)
	}
	if w := call("owner", "POST", "/api/admin/move", `{"new_address":"203.0.113.6","passphrase":"`+pass+`"}`); w.Code != http.StatusConflict {
		t.Fatalf("a new move after moving: %d %s", w.Code, w.Body)
	}
}
