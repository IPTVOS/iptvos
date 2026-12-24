package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestScopedIntegrations(t *testing.T) {
	r, b, pw := invitedOwner(t)
	grant := map[string]any{"name": "Reports", "scope": "read", "days": 1, "current": pw}
	b.call("integration", grant, 404)
	r.s.console.MerchantAPI = true
	reader := b.call("integration", grant, 200)["key"].(string)
	grant["name"], grant["scope"] = "Point of sale", "invoice"
	sales := b.call("integration", grant, 200)["key"].(string)
	bad := func(key, method, path string) {
		t.Helper()
		if code, _ := r.call(method, path, key, "example", nil); code != 401 {
			t.Fatal("unexpected access", method, path, code)
		}
	}
	bad(reader, "POST", "/v1/payments")
	bad(sales, "POST", "/v1/webhooks")
	bad(sales, "PUT", "/v1/wallets")
	bad(reader, "DELETE", "/v1/webhooks/fixture")
	code, store := r.call("GET", "/v1/store", reader, "", nil)
	if code != 200 || store["wallets"].([]any)[0].(map[string]any)["key"] != "" {
		t.Fatal("store fields")
	}
	code, inv := r.call("POST", "/v1/payments", sales, "example", map[string]string{"amount": "3.20", "order_id": "Example", "currency": "EUR"})
	if code != 200 {
		t.Fatal(code)
	}
	if status, _ := r.call("GET", "/v1/payments/"+inv["id"].(string), reader, "", nil); status != 200 {
		t.Fatal("read")
	}
	view := b.call("overview", nil, 200)
	data, _ := json.Marshal(view)
	if strings.Contains(string(data), reader) || strings.Contains(string(data), hash(reader)) {
		t.Fatal("credential in overview")
	}
	id := view["integrations"].([]any)[0].(map[string]any)["id"].(string)
	b.call("remove-integration", map[string]string{"id": id, "current": pw}, 204)
	bad(reader, "GET", "/v1/store")
	if code, _ := r.call("GET", "/v1/store", sales, "", nil); code != 200 {
		t.Fatal("independent access")
	}
	now := r.s.now().Add(25 * time.Hour)
	r.s.now = func() time.Time { return now }
	bad(sales, "GET", "/v1/store")
}
