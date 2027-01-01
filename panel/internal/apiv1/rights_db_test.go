package apiv1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/IPTVOS/iptvos/panel/internal/admin"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/plans"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// The rights of a reseller group added with 2.1.0, each walked over the
// routes a reseller reaches: the panel's API with a session and with a key,
// and /api/v1 (IPTVOS_TEST_DATABASE_URL).

const rightsPassword = "a-long-test-password"

// setupPanel: everything a reseller reaches on one mux, as the server mounts
// it: sign-in and the own account, the accounts, the lines, /api/v1.
func setupPanel(t *testing.T) *env {
	e := prepare(t)
	box, err := secure.NewBox("apiv1-test-secret-key")
	if err != nil {
		t.Fatal(err)
	}
	adm := admin.New(&config.Config{SecretKey: "apiv1-test-secret-key"}, e.b, e.log, auth.NewService(e.st, e.c), e.st, e.c,
		nil, e.guard, nil, e.set, nil, nil, nil, nil, nil, nil, nil)
	hooks := webhooks.New(e.st, box, e.log)
	adm.SetWebhooks(hooks)
	adm.SetPlans(plans.New(e.st, e.set, e.log))
	ctx, cancel := context.WithCancel(e.ctx)
	t.Cleanup(cancel)
	go hooks.Run(ctx)
	e.guard.Register(e.mux)
	e.guard.RegisterAdmins(e.mux)
	adm.Register(e.mux)
	a := New(e.guard, e.st, e.b, e.log, "v1.2.3")
	a.SetLines(adm.Lines())
	a.Register(e.mux)
	e.api = a
	e.h = a.NotFound(e.mux, e.mux)
	if _, err := e.pool.Exec(e.ctx, `DELETE FROM reseller_groups WHERE name LIKE 'rt %'`); err != nil {
		t.Fatal(err)
	}
	return e
}

// rightsGroup makes a group with the API right and the rights given.
func (e *env) rightsGroup(name string, rights map[string]any) int {
	e.t.Helper()
	all := map[string]json.RawMessage{}
	for k, v := range map[string]any{"api": true, "create_subs": false, "sub_groups": []int{}, "delete_lines": true} {
		all[k], _ = json.Marshal(v)
	}
	for k, v := range rights {
		all[k], _ = json.Marshal(v)
	}
	g, err := e.st.CreateResellerGroup(e.ctx, store.GroupInput{Name: "rt " + name, Rights: all, NoticeDismissable: true})
	if err != nil {
		e.t.Fatal(err)
	}
	return g.ID
}

// setRights replaces the rights of a group.
func (e *env) setRights(id int, rights map[string]any) {
	e.t.Helper()
	g, err := e.st.ResellerGroupByID(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	for k, v := range rights {
		g.Rights[k], _ = json.Marshal(v)
	}
	if _, err := e.st.UpdateResellerGroup(e.ctx, id, store.GroupInput{Name: g.Name, Rights: g.Rights, Notice: g.Notice, NoticeUntil: g.NoticeUntil, NoticeDismissable: g.NoticeDismissable}); err != nil {
		e.t.Fatal(err)
	}
}

// reseller is a reseller account in a group that can sign in.
func (e *env) reseller(name string, parent *int64, group, credits int) *store.Admin {
	e.t.Helper()
	hash, _ := bcrypt.GenerateFromPassword([]byte(rightsPassword), bcrypt.MinCost)
	a, err := e.st.CreateAdmin(e.ctx, store.NewAdmin{Username: name, Email: name + "@example.com", PasswordHash: string(hash),
		Role: store.RoleReseller, Lang: "en", ParentID: parent, GroupID: &group, EmailVerified: true})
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

// signIn is a session of the account: the cookie of a real sign-in.
func (e *env) signIn(name string) *http.Cookie {
	e.t.Helper()
	r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(fmt.Sprintf(`{"login":%q,"password":%q,"access":%q}`, name, rightsPassword, e.set.Get().ResellerPath)))
	r.RemoteAddr = "192.0.2.10:40000"
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || len(w.Result().Cookies()) == 0 {
		e.t.Fatalf("sign-in of %s: %d %s", name, w.Code, w.Body.String())
	}
	return w.Result().Cookies()[0]
}

// as runs a request with a session (ck) or a key and returns its status,
// the error code ("" = none) and the body.
func (e *env) as(ck *http.Cookie, key, method, path, body string) (int, string, map[string]any) {
	e.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = "192.0.2.10:40000"
	if ck != nil {
		r.AddCookie(ck)
		r.Header.Set("X-Requested-With", "iptvos")
	}
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, errCode(out), out
}

// want checks the status and error code of a call.
func (e *env) want(name string, code int, errc string, wantCode int, wantErr string) {
	e.t.Helper()
	if code != wantCode || errc != wantErr {
		e.t.Errorf("%s: %d %q, want %d %q", name, code, errc, wantCode, wantErr)
	}
}

// writes are changes a reseller can ask for, over every part of its panel
// and /api/v1; none of them needs to succeed, only to get past the guard
// (or not). {id} is one of its lines, {sub} an account below it.
var resellerWrites = []struct{ method, path, body string }{
	{"POST", "/api/admin/lines", `{"username":"gatewalk","password":"gatewalk-pw"}`},
	{"PATCH", "/api/admin/lines/{id}", `{"notes":"x"}`},
	{"DELETE", "/api/admin/lines/{id}", ``},
	{"POST", "/api/admin/lines/{id}/extend", `{}`},
	{"POST", "/api/admin/lines/{id}/package", `{}`},
	{"POST", "/api/admin/lines/codes", `{}`},
	{"POST", "/api/admin/lines/bulk", `{"ids":[],"action":"disable"}`},
	{"POST", "/api/admin/lines/bulk/jobs", `{"ids":[],"action":"disable"}`},
	{"POST", "/api/admin/lines/{id}/portal-token/rotate", ``},
	{"POST", "/api/admin/lines/{id}/view-as", ``},
	{"PUT", "/api/admin/lines/{id}/whitelist", `{"ips":[]}`},
	{"PUT", "/api/admin/lines/{id}/devices", `{"macs":[]}`},
	{"POST", "/api/admin/lines/{id}/messages", `{"text":"x"}`},
	{"POST", "/api/admin/accounts", `{"username":"gatewalksub","email":"gatewalksub@example.com","password":"a-long-test-password","role":"reseller"}`},
	{"PATCH", "/api/admin/accounts/{sub}", `{"company":"x"}`},
	{"DELETE", "/api/admin/accounts/{sub}", ``},
	{"POST", "/api/admin/accounts/{sub}/reset-2fa", ``},
	{"POST", "/api/admin/accounts/{sub}/invite", ``},
	{"POST", "/api/admin/accounts/{sub}/credits", `{"amount":1}`},
	{"PUT", "/api/admin/accounts/{sub}/permissions", `{"override":{}}`},
	{"PUT", "/api/admin/accounts/{sub}/prices", `{"prices":{}}`},
	{"PUT", "/api/admin/accounts/{sub}/parent", `{"parent_id":null}`},
	{"POST", "/api/admin/accounts/move", `{"ids":[1],"parent_id":null}`},
	{"PATCH", "/api/auth/me", `{"company":"x"}`},
	{"POST", "/api/auth/password", `{"current_password":"x","new_password":"y"}`},
	{"POST", "/api/auth/sessions/revoke-others", ``},
	{"POST", "/api/auth/api-keys", `{"name":"x"}`},
	{"POST", "/api/v1/lines", `{"username":"gatewalkv1"}`},
	{"POST", "/api/v1/lines/{id}/suspend", ``},
	{"POST", "/api/v1/lines/{id}/renew", `{}`},
	{"POST", "/api/v1/lines/{id}/password", `{}`},
	{"DELETE", "/api/v1/lines/{id}", ``},
	{"POST", "/api/v1/resellers", `{"username":"gatewalkv1sub","email":"gatewalkv1sub@example.com"}`},
	{"PATCH", "/api/v1/resellers/{sub}", `{"company":"x"}`},
	{"POST", "/api/v1/resellers/{sub}/credits", `{"amount":1}`},
	{"PUT", "/api/v1/resellers/{sub}/prices", `{"prices":{}}`},
}

// resellerReads are pages a reseller opens.
var resellerReads = []string{"/api/admin/lines", "/api/admin/lines/{id}", "/api/admin/lines/{id}/access", "/api/admin/packages", "/api/admin/accounts",
	"/api/admin/accounts/{sub}/permissions", "/api/admin/trials", "/api/auth/me", "/api/auth/credits", "/api/auth/notice",
	"/api/v1/ping", "/api/v1/lines", "/api/v1/lines/{id}", "/api/v1/lines/{id}/access", "/api/v1/credits", "/api/v1/resellers"}

func fill(path string, line *store.User, sub *store.Admin) string {
	return strings.NewReplacer("{id}", fmt.Sprint(line.ID), "{sub}", fmt.Sprint(sub.ID)).Replace(path)
}

// line is a line of the account with a stored password.
func (e *env) line(owner *store.Admin, name string) *store.User {
	e.t.Helper()
	box, _ := secure.NewBox("apiv1-test-secret-key")
	u, err := e.st.CreateUser(e.ctx, store.NewUser{Username: name, PasswordHash: "x", PasswordEnc: box.Seal("line-secret"), Status: "active",
		MaxConnections: 1, LangPreference: "en", Kind: "line", AdultMode: "allow", OwnerID: &owner.ID}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

// TestRequireTwoFactor: a session of an account whose group (or a group
// above) requires two-factor sign-in reaches only its own account and the
// setup until it has a second factor; its API keys keep working; the team
// can take the factor away and the account sets it up again.
func TestRequireTwoFactor(t *testing.T) {
	e := setupPanel(t)
	strict, plain := e.rightsGroup("strict", map[string]any{"require_2fa": true}), e.rightsGroup("plain", nil)
	top := e.reseller("tf-top", nil, strict, 10)
	sub := e.reseller("tf-sub", &top.ID, plain, 0) // its own group asks for nothing: the account above does
	free := e.reseller("tf-free", nil, plain, 0)
	line, lineSub := e.line(top, "tfline"), e.line(sub, "tfsubline")
	owner := e.account("tf-boss", "owner", nil, 0)
	team := e.key(owner, adminauth.AllScopes)

	for _, who := range []struct {
		a    *store.Admin
		line *store.User
	}{{top, line}, {sub, lineSub}} {
		ck, key := e.signIn(who.a.Username), e.key(who.a, adminauth.AllScopes)
		_, _, me := e.as(ck, "", "GET", "/api/auth/me", "")
		if me["two_factor_setup"] != true {
			t.Fatalf("%s: me does not ask for the setup: %v", who.a.Username, me)
		}
		for _, p := range resellerReads {
			code, errc, _ := e.as(ck, "", "GET", fill(p, who.line, sub), "")
			if p == "/api/auth/me" {
				e.want(p, code, errc, 200, "")
			} else if code != 403 || (errc != "error.2fa_setup_required" && errc != httpx.CodeForbidden) {
				t.Errorf("%s GET %s without a second factor: %d %q", who.a.Username, p, code, errc)
			}
		}
		for _, c := range resellerWrites {
			if code, errc, _ := e.as(ck, "", c.method, fill(c.path, who.line, sub), c.body); code != 403 || (errc != "error.2fa_setup_required" && errc != httpx.CodeForbidden) {
				t.Errorf("%s %s %s without a second factor: %d %q", who.a.Username, c.method, c.path, code, errc)
			}
		}
		// the key is no sign-in
		code, errc, _ := e.as(nil, key, "GET", "/api/v1/lines", "")
		e.want("key", code, errc, 200, "")
		// the setup is open, and with a factor everything is
		code, errc, _ = e.as(ck, "", "POST", "/api/auth/2fa/setup", "")
		e.want("setup", code, errc, 200, "")
		code, errc, _ = e.as(ck, "", "POST", "/api/auth/touch", "")
		e.want("touch", code, errc, 200, "")
		sealed := "x"
		if err := e.st.SetAdminTOTP(e.ctx, who.a.ID, &sealed, true, nil); err != nil {
			t.Fatal(err)
		}
		code, errc, _ = e.as(ck, "", "GET", "/api/admin/lines", "")
		e.want("with a factor", code, errc, 200, "")
		_, _, me = e.as(ck, "", "GET", "/api/auth/me", "")
		if me["two_factor_setup"] != nil {
			t.Errorf("%s: me still asks for the setup", who.a.Username)
		}
		// the last factor stays while the group requires one
		code, errc, _ = e.as(ck, "", "POST", "/api/auth/2fa/disable", `{"password":"`+rightsPassword+`"}`)
		e.want("disable", code, errc, 409, "error.2fa_required_by_group")
	}
	// the team takes it away: the account signs in and is led to the setup again
	code, errc, _ := e.as(nil, team, "POST", fmt.Sprintf("/api/admin/accounts/%d/reset-2fa", top.ID), "")
	e.want("reset", code, errc, 204, "")
	ck := e.signIn(top.Username)
	code, errc, _ = e.as(ck, "", "GET", "/api/admin/lines", "")
	e.want("after the reset", code, errc, 403, "error.2fa_setup_required")
	// a group that loses the right: free at the next request
	e.setRights(strict, map[string]any{"require_2fa": false})
	code, errc, _ = e.as(ck, "", "GET", "/api/admin/lines", "")
	e.want("the group lost the right", code, errc, 200, "")
	// and an account of a group without it was never held up
	code, errc, _ = e.as(e.signIn(free.Username), "", "GET", "/api/admin/lines", "")
	e.want("no requirement", code, errc, 200, "")
}

// TestSeeLinePasswords: without the right neither the panel nor /api/v1
// gives a line's password or a link that carries it, to the account and to
// the accounts below it; a password the account sets is answered once.
func TestSeeLinePasswords(t *testing.T) {
	e := setupPanel(t)
	blind, plain := e.rightsGroup("blind", map[string]any{"see_passwords": false}), e.rightsGroup("plain", nil)
	top := e.reseller("pw-top", nil, blind, 50)
	sub := e.reseller("pw-sub", &top.ID, plain, 0)
	open := e.reseller("pw-open", nil, plain, 50)
	pkg := e.pkg("Monthly", 30, 1, 1, false, true)
	hidden := func(name string, body map[string]any, want bool) {
		t.Helper()
		raw, _ := json.Marshal(body)
		if got := !strings.Contains(string(raw), "line-secret"); got != want || (want && body["password"] != nil) {
			t.Errorf("%s: hidden %v, want %v: %s", name, got, want, raw)
		}
	}
	for _, c := range []struct {
		a      *store.Admin
		hidden bool
	}{{top, true}, {sub, true}, {open, false}} {
		line := e.line(c.a, "pw"+c.a.Username[3:])
		ck, key := e.signIn(c.a.Username), e.key(c.a, adminauth.AllScopes)
		for _, path := range []string{"/api/admin/lines/%d/access", "/api/v1/lines/%d/access", "/api/admin/lines/%d", "/api/v1/lines/%d"} {
			for _, by := range []struct {
				ck  *http.Cookie
				key string
			}{{ck, ""}, {nil, key}} {
				code, _, body := e.as(by.ck, by.key, "GET", fmt.Sprintf(path, line.ID), "")
				if code != 200 {
					t.Fatalf("%s %s: %d %v", c.a.Username, path, code, body)
				}
				hidden(c.a.Username+" "+path, body, c.hidden || !strings.Contains(path, "access"))
				if strings.HasPrefix(path, "/api/admin") && strings.Contains(path, "access") && (body["password_hidden"] == true) != c.hidden {
					t.Errorf("%s %s: password_hidden %v", c.a.Username, path, body["password_hidden"])
				}
			}
		}
		code, _, list := e.as(nil, key, "GET", "/api/admin/lines", "")
		hidden(c.a.Username+" list", list, true) // no list ever carries a password
		if code != 200 {
			t.Fatalf("list: %d", code)
		}
		if c.a == sub {
			continue // no credits: the rest needs a line made through the API
		}
		// a password the account sets: answered once when it cannot read it later
		_, _, made := e.as(nil, key, "POST", "/api/v1/lines", fmt.Sprintf(`{"package_id":%d}`, pkg))
		once, _ := made["new_password"].(string)
		if (once != "") != c.hidden {
			t.Fatalf("%s create: new_password %q: %v", c.a.Username, once, made)
		}
		_, _, access := e.as(nil, key, "GET", fmt.Sprintf("/api/v1/lines/%d/access", lineID(made)), "")
		if (access["password"] == nil) != c.hidden {
			t.Errorf("%s access after create: %v", c.a.Username, access)
		}
		_, _, set := e.as(nil, key, "POST", fmt.Sprintf("/api/v1/lines/%d/password", lineID(made)), `{}`)
		again, _ := set["new_password"].(string)
		if (again != "") != c.hidden || (c.hidden && again == once) {
			t.Errorf("%s new password: %q after %q", c.a.Username, again, once)
		}
	}
	// the team reads it as before
	owner := e.account("pw-boss", "owner", nil, 0)
	var id int64
	if err := e.pool.QueryRow(e.ctx, `SELECT id FROM users WHERE username = 'pwtop'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	_, _, body := e.as(nil, e.key(owner, adminauth.AllScopes), "GET", fmt.Sprintf("/api/admin/lines/%d/access", id), "")
	if body["password"] != "line-secret" {
		t.Errorf("the team: %v", body)
	}
	// the group gets the right back: at the next request
	e.setRights(blind, map[string]any{"see_passwords": true})
	_, _, body = e.as(nil, e.key(top, adminauth.AllScopes), "GET", fmt.Sprintf("/api/admin/lines/%d/access", id), "")
	if body["password"] != "line-secret" {
		t.Errorf("with the right again: %v", body)
	}
}

// TestEditRestrictions: without the right a reseller (and the accounts below
// it) cannot set or change a line's countries, apps, addresses, ISP lock or
// VPN exemption, on create and on edit; everything else still saves.
func TestEditRestrictions(t *testing.T) {
	e := setupPanel(t)
	fixed, plain := e.rightsGroup("fixed", map[string]any{"edit_restrictions": false}), e.rightsGroup("plain", nil)
	top := e.reseller("rs-top", nil, fixed, 50)
	sub := e.reseller("rs-sub", &top.ID, plain, 50)
	open := e.reseller("rs-open", nil, plain, 50)
	pkg := e.pkg("Monthly", 30, 1, 1, false, true)
	changes := []string{`"allowed_countries":["DE"]`, `"allowed_ips":["192.0.2.1"]`, `"allowed_uas":["Player"]`, `"isp_lock":true`, `"allow_vpn":true`, `"reset_isp":true`}
	for _, c := range []struct {
		a   *store.Admin
		may bool
	}{{top, false}, {sub, false}, {open, true}} {
		line := e.line(c.a, "rs"+c.a.Username[3:])
		ck, key := e.signIn(c.a.Username), e.key(c.a, adminauth.AllScopes)
		status, errc := 403, "error.restrictions_off"
		if c.may {
			status, errc = 200, ""
		}
		for i, ch := range changes {
			by := []struct {
				ck  *http.Cookie
				key string
			}{{ck, ""}, {nil, key}}[i%2]
			code, got, _ := e.as(by.ck, by.key, "PATCH", fmt.Sprintf("/api/admin/lines/%d", line.ID), "{"+ch+"}")
			e.want(c.a.Username+" edit "+ch, code, got, status, errc)
			made := 201
			if !c.may {
				made = 403
			}
			code, got, _ = e.as(by.ck, by.key, "POST", "/api/admin/lines", fmt.Sprintf(`{"username":"rs%s%d","password":"some-pass","package_id":%d,%s}`, c.a.Username[3:], i, pkg, ch))
			if ch == `"reset_isp":true` && c.may {
				made = 201
			}
			e.want(c.a.Username+" create "+ch, code, got, made, errc)
		}
		// what is no restriction saves, and so do the rules a line has already
		now, err := e.st.UserByID(e.ctx, line.ID)
		if err != nil {
			t.Fatal(err)
		}
		same, _ := json.Marshal(map[string]any{"notes": "kept", "allowed_countries": now.AllowedCountries, "allowed_ips": now.AllowedIPs,
			"allowed_uas": now.AllowedUAs, "isp_lock": now.ISPLock, "allow_vpn": now.AllowVPN, "play_scheme": "https"})
		code, got, _ := e.as(ck, "", "PATCH", fmt.Sprintf("/api/admin/lines/%d", line.ID), string(same))
		e.want(c.a.Username+" the same rules", code, got, 200, "")
		code, got, _ = e.as(nil, key, "POST", "/api/v1/lines", fmt.Sprintf(`{"package_id":%d}`, pkg))
		e.want(c.a.Username+" a line without rules", code, got, 201, "")
	}
	// the team sets them on a line of the account that may not
	owner := e.account("rs-boss", "owner", nil, 0)
	var id int64
	if err := e.pool.QueryRow(e.ctx, `SELECT id FROM users WHERE username = 'rstop'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	code, got, _ := e.as(nil, e.key(owner, adminauth.AllScopes), "PATCH", fmt.Sprintf("/api/admin/lines/%d", id), `{"allowed_countries":["DE"]}`)
	e.want("the team", code, got, 200, "")
	// the reseller keeps what the team set, but cannot take it away
	key := e.key(top, adminauth.AllScopes)
	code, got, _ = e.as(nil, key, "PATCH", fmt.Sprintf("/api/admin/lines/%d", id), `{"allowed_countries":[]}`)
	e.want("taking a rule away", code, got, 403, "error.restrictions_off")
	e.setRights(fixed, map[string]any{"edit_restrictions": true})
	code, got, _ = e.as(nil, key, "PATCH", fmt.Sprintf("/api/admin/lines/%d", id), `{"allowed_countries":[]}`)
	e.want("with the right again", code, got, 200, "")
}

// TestTrialMinCredits: a test line needs the balance the group asks for, in
// the panel and in /api/v1, for the account and the accounts below it.
func TestTrialMinCredits(t *testing.T) {
	e := setupPanel(t)
	need, plain := e.rightsGroup("need", map[string]any{"trial_min_credits": 5}), e.rightsGroup("plain", nil)
	top := e.reseller("tm-top", nil, need, 4)
	sub := e.reseller("tm-sub", &top.ID, plain, 0)
	open := e.reseller("tm-open", nil, plain, 0)
	trial := e.pkg("Trial", 1, 0, 1, true, true)
	n := 0
	make := func(a *store.Admin, v1 bool) (int, string) {
		n++
		key := e.key(a, adminauth.AllScopes)
		if v1 {
			code, errc, _ := e.as(nil, key, "POST", "/api/v1/lines", fmt.Sprintf(`{"package_id":%d}`, trial))
			return code, errc
		}
		code, errc, _ := e.as(e.signIn(a.Username), "", "POST", "/api/admin/lines", fmt.Sprintf(`{"username":"tmline%d","password":"some-pass","package_id":%d}`, n, trial))
		return code, errc
	}
	for _, a := range []*store.Admin{top, sub} {
		code, errc := make(a, false)
		e.want(a.Username+" panel", code, errc, 409, "error.trial_min_credits")
		code, errc = make(a, true)
		e.want(a.Username+" v1", code, errc, 409, httpx.CodeTrialMinCredits)
		_, _, q := e.as(nil, e.key(a, adminauth.AllScopes), "GET", "/api/admin/trials", "")
		if quota, _ := q["quota"].(map[string]any); quota["short"] != true || quota["min_credits"] != 5.0 {
			t.Errorf("%s quota %v", a.Username, q["quota"])
		}
	}
	code, errc := make(open, true)
	e.want("no minimum", code, errc, 201, "")
	for _, a := range []*store.Admin{top, sub} { // exactly the minimum is enough; a trial costs nothing here
		have := credit.Whole(1)
		if a == sub {
			have = credit.Whole(5)
		}
		if _, err := e.st.AdjustCredits(e.ctx, a.ID, store.Grant{Amount: have}); err != nil {
			t.Fatal(err)
		}
		code, errc := make(a, false)
		e.want(a.Username+" with the balance", code, errc, 201, "")
		code, errc = make(a, true)
		e.want(a.Username+" with the balance, v1", code, errc, 201, "")
	}
	_, _, c := e.as(nil, e.key(top, adminauth.AllScopes), "GET", "/api/v1/credits", "")
	if c["trial_min_credits"] != 5.0 {
		t.Errorf("credits %v", c)
	}
}

// TestSubResellerFee: creating a sub-reseller books the group's fee once,
// with the account or not at all; two requests at once never take the
// balance below zero; the team pays nothing.
func TestSubResellerFee(t *testing.T) {
	e := setupPanel(t)
	subs := e.rightsGroup("subs", nil)
	paying := e.rightsGroup("paying", map[string]any{"create_subs": true, "sub_groups": []int{subs}, "sub_fee": 7.5})
	top := e.reseller("fee-top", nil, paying, 20)
	key := e.key(top, adminauth.AllScopes)
	create := func(key, name, path string) (int, string, map[string]any) {
		return e.as(nil, key, "POST", path, fmt.Sprintf(`{"username":%q,"email":"%s@example.com","password":%q,"role":"reseller","group_id":%d}`, name, name, rightsPassword, subs))
	}
	exists := func(name string) bool {
		var ok bool
		_ = e.pool.QueryRow(e.ctx, `SELECT EXISTS (SELECT 1 FROM admins WHERE username = $1)`, name).Scan(&ok)
		return ok
	}
	_, _, c := e.as(nil, key, "GET", "/api/v1/credits", "")
	if c["sub_reseller_fee"] != 7.5 {
		t.Fatalf("the fee is not told before: %v", c)
	}
	code, errc, made := create(key, "fee-one", "/api/admin/accounts")
	e.want("first", code, errc, 201, "")
	if made["charged"] != 7.5 || e.credits(top.ID) != 12.5 {
		t.Fatalf("charged %v, balance %v", made["charged"], e.credits(top.ID))
	}
	// a refused account costs nothing
	code, errc, _ = create(key, "fee-one", "/api/v1/resellers")
	e.want("the name is taken", code, errc, 409, httpx.CodeAccountExists)
	code, errc, _ = create(key, "x", "/api/v1/resellers")
	e.want("a bad name", code, errc, 400, httpx.CodeBadRequest)
	if e.credits(top.ID) != 12.5 {
		t.Fatalf("a refused account was charged: %v", e.credits(top.ID))
	}
	// 12.5 credits pay one more: of two requests at once exactly one goes through
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, name := range []string{"fee-two", "fee-three"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _, _ = create(key, name, []string{"/api/admin/accounts", "/api/v1/resellers"}[i])
		}()
	}
	wg.Wait()
	if !(codes[0] == 201 && codes[1] == 409 || codes[0] == 409 && codes[1] == 201) || exists("fee-two") == exists("fee-three") || e.credits(top.ID) != 5 {
		t.Fatalf("two at once: %v, accounts %v %v, balance %v", codes, exists("fee-two"), exists("fee-three"), e.credits(top.ID))
	}
	code, errc, _ = create(key, "fee-four", "/api/v1/resellers")
	e.want("too few credits", code, errc, 409, httpx.CodeInsufficientCredits)
	code, errc, _ = create(key, "fee-four", "/api/admin/accounts")
	e.want("too few credits, panel", code, errc, 409, "error.sub_fee_credits")
	if exists("fee-four") || e.credits(top.ID) != 5 {
		t.Fatalf("an account without its fee: %v, balance %v", exists("fee-four"), e.credits(top.ID))
	}
	// the ledger: two fees, each once, and it adds up
	var n int
	var sum credit.Amount
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*), COALESCE(sum(delta), 0) FROM credit_log WHERE account_id = $1 AND reason = 'sub_fee'`, top.ID).Scan(&n, &sum); err != nil {
		t.Fatal(err)
	}
	if n != 2 || sum != -credit.Whole(15) {
		t.Errorf("ledger: %d fees, %s credits", n, sum)
	}
	if chk, err := e.st.CheckLedger(e.ctx); err != nil || len(chk.Unbalanced) > 0 || len(chk.Mismatch) > 0 {
		t.Errorf("ledger check: %+v %v", chk, err)
	}
	// the team creates an account below it for nothing
	owner := e.account("fee-boss", "owner", nil, 0)
	code, errc, made = e.as(nil, e.key(owner, adminauth.AllScopes), "POST", "/api/admin/accounts",
		fmt.Sprintf(`{"username":"fee-team","email":"fee-team@example.com","password":%q,"role":"reseller","group_id":%d,"parent_id":%d}`, rightsPassword, subs, top.ID))
	e.want("the team", code, errc, 201, "")
	if made["charged"] != 0.0 || e.credits(top.ID) != 5 {
		t.Errorf("the team's account was charged: %v, balance %v", made["charged"], e.credits(top.ID))
	}
}

// TestGroupNotice: the accounts of a group read its notice until it ends or
// they dismiss it; a new text is read again; one that may not be dismissed stays.
func TestGroupNotice(t *testing.T) {
	e := setupPanel(t)
	g, other := e.rightsGroup("notice", nil), e.rightsGroup("quiet", nil)
	a, b := e.reseller("nt-a", nil, g, 0), e.reseller("nt-b", nil, other, 0)
	owner := e.account("nt-boss", "owner", nil, 0)
	team := e.key(owner, adminauth.AllScopes)
	set := func(text string, until any, dismissable bool) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"name": "rt notice", "permissions": map[string]any{"api": true}, "notice": text, "notice_until": until, "notice_dismissable": dismissable})
		code, errc, _ := e.as(nil, team, "PUT", fmt.Sprintf("/api/admin/reseller-groups/%d", g), string(body))
		e.want("set the notice", code, errc, 200, "")
	}
	cka, ckb := e.signIn(a.Username), e.signIn(b.Username)
	read := func(ck *http.Cookie) any {
		t.Helper()
		code, _, body := e.as(ck, "", "GET", "/api/auth/notice", "")
		if code != 200 {
			t.Fatalf("notice: %d %v", code, body)
		}
		if n, ok := body["notice"].(map[string]any); ok {
			return n["text"]
		}
		return nil
	}
	dismiss := func() {
		t.Helper()
		code, errc, _ := e.as(cka, "", "POST", "/api/auth/notice/dismiss", "")
		e.want("dismiss", code, errc, 204, "")
	}
	if read(cka) != nil {
		t.Fatal("a notice before there is one")
	}
	set("Prices change on Monday.", nil, true)
	if read(cka) != "Prices change on Monday." || read(ckb) != nil {
		t.Fatalf("notice: %v, the other group %v", read(cka), read(ckb))
	}
	dismiss()
	if read(cka) != nil {
		t.Error("a dismissed notice is back")
	}
	set("Prices change on Monday.", nil, true) // saved again unchanged: stays dismissed
	if read(cka) != nil {
		t.Error("the same text came back")
	}
	set("Prices change on Tuesday.", nil, true)
	if read(cka) != "Prices change on Tuesday." {
		t.Error("the new text is not read")
	}
	set("Read this.", nil, false)
	dismiss()
	if read(cka) != "Read this." {
		t.Error("a notice that stays was dismissed")
	}
	set("Read this.", time.Now().Add(-time.Minute), false)
	if read(cka) != nil {
		t.Error("an ended notice is read")
	}
	set("Read this.", time.Now().Add(time.Hour), false)
	if read(cka) != "Read this." {
		t.Error("a running notice is not read")
	}
	// resellers neither read the groups nor change them
	code, errc, _ := e.as(cka, "", "GET", "/api/admin/reseller-groups", "")
	e.want("a reseller reads the groups", code, errc, 403, "error.insufficient_role")
	long, _ := json.Marshal(map[string]any{"name": "rt notice", "notice": strings.Repeat("x", 1001)})
	code, errc, _ = e.as(nil, team, "PUT", fmt.Sprintf("/api/admin/reseller-groups/%d", g), string(long))
	e.want("too long", code, errc, 400, "error.bad_request")
}

// TestMoveAccounts: the preview changes nothing and says what would happen;
// the move takes those that may move and says why the others stay.
func TestMoveAccounts(t *testing.T) {
	e := setupPanel(t)
	g := e.rightsGroup("move", nil)
	owner := e.account("mv-boss", "owner", nil, 0)
	team := e.key(owner, adminauth.AllScopes)
	target, a, b := e.reseller("mv-target", nil, g, 0), e.reseller("mv-a", nil, g, 10), e.reseller("mv-b", nil, g, 3)
	a1 := e.reseller("mv-a1", &a.ID, g, 2)
	under := e.reseller("mv-under", &target.ID, g, 0) // below the target already
	planned := e.reseller("mv-planned", nil, g, 0)
	e.line(a, "mvline1")
	e.line(a1, "mvline2")
	pkg := e.pkg("Monthly", 30, 1, 1, false, true)
	if err := e.st.SetResellerPrices(e.ctx, a.ID, map[int]credit.Amount{pkg: credit.Whole(3)}); err != nil {
		t.Fatal(err)
	}
	var plan int
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO unlimited_plans (name, max_lines, monthly_credits) VALUES ('rt move ' || now()::text, 10, 1000) RETURNING id`).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	if err := e.st.StartPlan(e.ctx, planned.ID, plan, false, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	ids := fmt.Sprintf("[%d,%d,%d,%d,%d,999999999]", b.ID, a.ID, target.ID, under.ID, planned.ID)
	move := func(dry bool) map[int64]map[string]any {
		t.Helper()
		code, _, body := e.as(nil, team, "POST", "/api/admin/accounts/move", fmt.Sprintf(`{"ids":%s,"parent_id":%d,"dry_run":%v}`, ids, target.ID, dry))
		if code != 200 || body["moved"] != 2.0 || body["refused"] != 4.0 || body["dry_run"] != dry {
			t.Fatalf("move (dry run %v): %d %v", dry, code, body)
		}
		out := map[int64]map[string]any{}
		for _, x := range body["accounts"].([]any) {
			m := x.(map[string]any)
			out[int64(m["id"].(float64))] = m
		}
		return out
	}
	parent := func(x *store.Admin) int64 {
		t.Helper()
		now, err := e.st.AdminByID(e.ctx, x.ID)
		if err != nil {
			t.Fatal(err)
		}
		if now.ParentID == nil {
			return 0
		}
		return *now.ParentID
	}
	check := func(got map[int64]map[string]any) {
		t.Helper()
		for id, want := range map[int64]string{b.ID: "", a.ID: "", target.ID: "below_itself", under.ID: "same_parent", planned.ID: "has_plan", 999999999: "not_found"} {
			if r, _ := got[id]["refused"].(string); r != want {
				t.Errorf("account %d: refused %q, want %q", id, r, want)
			}
		}
		if m := got[a.ID]; m["accounts"] != 2.0 || m["lines"] != 2.0 || m["credits"] != 12.0 || m["prices_deleted"] != 1.0 {
			t.Errorf("what moves with the account: %v", m)
		}
	}
	check(move(true))
	prices, _ := e.st.ResellerPrices(e.ctx, a.ID)
	if parent(a) != 0 || parent(b) != 0 || len(prices) != 1 {
		t.Fatalf("the preview changed something: %d %d, %d prices", parent(a), parent(b), len(prices))
	}
	check(move(false))
	prices, _ = e.st.ResellerPrices(e.ctx, a.ID)
	if parent(a) != target.ID || parent(b) != target.ID || parent(a1) != a.ID || parent(target) != 0 || parent(planned) != 0 || len(prices) != 0 {
		t.Fatalf("after the move: a %d, b %d, a1 %d, target %d, planned %d, %d prices", parent(a), parent(b), parent(a1), parent(target), parent(planned), len(prices))
	}
	// a ring: the target below an account that is now below it
	code, _, body := e.as(nil, team, "POST", "/api/admin/accounts/move", fmt.Sprintf(`{"ids":[%d],"parent_id":%d}`, target.ID, a1.ID))
	if code != 200 || body["moved"] != 0.0 || body["accounts"].([]any)[0].(map[string]any)["refused"] != "below_itself" || parent(target) != 0 {
		t.Errorf("a ring: %d %v", code, body)
	}
	// back to the top, and only the team moves accounts
	code, _, body = e.as(nil, team, "POST", "/api/admin/accounts/move", fmt.Sprintf(`{"ids":[%d,%d],"parent_id":null}`, a.ID, b.ID))
	if code != 200 || body["moved"] != 2.0 || parent(a) != 0 {
		t.Errorf("to the top: %d %v", code, body)
	}
	code, errc, _ := e.as(nil, e.key(target, adminauth.AllScopes), "POST", "/api/admin/accounts/move", fmt.Sprintf(`{"ids":[%d],"parent_id":null}`, under.ID))
	e.want("a reseller", code, errc, 403, "error.insufficient_role")
	code, errc, _ = e.as(nil, team, "POST", "/api/admin/accounts/move", `{"ids":[],"parent_id":null}`)
	e.want("no accounts", code, errc, 400, "error.bad_request")
	code, errc, _ = e.as(nil, team, "POST", "/api/admin/accounts/move", fmt.Sprintf(`{"ids":[%d],"parent_id":%d}`, a.ID, owner.ID))
	e.want("below the team", code, errc, 400, "error.parent_required")
}

// TestMaintenanceReadOnly: while a maintenance window with the option runs,
// every change of a reseller is refused, with a session and with a key, in
// the panel's API and in /api/v1; reading, the session's clock, a notice
// read and signing out still work, and the team is not held up.
func TestMaintenanceReadOnly(t *testing.T) {
	e := setupPanel(t)
	t.Cleanup(func() { _, _ = e.pool.Exec(context.Background(), `DELETE FROM status_maintenance`) }) // no window outlives the test
	g := e.rightsGroup("ro", map[string]any{"create_subs": true})
	top := e.reseller("ro-top", nil, g, 50)
	sub := e.reseller("ro-sub", &top.ID, g, 0)
	line := e.line(top, "roline")
	owner := e.account("ro-boss", "owner", nil, 0)
	team := e.key(owner, adminauth.AllScopes)
	ck, key := e.signIn(top.Username), e.key(top, adminauth.AllScopes)

	window := func(readOnly bool) int64 {
		t.Helper()
		code, _, m := e.as(nil, team, "POST", "/api/admin/maintenance", fmt.Sprintf(`{"title":"Database work","now":true,"minutes":30,"reseller_read_only":%v}`, readOnly))
		if code != 201 || m["reseller_read_only"] != readOnly {
			t.Fatalf("window: %d %v", code, m)
		}
		return int64(m["id"].(float64))
	}
	end := func(id int64) {
		t.Helper()
		code, errc, _ := e.as(nil, team, "POST", fmt.Sprintf("/api/admin/maintenance/%d/end", id), "")
		e.want("end", code, errc, 200, "")
	}
	patch := func() (int, string) {
		code, errc, _ := e.as(ck, "", "PATCH", fmt.Sprintf("/api/admin/lines/%d", line.ID), `{"notes":"x"}`)
		return code, errc
	}
	// a window without the option leaves the panel as it is
	plain := window(false)
	code, errc := patch()
	e.want("a window without the option", code, errc, 200, "")
	end(plain)

	id := window(true)
	for _, c := range resellerWrites {
		for _, by := range []struct {
			ck  *http.Cookie
			key string
		}{{ck, ""}, {nil, key}} {
			code, errc, _ := e.as(by.ck, by.key, c.method, fill(c.path, line, sub), c.body)
			if code != 503 || (errc != "error.maintenance_read_only" && errc != httpx.CodeMaintenanceReadOnly) {
				t.Errorf("%s %s (key %v): %d %q", c.method, c.path, by.key != "", code, errc)
			}
		}
	}
	for _, p := range resellerReads {
		if code, errc, _ := e.as(ck, "", "GET", fill(p, line, sub), ""); code != 200 {
			t.Errorf("GET %s: %d %q", p, code, errc)
		}
		if code, errc, _ := e.as(nil, key, "GET", fill(p, line, sub), ""); code != 200 && errc != "error.session_required" {
			t.Errorf("GET %s with a key: %d %q", p, code, errc)
		}
	}
	code, errc, _ = e.as(ck, "", "POST", "/api/auth/touch", "")
	e.want("touch", code, errc, 200, "")
	code, errc, _ = e.as(ck, "", "POST", "/api/auth/notice/dismiss", "")
	e.want("a notice read", code, errc, 204, "")
	// nothing was changed
	if now, _ := e.st.UserByID(e.ctx, line.ID); now == nil || now.Notes != "x" || e.credits(top.ID) != 50 {
		t.Errorf("something changed during the window: %+v, %v credits", now, e.credits(top.ID))
	}
	// the team works on, also on the reseller's line
	code, errc, _ = e.as(nil, team, "PATCH", fmt.Sprintf("/api/admin/lines/%d", line.ID), `{"notes":"team"}`)
	e.want("the team", code, errc, 200, "")
	// signing in and out
	code, errc, _ = e.as(e.signIn(sub.Username), "", "POST", "/api/auth/logout", "")
	e.want("sign out", code, errc, 204, "")
	end(id)
	code, errc = patch()
	e.want("after the window", code, errc, 200, "")
}
