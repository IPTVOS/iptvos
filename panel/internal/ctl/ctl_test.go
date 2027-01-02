package ctl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fake is the panel's local API as the host command sees it.
type fake struct {
	mu    sync.Mutex
	calls []string
	body  map[string]map[string]any
}

func (f *fake) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	j := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("GET /api/admin/settings", func(w http.ResponseWriter, r *http.Request) {
		j(w, map[string]any{"values": map[string]any{"admin_path": "k7x2", "reseller_path": "partners", "panel_url": ""},
			"info": map[string]any{"public_url": "https://tv.example.com"}})
	})
	mux.HandleFunc("GET /api/admin/accounts", func(w http.ResponseWriter, r *http.Request) {
		j(w, []map[string]any{{"id": 1, "username": "owner", "email": "owner@example.com", "role": "owner", "totp_enabled": true},
			{"id": 2, "username": "sam", "email": "sam@example.com", "role": "admin"},
			{"id": 9, "username": "reseller1", "email": "r@example.com", "role": "reseller"}})
	})
	mux.HandleFunc("POST /api/admin/accounts/{id}/password", func(w http.ResponseWriter, r *http.Request) {
		j(w, map[string]string{"username": "sam", "password": "Fresh-Random-Password-1"})
	})
	mux.HandleFunc("POST /api/admin/accounts/{id}/reset-2fa", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("POST /api/admin/accounts/{id}/unlock", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("POST /api/admin/login-limits/unlock", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("DELETE /api/admin/security/bans/{ip}", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"code":"error.not_found","message":"Not found."}}`, 404)
	})
	mux.HandleFunc("PATCH /api/admin/settings", func(w http.ResponseWriter, r *http.Request) { j(w, map[string]any{}) })
	mux.HandleFunc("GET /api/admin/engine", func(w http.ResponseWriter, r *http.Request) {
		j(w, map[string]any{"servers": []map[string]any{
			{"id": 1, "name": "Main", "role": "main", "status": "active", "connected": true, "agent_version": "2.1.0", "play_at": "https://play.example.com"},
			{"id": 4, "name": "lb-one", "role": "lb", "status": "active", "connected": true, "agent_version": "2.0.9", "play_at": "https://203.0.113.4",
				"issues": []map[string]any{{"kind": "update_needed", "level": "critical", "reason": "too_old"}}},
			{"id": 5, "name": "lb-two", "role": "lb", "status": "active", "connected": false},
		}, "certificate": map[string]any{"domains": []string{"play.example.com"}, "state": "ok"}})
	})
	mux.HandleFunc("POST /api/admin/engine/servers/{id}/self-update", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "5" {
			w.WriteHeader(409)
			j(w, map[string]string{"reason": "away", "version": "2.1.0"})
			return
		}
		w.WriteHeader(202)
		j(w, map[string]string{"version": "2.1.0"})
	})
	mux.HandleFunc("POST /api/admin/maintenance", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.mu.Lock()
		f.body["maintenance"] = in
		f.mu.Unlock()
		w.WriteHeader(201)
		j(w, map[string]any{"id": 3, "title": in["title"], "starts_at": "2026-12-24T01:00:00Z", "ends_at": "2026-12-24T03:00:00Z", "state": "scheduled"})
	})
	mux.HandleFunc("GET /api/admin/maintenance", func(w http.ResponseWriter, r *http.Request) {
		j(w, map[string]any{"maintenance": []map[string]any{{"id": 3, "title": "Update", "state": "running", "starts_at": "2026-12-19T10:00:00Z", "ends_at": "2026-12-19T11:00:00Z"}}})
	})
	mux.HandleFunc("POST /api/admin/maintenance/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("action") == "cancel" {
			http.Error(w, `{"error":{"code":"error.maintenance_state","message":"no"}}`, 409)
			return
		}
		j(w, map[string]any{"id": 3, "title": "Update", "state": "done", "starts_at": "2026-12-19T10:00:00Z", "ends_at": "2026-12-19T10:30:00Z"})
	})
	mux.HandleFunc("PUT /api/admin/updates/channel", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in["channel"] == "stable" {
			http.Error(w, `{"error":{"code":"error.update_no_stable","message":"No stable release is published yet: the panel stays on Beta."}}`, 409)
			return
		}
		j(w, map[string]any{"status": map[string]any{"channel": in["channel"]}})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "{}", 401)
			return
		}
		f.mu.Lock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		mux.ServeHTTP(w, r)
	})
}

func rig(t *testing.T) (*Ctl, *fake, *bytes.Buffer) {
	f := &fake{body: map[string]map[string]any{}}
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	out := &bytes.Buffer{}
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	return &Ctl{Base: srv.URL, Token: "test-token", Out: out, Client: srv.Client(), Now: func() time.Time { return now }, Loc: time.UTC}, f, out
}

func run(t *testing.T, c *Ctl, args ...string) error {
	t.Helper()
	return c.Run(context.Background(), args)
}

func TestURLAndAdmins(t *testing.T) {
	c, f, out := rig(t)
	if err := run(t, c, "url"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "https://tv.example.com/k7x2") || !strings.Contains(out.String(), "https://tv.example.com/partners") {
		t.Fatalf("url:\n%s", out)
	}
	out.Reset()
	if err := run(t, c, "admin", "list"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "sam") || strings.Contains(out.String(), "reseller1") || strings.Contains(out.String(), "\033[") {
		t.Fatalf("admin list (team only, no colours off a terminal):\n%s", out)
	}
	out.Reset()
	if err := run(t, c, "admin", "password", "SAM@example.com"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Fresh-Random-Password-1") || !strings.Contains(out.String(), "not shown again") {
		t.Fatalf("password:\n%s", out)
	}
	if err := run(t, c, "admin", "password", "reseller1"); err == nil {
		t.Fatal("a reseller is no team account")
	}
	out.Reset()
	if err := run(t, c, "admin", "unlock", "203.0.113.9"); err != nil {
		t.Fatalf("unlock an address without a ban: %v", err)
	}
	if err := run(t, c, "admin", "2fa-off", "owner"); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /api/admin/accounts/2/password", "POST /api/admin/login-limits/unlock", "DELETE /api/admin/security/bans/203.0.113.9", "POST /api/admin/accounts/1/reset-2fa"}
	got := strings.Join(f.calls, "\n")
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("no call %s in\n%s", w, got)
		}
	}
	if err := run(t, c, "admin", "password"); !errors.Is(err, ErrUsage) {
		t.Fatalf("missing user: %v", err)
	}
}

func TestServersAndLBUpdate(t *testing.T) {
	c, f, out := rig(t)
	c.Color = true
	if err := run(t, c, "servers"); err != nil {
		t.Fatal(err)
	}
	s := stripANSI(out.String())
	if !strings.Contains(s, "lb-one") || !strings.Contains(s, "update_needed (too_old)") || !strings.Contains(s, "away") {
		t.Fatalf("servers:\n%s", s)
	}
	if !strings.Contains(out.String(), "\033[31m") {
		t.Fatal("colours on a terminal")
	}
	out.Reset()
	c.Color = false
	err := run(t, c, "lb", "update", "--all")
	if err == nil || !strings.Contains(err.Error(), "1 of 2") {
		t.Fatalf("--all with one away: %v", err)
	}
	if !strings.Contains(out.String(), "lb-one: asked to update to 2.1.0") || !strings.Contains(out.String(), "lb-two: not connected") {
		t.Fatalf("lb update:\n%s", out)
	}
	if strings.Contains(strings.Join(f.calls, " "), "servers/1/self-update") {
		t.Fatal("Main is not a load balancer")
	}
	out.Reset()
	c.JSON = true
	if err := run(t, c, "servers"); err != nil {
		t.Fatal(err)
	}
	var list []map[string]any
	if err := json.Unmarshal(out.Bytes(), &list); err != nil || len(list) != 3 {
		t.Fatalf("--json: %v %s", err, out)
	}
}

func TestMaintenance(t *testing.T) {
	c, f, out := rig(t)
	if err := run(t, c, "maintenance", "announce", "--title", "Update", "--start", "2026-12-24 01:00", "--minutes", "120",
		"--announce", "3d", "--components", "panel, server:4", "--broadcast", "--reseller-read-only"); err != nil {
		t.Fatal(err)
	}
	b := f.body["maintenance"]
	if b["title"] != "Update" || b["starts_at"] != "2026-12-24T01:00:00Z" || b["ends_at"] != "2026-12-24T03:00:00Z" ||
		b["announce_from"] != "2026-12-21T01:00:00Z" || b["broadcast"] != true || b["reseller_read_only"] != true || len(b["components"].([]any)) != 2 {
		t.Fatalf("announce body %v", b)
	}
	if !strings.Contains(out.String(), "Maintenance #3") {
		t.Fatalf("announce:\n%s", out)
	}
	if err := run(t, c, "maintenance", "start", "--title", "Urgent", "--minutes", "30"); err != nil {
		t.Fatal(err)
	}
	if b := f.body["maintenance"]; b["now"] != true || b["minutes"] != float64(30) {
		t.Fatalf("start now %v", b)
	}
	out.Reset()
	if err := run(t, c, "maintenance", "end"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(f.calls, " "), "POST /api/admin/maintenance/3/end") || !strings.Contains(out.String(), "ended now") {
		t.Fatalf("end the only running one: %v\n%s", f.calls, out)
	}
	if err := run(t, c, "maintenance", "cancel", "3"); err == nil || !strings.Contains(err.Error(), "cannot be cancelled") {
		t.Fatalf("cancel a running one: %v", err)
	}
	for _, bad := range [][]string{{"maintenance", "announce", "--start", "2026-12-24 01:00", "--minutes", "5"}, {"maintenance", "announce", "--title", "x", "--start", "tomorrow"},
		{"maintenance", "extend", "3"}, {"maintenance", "nope"}} {
		if err := run(t, c, bad...); !errors.Is(err, ErrUsage) {
			t.Errorf("%v: %v", bad, err)
		}
	}
}

func TestMainExitCodes(t *testing.T) {
	c, _, _ := rig(t)
	var errOut bytes.Buffer
	if code := Main(c, []string{"status-page", "off"}, &errOut); code != 0 {
		t.Fatalf("status-page off: %d %s", code, errOut.String())
	}
	if code := Main(c, []string{"frobnicate"}, &errOut); code != 2 {
		t.Fatalf("unknown command: %d", code)
	}
	c.Token = "wrong"
	errOut.Reset()
	if code := Main(c, []string{"url"}, &errOut); code != 1 || !strings.Contains(errOut.String(), "ADMIN_TOKEN") {
		t.Fatalf("refused token: %d %s", code, errOut.String())
	}
	c.Token = ""
	if code := Main(c, []string{"url"}, io.Discard); code != 1 {
		t.Fatalf("no token: %d", code)
	}
}

// TestReleaseChannel: iptvos update --channel sets the panel's channel with
// the host's token (#195); the panel's refusal is the command's error.
func TestReleaseChannel(t *testing.T) {
	c, f, out := rig(t)
	if err := run(t, c, "release-channel", "dev"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "development channel") || !strings.Contains(strings.Join(f.calls, " "), "PUT /api/admin/updates/channel") {
		t.Fatalf("dev: %v\n%s", f.calls, out)
	}
	if err := run(t, c, "release-channel", "stable"); err == nil || !strings.Contains(err.Error(), "No stable release") {
		t.Fatalf("stable before it is published: %v", err)
	}
	if err := run(t, c, "release-channel", "nightly"); !errors.Is(err, ErrUsage) {
		t.Fatalf("nightly: %v", err)
	}
}

// TestDoctor: what the panel's part of iptvos doctor marks FAIL also ends the
// command with an error, so the host's part does not say that all is well.
func TestDoctor(t *testing.T) {
	for _, tc := range []struct {
		name, health, incidents string
		wants                   []string
		fails                   bool
	}{
		{"nothing", `{"servers":[],"issues":[]}`, `{"stats":{"open":0,"critical":0}}`, []string{"ok   no problems", "ok   no open incidents"}, false},
		{"warnings only", `{"servers":[{"name":"Main","issues":[{"level":"warning","key":"admin.issue_cpu","server":"Main"}]}],"issues":[]}`, `{"stats":{"open":1,"critical":0}}`,
			[]string{"warn Main: cpu", "warn 1 open incident"}, false},
		{"a critical problem", `{"servers":[{"name":"Main","issues":[{"level":"critical","key":"admin.issue_disk","server":"Main"}]}],"issues":[]}`, `{"stats":{"open":0,"critical":0}}`,
			[]string{"FAIL Main: disk"}, true},
		{"a critical incident", `{"servers":[],"issues":[]}`, `{"stats":{"open":2,"critical":1}}`, []string{"FAIL 2 open incident"}, true},
		{"incidents not readable", `{"servers":[],"issues":[]}`, "", []string{"FAIL the open incidents"}, true},
	} {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /api/admin/health", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, tc.health) })
		mux.HandleFunc("GET /api/admin/ops-incidents", func(w http.ResponseWriter, _ *http.Request) {
			if tc.incidents == "" {
				w.WriteHeader(http.StatusInternalServerError)
			}
			_, _ = io.WriteString(w, tc.incidents)
		})
		srv := httptest.NewServer(mux)
		out := &bytes.Buffer{}
		err := run(t, &Ctl{Base: srv.URL, Token: "test-token", Out: out, Client: srv.Client(), Now: time.Now, Loc: time.UTC}, "doctor")
		srv.Close()
		if (err != nil) != tc.fails {
			t.Errorf("%s: error %v, wanted one: %v", tc.name, err, tc.fails)
		}
		for _, w := range tc.wants {
			if !strings.Contains(out.String(), w) {
				t.Errorf("%s: no %q in:\n%s", tc.name, w, out.String())
			}
		}
	}
}
