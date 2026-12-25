package main

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestApplicationConsent(t *testing.T) {
	r, b, pw := invitedOwner(t)
	c := r.s.console
	store := c.Users[0].Store
	admin := &consoleBrowser{t: t, h: b.h}
	code, pass := token(32), token(21)
	c.Users = append(c.Users, operator{"ops", hash(code), "admin", ""})
	admin.call("login", map[string]string{"name": "ops", "code": code}, 200)
	admin.call("password", map[string]string{"current": code, "new": pass}, 204)
	reg := map[string]string{"name": "Example", "site": "https://app.example.test", "scope": "invoice", "current": pass}
	admin.call("register-app", reg, 404)
	c.Applications = true
	c.MerchantAPI = true
	b.call("register-app", reg, 404)
	reg["site"] = "https://app.example.test/path"
	admin.call("register-app", reg, 422)
	reg["site"] = "https://app.example.test"
	first := admin.call("register-app", reg, 200)["credential"].(string)
	reg["name"], reg["site"], reg["scope"] = "Second", "https://second.example.test", "read"
	second := admin.call("register-app", reg, 200)["credential"].(string)
	client := func(s string) string { a, _, _ := strings.Cut(strings.TrimPrefix(s, "ipa_"), "."); return a }
	grant := map[string]any{"store": store, "id": client(second), "days": 2, "current": pw, "scope": "invoice"}
	admin.call("approve-app", grant, 404)
	b.call("approve-app", grant, 422)
	grant["id"], grant["scope"] = client(first), "panel"
	b.call("approve-app", grant, 422)
	grant["scope"] = "invoice"
	grant["store"] = "other"
	b.call("approve-app", grant, 422)
	grant["store"] = store
	approval := b.call("approve-app", grant, 200)["code"].(string)
	b.call("approve-app", grant, 422)
	redeem := func(k, s string) (int, map[string]any) {
		return r.call("POST", "/v1/applications/exchange", k, "", map[string]string{"code": s})
	}
	if status, _ := redeem(second, approval); status != 401 {
		t.Fatal("wrong client")
	}
	var group sync.WaitGroup
	responses := make(chan string, 6)
	for range cap(responses) {
		group.Go(func() {
			status, result := redeem(first, approval)
			if status == 200 {
				responses <- result["key"].(string)
			} else if status != 401 {
				t.Errorf("unexpected status %d", status)
			}
		})
	}
	group.Wait()
	if len(responses) != 1 {
		t.Fatalf("key issued %d times", len(responses))
	}
	key := <-responses
	var legacy struct{ Integrations []struct{ Digest string } }
	if !r.s.j.get("store/"+store, &legacy) || len(legacy.Integrations) != 1 || legacy.Integrations[0].Digest != "" {
		t.Fatal("application credential available to legacy reader")
	}
	if status, _ := r.call("GET", "/v1/store", key, "", nil); status != 200 {
		t.Fatal("store access")
	}
	for _, op := range []struct{ method, path string }{{"PUT", "/v1/wallets"}, {"POST", "/v1/webhooks"}, {"DELETE", "/v1/webhooks/sample"}} {
		if status, _ := r.call(op.method, op.path, key, "", nil); status != 401 {
			t.Fatal("unexpected permission")
		}
	}
	if status, _ := r.call("POST", "/v1/payments", key, "console/App", order("app")); status != 200 {
		t.Fatal("invoice")
	}
	b.call("create", map[string]string{"order": "App", "amount": "1.00"}, 200)
	view := b.call("overview", nil, 200)
	data, _ := json.Marshal(view)
	for _, value := range []string{approval, first, second, key, hash(first), hash(approval), hash(key)} {
		if strings.Contains(string(data), value) {
			t.Fatal("credential leak")
		}
	}
	id := view["connections"].([]any)[0].(map[string]any)["id"]
	b.call("remove-integration", map[string]any{"id": id, "current": pw}, 204)
	if status, _ := r.call("GET", "/v1/store", key, "", nil); status != 401 {
		t.Fatal("revocation")
	}
	grant["scope"] = "read"
	v := b.call("approve-app", grant, 200)
	now := r.s.now().Add(11 * time.Minute)
	r.s.now = func() time.Time { return now }
	if status, _ := redeem(first, v["code"].(string)); status != 401 {
		t.Fatal("expired code")
	}
	next := b.call("approve-app", grant, 200)
	status, result := redeem(first, next["code"].(string))
	if status != 200 {
		t.Fatal("new code")
	}
	key = result["key"].(string)
	if status, _ := r.call("POST", "/v1/payments", key, "denied", order("denied")); status != 401 {
		t.Fatal("read grant")
	}
	admin.call("suspend-user", map[string]string{"name": "owner", "current": pass}, 204)
	if status, _ := r.call("GET", "/v1/store", key, "", nil); status != 401 {
		t.Fatal("suspended")
	}
	admin.call("resume-user", map[string]string{"name": "owner", "current": pass}, 204)
	if status, _ := r.call("GET", "/v1/store", key, "", nil); status != 200 {
		t.Fatal("resumed")
	}
	admin.call("delete-app", map[string]string{"id": client(first), "current": pass}, 204)
	if status, _ := r.call("GET", "/v1/store", key, "", nil); status != 401 {
		t.Fatal("client removal")
	}
}
