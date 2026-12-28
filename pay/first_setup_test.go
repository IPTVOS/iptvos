package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	owner := first("boss", pw, code, 200)["owner"].(string)
	first("second", pw, code, 422)
	if o := visitor().call("access-options", nil, 200); o["setup"] != false {
		t.Fatal(o)
	}
	view := b.call("login", map[string]string{"name": "boss", "password": pw}, 200)
	if view["access"] != "admin" {
		t.Fatal(view["access"])
	}
	b.call("wallet", map[string]string{"coin": "BTC", "public": zpub}, 404)
	// A second invitation from before the first owner joined leads nowhere.
	link := b.call("invite", map[string]string{"access": "owner", "current": pw}, 200)["link"].(string)
	_, spare, _ := strings.Cut(link, "#join=")
	m := visitor()
	m.call("accept", map[string]string{"token": owner, "name": "boss", "password": pw}, 422)
	m.call("accept", map[string]string{"token": owner, "name": "seller", "password": pw}, 204)
	m.call("accept", map[string]string{"token": spare, "name": "intruder", "password": pw}, 404)
	m.call("login", map[string]string{"name": "seller", "password": pw}, 200)
	m.call("setup", map[string]string{"name": "Example", "currency": "EUR"}, 200)
	var st payStore
	if !r.s.j.get("store/"+c.TronWatchStore, &st) {
		t.Fatal("the first owner did not get the store of the monitors")
	}
	if id := c.ownerStore(r.s); id == c.TronWatchStore {
		t.Fatal("second owner in the same store")
	}
	raw, _ := json.Marshal(m.call("overview", nil, 200))
	if strings.Contains(string(raw), c.Setup) {
		t.Fatal("setup digest shown")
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
