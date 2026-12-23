package apiv1

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/whmcsmod"
)

// Database tests of what the WHMCS module needs beyond provisioning:
// paging and filters of GET /lines, ping's whmcs_module with the download,
// and the one-time sign-in links (IPTVOS_TEST_DATABASE_URL).

func ids(t *testing.T, body map[string]any) []int64 {
	t.Helper()
	list, ok := body["lines"].([]any)
	if !ok {
		t.Fatalf("no lines: %v", body)
	}
	out := []int64{}
	for _, l := range list {
		out = append(out, lineID(l.(map[string]any)))
	}
	return out
}

func TestLinePages(t *testing.T) {
	e, _ := setupLines(t)
	shop := e.account("shop", store.RoleReseller, nil, 100)
	other := e.account("other", store.RoleReseller, nil, 100)
	k, ko := e.key(shop, whmcs), e.key(other, whmcs)
	monthly := e.pkg("Monthly", 30, 1, 1, false, true)
	var made []int64
	for i := range 5 {
		made = append(made, lineID(e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d,"external_ref":"svc-%d"}`, monthly, i)}, 201)))
	}
	theirs := lineID(e.ok(call{method: "POST", path: "/api/v1/lines", key: ko, body: fmt.Sprintf(`{"package_id":%d}`, monthly)}, 201))

	// every line of the account, a page at a time
	all := e.ok(call{method: "GET", path: "/api/v1/lines", key: k}, 200)
	if got := ids(t, all); fmt.Sprint(got) != fmt.Sprint(made) || all["next_after"] != nil {
		t.Fatalf("all lines %v (next %v), want %v", got, all["next_after"], made)
	}
	var paged []int64
	after := "0"
	for pages := 0; ; pages++ {
		if pages > 3 {
			t.Fatal("paging does not end")
		}
		page := e.ok(call{method: "GET", path: "/api/v1/lines?limit=2&after=" + after, key: k}, 200)
		paged = append(paged, ids(t, page)...)
		next, ok := page["next_after"].(float64)
		if !ok {
			break
		}
		after = fmt.Sprint(int64(next))
	}
	if fmt.Sprint(paged) != fmt.Sprint(made) {
		t.Fatalf("pages %v, want %v", paged, made)
	}
	if got := ids(t, e.ok(call{method: "GET", path: "/api/v1/lines?external_ref=svc-3", key: k}, 200)); len(got) != 1 || got[0] != made[3] {
		t.Fatalf("external_ref = %v", got)
	}
	for _, q := range []string{"limit=0", "limit=501", "after=-1", "limit=x", "status=disabled", "updated_since=yesterday"} {
		e.fails(call{method: "GET", path: "/api/v1/lines?" + q, key: k}, 400, httpx.CodeBadRequest)
	}

	// status and updated_since: a suspend moves the line, a connection count does not
	var since time.Time
	if err := e.pool.QueryRow(e.ctx, `SELECT now()`).Scan(&since); err != nil {
		t.Fatal(err)
	}
	e.ok(call{method: "POST", path: fmt.Sprintf("/api/v1/lines/%d/suspend", made[1]), key: k, body: `{}`}, 200)
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET active_connections = 3 WHERE id = $1`, made[2]); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET status = 'active' WHERE id = $1`, theirs); err != nil {
		t.Fatal(err)
	}
	changed := "/api/v1/lines?updated_since=" + url.QueryEscape(since.UTC().Format(time.RFC3339Nano))
	if got := ids(t, e.ok(call{method: "GET", path: changed, key: k}, 200)); len(got) != 1 || got[0] != made[1] {
		t.Fatalf("changed since %v: %v, want [%d]", since, got, made[1])
	}
	if got := ids(t, e.ok(call{method: "GET", path: "/api/v1/lines?status=suspended", key: k}, 200)); len(got) != 1 || got[0] != made[1] {
		t.Fatalf("suspended = %v", got)
	}
	if got := ids(t, e.ok(call{method: "GET", path: "/api/v1/lines?status=active", key: k}, 200)); len(got) != 4 {
		t.Fatalf("active = %v", got)
	}
	l := e.ok(call{method: "GET", path: fmt.Sprintf("/api/v1/lines/%d", made[1]), key: k}, 200)
	if at, err := time.Parse(time.RFC3339Nano, fmt.Sprint(l["updated_at"])); err != nil || at.Before(since) {
		t.Fatalf("updated_at %v (%v), want after %v", l["updated_at"], err, since)
	}

	// a MAG box moves its line
	mag := lineID(e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d,"kind":"mag","mac":"00:1A:79:00:00:42"}`, monthly)}, 201))
	if err := e.pool.QueryRow(e.ctx, `SELECT now()`).Scan(&since); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE stb_devices SET mac = '00:1A:79:00:00:43' WHERE user_id = $1`, mag); err != nil {
		t.Fatal(err)
	}
	changed = "/api/v1/lines?updated_since=" + url.QueryEscape(since.UTC().Format(time.RFC3339Nano))
	if got := ids(t, e.ok(call{method: "GET", path: changed, key: k}, 200)); len(got) != 1 || got[0] != mag {
		t.Fatalf("after the box changed: %v, want [%d]", got, mag)
	}
}

func moduleZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, body := range map[string]string{
		"modules/servers/iptvos/CHANGELOG.md":    "# Changelog\n\n## 1.0.0\n\n- First public version.\n",
		"modules/servers/iptvos/lib/Service.php": "public const API_VERSION = 1;",
	} {
		w, _ := z.Create(name)
		_, _ = w.Write([]byte(body))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPingWHMCSModule(t *testing.T) {
	defer func(v bool) { whmcsmod.Offered = v }(whmcsmod.Offered)
	whmcsmod.Offered = true
	e := prepare(t)
	dir := t.TempDir()
	a := New(e.guard, e.st, e.b, e.log, "v1.2.3")
	a.SetWHMCSModule(func() string { return dir })
	a.Register(e.mux)
	e.h = a.NotFound(e.mux, e.mux)
	shop := e.account("shop", store.RoleReseller, nil, 0)
	k, credits := e.key(shop, whmcs), e.key(shop, []string{adminauth.ScopeCreditsRead})

	if body := e.ok(call{method: "GET", path: "/api/v1/ping", key: k}, 200); body["whmcs_module"] != nil {
		t.Fatalf("no module: %v", body["whmcs_module"])
	}
	e.fails(call{method: "GET", path: "/api/v1/whmcs-module/download", key: k}, 404, httpx.CodeNotFound)

	mod := moduleZip(t)
	sum := sha256.Sum256(mod)
	sums := hex.EncodeToString(sum[:]) + "  iptvos-whmcs-1.0.0.zip\n"
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	for name, body := range map[string][]byte{"iptvos-whmcs-1.0.0.zip": mod, whmcsmod.SumsFile: []byte(sums), whmcsmod.SigFile: ed25519.Sign(priv, []byte(sums))} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := e.ok(call{method: "GET", path: "/api/v1/ping", key: credits}, 200)["whmcs_module"].(map[string]any) // every key sees it
	if m == nil || m["version"] != "1.0.0" || m["sha256"] != hex.EncodeToString(sum[:]) || m["min_api_version"] != float64(1) ||
		m["download_url"] != "http://example.com/api/v1/whmcs-module/download" || m["sha256sums"] != sums || fmt.Sprint(m["changelog"]) != "[First public version.]" {
		t.Fatalf("whmcs_module = %v", m)
	}
	sig, err := base64.StdEncoding.DecodeString(fmt.Sprint(m["signature"]))
	if err != nil || !ed25519.Verify(priv.Public().(ed25519.PublicKey), []byte(sums), sig) {
		t.Fatalf("signature %v: %v", m["signature"], err)
	}

	// the download: with lines:read, the zip itself
	e.fails(call{method: "GET", path: "/api/v1/whmcs-module/download", key: credits}, 403, httpx.CodeScopeMissing)
	r := httptest.NewRequest("GET", "/api/v1/whmcs-module/download", nil)
	r.RemoteAddr = "192.0.2.10:40000"
	r.Header.Set("Authorization", "Bearer "+k)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), mod) || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("download: %d %s, %d bytes", w.Code, w.Header().Get("Content-Type"), w.Body.Len())
	}

	whmcsmod.Offered = false // before the module's release the panel offers none
	if body := e.ok(call{method: "GET", path: "/api/v1/ping", key: k}, 200); body["whmcs_module"] != nil {
		t.Fatalf("not offered yet: %v", body["whmcs_module"])
	}
}

func TestSSO(t *testing.T) {
	e, _ := setupLines(t)
	e.guard.Register(e.mux)
	shop := e.account("shop", store.RoleReseller, nil, 10)
	other := e.account("other", store.RoleReseller, nil, 10)
	login := append(append([]string{}, whmcs...), adminauth.ScopePanelLogin)
	k, plain, ko := e.key(shop, login), e.key(shop, whmcs), e.key(other, login)
	// no PUBLIC_URL and no address learned yet: a configuration error the admin can act on, not a 500
	e.fails(call{method: "POST", path: "/api/v1/sso", key: k, body: `{}`}, 503, httpx.CodePublicURLMissing)
	if _, err := e.set.Update(e.ctx, map[string]any{"panel_url": "https://panel.example.com"}); err != nil {
		t.Fatal(err)
	}
	monthly := e.pkg("Monthly", 30, 1, 1, false, true)
	line := lineID(e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, monthly)}, 201))

	e.fails(call{method: "POST", path: "/api/v1/sso", key: plain, body: `{}`}, 403, httpx.CodeScopeMissing)
	e.fails(call{method: "POST", path: "/api/v1/sso", key: ko, body: fmt.Sprintf(`{"line_id":%d}`, line)}, 404, httpx.CodeNotFound)
	body := e.ok(call{method: "POST", path: "/api/v1/sso", key: k, body: fmt.Sprintf(`{"line_id":%d}`, line)}, 200)
	link, _ := body["url"].(string)
	exp, err := time.Parse(time.RFC3339, fmt.Sprint(body["expires_at"]))
	if !strings.HasPrefix(link, "https://panel.example.com/api/auth/sso?t=") || err != nil || time.Until(exp) > time.Minute || time.Until(exp) < 50*time.Second {
		t.Fatalf("link %q, expires %v (%v)", link, body["expires_at"], err)
	}
	open := func() *httptest.ResponseRecorder {
		u, _ := url.Parse(link)
		w := httptest.NewRecorder()
		e.mux.ServeHTTP(w, httptest.NewRequest("GET", u.RequestURI(), nil))
		return w
	}
	w := open()
	page := fmt.Sprintf("/%s/lines/%d/edit", e.set.Get().ResellerPath, line)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `url=`+page+`"`) || !strings.Contains(w.Header().Get("Set-Cookie"), "iptvos_session=") {
		t.Fatalf("sign in: %d %q %q", w.Code, w.Body.String(), w.Header().Get("Set-Cookie"))
	}
	// the session is the account's
	ck := w.Result().Cookies()[0]
	r := httptest.NewRequest("GET", "/api/auth/me", nil)
	r.AddCookie(ck)
	me := httptest.NewRecorder()
	e.mux.ServeHTTP(me, r)
	if me.Code != 200 || !strings.Contains(me.Body.String(), `"username":"shop"`) {
		t.Fatalf("me: %d %s", me.Code, me.Body.String())
	}
	if w := open(); w.Code != http.StatusGone {
		t.Fatalf("second use: %d", w.Code)
	}
	// without line_id: the panel's start
	link, _ = e.ok(call{method: "POST", path: "/api/v1/sso", key: k}, 200)["url"].(string)
	if w := open(); w.Code != 200 || !strings.Contains(w.Body.String(), `url=/`+e.set.Get().ResellerPath+`/"`) {
		t.Fatalf("start page: %d %s", w.Code, w.Body.String())
	}

	// the session is marked as the key's: /me says so, and the account's own
	// settings and "sign in as" refuse it
	session := func(ck *http.Cookie, method, path, body string) (int, string) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(ck)
		r.Header.Set("X-Requested-With", "iptvos")
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		e.mux.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	kid, err := e.st.APIKeyByHash(e.ctx, secure.HashToken(k))
	if err != nil {
		t.Fatal(err)
	}
	if code, body := session(ck, "GET", "/api/auth/me", ""); code != 200 || !strings.Contains(body, fmt.Sprintf(`"sso_key":{"id":%d,"name":"test"}`, kid.ID)) {
		t.Fatalf("me as SSO: %d %s", code, body)
	}
	sub := e.account("sub", store.RoleReseller, &shop.ID, 0)
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/auth/api-keys", `{"name":"x","scopes":["lines:read"]}`},
		{"GET", "/api/auth/api-keys", ""},
		{"POST", "/api/auth/2fa/setup", `{}`},
		{"POST", "/api/auth/password", `{"current":"x","new":"y"}`},
		{"POST", "/api/auth/sessions/revoke-others", `{}`},
		{"PATCH", "/api/auth/me", `{"lang_preference":"de"}`},
		{"POST", "/api/auth/passkeys/register/begin", `{}`},
		{"POST", fmt.Sprintf("/api/admin/accounts/%d/impersonate", sub.ID), `{}`},
	} {
		if code, body := session(ck, c.method, c.path, c.body); code != http.StatusForbidden || !strings.Contains(body, "error.sso_session") {
			t.Fatalf("%s %s as SSO: %d %s", c.method, c.path, code, body)
		}
	}
	if keys, _ := e.st.ListAPIKeys(e.ctx, shop.ID); len(keys) != 2 {
		t.Fatalf("keys of shop: %d", len(keys))
	}

	// a link of a key revoked before it is opened signs nobody in
	link, _ = e.ok(call{method: "POST", path: "/api/v1/sso", key: k}, 200)["url"].(string)
	if _, err := e.st.UpdateAPIKey(e.ctx, shop.ID, kid.ID, false, whmcs, nil, store.KeyExpiry{}); err != nil { // no panel:login
		t.Fatal(err)
	}
	if w := open(); w.Code != http.StatusGone || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("link of a key without panel:login: %d %q", w.Code, w.Header().Get("Set-Cookie"))
	}
	// ... and the sessions it started end
	if code, _ := session(ck, "GET", "/api/auth/me", ""); code != http.StatusUnauthorized {
		t.Fatalf("SSO session after panel:login was taken: %d", code)
	}

	// the key's allow-list counts when the link is opened: the address it was
	// asked from must still be in it
	if _, err := e.st.UpdateAPIKey(e.ctx, shop.ID, kid.ID, false, login, []string{"192.0.2.10/32"}, store.KeyExpiry{}); err != nil {
		t.Fatal(err)
	}
	link, _ = e.ok(call{method: "POST", path: "/api/v1/sso", key: k}, 200)["url"].(string)
	if _, err := e.st.UpdateAPIKey(e.ctx, shop.ID, kid.ID, false, login, []string{"198.51.100.0/24"}, store.KeyExpiry{}); err != nil {
		t.Fatal(err)
	}
	if w := open(); w.Code != http.StatusGone {
		t.Fatalf("link asked from an address no longer allowed: %d", w.Code)
	}
	if _, err := e.st.UpdateAPIKey(e.ctx, shop.ID, kid.ID, false, login, nil, store.KeyExpiry{}); err != nil {
		t.Fatal(err)
	}

	// a revoked key ends its sessions
	link, _ = e.ok(call{method: "POST", path: "/api/v1/sso", key: k}, 200)["url"].(string)
	w = open()
	if w.Code != 200 {
		t.Fatalf("sign in again: %d", w.Code)
	}
	ck = w.Result().Cookies()[0]
	if code, _ := session(ck, "GET", "/api/auth/me", ""); code != 200 {
		t.Fatalf("me: %d", code)
	}
	if err := e.st.DeleteAPIKey(e.ctx, shop.ID, kid.ID); err != nil {
		t.Fatal(err)
	}
	if code, _ := session(ck, "GET", "/api/auth/me", ""); code != http.StatusUnauthorized {
		t.Fatalf("SSO session of a revoked key: %d", code)
	}
}
