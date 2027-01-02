package apiv1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/IPTVOS/iptvos/panel/internal/admin"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/plans"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
	"github.com/IPTVOS/iptvos/panel/internal/xtream/account"
)

// whole is the panel with its billing pages and the customer area on one
// mux, as the server mounts them. Its webhooks are queued and not sent.
type whole struct {
	*env
	adm   *admin.Handler
	bill  *billing.Service
	hooks *webhooks.Service
	acc   *account.Handler
}

func setupWhole(t *testing.T) *whole {
	e := prepare(t)
	const secret = "apiv1-test-secret-key"
	box, err := secure.NewBox(secret)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{SecretKey: secret, PublicURL: "https://panel.example.com"}
	lines := auth.NewService(e.st, e.c)
	w := &whole{env: e, hooks: webhooks.New(e.st, box, e.log)}
	w.adm = admin.New(cfg, e.b, e.log, lines, e.st, e.c, nil, e.guard, nil, e.set, nil, nil, nil, nil, nil, nil, nil)
	w.adm.SetWebhooks(w.hooks)
	w.adm.SetPlans(plans.New(e.st, e.set, e.log))
	w.bill = billing.New(e.st, e.c, box, e.set, e.b, e.log, nil, cfg.PublicURL)
	w.bill.SetWebhooks(w.hooks)
	w.acc = account.New(nil, cfg, e.b, e.log, lines, e.st, e.c, e.set)
	w.acc.SetBilling(w.bill)
	w.adm.SetCustomerAreaOpener(w.acc.OpenAs)
	e.guard.Register(e.mux)
	e.guard.RegisterAdmins(e.mux)
	w.adm.Register(e.mux)
	w.bill.Register(e.mux, e.guard)
	w.acc.Register(e.mux)
	a := New(e.guard, e.st, e.b, e.log, "v1.2.3")
	a.SetLines(w.adm.Lines())
	a.Register(e.mux)
	e.api = a
	e.h = a.NotFound(e.mux, e.mux)
	if _, err := e.pool.Exec(e.ctx, `DELETE FROM reseller_groups WHERE name LIKE 'rt %'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `DELETE FROM orders WHERE ref LIKE 'rt-%'`); err != nil {
		t.Fatal(err)
	}
	return w
}

// raw runs a request with cookies or a key and returns the whole answer.
func (e *env) raw(cks []*http.Cookie, key, method, path, body string, header ...string) *httptest.ResponseRecorder {
	e.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = "192.0.2.10:40000"
	for _, ck := range cks {
		r.AddCookie(ck)
	}
	r.Header.Set("X-Requested-With", "iptvos")
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// teamSession is a browser session of a new owner account.
func (e *env) teamSession(name string) (*store.Admin, *http.Cookie) {
	e.t.Helper()
	hash, _ := bcrypt.GenerateFromPassword([]byte(rightsPassword), bcrypt.MinCost)
	a, err := e.st.CreateAdmin(e.ctx, store.NewAdmin{Username: name, Email: name + "@example.com", PasswordHash: string(hash), Role: "owner", Lang: "en", EmailVerified: true})
	if err != nil {
		e.t.Fatal(err)
	}
	w := e.raw(nil, "", "POST", "/api/auth/login", fmt.Sprintf(`{"login":%q,"password":%q,"access":%q}`, name, rightsPassword, e.set.Get().AdminPath))
	if w.Code != http.StatusOK || len(w.Result().Cookies()) == 0 {
		e.t.Fatalf("sign-in of %s: %d %s", name, w.Code, w.Body.String())
	}
	return a, w.Result().Cookies()[0]
}

// lineOrder is a paid shop order of a new line, as its order page shows it.
func (e *env) lineOrder(ref string, line *store.User) *store.Order {
	e.t.Helper()
	o, err := e.st.CreateOrder(e.ctx, &store.Order{Ref: ref, Kind: "line", LineKind: "line", Days: 30, AmountCents: 1000, Currency: "EUR", Method: "manual", UserID: &line.ID})
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE orders SET status = 'paid', paid_at = now(), checkout_url = $2, invoice_id = $3 WHERE id = $1`,
		o.ID, "https://panel.example.com/shop/order/"+ref, "inv-"+ref); err != nil {
		e.t.Fatal(err)
	}
	return o
}

// TestViewAsWithoutPasswords: "View as" stays open to an account that may not
// read line passwords, but the customer area it opens shows no password, no
// address that carries one and no order reference that opens the order page
// of a line, on any page it reads. An account with the right sees them.
func TestViewAsWithoutPasswords(t *testing.T) {
	w := setupWhole(t)
	e := w.env
	for _, c := range []struct {
		name string
		sees bool
	}{{"vablind", false}, {"vaopen", true}} {
		g := e.rightsGroup(c.name, map[string]any{"see_passwords": c.sees})
		top := e.reseller(c.name, nil, g, 0)
		line := e.line(top, c.name+"line")
		ref := "rt-" + c.name + "-0123456789abcdefgh"
		e.lineOrder(ref, line)
		opened := e.raw([]*http.Cookie{e.signIn(top.Username)}, "", "POST", fmt.Sprintf("/api/admin/lines/%d/view-as", line.ID), "")
		if opened.Code != 200 || len(opened.Result().Cookies()) == 0 {
			t.Fatalf("%s view-as: %d %s", c.name, opened.Code, opened.Body.String())
		}
		area := opened.Result().Cookies()
		get := func(path string) (int, string) {
			r := e.raw(area, "", "GET", path, "")
			return r.Code, r.Body.String()
		}
		base := fmt.Sprintf("/api/account/lines/%d", line.ID)
		code, access := get(base + "/access")
		var a map[string]any
		_ = json.Unmarshal([]byte(access), &a)
		if code != 200 || a["username"] != line.Username {
			t.Fatalf("%s access: %d %s", c.name, code, access)
		}
		code, orders := get("/api/account/orders")
		if code != 200 || !strings.Contains(orders, ref[:store.OrderRefShown]) {
			t.Fatalf("%s orders: %d %s", c.name, code, orders)
		}
		if c.sees {
			if a["password"] != "line-secret" || !strings.Contains(fmt.Sprint(a["m3u"]), "line-secret") || a["password_hidden"] != nil {
				t.Errorf("with the right: %s", access)
			}
			if !strings.Contains(orders, ref) {
				t.Errorf("with the right, orders: %s", orders)
			}
			continue
		}
		if a["password"] != nil || a["m3u"] != nil || a["devices"] != nil || a["password_hidden"] != true {
			t.Errorf("without the right: %s", access)
		}
		// every page the session reads
		for _, p := range []string{"/api/account/session", "/api/account/lines", base, base + "/access", base + "/ips", base + "/packages",
			base + "/bouquet-order", "/api/account/orders", "/api/account/rewards", "/api/account/incidents"} {
			code, body := get(p)
			if code >= 500 {
				t.Errorf("GET %s: %d %s", p, code, body)
			}
			if strings.Contains(body, "line-secret") || strings.Contains(body, ref) || strings.Contains(body, "inv-rt-") {
				t.Errorf("GET %s shows a login: %s", p, body)
			}
		}
		// the number of the order is no reference
		if code, _ := get("/api/account/orders/" + ref[:store.OrderRefShown]); code != 404 {
			t.Errorf("the order by its number: %d", code)
		}
		if _, err := e.st.OrderByRef(e.ctx, ref[:store.OrderRefShown]); err == nil {
			t.Error("the number of an order finds the order")
		}
		// and it changes nothing, like every view from the panel
		if r := e.raw(area, "", "POST", base+"/password", `{}`); r.Code != 403 {
			t.Errorf("a write in the view: %d %s", r.Code, r.Body.String())
		}
	}
}

// TestOrderReferences: an account that may not read line passwords gets the
// orders of new lines with their number only, in the panel's lists and in
// the events its webhooks receive; its own credit orders, the accounts with
// the right and the team get the reference.
func TestOrderReferences(t *testing.T) {
	w := setupWhole(t)
	e := w.env
	open := e.rightsGroup("oropen", map[string]any{"create_subs": true})
	blind := e.rightsGroup("orblind", map[string]any{"see_passwords": false})
	top := e.reseller("or-top", nil, open, 0)
	sub := e.reseller("or-sub", &top.ID, blind, 0)
	lineTop, lineSub := e.line(top, "ortopline"), e.line(sub, "orsubline")
	refTop, refSub := "rt-or-top-0123456789abcdefgh", "rt-or-sub-0123456789abcdefgh"
	e.lineOrder(refTop, lineTop)
	e.lineOrder(refSub, lineSub)
	own, err := e.st.CreateOrder(e.ctx, &store.Order{Ref: "rt-or-credits-0123456789abcd", Kind: "credits", Credits: credit.Whole(5), AmountCents: 500, Currency: "EUR", Method: "manual", AccountID: &sub.ID})
	if err != nil {
		t.Fatal(err)
	}
	list := func(a *store.Admin, key bool) string {
		var r *httptest.ResponseRecorder
		if key {
			r = e.raw(nil, e.key(a, adminauth.AllScopes), "GET", "/api/admin/billing/orders", "")
		} else {
			r = e.raw([]*http.Cookie{e.signIn(a.Username)}, "", "GET", "/api/admin/billing/orders", "")
		}
		if r.Code != 200 {
			t.Fatalf("orders of %s: %d %s", a.Username, r.Code, r.Body.String())
		}
		return r.Body.String()
	}
	for _, key := range []bool{false, true} {
		got := list(sub, key)
		if strings.Contains(got, refSub) || strings.Contains(got, "inv-rt-") || strings.Contains(got, "/shop/order/") ||
			!strings.Contains(got, `"ref":"`+refSub[:store.OrderRefShown]+`"`) {
			t.Errorf("without the right (key %v): %s", key, got)
		}
		if !strings.Contains(got, own.Ref) {
			t.Errorf("its own credit order lost its reference (key %v): %s", key, got)
		}
		if got := list(top, key); !strings.Contains(got, refTop) {
			t.Errorf("with the right (key %v): %s", key, got)
		}
	}
	// a single order is read by its reference: of the orders of lines that is nobody's here
	for _, ref := range []string{refSub, refSub[:store.OrderRefShown]} {
		if r := e.raw([]*http.Cookie{e.signIn(sub.Username)}, "", "GET", "/api/admin/billing/orders/"+ref, ""); r.Code != 404 {
			t.Errorf("the order of a line by %q: %d %s", ref, r.Code, r.Body.String())
		}
	}
	if r := e.raw([]*http.Cookie{e.signIn(sub.Username)}, "", "GET", "/api/admin/billing/orders/"+own.Ref, ""); r.Code != 200 || !strings.Contains(r.Body.String(), own.Ref) {
		t.Errorf("its own credit order: %d %s", r.Code, r.Body.String())
	}

	// events: the account's own hook, the hook of the account above, the panel's own
	hook := func(account *int64, name string) int64 {
		h, err := e.st.SaveWebhook(e.ctx, 0, store.Webhook{AccountID: account, URL: "https://hooks.example.com/" + name, Events: []string{}, Enabled: true, Description: name})
		if err != nil {
			t.Fatal(err)
		}
		return h.ID
	}
	hSub, hTop, hPanel := hook(&sub.ID, "sub"), hook(&top.ID, "top"), hook(nil, "panel")
	o, err := e.st.OrderByRef(e.ctx, refSub)
	if err != nil {
		t.Fatal(err)
	}
	w.hooks.PublishFor(e.ctx, "order.paid", &sub.ID, func(full bool) any {
		if full {
			return billing.OrderData(o)
		}
		short := o.WithoutAccess()
		return billing.OrderData(&short)
	})
	bodies := map[int64]string{}
	rows, err := e.pool.Query(e.ctx, `SELECT webhook_id, body FROM webhook_outbox WHERE webhook_id = ANY($1)`, []int64{hSub, hTop, hPanel})
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var body string
		if err := rows.Scan(&id, &body); err != nil {
			t.Fatal(err)
		}
		bodies[id] = body
	}
	rows.Close()
	if len(bodies) != 3 {
		t.Fatalf("queued events: %v", bodies)
	}
	if strings.Contains(bodies[hSub], refSub) || !strings.Contains(bodies[hSub], refSub[:store.OrderRefShown]) {
		t.Errorf("the event of the account without the right: %s", bodies[hSub])
	}
	if !strings.Contains(bodies[hTop], refSub) || !strings.Contains(bodies[hPanel], refSub) {
		t.Errorf("the events of the account above and the panel: %s / %s", bodies[hTop], bodies[hPanel])
	}
}

// TestWhitelistNeedsRestrictions: the server addresses of a restream line are
// a restriction of the line: replacing them needs the right, for a session
// and a key.
func TestWhitelistNeedsRestrictions(t *testing.T) {
	e := setupPanel(t)
	box, _ := secure.NewBox("apiv1-test-secret-key")
	for _, c := range []struct {
		name string
		may  bool
	}{{"wlno", false}, {"wlyes", true}} {
		g := e.rightsGroup(c.name, map[string]any{"edit_restrictions": c.may})
		top := e.reseller(c.name, nil, g, 0)
		u, err := e.st.CreateUser(e.ctx, store.NewUser{Username: c.name + "line", PasswordHash: "x", PasswordEnc: box.Seal("line-secret"), Status: "active",
			MaxConnections: 1, LangPreference: "en", Kind: "restream", AdultMode: "allow", OwnerID: &top.ID, AllowedIPs: []string{"198.51.100.1"}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		path := fmt.Sprintf("/api/admin/lines/%d/whitelist", u.ID)
		for i, by := range []struct {
			ck  *http.Cookie
			key string
		}{{e.signIn(top.Username), ""}, {nil, e.key(top, adminauth.AllScopes)}} {
			ip := fmt.Sprintf("203.0.113.%d", 9+i)
			code, errc, _ := e.as(by.ck, by.key, "PUT", path, `{"ips":["`+ip+`"]}`)
			now, err := e.st.UserByID(e.ctx, u.ID)
			if err != nil {
				t.Fatal(err)
			}
			if c.may {
				e.want(c.name, code, errc, 200, "")
				if len(now.AllowedIPs) != 1 || now.AllowedIPs[0] != ip {
					t.Errorf("%s: the addresses are %v", c.name, now.AllowedIPs)
				}
				continue
			}
			e.want(c.name, code, errc, 403, "error.restrictions_off")
			if len(now.AllowedIPs) != 1 || now.AllowedIPs[0] != "198.51.100.1" {
				t.Errorf("%s: the addresses changed to %v", c.name, now.AllowedIPs)
			}
			// reading them, and saving them as they are, stays possible
			code, errc, _ = e.as(by.ck, by.key, "GET", path, "")
			e.want(c.name+" read", code, errc, 200, "")
			code, errc, _ = e.as(by.ck, by.key, "PUT", path, `{"ips":["198.51.100.1"]}`)
			e.want(c.name+" unchanged", code, errc, 200, "")
		}
	}
}

// TestOverrideKeepsGroupDuties: what binds a group (two-factor sign-in, the
// credits before test lines, the fee for a sub-reseller) binds its accounts
// whatever the account above sets for one of them: it can ask for more, not
// for less. The team sets less, and that stays when the account above saves
// the permissions again without touching it.
func TestOverrideKeepsGroupDuties(t *testing.T) {
	e := setupPanel(t)
	strict := e.rightsGroup("strict", map[string]any{"require_2fa": true, "trial_min_credits": 50, "sub_fee": 20, "create_subs": true})
	loose := e.rightsGroup("loose", map[string]any{"create_subs": true, "sub_groups": []int{strict}})
	top := e.reseller("ov-top", nil, loose, 0)
	sub := e.reseller("ov-sub", &top.ID, strict, 0)
	owner := e.account("ov-boss", "owner", nil, 0)
	team := e.key(owner, adminauth.AllScopes)
	ckTop, ckSub := e.signIn(top.Username), e.signIn(sub.Username)
	path := fmt.Sprintf("/api/admin/accounts/%d/permissions", sub.ID)
	set := func(ck *http.Cookie, key, override string) map[string]any {
		t.Helper()
		code, errc, body := e.as(ck, key, "PUT", path, `{"override":`+override+`}`)
		e.want("override "+override, code, errc, 200, "")
		eff, _ := body["effective"].(map[string]any)
		return eff
	}
	check := func(what string, eff map[string]any, twoFA bool, min, fee float64) {
		t.Helper()
		if eff["require_2fa"] != twoFA || eff["trial_min_credits"] != min || eff["sub_fee"] != fee {
			t.Errorf("%s: require_2fa %v, trial_min_credits %v, sub_fee %v; want %v %v %v", what, eff["require_2fa"], eff["trial_min_credits"], eff["sub_fee"], twoFA, min, fee)
		}
	}
	held := func(what string, want bool) {
		t.Helper()
		code, errc, _ := e.as(ckSub, "", "GET", "/api/admin/lines", "")
		if want {
			e.want(what, code, errc, 403, "error.2fa_setup_required")
		} else {
			e.want(what, code, errc, 200, "")
		}
	}
	held("before", true)
	// the account above: less has no effect, more has
	check("the account above asks for less", set(ckTop, "", `{"require_2fa":false,"trial_min_credits":0,"sub_fee":0}`), true, 50, 20)
	held("after the account above asked for less", true)
	check("the account above asks for more", set(ckTop, "", `{"trial_min_credits":80,"sub_fee":30}`), true, 80, 30)
	// the team: less holds
	check("the team asks for less", set(nil, team, `{"require_2fa":false,"trial_min_credits":0,"sub_fee":5}`), false, 0, 5)
	held("after the team lifted it", false)
	// the account above saves another permission and leaves these as they are: they stay
	check("saved again by the account above", set(ckTop, "", `{"require_2fa":false,"trial_min_credits":0,"sub_fee":5,"delete_lines":false}`), false, 0, 5)
	// it changes one of them: that one is the group's again, the others stay the team's
	check("one changed by the account above", set(ckTop, "", `{"require_2fa":false,"trial_min_credits":0,"sub_fee":1}`), false, 0, 20)
	// and cannot win it back by writing the team's value again
	check("the team's value written by the account above", set(ckTop, "", `{"require_2fa":false,"trial_min_credits":0,"sub_fee":5}`), false, 0, 20)
	// an override without the keys: the group's values
	check("no override", set(ckTop, "", `{}`), true, 50, 20)
	held("without an override", true)
}

// TestIdempotencyAnswerSealed: the kept answer of a write is stored sealed
// and repeated for the API key that made the call only; another key of the
// account learns that the call is done, and nothing runs twice. An answer
// kept before answers were sealed is still repeated.
func TestIdempotencyAnswerSealed(t *testing.T) {
	e := setupPanel(t)
	blind := e.rightsGroup("idblind", map[string]any{"see_passwords": false})
	top := e.reseller("id-top", nil, blind, 50)
	line := e.line(top, "idline")
	key, other := e.key(top, adminauth.AllScopes), e.key(top, adminauth.AllScopes)
	path := fmt.Sprintf("/api/v1/lines/%d/password", line.ID)
	call := func(k string) (*httptest.ResponseRecorder, map[string]any) {
		r := e.raw(nil, k, "POST", path, `{}`, "Idempotency-Key", "rt-seal-1")
		var m map[string]any
		_ = json.Unmarshal(r.Body.Bytes(), &m)
		return r, m
	}
	first, m := call(key)
	pw, _ := m["new_password"].(string)
	if first.Code != 200 || pw == "" {
		t.Fatalf("first: %d %s", first.Code, first.Body.String())
	}
	hash := func() string {
		u, err := e.st.UserByID(e.ctx, line.ID)
		if err != nil {
			t.Fatal(err)
		}
		return u.PasswordHash
	}
	set := hash()
	var stored []byte
	var sealed bool
	if err := e.pool.QueryRow(e.ctx, `SELECT body, sealed FROM api_idempotency WHERE key = 'rt-seal-1' AND account_id = $1`, top.ID).Scan(&stored, &sealed); err != nil {
		t.Fatal(err)
	}
	if !sealed || strings.Contains(string(stored), pw) || strings.Contains(string(stored), "new_password") || strings.Contains(string(stored), line.Username) {
		t.Errorf("the kept answer can be read in the table (sealed %v): %.80s", sealed, stored)
	}
	again, m := call(key)
	if again.Code != 200 || m["new_password"] != pw || again.Header().Get(replayHeader) != "true" || again.Body.String() != first.Body.String() {
		t.Errorf("the same key again: %d %s", again.Code, again.Body.String())
	}
	by, m := call(other)
	if by.Code != 200 || m["idempotent_replay"] != "other_key" || by.Header().Get(replayHeader) != "true" || strings.Contains(by.Body.String(), pw) {
		t.Errorf("another key of the account: %d %s", by.Code, by.Body.String())
	}
	if hash() != set {
		t.Error("a repeated call set the password again")
	}
	// kept before this version: plain, of no key
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO api_idempotency (account_id, key, request_hash, status, content_type, body)
		VALUES ($1, 'rt-seal-old', $2, 200, 'application/json', '{"kept":"before"}')`, top.ID,
		requestHash(httptest.NewRequest("POST", path, nil), []byte(`{}`))); err != nil {
		t.Fatal(err)
	}
	old := e.raw(nil, other, "POST", path, `{}`, "Idempotency-Key", "rt-seal-old")
	if old.Code != 200 || old.Body.String() != `{"kept":"before"}` || old.Header().Get(replayHeader) != "true" || hash() != set {
		t.Errorf("an answer kept before: %d %s", old.Code, old.Body.String())
	}
}

// TestOwnSignInDuringReadOnly: in a read-only maintenance window a reseller
// still sets up its second factor, manages its passkeys and signs out, so an
// account whose group requires a second factor is not shut out for the
// window; the panel's data stays closed.
func TestOwnSignInDuringReadOnly(t *testing.T) {
	e := setupPanel(t)
	t.Cleanup(func() { _, _ = e.pool.Exec(context.Background(), `DELETE FROM status_maintenance`) })
	strict := e.rightsGroup("lostrict", map[string]any{"require_2fa": true})
	top := e.reseller("lo-top", nil, strict, 0)
	line := e.line(top, "loline")
	owner := e.account("lo-boss", "owner", nil, 0)
	code, errc, _ := e.as(nil, e.key(owner, adminauth.AllScopes), "POST", "/api/admin/maintenance", `{"title":"Database work","now":true,"minutes":30,"reseller_read_only":true}`)
	e.want("window", code, errc, 201, "")
	ck := e.signIn(top.Username)
	code, errc, _ = e.as(ck, "", "GET", "/api/admin/lines", "")
	e.want("before the setup", code, errc, 403, "error.2fa_setup_required")
	code, errc, setup := e.as(ck, "", "POST", "/api/auth/2fa/setup", "")
	e.want("setup", code, errc, 200, "")
	if setup["secret"] == nil && setup["otpauth_url"] == nil && setup["url"] == nil {
		t.Errorf("setup answer: %v", setup)
	}
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/auth/2fa/enable", `{"code":"000000"}`}, // a wrong code: refused for that, not for the window
		{"POST", "/api/auth/passkeys/register/begin", `{"password":"` + rightsPassword + `"}`},
		{"POST", "/api/auth/sessions/revoke-others", `{}`},
	} {
		if code, errc, _ := e.as(ck, "", c.method, c.path, c.body); code == 503 || errc == "error.maintenance_read_only" {
			t.Errorf("%s %s during the window: %d %q", c.method, c.path, code, errc)
		}
	}
	// with a factor the panel opens for reading; changes wait for the window's end
	sealed := "x"
	if err := e.st.SetAdminTOTP(e.ctx, top.ID, &sealed, true, nil); err != nil {
		t.Fatal(err)
	}
	code, errc, _ = e.as(ck, "", "GET", "/api/admin/lines", "")
	e.want("read", code, errc, 200, "")
	code, errc, _ = e.as(ck, "", "PATCH", fmt.Sprintf("/api/admin/lines/%d", line.ID), `{"notes":"x"}`)
	e.want("write", code, errc, 503, "error.maintenance_read_only")
	code, errc, _ = e.as(ck, "", "PATCH", "/api/auth/me", `{"lang":"de"}`)
	e.want("its own profile", code, errc, 503, "error.maintenance_read_only")
	if r := e.raw([]*http.Cookie{ck}, "", "POST", "/api/auth/logout", ""); r.Code != 204 {
		t.Errorf("sign-out: %d %s", r.Code, r.Body.String())
	}
	if code, _, _ := e.as(ck, "", "GET", "/api/auth/me", ""); code != 401 {
		t.Errorf("after the sign-out: %d", code)
	}
}

// TestMovesAtOnce: two moves that touch the same accounts in opposite order
// both finish, round after round.
func TestMovesAtOnce(t *testing.T) {
	e := setupPanel(t)
	g := e.rightsGroup("mv", map[string]any{"create_subs": true})
	p1, p2 := e.reseller("mv-p1", nil, g, 0), e.reseller("mv-p2", nil, g, 0)
	lo, hi := e.reseller("mv-lo", nil, g, 0), e.reseller("mv-hi", nil, g, 0)
	for i := 0; i < 150; i++ {
		a, b := &p1.ID, &p2.ID
		if i%2 == 1 {
			a, b = b, a
		}
		var wg sync.WaitGroup
		errs := make([]error, 3)
		run := func(n int, ids []int64, parent *int64) {
			defer wg.Done()
			_, errs[n] = e.st.MoveAccounts(e.ctx, ids, parent, false)
		}
		wg.Add(3)
		go run(0, []int64{lo.ID, hi.ID}, a)
		go run(1, []int64{hi.ID, lo.ID}, b)
		go func() { defer wg.Done(); errs[2] = e.st.MoveAccount(e.ctx, hi.ID, nil) }()
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatalf("round %d: %v", i, err)
			}
		}
	}
	// the tree is whole: both accounts are somewhere, under one of the two or at the top
	for _, id := range []int64{lo.ID, hi.ID} {
		a, err := e.st.AdminByID(e.ctx, id)
		if err != nil || (a.ParentID != nil && *a.ParentID != p1.ID && *a.ParentID != p2.ID) {
			t.Errorf("account %d after the moves: %+v %v", id, a, err)
		}
	}
}

// TestSSOWithRequiredSecondFactor: a billing system's sign-in link opens the
// panel for an account that has its second factor; for one that has none
// yet the session is refused with the way to set it up (the session itself
// cannot: it changes nothing of the account).
func TestSSOWithRequiredSecondFactor(t *testing.T) {
	e := setupPanel(t)
	if _, err := e.set.Update(e.ctx, map[string]any{"panel_url": "https://panel.example.com"}); err != nil {
		t.Fatal(err)
	}
	strict := e.rightsGroup("ssostrict", map[string]any{"require_2fa": true})
	top := e.reseller("sso-top", nil, strict, 0)
	key := e.key(top, adminauth.AllScopes)
	open := func() *http.Cookie {
		t.Helper()
		_, _, body := e.as(nil, key, "POST", "/api/v1/sso", `{}`)
		link, _ := body["url"].(string)
		u, err := url.Parse(link)
		if err != nil || link == "" {
			t.Fatalf("link: %v %v", body, err)
		}
		r := e.raw(nil, "", "GET", u.RequestURI(), "")
		if r.Code != 200 || len(r.Result().Cookies()) == 0 {
			t.Fatalf("opening the link: %d %s", r.Code, r.Body.String())
		}
		return r.Result().Cookies()[0]
	}
	ck := open()
	_, _, me := e.as(ck, "", "GET", "/api/auth/me", "")
	if me["two_factor_setup"] != true || me["sso_key"] == nil {
		t.Errorf("me: %v", me)
	}
	code, errc, _ := e.as(ck, "", "GET", "/api/admin/lines", "")
	e.want("without a second factor", code, errc, 403, "error.2fa_setup_sso")
	code, errc, _ = e.as(ck, "", "POST", "/api/auth/2fa/setup", "")
	e.want("the setup in that session", code, errc, 403, "error.sso_session")
	// set up in the account's own sign-in: the link opens the panel
	sealed := "x"
	if err := e.st.SetAdminTOTP(e.ctx, top.ID, &sealed, true, nil); err != nil {
		t.Fatal(err)
	}
	code, errc, _ = e.as(open(), "", "GET", "/api/admin/lines", "")
	e.want("with a second factor", code, errc, 200, "")
}

// TestLastPasskeyStays: while the group requires a second factor, the last
// one cannot be removed, a passkey no more than the authenticator app.
func TestLastPasskeyStays(t *testing.T) {
	e := setupPanel(t)
	strict, plain := e.rightsGroup("pkstrict", map[string]any{"require_2fa": true}), e.rightsGroup("pkplain", nil)
	top, free := e.reseller("pk-top", nil, strict, 0), e.reseller("pk-free", nil, plain, 0)
	keys := func(a *store.Admin, n int) []int64 {
		t.Helper()
		for i := 0; i < n; i++ {
			if err := e.st.AddPasskey(e.ctx, a.ID, fmt.Sprintf("key %d", i), "panel.example.com", fmt.Sprintf("cred-%d-%d", a.ID, i), []byte("{}")); err != nil {
				t.Fatal(err)
			}
		}
		var ids []int64
		rows, err := e.pool.Query(e.ctx, `SELECT id FROM admin_passkeys WHERE admin_id = $1 ORDER BY id`, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			_ = rows.Scan(&id)
			ids = append(ids, id)
		}
		return ids
	}
	remove := func(ck *http.Cookie, id int64) (int, string) {
		code, errc, _ := e.as(ck, "", "DELETE", fmt.Sprintf("/api/auth/passkeys/%d", id), `{"password":"`+rightsPassword+`"}`)
		return code, errc
	}
	ck := e.signIn(top.Username) // before the passkeys: with one the sign-in asks for it
	ids := keys(top, 2)
	code, errc := remove(ck, ids[0])
	e.want("one of two", code, errc, 204, "")
	code, errc = remove(ck, ids[1])
	e.want("the last", code, errc, 409, "error.passkey_required_by_group")
	if n, _ := e.st.PasskeyCount(e.ctx, top.ID); n != 1 {
		t.Errorf("passkeys left: %d", n)
	}
	// with an authenticator app the passkey may go; then the app is the last
	sealed := "x"
	if err := e.st.SetAdminTOTP(e.ctx, top.ID, &sealed, true, nil); err != nil {
		t.Fatal(err)
	}
	code, errc = remove(ck, ids[1])
	e.want("the last passkey beside the app", code, errc, 204, "")
	code, errc, _ = e.as(ck, "", "POST", "/api/auth/2fa/disable", `{"password":"`+rightsPassword+`"}`)
	e.want("the app as the last", code, errc, 409, "error.2fa_required_by_group")
	// no requirement: the last passkey goes
	ckFree := e.signIn(free.Username)
	ids = keys(free, 1)
	code, errc = remove(ckFree, ids[0])
	e.want("no requirement", code, errc, 204, "")
}

// TestSubFeeTeamSignedInAs: a team member signed in as a reseller creates a
// sub-reseller for nothing, like the team in its own session; the account
// above signed in as the reseller pays the reseller's fee from the
// reseller's credits, as the reseller would.
func TestSubFeeTeamSignedInAs(t *testing.T) {
	e := setupPanel(t)
	subs := e.rightsGroup("fsubs", nil)
	paying := e.rightsGroup("fpaying", map[string]any{"create_subs": true, "sub_groups": []int{subs}, "sub_fee": 7.5})
	above := e.reseller("fi-above", nil, e.rightsGroup("fabove", map[string]any{"create_subs": true, "sub_groups": []int{subs}}), 0)
	top := e.reseller("fi-top", &above.ID, paying, 20)
	_, team := e.teamSession("fi-boss")
	as := func(own *http.Cookie) []*http.Cookie {
		t.Helper()
		r := e.raw([]*http.Cookie{own}, "", "POST", fmt.Sprintf("/api/admin/accounts/%d/impersonate", top.ID), `{}`)
		if r.Code != 200 {
			t.Fatalf("sign in as: %d %s", r.Code, r.Body.String())
		}
		return r.Result().Cookies()
	}
	create := func(cks []*http.Cookie, name string) map[string]any {
		t.Helper()
		r := e.raw(cks, "", "POST", "/api/admin/accounts", fmt.Sprintf(`{"username":%q,"email":"%s@example.com","password":%q,"role":"reseller","group_id":%d}`, name, name, rightsPassword, subs))
		var m map[string]any
		_ = json.Unmarshal(r.Body.Bytes(), &m)
		if r.Code != 201 {
			t.Fatalf("%s: %d %s", name, r.Code, r.Body.String())
		}
		return m
	}
	cks := as(team)
	var me map[string]any
	_ = json.Unmarshal(e.raw(cks, "", "GET", "/api/auth/me", "").Body.Bytes(), &me)
	if imp, _ := me["impersonator"].(map[string]any); imp["team"] != true {
		t.Errorf("me of the team signed in as the reseller: %v", me["impersonator"])
	}
	if made := create(cks, "fi-by-team"); made["charged"] != 0.0 || e.credits(top.ID) != 20 {
		t.Errorf("the team signed in as the reseller: charged %v, balance %v", made["charged"], e.credits(top.ID))
	}
	cks = as(e.signIn(above.Username))
	_ = json.Unmarshal(e.raw(cks, "", "GET", "/api/auth/me", "").Body.Bytes(), &me)
	if imp, _ := me["impersonator"].(map[string]any); imp["team"] != false {
		t.Errorf("me of the account above signed in as the reseller: %v", me["impersonator"])
	}
	if made := create(cks, "fi-by-above"); made["charged"] != 7.5 || e.credits(top.ID) != 12.5 {
		t.Errorf("the account above signed in as the reseller: charged %v, balance %v", made["charged"], e.credits(top.ID))
	}
}

// TestTrialMinCreditsOnPlan: the least balance before test lines is for
// accounts that pay per line; an account an unlimited plan covers makes its
// test lines without it.
func TestTrialMinCreditsOnPlan(t *testing.T) {
	e := setupPanel(t)
	need := e.rightsGroup("pneed", map[string]any{"trial_min_credits": 5})
	top := e.reseller("tp-top", nil, need, 0)
	sub := e.reseller("tp-sub", &top.ID, need, 0)
	trial := e.pkg("Trial", 1, 0, 1, true, true)
	quota := func(a *store.Admin) map[string]any {
		_, _, q := e.as(nil, e.key(a, adminauth.AllScopes), "GET", "/api/admin/trials", "")
		m, _ := q["quota"].(map[string]any)
		return m
	}
	if q := quota(sub); q["short"] != true || q["min_credits"] != 5.0 {
		t.Fatalf("before the plan: %v", q)
	}
	plan, err := e.st.SaveUnlimitedPlan(e.ctx, 0, store.UnlimitedPlan{Name: "rt plan", MaxLines: 100, MonthlyCredits: credit.Whole(1), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = e.st.EndPlan(context.Background(), top.ID)
		_ = e.st.DeleteUnlimitedPlan(context.Background(), plan.ID)
	})
	if err := e.st.StartPlan(e.ctx, top.ID, plan.ID, false, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	for _, a := range []*store.Admin{top, sub} { // the plan of the account above covers the one below
		if q := quota(a); q["short"] != false || q["min_credits"] != 0.0 {
			t.Errorf("%s on the plan: %v", a.Username, q)
		}
		key := e.key(a, adminauth.AllScopes)
		code, errc, _ := e.as(nil, key, "POST", "/api/v1/lines", fmt.Sprintf(`{"package_id":%d}`, trial))
		e.want(a.Username+" test line on the plan", code, errc, 201, "")
		if _, _, c := e.as(nil, key, "GET", "/api/v1/credits", ""); c["trial_min_credits"] != 0.0 {
			t.Errorf("%s credits: %v", a.Username, c)
		}
	}
}

// TestRightsTiming measures how long the rights of an account take with
// 5,000 reseller accounts in chains ten deep (RIGHTS_TIMING=1; it only
// reports).
func TestRightsTiming(t *testing.T) {
	if os.Getenv("RIGHTS_TIMING") == "" {
		t.Skip("RIGHTS_TIMING is not set")
	}
	e := setupPanel(t)
	g := e.rightsGroup("timing", map[string]any{"create_subs": true, "require_2fa": true, "see_passwords": false, "trial_min_credits": 5, "sub_fee": 2})
	// 500 chains of ten accounts
	if _, err := e.pool.Exec(e.ctx, `
		INSERT INTO admins (username, email, password, role, lang_preference, group_id, email_verified, rights_override)
		SELECT 'tm-' || c || '-0', 'tm-' || c || '-0@example.com', 'x', 'reseller', 'en', $1, true, '{"sub_fee": 3}'
		  FROM generate_series(1, 500) c`, g); err != nil {
		t.Fatal(err)
	}
	for depth := 1; depth < 10; depth++ {
		if _, err := e.pool.Exec(e.ctx, `
			INSERT INTO admins (username, email, password, role, lang_preference, group_id, email_verified, parent_id, rights_override)
			SELECT 'tm-' || c || '-' || $2::int, 'tm-' || c || '-' || $2::int || '@example.com', 'x', 'reseller', 'en', $1, true,
			       (SELECT id FROM admins WHERE username = 'tm-' || c || '-' || ($2::int - 1)), '{"trial_min_credits": 7}'
			  FROM generate_series(1, 500) c`, g, depth); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	_ = e.pool.QueryRow(e.ctx, `SELECT count(*) FROM admins WHERE role = 'reseller'`).Scan(&n)
	var deepID int64
	if err := e.pool.QueryRow(e.ctx, `SELECT id FROM admins WHERE username = 'tm-250-9'`).Scan(&deepID); err != nil {
		t.Fatal(err)
	}
	deep, err := e.st.AdminByID(e.ctx, deepID)
	if err != nil {
		t.Fatal(err)
	}
	const rounds = 2000
	start := time.Now()
	for i := 0; i < rounds; i++ {
		if _, err := e.st.EffectiveRights(e.ctx, deep, store.TrialDefaults{PerDay: 5}); err != nil {
			t.Fatal(err)
		}
	}
	per := time.Since(start) / rounds
	start = time.Now()
	for i := 0; i < rounds; i++ {
		var one int
		if err := e.pool.QueryRow(e.ctx, `SELECT 1`).Scan(&one); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d reseller accounts; rights of an account ten deep: %s per call (an empty query on this database: %s)", n, per, time.Since(start)/rounds)
	top, err := e.st.AdminByID(e.ctx, *deep.ParentID)
	if err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	for i := 0; i < rounds; i++ {
		if _, err := e.st.EffectiveRights(e.ctx, top, store.TrialDefaults{PerDay: 5}); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("rights of an account nine deep: %s per call", time.Since(start)/rounds)
	// whole requests of the account ten deep, with a key (a key may make 60 a minute)
	line := e.line(deep, "tmline")
	for _, path := range []string{"/api/admin/lines", fmt.Sprintf("/api/admin/lines/%d/access", line.ID)} {
		key := e.key(deep, adminauth.AllScopes)
		const calls = 50
		start = time.Now()
		for i := 0; i < calls; i++ {
			if code, errc, _ := e.as(nil, key, "GET", path, ""); code != 200 {
				t.Fatal(path, code, errc)
			}
		}
		t.Logf("GET %s: %s per request", path, time.Since(start)/calls)
	}
}

// TestMassRestrictAndConvert: the mass edit "rules" and the way of a line to
// MAG (which ends its allowed apps) change a line's restrictions, so they
// need the permission like the single edit.
func TestMassRestrictAndConvert(t *testing.T) {
	e := setupPanel(t)
	pkg := e.pkg("Both kinds", 30, 1, 1, false, true)
	for _, c := range []struct {
		name string
		may  bool
	}{{"mrno", false}, {"mryes", true}} {
		g := e.rightsGroup(c.name, map[string]any{"edit_restrictions": c.may})
		top := e.reseller(c.name, nil, g, 0)
		line := e.line(top, c.name+"line")
		if _, err := e.pool.Exec(e.ctx, `UPDATE users SET allowed_uas = '{VLC}', package_id = $2 WHERE id = $1`, line.ID, pkg); err != nil {
			t.Fatal(err)
		}
		ck := e.signIn(top.Username)
		body := fmt.Sprintf(`{"ids":[%d],"action":"rules","rules":{"allowed_countries":["DE"]}}`, line.ID)
		want, errWant := 200, ""
		if !c.may {
			want, errWant = 403, "error.restrictions_off"
		}
		code, errc, pre := e.as(ck, "", "POST", "/api/admin/lines/bulk/preview", body)
		e.want(c.name+" preview", code, errc, want, errWant)
		if c.may && pre["change"] != 1.0 {
			t.Errorf("preview: %v", pre)
		}
		code, errc, _ = e.as(ck, "", "POST", "/api/admin/lines/bulk", body)
		e.want(c.name+" mass edit", code, errc, want, errWant)
		now, err := e.st.UserByID(e.ctx, line.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(now.AllowedCountries) == 1; got != c.may {
			t.Errorf("%s: the line's countries are %v", c.name, now.AllowedCountries)
		}
		// a selection the rules change nothing in is no change of restrictions
		same := fmt.Sprintf(`{"ids":[%d],"action":"rules","rules":{"allowed_uas":["VLC"]}}`, line.ID)
		code, errc, _ = e.as(ck, "", "POST", "/api/admin/lines/bulk/preview", same)
		e.want(c.name+" nothing to change", code, errc, 200, "")

		_, _, plan := e.as(ck, "", "GET", fmt.Sprintf("/api/admin/lines/%d/convert?to=mag", line.ID), "")
		refused := ""
		if !c.may {
			refused = "error.restrictions_off"
		}
		if plan["refused"] != refused {
			t.Errorf("%s: the plan of the way to MAG: %v", c.name, plan)
		}
		code, errc, _ = e.as(ck, "", "POST", fmt.Sprintf("/api/admin/lines/%d/convert", line.ID), `{"to":"mag","mac":"00:1A:79:00:00:0`+fmt.Sprint(map[bool]int{false: 1, true: 2}[c.may])+`"}`)
		e.want(c.name+" to MAG", code, errc, want, errWant)
		now, err = e.st.UserByID(e.ctx, line.ID)
		if err != nil {
			t.Fatal(err)
		}
		if c.may != (now.Kind == "mag") || c.may != (len(now.AllowedUAs) == 0) {
			t.Errorf("%s: the line is %s with the apps %v", c.name, now.Kind, now.AllowedUAs)
		}
	}
}
