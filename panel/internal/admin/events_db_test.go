package admin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/internal/engine/logring"
	"github.com/IPTVOS/iptvos/internal/engine/logsafe"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestEventsLogsBundleRights: who reaches the events, the thresholds, the
// logs and the support bundle, what each role is shown of the logs, and
// what the audit log keeps.
func TestEventsLogsBundleRights(t *testing.T) {
	h := newsHandler(t)
	ctx := context.Background()
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h.c = c
	h.cfg.SessionTTL = time.Hour
	if h.guard, err = adminauth.New(h.cfg, h.st, c, h.b, h.log, nil); err != nil {
		t.Fatal(err)
	}
	if h.secretBox, err = secure.NewBox(h.cfg.SecretKey); err != nil {
		t.Fatal(err)
	}
	h.logRing = logring.New(50)
	h.logRing.Add(time.Now(), "warn", "viewer 198.51.100.7 refused, password=hunter22")
	h.logRing.Add(time.Now(), "info", "started")
	slog.New(logring.Handler(slog.NewTextHandler(io.Discard, nil), h.logRing)).Info("Line zoeline refused: expired", "msg_key", "log.line_restricted", "user", "zoeline")
	mux := http.NewServeMux()
	h.registerEvents(mux)
	h.registerServerLogs(mux)
	h.registerSupportBundle(mux)
	mux.HandleFunc("GET /api/admin/connections/quality", h.guard.Protect("viewer", h.connectionQuality))
	if _, err := h.st.Pool().Exec(ctx, `DELETE FROM settings WHERE key = $1`, AlertRulesKey); err != nil {
		t.Fatal(err)
	}

	sfx := words.Digits(8)
	session := func(name, role string, perms map[string]string) string {
		a, err := h.st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if perms != nil {
			if err := h.st.SetAdminPermissions(ctx, a.ID, perms); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() { _, _ = h.st.Pool().Exec(ctx, `DELETE FROM admins WHERE id = $1`, a.ID) })
		tok := name + sfx
		if err := c.KVSet(ctx, "as:"+secure.HashToken(tok), strconv.FormatInt(a.ID, 10), time.Hour); err != nil {
			t.Fatal(err)
		}
		return tok
	}
	who := map[string]string{
		"owner": session("eowner", "owner", nil), "admin": session("eadmin", "admin", nil), "viewer": session("eviewer", "viewer", nil),
		"reseller": session("eres", "reseller", nil),
		"channels": session("echan", "staff", map[string]string{"channels": "read"}),
		"servers":  session("esrv", "staff", map[string]string{"servers": "read"}),
		"srvconn":  session("esc", "staff", map[string]string{"servers": "read", "connections": "read"}),
		"settings": session("eset", "staff", map[string]string{"settings": "write"}),
		"lines":    session("elin", "staff", map[string]string{"lines": "write", "connections": "write"}),
	}
	call := func(as, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "iptvos_session", Value: who[as]})
		r.Header.Set("X-Requested-With", "iptvos")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code == http.StatusUnauthorized {
			t.Fatalf("%s %s as %s: %d", method, path, as, w.Code)
		}
		return w
	}
	for _, c := range []struct {
		method, path, body, may string
	}{
		{"GET", "/api/admin/events", "", "owner admin viewer channels servers srvconn"},
		{"GET", "/api/admin/events?view=now", "", "owner admin viewer channels servers srvconn"},
		{"GET", "/api/admin/alert-rules", "", "owner admin viewer settings"},
		{"PUT", "/api/admin/alert-rules", "{", "owner admin settings"},
		{"GET", "/api/admin/server-logs/sources", "", "owner admin viewer servers srvconn"},
		{"GET", "/api/admin/server-logs?source=panel", "", "owner admin viewer servers srvconn"},
		{"GET", "/api/admin/connections/quality", "", "owner admin viewer srvconn lines"},
		{"POST", "/api/admin/support-bundle", "", "owner"},
		{"GET", "/api/admin/support-bundle/x/download", "", "owner"},
	} {
		for as := range who {
			want := strings.Contains(" "+c.may+" ", " "+as+" ")
			if got := call(as, c.method, c.path, c.body).Code != http.StatusForbidden; got != want {
				t.Errorf("%s %s as %s: allowed %v, want %v", c.method, c.path, as, got, want)
			}
		}
	}

	// a sub-reseller reaches as little as the reseller above it, and an API key as
	// much as its account does within the key's scopes
	idOf := func(as string) (id int64) {
		t.Helper()
		if err := h.st.Pool().QueryRow(ctx, `SELECT id FROM admins WHERE username = $1`, who[as]).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	above := idOf("reseller")
	sub, err := h.st.CreateAdmin(ctx, store.NewAdmin{Username: "esub" + sfx, Email: "esub" + sfx + "@example.com", PasswordHash: "x", Role: "reseller", Lang: "en", ParentID: &above})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = h.st.Pool().Exec(ctx, `DELETE FROM admins WHERE id = $1`, sub.ID) })
	withKey := func(account int64, method, path string, scopes ...string) int {
		t.Helper()
		key := "ipk_" + secure.RandomToken(32)
		if _, err := h.st.CreateAPIKey(ctx, store.APIKey{AdminID: account, Name: "k", Prefix: key[:8], Hash: secure.HashToken(key), Scopes: scopes}); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, path, strings.NewReader("{"))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code == http.StatusUnauthorized {
			t.Fatalf("%s %s with a key: %d %s", method, path, w.Code, w.Body)
		}
		return w.Code
	}
	for _, c := range []struct{ method, path, scope string }{
		{"GET", "/api/admin/events", "account:read"}, {"GET", "/api/admin/alert-rules", "account:read"}, {"PUT", "/api/admin/alert-rules", "account:admin"},
		{"GET", "/api/admin/server-logs/sources", "account:read"}, {"GET", "/api/admin/server-logs?source=panel", "account:read"},
		{"GET", "/api/admin/connections/quality", "account:read"}, {"POST", "/api/admin/support-bundle", "account:admin"},
		{"GET", "/api/admin/support-bundle/x/download", "account:read"},
	} {
		if code := withKey(sub.ID, c.method, c.path, adminauth.AllScopes...); code != http.StatusForbidden {
			t.Errorf("%s %s with a sub-reseller's key: %d", c.method, c.path, code)
		}
		if code := withKey(idOf("owner"), c.method, c.path, "lines:read", "lines:write", "packages:read", "credits:read"); code != http.StatusForbidden {
			t.Errorf("%s %s with the owner's key for lines: %d", c.method, c.path, code)
		}
		if c.scope == "account:admin" {
			if code := withKey(idOf("owner"), c.method, c.path, "account:read"); code != http.StatusForbidden {
				t.Errorf("%s %s with a reading key: %d", c.method, c.path, code)
			}
		}
		if code := withKey(idOf("owner"), c.method, c.path, c.scope); code == http.StatusForbidden {
			t.Errorf("%s %s with the owner's key for %s: refused", c.method, c.path, c.scope)
		}
	}
	who["sub"] = "esub" + sfx
	if err := c.KVSet(ctx, "as:"+secure.HashToken(who["sub"]), strconv.FormatInt(sub.ID, 10), time.Hour); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/admin/events", "/api/admin/alert-rules", "/api/admin/server-logs/sources", "/api/admin/server-logs", "/api/admin/connections/quality", "/api/admin/support-bundle/x/download"} {
		if code := call("sub", "GET", path, "").Code; code != http.StatusForbidden {
			t.Errorf("GET %s as a sub-reseller: %d", path, code)
		}
	}

	// the logs: never access data; the addresses only for who may see the connections
	for as, sees := range map[string]bool{"owner": true, "admin": true, "srvconn": true, "viewer": false, "servers": false} {
		body := call(as, "GET", "/api/admin/server-logs?source=panel", "").Body.String()
		if strings.Contains(body, "hunter22") {
			t.Errorf("%s reads a password in the log", as)
		}
		if got := strings.Contains(body, "198.51.100.7"); got != sees {
			t.Errorf("%s: address shown %v, want %v: %s", as, got, sees, body)
		}
		if !strings.Contains(body, "refused") {
			t.Errorf("%s: no log lines: %s", as, body)
		}
	}
	// the names of lines: for who may see lines; a search does not tell a hidden one
	for as, sees := range map[string]bool{"owner": true, "viewer": true, "servers": false, "srvconn": false} {
		body := call(as, "GET", "/api/admin/server-logs?source=panel", "").Body.String()
		if got := strings.Contains(body, "zoeline"); got != sees || strings.Contains(body, logsafe.Mark) {
			t.Errorf("%s: name shown %v, want %v: %s", as, got, sees, body)
		}
		found := strings.Contains(call(as, "GET", "/api/admin/server-logs?source=panel&q=zoeline", "").Body.String(), "expired")
		if found != sees {
			t.Errorf("%s: search for a name finds %v", as, found)
		}
	}
	if body := call("servers", "GET", "/api/admin/server-logs?source=panel&q=198.51", "").Body.String(); strings.Contains(body, "refused") {
		t.Errorf("a search for a hidden address finds: %s", body)
	}
	if body := call("owner", "GET", "/api/admin/server-logs?source=panel&level=warn&q=REFUSED", "").Body.String(); strings.Contains(body, "started") || !strings.Contains(body, "refused") {
		t.Errorf("level and text filter: %s", body)
	}
	if code := call("owner", "GET", "/api/admin/server-logs?source=77", "").Code; code != http.StatusNotFound {
		t.Errorf("a server without engine: %d", code)
	}
	if code := call("owner", "GET", "/api/admin/server-logs?source=panel&level=loud", "").Code; code != http.StatusBadRequest {
		t.Errorf("bad level: %d", code)
	}

	// the events' filter refuses what it does not know
	for _, q := range []string{"kind=nonsense", "severity=loud", "server=x", "stream=-1"} {
		if code := call("viewer", "GET", "/api/admin/events?"+q, "").Code; code != http.StatusBadRequest {
			t.Errorf("events?%s: %d", q, code)
		}
	}
	var page struct {
		KeepDays int             `json:"keep_days"`
		MaxRows  int             `json:"max_rows"`
		Links    map[string]bool `json:"links"`
	}
	_ = json.Unmarshal(call("channels", "GET", "/api/admin/events?hours=48&q=x", "").Body.Bytes(), &page)
	if page.KeepDays != 14 || page.MaxRows != 500_000 || !page.Links["channels"] || page.Links["servers"] {
		t.Errorf("events page: %+v", page)
	}

	// the thresholds: off until somebody switches one on, but for the networks
	// that do not arrive; bad numbers are refused
	var rules struct {
		Rules struct {
			ChannelDown struct {
				On    bool `json:"on"`
				Value int  `json:"value"`
			} `json:"channel_down"`
			Reach struct {
				On bool `json:"on"`
			} `json:"reach"`
			Resolved bool `json:"resolved"`
		} `json:"rules"`
	}
	raw := call("viewer", "GET", "/api/admin/alert-rules", "").Body.Bytes()
	_ = json.Unmarshal(raw, &rules)
	if rules.Rules.ChannelDown.On || rules.Rules.ChannelDown.Value != 5 || !rules.Rules.Resolved || !rules.Rules.Reach.On || strings.Count(string(raw), `"on":true`) != 2 { // the rules and the defaults
		t.Fatalf("defaults: %s", raw)
	}
	var doc map[string]json.RawMessage
	_ = json.Unmarshal(raw, &doc)
	good := strings.Replace(string(doc["rules"]), `"channel_down":{"on":false,"value":5`, `"channel_down":{"on":true,"value":3`, 1)
	if code := call("admin", "PUT", "/api/admin/alert-rules", strings.Replace(good, `"value":3`, `"value":0`, 1)).Code; code != http.StatusBadRequest {
		t.Errorf("a threshold of 0 minutes: %d", code)
	}
	if w := call("settings", "PUT", "/api/admin/alert-rules", good); w.Code != http.StatusOK {
		t.Fatalf("saving: %d %s", w.Code, w.Body)
	}
	if got, err := h.AlertRules(ctx); err != nil || !got.ChannelDown.On || got.ChannelDown.Value != 3 || got.ServerCPU.On {
		t.Errorf("saved rules: %+v", got)
	}
	// a client that does not know a threshold leaves it as it is
	for _, c := range []struct {
		put string
		on  bool
	}{{`{"channel_down":{"on":true,"value":4}}`, true}, {`{"reach":{"on":false}}`, false}, {`{"channel_down":{"on":true,"value":5}}`, false}} {
		if w := call("settings", "PUT", "/api/admin/alert-rules", c.put); w.Code != http.StatusOK {
			t.Fatalf("saving %s: %d %s", c.put, w.Code, w.Body)
		}
		if got, err := h.AlertRules(ctx); err != nil || got.Reach.On != c.on || !got.ChannelDown.On || got.ServerCPU.Value != 90 {
			t.Errorf("after %s: %+v %v", c.put, got, err)
		}
	}

	// the bundle: what is shown is what is downloaded, once made; the audit log keeps both
	var made struct {
		ID    string `json:"id"`
		Bytes int    `json:"bytes"`
		Files []struct {
			Name string `json:"name"`
			Text string `json:"text"`
		} `json:"files"`
	}
	w := call("owner", "POST", "/api/admin/support-bundle", "")
	if err := json.Unmarshal(w.Body.Bytes(), &made); err != nil || made.ID == "" || len(made.Files) < 6 {
		t.Fatalf("bundle: %d %s", w.Code, w.Body)
	}
	if code := call("owner", "GET", "/api/admin/support-bundle/"+made.ID+"x/download", "").Code; code != http.StatusNotFound {
		t.Errorf("another id: %d", code)
	}
	dl := call("owner", "GET", "/api/admin/support-bundle/"+made.ID+"/download", "")
	if dl.Code != http.StatusOK || dl.Body.Len() != made.Bytes || dl.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("download: %d, %d bytes of %d", dl.Code, dl.Body.Len(), made.Bytes)
	}
	zr, err := zip.NewReader(bytes.NewReader(dl.Body.Bytes()), int64(dl.Body.Len()))
	if err != nil || len(zr.File) != len(made.Files) {
		t.Fatalf("zip: %v, %d files, shown %d", err, len(zr.File), len(made.Files))
	}
	for i, f := range zr.File {
		if f.Name != made.Files[i].Name {
			t.Errorf("file %d is %s, shown as %s", i, f.Name, made.Files[i].Name)
		}
	}
	var log string
	for _, f := range made.Files {
		if f.Name == "logs/panel.log" {
			log = f.Text
		}
	}
	if !strings.Contains(log, "refused") || strings.Contains(log, "198.51.100.7") || strings.Contains(log, "hunter22") {
		t.Errorf("the bundle's panel log: %q", log)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int
		_ = h.st.Pool().QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'support_bundle.download' AND actor = $1`, "eowner"+sfx).Scan(&n)
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the download is not in the audit log (%d)", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, _ = h.st.Pool().Exec(ctx, `DELETE FROM settings WHERE key = $1`, AlertRulesKey)
}
