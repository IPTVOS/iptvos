package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestFirstAdministrator(t *testing.T) {
	r, _, _ := consoleRig(t)
	c, code := r.s.console, token(32)
	c.Users, c.Setup, c.Network, c.AllowSetup, c.TronWatchStore = nil, hash(code), "mainnet", true, "st1234567890abcdef"
	visitor := func() *consoleBrowser { return &consoleBrowser{t: t, h: r.s.handler()} }
	b := visitor()
	if o := b.call("access-options", nil, 200); o["setup"] != true || o["codes"] != false {
		t.Fatal(o)
	}
	pw := token(18)
	first := func(name, password, code string, want int) map[string]any {
		t.Helper()
		return b.call("first-admin", map[string]string{"name": name, "password": password, "code": code}, want)
	}
	first("boss", pw, "", 422)
	first("boss", pw, token(32), 422)
	first("boss", pw, c.Setup, 422) // the digest from the server is not the code
	first("boss", "short", code, 422)
	first("a b", pw, code, 422)
	if len(r.s.j.list("member/")) != 0 {
		t.Fatal("account from a refused setup")
	}
	first("boss", pw, code, 204)
	first("second", pw, code, 422)
	if o := visitor().call("access-options", nil, 200); o["setup"] != false {
		t.Fatal(o)
	}
	view := b.call("login", map[string]string{"name": "boss", "password": pw}, 200)
	if view["access"] != "owner" || view["platform"] != true || view["setup"] != true {
		t.Fatal(view["access"], view["platform"], view["setup"])
	}
	b.call("setup", map[string]string{"name": "Example", "currency": "EUR"}, 200)
	var st payStore
	if !r.s.j.get("store/"+c.TronWatchStore, &st) {
		t.Fatal("the first account did not get the store of the monitors")
	}
	// Rights of an administrator only in the administration view, and the
	// store only outside of it.
	b.call("system", nil, 404)
	b.call("pause", map[string]any{"store": st.ID, "paused": true}, 404)
	b.call("invite", map[string]string{"access": "owner", "current": pw}, 404)
	b.view = "admin"
	b.call("system", nil, 200)
	if v := b.call("overview", nil, 200); v["role"] != "admin" || v["access"] != "admin" || len(v["people"].([]any)) != 1 {
		t.Fatal("administration view")
	}
	for _, op := range []string{"wallet", "setup", "create", "settings", "api-key", "webhook", "add-store", "pool-view", "own-store"} {
		b.call(op, nil, 404)
	}
	b.call("suspend-user", map[string]string{"name": "boss", "current": pw}, 404)
	// The first merchant may come before the administrator opens a store.
	offer := b.call("invite", map[string]string{"access": "owner", "current": pw}, 200)
	_, invite, _ := strings.Cut(offer["link"].(string), "#join=")
	if shown := offer["code"].(string); len(shown) != 14 || strings.ReplaceAll(shown, "-", "") != invite {
		t.Fatal("code and link differ")
	}
	m := visitor()
	m.call("accept", map[string]string{"token": "ABCD-EFGH-JKMN", "name": "seller", "password": pw}, 422)
	m.call("accept", map[string]string{"token": " " + strings.ToLower(offer["code"].(string)) + " ", "name": "seller", "password": pw}, 204)
	m.call("accept", map[string]string{"token": invite, "name": "second", "password": pw}, 422)
	m.call("login", map[string]string{"name": "seller", "password": pw}, 200)
	// An invited merchant is independent and cannot reach either view.
	m.view = "admin"
	m.call("overview", nil, 404)
	m.call("system", nil, 404)
	m.view = ""
	m.call("own-store", map[string]string{"current": pw}, 404)
	m.call("setup", map[string]string{"name": "Other", "currency": "EUR"}, 200)
	m.store = st.ID
	m.call("overview", nil, 404)
	m.store = ""
	b.call("remove-user", map[string]string{"name": "seller", "current": pw}, 404) // has a store
	b.call("suspend-user", map[string]string{"name": "seller", "current": pw}, 204)
	m.call("overview", nil, 401)
	raw, _ := json.Marshal(b.call("overview", nil, 200))
	if strings.Contains(string(raw), c.Setup) {
		t.Fatal("setup digest shown")
	}
}

func TestPlatformWalletNeedsFactor(t *testing.T) {
	r, _, _ := consoleRig(t)
	c, code, pw := r.s.console, token(32), token(18)
	c.Users, c.Setup = nil, hash(code)
	now := time.Now().UTC().Truncate(30 * time.Second)
	r.s.now = func() time.Time { return now }
	b := &consoleBrowser{t: t, h: r.s.handler()}
	b.call("first-admin", map[string]string{"name": "boss", "password": pw, "code": code}, 204)
	b.call("login", map[string]string{"name": "boss", "password": pw}, 200)
	b.call("setup", map[string]string{"name": "Example", "currency": "EUR"}, 200)
	in := map[string]string{"coin": "BTC", "public": zpub, "current": pw}
	b.call("wallet", in, 422) // no second factor yet
	secret := b.call("begin-factor", map[string]string{"current": pw}, 200)["secret"].(string)
	otp := func() string {
		now = now.Add(30 * time.Second)
		v, err := totp.GenerateCode(secret, now)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	b.call("confirm-factor", map[string]string{"otp": otp()}, 200)
	b.call("wallet", in, 422)
	in["current"], in["otp"] = "", otp()
	b.call("wallet", in, 422)
	in["current"] = pw
	b.call("wallet", in, 204)
	in["coin"], in["public"] = "LTC", ext("019da462", 2)
	b.call("wallet", in, 422) // a code works once
}

// The first beta made two accounts. The administrator takes over the store.
func TestAdministratorOpensStore(t *testing.T) {
	r, _, _ := consoleRig(t)
	c, pw := r.s.console, token(18)
	c.Users, c.Setup, c.TronWatchStore = nil, hash("x"), "st1234567890abcdef"
	now := time.Now().UTC().Truncate(30 * time.Second)
	r.s.now = func() time.Time { return now }
	for name, inv := range map[string]invitation{"boss": {Access: "admin"}, "seller": {Access: "owner", Store: c.TronWatchStore}} {
		if err := c.createMember(r.s, name, pw, inv, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	in := func() *consoleBrowser { return &consoleBrowser{t: t, h: r.s.handler()} }
	b, other, seller := in(), in(), in()
	login := map[string]string{"name": "boss", "password": pw}
	if v := b.call("login", login, 200); v["canOwn"] != true || v["platform"] != false {
		t.Fatal("offer missing")
	}
	other.call("login", login, 200)
	seller.call("login", map[string]string{"name": "seller", "password": pw}, 200)
	secret := b.call("begin-factor", map[string]string{"current": pw}, 200)["secret"].(string)
	otp := func() string {
		now = now.Add(30 * time.Second)
		v, err := totp.GenerateCode(secret, now)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	b.call("confirm-factor", map[string]string{"otp": otp()}, 200)
	b.call("own-store", map[string]string{"current": pw, "otp": otp()}, 422) // reserved
	seller.call("remove-user", map[string]string{"name": "boss", "current": pw}, 404)
	b.call("remove-user", map[string]string{"name": "seller", "current": pw}, 422)
	b.call("remove-user", map[string]string{"name": "seller", "current": pw, "otp": otp()}, 204)
	seller.call("setup", map[string]string{"name": "Late", "currency": "EUR"}, 401)
	seller.call("login", map[string]string{"name": "seller", "password": pw}, 401)
	other.call("login", map[string]string{"name": "boss", "password": pw, "otp": otp()}, 200)
	b.call("own-store", map[string]string{"current": pw}, 422)
	b.call("own-store", map[string]string{"current": pw, "otp": otp()}, 204)
	other.call("overview", nil, 401)
	b.call("setup", map[string]string{"name": "Mine", "currency": "EUR"}, 200)
	var st payStore
	if !r.s.j.get("store/"+c.TronWatchStore, &st) || len(r.s.j.list("security/")) != 1 || len(r.s.j.list("member/")) != 1 {
		t.Fatal("not one account with the store of the monitors")
	}
	login["otp"] = otp() // the authenticator still works
	if v := other.call("login", login, 200); v["platform"] != true || v["canOwn"] != false {
		t.Fatal("not one account for both")
	}
	other.view = "admin"
	other.call("system", nil, 200)
	if c.setupOpen(r.s) {
		t.Fatal("setup open again")
	}
}

func TestOpenRegistration(t *testing.T) {
	r, _, _ := consoleRig(t)
	c, code, pw := r.s.console, token(32), token(18)
	c.Users, c.Setup, c.TronWatchStore = nil, hash(code), "st1234567890abcdef"
	now := time.Now().UTC()
	r.s.now = func() time.Time { return now }
	in := func() *consoleBrowser { return &consoleBrowser{t: t, h: r.s.handler()} }
	b, m := in(), in()
	join := func(name string, want int) {
		t.Helper()
		m.call("open-account", map[string]string{"name": name, "password": pw}, want)
	}
	join("early", 404) // before the setup
	if err := c.createMember(r.s, "boss", pw, invitation{Access: "admin"}, "", ""); err != nil {
		t.Fatal(err)
	}
	join("closed", 404)
	b.call("login", map[string]string{"name": "boss", "password": pw}, 200)
	b.call("registration", map[string]any{"open": true}, 422)
	b.call("registration", map[string]any{"open": true, "current": pw}, 204)
	if m.call("access-options", nil, 200)["open"] != true || b.call("overview", nil, 200)["openSignup"] != true {
		t.Fatal("not open")
	}
	join("shop-a", 204)
	join("shop-a", 422)
	join("boss", 422)
	m.call("login", map[string]string{"name": "shop-a", "password": pw}, 200)
	m.call("registration", map[string]any{"open": false, "current": pw}, 404)
	m.call("detail", map[string]string{"user": "boss"}, 404)
	m.view = "admin"
	m.call("detail", map[string]string{"user": "boss"}, 404)
	m.view = ""
	m.call("setup", map[string]string{"name": "Shop A", "currency": "EUR"}, 200)
	shop, _ := c.member(r.s, "shop-a")
	if shop.User.Store == c.TronWatchStore || shop.Platform || !shop.Open {
		t.Fatal("a stranger got the store of the monitors or more rights")
	}
	m.call("wallet", map[string]string{"coin": "BTC", "public": zpub}, 204)
	// Limits of their own: sign-ins go on while strangers have to wait.
	join("a b", 422)
	join("shop-b", 204)
	for range 30 {
		m.call("open-account", map[string]string{"name": "boss", "password": pw}, map[bool]int{true: 429, false: 422}[c.probeWindow.Count >= 30])
	}
	join("boss", 429) // no list of the users
	now = now.Add(time.Minute)
	join("shop-b2", 204)
	c.openWindow.Count = openPerMinute
	join("shop-c", 429)
	in().call("login", map[string]string{"name": "boss", "password": pw}, 200)
	now = now.Add(time.Minute)
	for i := range openPerDay {
		if err := r.s.j.put("member/x"+token(6), membership{User: operator{Name: token(6)}, Open: true, Created: now.Add(-time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	join("shop-c", 422)
	now = now.Add(25 * time.Hour)
	join("shop-c", 204)
	b = in()
	b.call("login", map[string]string{"name": "boss", "password": pw}, 200)

	user := b.call("detail", map[string]string{"user": "shop-a"}, 200)
	if user["open"] != true || user["access"] != "owner" || len(user["stores"].([]any)) != 1 || len(user["activity"].([]any)) == 0 {
		t.Fatal(user)
	}
	b.call("detail", map[string]string{"user": "nobody"}, 404)
	b.call("detail", map[string]string{"store": "st0000000000000000"}, 404)
	store := b.call("detail", map[string]string{"store": shop.User.Store}, 200)
	if store["name"] != "Shop A" || len(store["people"].([]any)) != 1 || len(store["wallets"].([]any)) != 1 || store["total"] != 0.0 || len(store["pools"].([]any)) != 0 {
		t.Fatal(store)
	}
	raw, _ := json.Marshal([]any{user, store})
	var sec accountSecurity
	r.s.j.get(securityKey(shop.User), &sec)
	for _, secret := range []string{zpub, shop.User.Digest, string(sec.Verifier)} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("detail shows a key")
		}
	}
	b.call("registration", map[string]any{"open": false, "current": pw}, 204)
	join("shop-d", 404)
}

func TestSetupConfiguration(t *testing.T) {
	d := hash("x")
	for body, ok := range map[string]bool{
		`{"Origin":"https://a.example"}`:                     false,
		`{"Origin":"https://a.example","Setup":"x"}`:         false,
		`{"Origin":"https://a.example","Setup":"` + d + `"}`: true,
		`{"Origin":"https://a.example","Setup":"` + d + `","Users":[{"Name":"ops","Role":"admin","Digest":"` + hash("y") + `"}]}`: false,
		`{"Origin":"https://a.example","Users":[{"Name":"ops","Role":"admin","Digest":"` + hash("y") + `"}]}`:                     true,
	} {
		f := filepath.Join(t.TempDir(), "console.json")
		if err := os.WriteFile(f, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadConsole(f); (err == nil) != ok {
			t.Fatal(body, err)
		}
	}
}

func TestSharedInvitation(t *testing.T) {
	r, _, _ := consoleRig(t)
	c, pw := r.s.console, token(18)
	c.Users, c.TronWatchStore = nil, "st1234567890abcdef"
	now := time.Now().UTC()
	r.s.now = func() time.Time { return now }
	in := func() *consoleBrowser { return &consoleBrowser{t: t, h: r.s.handler()} }
	if err := c.createMember(r.s, "boss", pw, invitation{Access: "admin"}, "", ""); err != nil {
		t.Fatal(err)
	}
	b := in()
	b.call("login", map[string]string{"name": "boss", "password": pw}, 200)
	invite := func(valid, uses string, want int) string {
		t.Helper()
		out := b.call("invite", map[string]string{"access": "owner", "current": pw, "valid": valid, "uses": uses}, want)
		code, _ := out["code"].(string)
		return code
	}
	invite("90", "one", 404)
	invite("7", "all", 404)
	forever, once, month := invite("never", "many", 200), invite("never", "one", 200), invite("30", "many", 200)
	join := func(code, name string, want int) {
		t.Helper()
		in().call("accept", map[string]string{"token": code, "name": name, "password": pw}, want)
	}
	// A bad name or password uses up neither the invitation nor the limit.
	for range openPerMinute {
		join(forever, "a b", 422)
	}
	join(forever, "shop1", 204)
	join(forever, "shop2", 204)
	join(once, "shop3", 204)
	join(once, "shop4", 422)
	for i := range openPerMinute - 2 {
		join(month, "more"+string(rune('a'+i)), 204)
	}
	join(forever, "late", 429)
	now = now.Add(29 * 24 * time.Hour)
	join(month, "day29", 204)
	now = now.Add(400 * 24 * time.Hour)
	join(month, "day430", 422)
	b = in()
	b.call("login", map[string]string{"name": "boss", "password": pw}, 200)
	invite("7", "one", 200) // also clears expired ones
	join(forever, "years", 204)
	stores := map[string]bool{c.TronWatchStore: true}
	for _, n := range []string{"shop1", "shop2", "shop3", "years"} {
		m, ok := c.member(r.s, n)
		if !ok || m.Access != "owner" || m.Platform || m.Open || m.Shared == (n == "shop3") || stores[m.User.Store] {
			t.Fatal(n, m)
		}
		stores[m.User.Store] = true
	}
	id, seen := "", 0
	for _, v := range b.call("overview", nil, 200)["pending"].([]any) {
		row := v.(map[string]any)
		if row["shared"] == true {
			seen++
			id = row["id"].(string)
			if row["used"] != 3.0 || row["never"] != true || row["share"].(map[string]any)["code"] != forever {
				t.Fatal(row)
			}
		} else if row["share"] != nil {
			t.Fatal("a personal code stays readable")
		}
	}
	if seen != 1 {
		t.Fatal(seen)
	}
	b.call("cancel-invite", map[string]string{"id": id, "current": pw}, 204)
	now = now.Add(time.Minute)
	join(forever, "revoked", 422)

	// Teams have a limit per store, and the administrator can remove members.
	m := in()
	m.call("login", map[string]string{"name": "shop1", "password": pw}, 200)
	m.call("setup", map[string]string{"name": "One", "currency": "EUR"}, 200)
	m.call("invite", map[string]string{"access": "owner", "current": pw, "uses": "many"}, 404)
	code := m.call("invite", map[string]string{"access": "viewer", "current": pw, "uses": "many", "valid": "never"}, 200)["code"].(string)
	join(code, "helper", 204)
	join(code, "helper2", 422) // team invitations are never shared
	for range teamSize - 1 {
		m.call("invite", map[string]string{"access": "viewer", "current": pw}, 200)
		now = now.Add(3 * time.Second)
	}
	m.call("invite", map[string]string{"access": "viewer", "current": pw}, 422)
	b.call("invite", map[string]string{"access": "owner", "current": pw}, 200)
	// A busy store holds up neither this nor the sign-ins.
	helper, _ := c.member(r.s, "helper")
	free := r.s.lock("store/" + helper.User.Store)
	b.call("remove-user", map[string]string{"name": "helper", "current": pw}, 204)
	free()
	b.call("remove-user", map[string]string{"name": "shop1", "current": pw}, 404)

	// An offer of an earlier version never hands out the reserved store.
	boss, _ := c.member(r.s, "boss")
	old := token(32)
	r.s.j.put("invite/"+hash(old), invitation{Access: "owner", Store: c.TronWatchStore, Issuer: securityKey(boss.User), Binding: identityBinding(boss.User), Expires: now.Add(time.Hour)})
	join(old, "early", 204)
	if m, _ := c.member(r.s, "early"); m.User.Store == c.TronWatchStore {
		t.Fatal("reserved store given away")
	}
}

func TestPasskeyIsTheSecondFactor(t *testing.T) {
	r, _, _ := consoleRig(t)
	c, pw := r.s.console, token(18)
	c.Users, c.TronWatchStore = nil, ""
	if err := c.createMember(r.s, "boss", pw, invitation{Access: "owner", Store: newStore(), platform: true}, "", ""); err != nil {
		t.Fatal(err)
	}
	b := &consoleBrowser{t: t, h: r.s.handler()}
	b.call("login", map[string]string{"name": "boss", "password": pw}, 200)
	b.call("setup", map[string]string{"name": "Own", "currency": "EUR"}, 200)
	b.call("wallet", map[string]string{"coin": "BTC", "public": zpub, "current": pw}, 422)
	boss, _ := c.member(r.s, "boss")
	sec := r.s.security(boss.User)
	sec.Keys = []securityKeyEntry{{ID: "one"}}
	if err := r.s.j.put(securityKey(boss.User), sec); err != nil {
		t.Fatal(err)
	}
	// The password alone must not enrol, remove or replace anything.
	for action, in := range map[string]map[string]string{
		"wallet":          {"coin": "BTC", "public": zpub},
		"begin-factor":    {},
		"passkey-add":     {},
		"passkey-remove":  {"id": "one"},
		"password":        {"new": token(18)},
		"revoke-sessions": {},
	} {
		in["current"] = pw
		if got := b.call(action, in, 422)["error"].(map[string]any)["message"]; got != "Confirm with your passkey." {
			t.Fatal(action, got)
		}
	}
	// Visitors cannot use up the places for proofs, and one session holds one.
	for i := range 128 {
		c.ceremonies[token(8)] = ceremony{Expires: r.s.now().Add(time.Duration(i+1) * time.Minute)}
	}
	b.call("passkey-proof", map[string]string{"for": "wallet"}, 200)
	b.call("passkey-proof", map[string]string{"for": "wallet"}, 200)
	if len(c.proofs) != 1 {
		t.Fatal(len(c.proofs))
	}
	// The way out for an owner without the passkey: a command on the server.
	path := "/admin/v1/users/boss/reset-passkeys"
	if st, _ := r.call("POST", path, "wrong", "", nil); st != 401 {
		t.Fatal(st)
	}
	if st, _ := r.call("POST", "/admin/v1/users/nobody/reset-passkeys", "ADMIN", "", nil); st != 404 {
		t.Fatal(st)
	}
	if st, _ := r.call("POST", path, "ADMIN", "", nil); st != 200 || len(r.s.security(boss.User).Keys) != 0 {
		t.Fatal(st)
	}
	b.call("overview", nil, 401)
	b.call("login", map[string]string{"name": "boss", "password": pw}, 200)
	b.call("begin-factor", map[string]string{"current": pw}, 200)
}

func TestSessionsAndHistoryPerUser(t *testing.T) {
	r, _, _ := consoleRig(t)
	c, pw := r.s.console, token(18)
	c.Users = nil
	now := time.Now().UTC()
	r.s.now = func() time.Time { return now }
	for name, inv := range map[string]invitation{"boss": {Access: "admin"}, "shop": {Access: "owner", Store: newStore()}} {
		if err := c.createMember(r.s, name, pw, inv, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	login := func(name string, want int) *consoleBrowser {
		t.Helper()
		now = now.Add(time.Second)
		b := &consoleBrowser{t: t, h: r.s.handler()}
		b.call("login", map[string]string{"name": name, "password": pw}, want)
		return b
	}
	first := login("shop", 200)
	var last *consoleBrowser
	for range userSessions {
		last = login("shop", 200)
	}
	if len(c.sessions) != userSessions {
		t.Fatal(len(c.sessions))
	}
	first.call("overview", nil, 401)
	last.call("overview", nil, 200)
	for len(c.sessions) < allSessions {
		c.sessions[token(8)] = consoleSession{User: operator{Name: "x"}, Expires: now.Add(time.Hour)}
	}
	login("boss", 200).call("overview", nil, 200)
	login("shop", 200).call("overview", nil, 200)
	if len(c.sessions) > allSessions {
		t.Fatal(len(c.sessions))
	}

	keep := "activity/0"
	r.s.j.put(keep, logItem{User: "boss", Action: "pause"})
	for i := range 2100 {
		r.s.j.put("activity/1"+token(8), logItem{Store: "st" + string(rune('a'+i%5))})
	}
	r.s.logAction("shop", "sta", "login", "Success")
	var e logItem
	if !r.s.j.get(keep, &e) {
		t.Fatal("a store pushed out a record of the administrator")
	}
}
