package main

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestCallbackPath(t *testing.T) {
	const site = "https://app.example.test"
	for _, path := range []string{"", "/", "//cb", "/a/../cb", "/%2e/cb", "/cb?", "/cb#x", "/cb\\test", ".other.test/cb", ":8443/cb", "@other.test/cb"} {
		if validCallback(site, site+path) {
			t.Errorf("accepted %s", path)
		}
	}
	if !validCallback(site, site+"/oauth/return.php") {
		t.Fatal("valid callback")
	}
}

func TestOAuthConsent(t *testing.T) {
	r, b, pw := invitedOwner(t)
	c := r.s.console
	store := c.Users[0].Store
	ops := &consoleBrowser{t: t, h: b.h}
	initial, pass := token(32), token(20)
	c.Users = append(c.Users, operator{"ops", hash(initial), "admin", ""})
	ops.call("login", map[string]string{"name": "ops", "code": initial}, 200)
	ops.call("password", map[string]string{"current": initial, "new": pass}, 204)
	const site = "https://app.example.test"
	const cb = site + "/callback"
	start := func(raw string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		b.h.ServeHTTP(w, httptest.NewRequest("GET", c.Origin+"/console/authorize?"+raw, nil))
		loc := w.Header().Get("Location")
		if w.Code != want || (want != 303 && loc != "") || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("authorization status %d", w.Code)
		}
		return loc
	}
	start("", 404)
	c.Applications, c.MerchantAPI = true, true
	reg := map[string]string{"name": "Example", "site": site, "scope": "invoice", "current": pass, "redirect": "https://other.example.test/cb"}
	ops.call("register-app", reg, 422)
	reg["redirect"] = cb
	app := ops.call("register-app", reg, 200)
	id, secret := app["id"].(string), app["credential"].(string)
	verifier := token(40)
	state := token(24)
	q := url.Values{"client_id": {id}, "redirect_uri": {cb}, "response_type": {"code"}, "scope": {"read"}, "state": {state}, "code_challenge": {pkceChallenge(verifier)}, "code_challenge_method": {"S256"}}
	raw := q.Encode()
	if start(raw, 303) != "/console/#authorize="+raw {
		t.Fatal("unexpected redirect")
	}
	for k, v := range map[string]string{"client_id": "other", "redirect_uri": cb + "/", "state": "short", "scope": "admin", "response_type": "token", "code_challenge_method": "plain", "code_challenge": token(31)} {
		orig := q.Get(k)
		q.Set(k, v)
		start(q.Encode(), 400)
		q.Set(k, orig)
	}
	start(raw+"&scope=invoice", 400)
	start(raw+"&extra=1", 400)
	grant := map[string]any{"id": id, "scope": "read", "store": store, "days": 1, "current": pw}
	b.call("approve-app", grant, 422)
	grant["request"] = raw
	ops.call("approve-app", grant, 404)
	grant["scope"] = "invoice"
	b.call("approve-app", grant, 422)
	grant["scope"] = "read"
	decision := func(action string) string {
		t.Helper()
		out := b.call(action, grant, 200)
		link, err := url.Parse(out["redirect"].(string))
		if err != nil || len(out) != 1 || !strings.HasPrefix(link.String(), cb+"?") || link.Query().Get("state") != state || link.Query().Get("iss") != c.Origin || len(link.Query()) != 3 {
			t.Fatal("callback binding")
		}
		if action == "deny-app" && link.Query().Get("error") != "access_denied" {
			t.Fatal("denial")
		}
		return link.Query().Get("code")
	}
	if decision("deny-app") != "" {
		t.Fatal("denial granted access")
	}
	code := decision("approve-app")
	if status, _ := r.call("POST", "/v1/applications/exchange", secret, "", map[string]string{"code": code}); status != 401 {
		t.Fatal("manual exchange")
	}
	post := func(path, credential, body string, want int) map[string]any {
		t.Helper()
		req := httptest.NewRequest("POST", "/v1/oauth/"+path, strings.NewReader(body))
		req.SetBasicAuth(id, credential)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		b.h.ServeHTTP(w, req)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected %s status %d", path, w.Code)
		}
		var data map[string]any
		if path == "token" && (json.Unmarshal(w.Body.Bytes(), &data) != nil || want != 200 && (data["error"] == nil || len(data) != 1)) {
			t.Fatal("invalid token response")
		}
		return data
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {cb}, "code_verifier": {verifier}}
	post("token", token(24), form.Encode(), 401)
	post("token", secret, form.Encode()+"&code=test", 400)
	for k, v := range map[string]string{"redirect_uri": cb + "/", "code_verifier": token(32), "grant_type": "password", "code": code + "x"} {
		orig := form.Get(k)
		form.Set(k, v)
		post("token", secret, form.Encode(), 400)
		form.Set(k, orig)
	}
	redeem := func() string {
		t.Helper()
		data := post("token", secret, form.Encode(), 200)
		if data["store"] != store || data["token_type"] != "Bearer" || data["scope"] != "read" || data["expires_in"].(float64) < 86390 || len(data) != 5 {
			t.Fatal("grant response")
		}
		key := data["access_token"].(string)
		if status, _ := r.call("GET", "/v1/store", key, "", nil); status != 200 {
			t.Fatal("store")
		}
		if status, _ := r.call("POST", "/v1/payments", key, "sample", order("read")); status != 401 {
			t.Fatal("read scope")
		}
		return key
	}
	key := redeem()
	post("token", secret, form.Encode(), 400)
	if status, _ := r.call("GET", "/v1/store", key, "", nil); status != 401 {
		t.Fatal("replay")
	}
	form.Set("code", decision("approve-app"))
	key = redeem()
	revoke := url.Values{"token": {key}, "token_type_hint": {"access_token"}}.Encode()
	post("revoke", secret, revoke+"&token_type_hint=access_token", 400)
	post("revoke", secret, revoke, 200)
	if status, _ := r.call("GET", "/v1/store", key, "", nil); status != 401 {
		t.Fatal("revoke")
	}
	post("revoke", secret, url.Values{"token": {key}}.Encode(), 200)
	form.Set("code", decision("approve-app"))
	now := r.s.now().Add(2 * time.Minute)
	r.s.now = func() time.Time { return now }
	post("token", secret, form.Encode(), 400)
}
