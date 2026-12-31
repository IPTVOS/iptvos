package admin

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/hostops"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/updates"
)

// TestInstallUpdate: the owner starts the update to what the signed channel
// offers – a job for the host with the version and the channel; a version
// the channel does not offer, an older one, a panel without the host's side
// and a second update while one runs are refused, and nobody but the owner
// gets through.
func TestInstallUpdate(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	keyFile := filepath.Join(t.TempDir(), "release-signing.pub")
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644)
	channel := []byte("2.0.1-beta.1\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case updates.ChannelPath("beta"):
			_, _ = w.Write(channel)
		case updates.ChannelPath("beta") + ".sig":
			_, _ = w.Write(ed25519.Sign(priv, channel))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	cfg := &config.Config{Version: "2.0.0-beta.3", AdminToken: "owner-api-token", SecretKey: strings.Repeat("k", 32)}
	guard, err := adminauth.New(cfg, nil, nil, b, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	upd := updates.New(srv.URL, func() string { return "beta" }, keyFile, cfg.Version)
	h := &Handler{cfg: cfg, b: b, log: log, guard: guard, updates: upd, hostops: hostops.New(data)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/admin/updates/install", h.guard.Protect("owner", h.installUpdate))
	post := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/admin/updates/install", strings.NewReader(body))
		w := httptest.NewRecorder()
		h.installUpdate(w, r.WithContext(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Role: "owner", APIKey: true})))
		return w
	}

	// not signed in: refused by the guard
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/admin/updates/install", strings.NewReader(`{}`)))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no sign-in: %d", w.Code)
	}
	// nothing checked yet: nothing on offer
	if w := post(`{}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "error.update_not_offered") {
		t.Fatalf("before a check: %d %s", w.Code, w.Body)
	}
	if st := upd.Check(context.Background()); !st.Available || st.Latest != "2.0.1-beta.1" {
		t.Fatalf("check: %+v", st)
	}
	// the host's side is not installed (development, Docker)
	if w := post(`{}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "error.update_no_host") {
		t.Fatalf("no host: %d %s", w.Code, w.Body)
	}
	_ = os.WriteFile(filepath.Join(data, "agent.json"), []byte(`{"version":"2.0.0-beta.3"}`), 0o644)
	// the version that runs only while its update is not finished: the host
	// names another one (it writes agent.json last)
	unfinished := func() bool {
		w := httptest.NewRecorder()
		h.updateStatus(w, httptest.NewRequest(http.MethodGet, "/api/admin/updates", nil))
		var st struct {
			Unfinished bool `json:"unfinished"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &st) != nil {
			t.Fatalf("status: %d %s", w.Code, w.Body)
		}
		return st.Unfinished
	}
	if w := post(`{"version":"2.0.0-beta.3"}`); w.Code != http.StatusConflict || unfinished() {
		t.Fatalf("the version that runs, finished: %d %s", w.Code, w.Body)
	}
	_ = os.WriteFile(filepath.Join(data, "agent.json"), []byte(`{"version":"2.0.0-beta.2"}`), 0o644)
	if !unfinished() {
		t.Fatal("the interrupted update is not reported")
	}
	if w := post(`{"version":"2.0.0-beta.3"}`); w.Code != http.StatusAccepted || unfinished() {
		t.Fatalf("finishing the update: %d %s", w.Code, w.Body)
	}
	jobs, _ := filepath.Glob(filepath.Join(data, "jobs", "queue", "*.job"))
	if raw, _ := os.ReadFile(jobs[0]); !strings.Contains(string(raw), "version=2.0.0-beta.3\n") {
		t.Fatalf("the job that finishes it:\n%s", raw)
	}
	_ = os.Remove(jobs[0])
	_ = os.WriteFile(filepath.Join(data, "agent.json"), []byte(`{"version":"2.0.0-beta.3"}`), 0o644)
	// only the version on offer
	for _, v := range []string{`{"version":"2.0.2"}`, `{"version":"1.9.0"}`} {
		if w := post(v); w.Code != http.StatusConflict {
			t.Fatalf("%s: %d %s", v, w.Code, w.Body)
		}
	}
	w = post(`{"version":"2.0.1-beta.1"}`)
	var out struct {
		Job hostops.Job `json:"job"`
	}
	if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("install: %d %s", w.Code, w.Body)
	}
	raw, _ := os.ReadFile(filepath.Join(data, "jobs", "queue", out.Job.ID+".job"))
	if !strings.Contains(string(raw), "type=update\n") || !strings.Contains(string(raw), "version=2.0.1-beta.1\n") || !strings.Contains(string(raw), "channel=beta\n") {
		t.Fatalf("job:\n%s", raw)
	}
	if w := post(`{}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "error.update_running") {
		t.Fatalf("second update: %d %s", w.Code, w.Body)
	}
}

// TestSwitchPackage (docs/modules.md): the owner switches to the package with
// modules only while a module that needs it runs, and back to the open one
// only once none does; the job names the running version and the package.
func TestSwitchPackage(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	cfg := &config.Config{Version: "2.1.0", AdminToken: "owner-api-token", SecretKey: strings.Repeat("k", 32)}
	guard, err := adminauth.New(cfg, nil, nil, b, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	needs := []string{}
	h := &Handler{cfg: cfg, b: b, log: log, guard: guard, hostops: hostops.New(data), packageNeeds: func() []string { return needs }}
	post := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/admin/updates/switch", strings.NewReader(body))
		w := httptest.NewRecorder()
		h.switchPackage(w, r.WithContext(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Role: "owner", APIKey: true})))
		return w
	}
	// the open build, no module needs the package: nothing on offer
	if st := h.packageState(); st.Edition != "open" || st.Offer != "" {
		t.Fatalf("state: %+v", st)
	}
	if w := post(`{"edition":"modules"}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "error.update_not_offered") {
		t.Fatalf("not offered: %d %s", w.Code, w.Body)
	}
	needs = []string{"hello"}
	if st := h.packageState(); st.Offer != "modules" {
		t.Fatalf("offer: %+v", st)
	}
	for _, bad := range []string{`{"edition":"open"}`, `{"edition":""}`, `{"edition":"modules\nfile=x"}`} {
		if w := post(bad); w.Code != http.StatusConflict && w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, w.Code)
		}
	}
	// no host side installed yet
	if w := post(`{"edition":"modules"}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "error.update_no_host") {
		t.Fatalf("no host: %d %s", w.Code, w.Body)
	}
	_ = os.WriteFile(filepath.Join(data, "agent.json"), []byte(`{"version":"2.1.0"}`), 0o644)
	w := post(`{"edition":"modules"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("switch: %d %s", w.Code, w.Body)
	}
	var out struct{ Job hostops.Job }
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	raw, _ := os.ReadFile(filepath.Join(data, "jobs", "queue", out.Job.ID+".job"))
	if !strings.Contains(string(raw), "edition=modules\n") || !strings.Contains(string(raw), "version=2.1.0\n") {
		t.Fatalf("job file:\n%s", raw)
	}
	// a development build never switches
	h.cfg = &config.Config{Version: "dev", AdminToken: cfg.AdminToken, SecretKey: cfg.SecretKey}
	if w := post(`{"edition":"modules"}`); w.Code != http.StatusConflict {
		t.Fatalf("dev build: %d", w.Code)
	}
}

// TestChannelChange (#195, K-247): dev is set and left only with the host's
// ADMIN_TOKEN (iptvos update --channel), never from a session or a personal
// API key; stable only once the stable channel is published.
func TestChannelChange(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	keyFile := filepath.Join(t.TempDir(), "release-signing.pub")
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644)
	files := map[string][]byte{"beta": []byte("2.0.0-beta.2\n")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for ch, body := range files {
			switch r.URL.Path {
			case updates.ChannelPath(ch):
				_, _ = w.Write(body)
				return
			case updates.ChannelPath(ch) + ".sig":
				_, _ = w.Write(ed25519.Sign(priv, body))
				return
			}
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	set := settings.New(nil)
	set.Get().UpdateChannel = "beta"
	h := &Handler{set: set, updates: updates.New(srv.URL, func() string { return set.Get().UpdateChannel }, keyFile, "2.0.0-beta.1")}
	as := func(p *adminauth.Principal) *http.Request {
		r := httptest.NewRequest(http.MethodPut, "/api/admin/updates/channel", nil)
		return r.WithContext(adminauth.WithPrincipal(r.Context(), p))
	}
	host := &adminauth.Principal{Role: "owner", APIKey: true}
	owner := &adminauth.Principal{Role: "owner", Admin: &store.Admin{ID: 1, Username: "owner", Role: "owner"}}
	ownerKey := &adminauth.Principal{Role: "owner", Admin: owner.Admin, KeyID: 4}
	try := func(p *adminauth.Principal, to string) (int, string) { return h.channelChange(as(p), to) }

	if st, key := try(owner, "beta"); key != "" {
		t.Fatalf("unchanged: %d %s", st, key)
	}
	if st, key := try(owner, "stable"); st != http.StatusConflict || key != "error.update_no_stable" {
		t.Fatalf("stable before it is published: %d %s", st, key)
	}
	for _, p := range []*adminauth.Principal{owner, ownerKey} {
		if st, key := try(p, "dev"); st != http.StatusForbidden || key != "error.update_channel_server" {
			t.Fatalf("dev from %+v: %d %s", p, st, key)
		}
	}
	if _, key := try(host, "dev"); key != "" {
		t.Fatalf("dev from the host: %s", key)
	}
	set.Get().UpdateChannel = "dev"
	if _, key := try(owner, "beta"); key != "error.update_channel_server" {
		t.Fatalf("leaving dev from a session: %s", key)
	}
	if _, key := try(host, "beta"); key != "" {
		t.Fatalf("leaving dev from the host: %s", key)
	}
	// published since the last check: read again when asked
	files["stable"] = []byte("2.0.0\n")
	set.Get().UpdateChannel = "beta"
	if _, key := try(owner, "stable"); key != "" {
		t.Fatalf("stable once published: %s", key)
	}
	// the update server does not answer: "could not check", never "no stable release"
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "busy", http.StatusBadGateway) }))
	defer down.Close()
	h.updates = updates.New(down.URL, func() string { return set.Get().UpdateChannel }, keyFile, "2.0.0-beta.1")
	if st, key := try(owner, "stable"); st != http.StatusServiceUnavailable || key != "error.update_stable_unknown" {
		t.Fatalf("stable, the update server down: %d %s", st, key)
	}
}
