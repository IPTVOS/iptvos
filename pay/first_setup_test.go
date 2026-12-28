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
	link := b.call("invite", map[string]string{"access": "owner", "current": pw}, 200)["link"].(string)
	_, invite, _ := strings.Cut(link, "#join=")
	m := visitor()
	m.call("accept", map[string]string{"token": invite, "name": "seller", "password": pw}, 204)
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
