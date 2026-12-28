package main

import (
	"bytes"
	"encoding/json"
	"github.com/pquerna/otp/totp"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type consoleBrowser struct {
	view   string
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
	store  string
	actor  string
}

func (b *consoleBrowser) call(action string, body any, want int) map[string]any {
	b.t.Helper()
	raw, _ := json.Marshal(body)
	const origin = "https://console.example.test"
	r := httptest.NewRequest("POST", origin+"/console/api/"+action, bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", origin)
	r.Header.Set("X-11Pay", "console")
	if b.actor != "" {
		r.Header.Set("X-11Pay-Actor", b.actor)
	}
	if b.store != "" {
		r.Header.Set("X-11Pay-Store", b.store)
	}
	if b.view != "" {
		r.Header.Set("X-11Pay-View", b.view)
	}
	if b.cookie != nil {
		r.AddCookie(b.cookie)
	}
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	if w.Code != want {
		b.t.Fatalf("%s returned %d, wanted %d", action, w.Code, want)
	}
	if cookies := w.Result().Cookies(); len(cookies) > 0 {
		b.cookie = cookies[0]
	}
	var out map[string]any
	if w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			b.t.Fatal(err)
		}
	} else {
		_ = json.Unmarshal(w.Body.Bytes(), &out)
	}
	return out
}
func consoleRig(t *testing.T) (*rig, *consoleBrowser, string) {
	r := newRig(t)
	code := token(32)
	r.s.console = &console{Network: "mainnet", AllowSetup: true, Origin: "https://console.example.test", Users: []operator{{"owner", hash(code), "merchant", "st1111111111111111"}}, sessions: map[string]consoleSession{}}
	return r, &consoleBrowser{t: t, h: r.s.handler()}, code
}
func TestPasswordAndAuthenticator(t *testing.T) {
	r, b, code := consoleRig(t)
	now := time.Now().UTC().Truncate(30 * time.Second)
	r.s.now = func() time.Time { return now }
	login := map[string]string{"name": "owner", "code": code}
	b.call("login", login, 200)
	other := *b
	b.call("login", login, 200)
	pw := token(19)
	b.call("password", map[string]string{"current": code, "new": pw}, 204)
	other.call("overview", nil, 401)
	other.call("login", login, 401)
	b.call("login", map[string]string{"name": "owner", "password": pw}, 200)
	start := b.call("begin-factor", map[string]string{"current": pw}, 200)
	secret := start["secret"].(string)
	otp := func() string {
		v, err := totp.GenerateCode(secret, now)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	b.call("confirm-factor", map[string]string{"otp": "bad"}, 422)
	ok := b.call("confirm-factor", map[string]string{"otp": otp()}, 200)
	recovery := ok["recovery"].([]any)[0].(string)
	if len(recovery) != 16 {
		t.Fatal("incorrect recovery length")
	}
	for _, k := range r.s.j.list("security/") {
		var raw json.RawMessage
		r.s.j.get(k, &raw)
		for _, field := range []string{pw, secret, recovery} {
			if strings.Contains(string(raw), field) {
				t.Fatal("plaintext security field")
			}
		}
	}
	b.call("logout", nil, 204)
	login = map[string]string{"name": "owner", "password": pw}
	b.call("login", login, 401)
	login["otp"] = otp()
	b.call("login", login, 401)
	now = now.Add(time.Minute)
	login["otp"] = otp()
	b.call("login", login, 200)
	other.call("login", login, 401)
	login["otp"] = recovery
	other.call("login", login, 200)
	other.call("login", login, 401)
	now = now.Add(time.Minute)
	b.call("disable-factor", map[string]string{"current": pw, "otp": otp()}, 204)
	other.call("overview", nil, 401)
	b.call("login", map[string]string{"name": "owner", "password": pw}, 200)
}

func TestWorkspaceIsolation(t *testing.T) {
	r, b, code := consoleRig(t)
	c := r.s.console
	c.MaxStores = 2
	login := map[string]string{"name": "owner", "code": code}
	b.call("login", login, 200)
	b.call("setup", map[string]string{"name": "Main", "currency": "EUR"}, 200)
	second := map[string]string{"name": "Extra", "currency": "USD"}
	id := b.call("add-store", second, 200)["id"].(string)
	b.call("add-store", second, 422)
	b.store = id
	b.call("product", map[string]string{"name": "Demo", "amount": "12.99"}, 204)
	if len(b.call("overview", nil, 200)["products"].([]any)) != 1 {
		t.Fatal("missing product")
	}
	pw := token(19)
	b.call("password", map[string]string{"current": code, "new": pw}, 204)
	b.store = ""
	if p, _ := b.call("overview", nil, 200)["products"].([]any); len(p) != 0 {
		t.Fatal("cross-store catalog")
	}
	b.call("login", login, 401)
	b.call("login", map[string]string{"name": "owner", "password": pw}, 200)
	other := token(32)
	c.Users = append(c.Users, operator{"other", hash(other), "merchant", "st2222222222222222"})
	b.call("login", map[string]string{"name": "other", "code": other}, 200)
	b.store = id
	b.call("overview", nil, 404)
	b.call("product", map[string]string{"name": "No", "amount": "10"}, 404)
	b.store = ""
	c.Users[0].Store = "st3333333333333333"
	b.call("login", login, 401)
	b.call("login", map[string]string{"name": "owner", "password": pw}, 401)
}
