package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestFillAccess(t *testing.T) {
	text := "Hello\nServer: {server}\nUser {username} / {password}\nPortal: {portal}\n\nUntil {expiry}\n{apps}\n{unknown} stays"
	got := fillAccess(text, map[string]string{"server": "http://tv.example.test", "username": "anna", "password": ""})
	want := "Hello\nServer: http://tv.example.test\nUser anna /\n\n{unknown} stays"
	if got != want {
		t.Errorf("%q, want %q", got, want)
	}
	// a value is never read as a placeholder again
	if got := fillAccess("{username} {password}", map[string]string{"username": "{password}", "password": "x"}); got != "{password} x" {
		t.Errorf("a login that looks like a placeholder: %q", got)
	}
	for in, ok := range map[string]bool{"plain\ntext\twith tabs": true, strings.Repeat("ü", 20): true, strings.Repeat("a", 21): false, "bell\a": false, "bad\xff": false} {
		if _, got := cleanAccessText(in, 20); got != ok {
			t.Errorf("%q: %v", in, got)
		}
	}
}

// lang runs a handler of the access text as p for the path's language.
func (e *rulesEnv) lang(fn http.HandlerFunc, p *adminauth.Principal, method, lang, body string) (int, string) {
	e.t.Helper()
	r := httptest.NewRequest(method, "/api/admin/access-text/"+lang, strings.NewReader(body))
	r.Host = "panel.example.test"
	r.SetPathValue("lang", lang)
	w := httptest.NewRecorder()
	fn(w, r.WithContext(adminauth.WithPrincipal(r.Context(), p)))
	return w.Code, w.Body.String()
}

func (e *rulesEnv) accessText(p *adminauth.Principal, line int64) (text string, has bool, all string) {
	e.t.Helper()
	code, body := e.call(e.h.lineAccess, p, "GET", strconv.FormatInt(line, 10), "")
	var out map[string]any
	if err := json.Unmarshal([]byte(body), &out); err != nil || code != http.StatusOK {
		e.t.Fatalf("access: %d %s", code, body)
	}
	text, has = out["text"].(string)
	return text, has, body
}

// TestAccessText: the panel's text, a reseller's own, the built-in one, the
// line's language, the preview with an invented line, and who gets no text:
// an account that may not read line passwords.
func TestAccessText(t *testing.T) {
	e := newRulesEnv(t)
	t.Cleanup(func() { _, _ = e.h.st.Pool().Exec(e.ctx, `DELETE FROM access_texts WHERE account_id IS NULL`) })
	pkg := e.pkg("access", "")
	line := e.line(e.res, "at-a", pkg, "")
	theirs := e.line(e.other, "at-b", pkg, "")

	// nobody wrote one: the built-in text, with the line's own values
	text, has, _ := e.accessText(e.res, line.ID)
	if !has || !strings.Contains(text, "Username: at-a"+e.sfx) || !strings.Contains(text, "Password: pass1234") || !strings.Contains(text, "Package: access"+e.sfx) ||
		strings.Contains(text, "Portal") || strings.Contains(text, "{") {
		t.Fatalf("the built-in text: %q", text)
	}

	// the team writes the panel's text and its app links; a reseller cannot write those
	if code, body := e.lang(e.h.putAccessText, e.owner, "PUT", "en", `{"body":"Panel text for {username}\r\nApps:\n{apps}"}`); code != http.StatusNoContent {
		t.Fatalf("the team's text: %d %s", code, body)
	}
	if code, body := e.lang(e.h.putAccessText, e.owner, "PUT", "apps", `{"body":"https://apps.example.test"}`); code != http.StatusNoContent {
		t.Fatalf("the app links: %d %s", code, body)
	}
	if code, _ := e.lang(e.h.putAccessText, e.res, "PUT", "apps", `{"body":"x"}`); code != http.StatusBadRequest {
		t.Errorf("a reseller writes the app links: %d", code)
	}
	for _, bad := range []string{`{"body":"` + strings.Repeat("a", maxAccessText+1) + `"}`, `{"body":"a\u0007"}`} {
		if code, body := e.lang(e.h.putAccessText, e.owner, "PUT", "en", bad); code != http.StatusBadRequest || !strings.Contains(body, "2000") {
			t.Errorf("a text that is none: %d %s", code, body)
		}
	}
	if code, _ := e.lang(e.h.putAccessText, e.owner, "PUT", "xx", `{"body":"x"}`); code != http.StatusBadRequest {
		t.Errorf("a language the panel does not have: %d", code)
	}
	if text, _, _ := e.accessText(e.res, line.ID); text != "Panel text for at-a"+e.sfx+"\nApps:\nhttps://apps.example.test" {
		t.Errorf("the panel's text: %q", text)
	}

	// a reseller's own: for its lines only, and only when it copies
	if code, body := e.lang(e.h.putAccessText, e.res, "PUT", "en", `{"body":"Mine: {username} {password} {apps}"}`); code != http.StatusNoContent {
		t.Fatalf("a reseller's text: %d %s", code, body)
	}
	if text, _, _ := e.accessText(e.res, line.ID); text != "Mine: at-a"+e.sfx+" pass1234 https://apps.example.test" {
		t.Errorf("the reseller's text: %q", text)
	}
	if text, _, _ := e.accessText(e.other, theirs.ID); !strings.HasPrefix(text, "Panel text for at-b") {
		t.Errorf("another reseller got %q", text)
	}
	if text, _, _ := e.accessText(e.owner, line.ID); !strings.HasPrefix(text, "Panel text for at-a") {
		t.Errorf("the team got %q", text)
	}
	code, body := e.call(e.h.getAccessText, e.res, "GET", "", "")
	if code != http.StatusOK || !strings.Contains(body, `"en":"Mine: {username}`) || !strings.Contains(body, `"own":true`) || strings.Contains(body, `"apps":`) ||
		!strings.Contains(body, `"inherited":{"de":"Server: {server}`) || !strings.Contains(body, `"en":"Panel text for {username}\nApps:\n{apps}"`) {
		t.Errorf("the reseller's settings: %d %s", code, body)
	}
	// the line's language: German has no text of anybody's, so the built-in one
	if _, err := e.h.st.Pool().Exec(e.ctx, `UPDATE users SET lang_preference = 'de' WHERE id = $1`, line.ID); err != nil {
		t.Fatal(err)
	}
	if text, _, _ := e.accessText(e.res, line.ID); !strings.Contains(text, "Benutzername: at-a") {
		t.Errorf("a German line: %q", text)
	}
	// "" takes the reseller's text away again
	if code, _ := e.lang(e.h.putAccessText, e.res, "PUT", "en", `{"body":""}`); code != http.StatusNoContent {
		t.Fatal(code)
	}
	if text, _, _ := e.accessText(e.res, line.ID); strings.HasPrefix(text, "Mine") {
		t.Errorf("the text that was taken away: %q", text)
	}

	// the preview: an invented line, the text as typed, nothing saved
	code, body = e.lang(e.h.previewAccessText, e.res, "POST", "en", `{"body":"{username} {password} {m3u} {portal} {expiry} {package} {server}"}`)
	if code != http.StatusOK || !strings.Contains(body, "example-line Example-Pass-123 http://panel.example.test/") || strings.Contains(body, "at-a") || strings.Contains(body[1:], "{") {
		t.Errorf("preview: %d %s", code, body)
	}
	if code, body = e.lang(e.h.previewAccessText, e.owner, "POST", "en", `{"body":""}`); code != http.StatusOK || !strings.Contains(body, "Panel text for example-line") {
		t.Errorf("preview of the saved text: %d %s", code, body)
	}
	// the app links as the team types them; a reseller's are not taken
	if code, body = e.lang(e.h.previewAccessText, e.owner, "POST", "en", `{"body":"{apps}","apps":"typed links"}`); code != http.StatusOK || !strings.Contains(body, `"typed links"`) {
		t.Errorf("preview of typed app links: %d %s", code, body)
	}
	if code, body = e.lang(e.h.previewAccessText, e.res, "POST", "en", `{"body":"{apps}","apps":"typed links"}`); code != http.StatusOK || !strings.Contains(body, "apps.example.test") {
		t.Errorf("a reseller's preview with app links: %d %s", code, body)
	}

	// an account that may not read line passwords gets no text, and the viewer role none
	off, _ := json.Marshal(false)
	g, err := e.h.st.CreateResellerGroup(e.ctx, store.GroupInput{Name: "at blind " + e.sfx, Rights: map[string]json.RawMessage{"see_passwords": off}, NoticeDismissable: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.h.st.Pool().Exec(e.ctx, `UPDATE admins SET group_id = $1 WHERE id = $2`, g.ID, e.other.ID()); err != nil {
		t.Fatal(err)
	}
	blind, err := e.h.st.AdminByID(e.ctx, e.other.ID())
	if err != nil {
		t.Fatal(err)
	}
	if _, has, all := e.accessText(&adminauth.Principal{Admin: blind, Role: blind.Role}, theirs.ID); has || strings.Contains(all, "pass1234") || !strings.Contains(all, "password_hidden") {
		t.Errorf("an account without the right to read passwords: %s", all)
	}
	viewer := &adminauth.Principal{Admin: &store.Admin{ID: e.owner.ID(), Role: "viewer"}, Role: "viewer"}
	if _, has, all := e.accessText(viewer, line.ID); has || strings.Contains(all, "pass1234") {
		t.Errorf("the viewer role: %s", all)
	}
}

// TestAccessTextRights: who the routes admit. The team needs the Settings
// right to write the panel's text, the viewer role only reads, a reseller
// writes its own.
func TestAccessTextRights(t *testing.T) {
	e := newRulesEnv(t)
	t.Cleanup(func() { _, _ = e.h.st.Pool().Exec(e.ctx, `DELETE FROM access_texts WHERE account_id IS NULL`) })
	mux := http.NewServeMux()
	e.h.registerAccessText(mux)
	session := func(name, role string, perms map[string]string) string {
		a, err := e.h.st.CreateAdmin(e.ctx, store.NewAdmin{Username: name + e.sfx, Email: name + e.sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.h.st.SetAdminPermissions(e.ctx, a.ID, perms); err != nil {
			t.Fatal(err)
		}
		tok := name + e.sfx
		if err := e.h.c.KVSet(e.ctx, "as:"+secure.HashToken(tok), strconv.FormatInt(a.ID, 10), time.Hour); err != nil {
			t.Fatal(err)
		}
		return tok
	}
	for _, c := range []struct {
		name, role  string
		perms       map[string]string
		read, write bool
	}{
		{"atadmin", "admin", nil, true, true},
		{"atviewer", "viewer", nil, true, false},
		{"atset", "staff", map[string]string{"settings": "write"}, true, true},
		{"atsetro", "staff", map[string]string{"settings": "read"}, true, false},
		{"atlines", "staff", map[string]string{"lines": "write"}, false, false},
		{"atres", store.RoleReseller, nil, true, true},
	} {
		tok := session(c.name, c.role, c.perms)
		do := func(method, path, body string) int {
			r := httptest.NewRequest(method, path, strings.NewReader(body))
			r.AddCookie(&http.Cookie{Name: "iptvos_session", Value: tok})
			r.Header.Set("X-Requested-With", "iptvos")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			return w.Code
		}
		if got := do("GET", "/api/admin/access-text", "") == http.StatusOK; got != c.read {
			t.Errorf("%s reads: %v", c.name, got)
		}
		if got := do("PUT", "/api/admin/access-text/en", `{"body":"Hello {username}"}`) == http.StatusNoContent; got != c.write {
			t.Errorf("%s writes: %v", c.name, got)
		}
		if got := do("POST", "/api/admin/access-text/en/preview", `{"body":"Hello {username}"}`) == http.StatusOK; got != c.write {
			t.Errorf("%s previews: %v", c.name, got)
		}
	}
	// the reseller wrote its own, not the panel's
	var n int
	if err := e.h.st.Pool().QueryRow(e.ctx, `SELECT count(*) FROM access_texts t JOIN admins a ON a.id = t.account_id WHERE a.username = $1`, "atres"+e.sfx).Scan(&n); err != nil || n != 1 {
		t.Errorf("the reseller's own text: %d (%v)", n, err)
	}
}
