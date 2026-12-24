package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func commerceRig(t *testing.T) (*rig, *consoleBrowser) {
	t.Helper()
	r, b, code := consoleRig(t)
	b.call("login", map[string]string{"name": "owner", "code": code}, 200)
	b.call("setup", map[string]string{"name": "Sample", "currency": "EUR"}, 200)
	b.call("wallet", map[string]string{"coin": "BTC", "public": zpub}, 204)
	return r, b
}

func TestCatalogDiscount(t *testing.T) {
	r, b := commerceRig(t)
	b.call("product", catalogItem{Name: "Example", Amount: "10.05"}, 204)
	var st payStore
	if !r.s.j.get("store/"+r.s.console.Users[0].Store, &st) {
		t.Fatal("missing store")
	}
	id := st.Products[0].ID
	discount := promotion{Code: "SAMPLE", Product: id, Percent: 10, Ends: r.s.now().UTC().Format(time.DateOnly)}
	b.call("discount", discount, 204)
	in := map[string]string{"product": id, "discount": discount.Code, "amount": "9.04", "order": "Ord1"}
	b.call("create", in, 422)
	in["amount"] = "9.05"
	view := b.call("create", in, 200)
	if view["amount"] != "9.05" || view["product"].(map[string]any)["Code"] != "SAMPLE" {
		t.Fatal("wrong quote")
	}
	if b.call("create", in, 200)["id"] != view["id"] {
		t.Fatal("duplicate sale")
	}
	b.call("discount", discount, 409)
	refreshDiscount := func() {
		var latest payStore
		r.s.j.get("store/"+st.ID, &latest)
		discount = latest.Discounts[0]
	}
	refreshDiscount()
	discount.Disabled = true
	b.call("discount", discount, 204)
	b.call("discount", discount, 409)
	refreshDiscount()
	if b.call("create", in, 200)["id"] != view["id"] {
		t.Fatal("replay of discounted order failed")
	}
	in["order"] = "Ord2"
	b.call("create", in, 422)
	discount.Disabled = false
	discount.Ends = "2000-01-01"
	b.call("discount", discount, 204)
	b.call("create", in, 422)
	discount.Percent = 100
	b.call("discount", discount, 422)
	discount.Percent = 10
	discount.Product = "foreign"
	b.call("discount", discount, 404)
	b.call("product", catalogItem{ID: id, Revision: st.Products[0].Revision, Name: "Changed", Amount: "1", Archived: true}, 204)
	b.call("create", in, 404)
	details := b.call("invoice", map[string]any{"id": view["id"]}, 200)
	if details["product"].(map[string]any)["Name"] != "Example" {
		t.Fatal("historical sale changed")
	}
}

func TestInvoiceReview(t *testing.T) {
	r, b := commerceRig(t)
	sale := b.call("create", map[string]string{"order": "a", "amount": "10.00"}, 200)
	id := sale["id"].(string)
	lookup := map[string]string{"id": id}
	change := func(key string, value any) { r.f.mu.Lock(); defer r.f.mu.Unlock(); r.f.invoices[id][key] = value }
	change("exception_status", "paid_partial")
	change("payment_id", "pay1")
	change("payments", []any{map[string]any{"id": "pay1", "currency": "btc", "confirmations": 1, "required_confirmations": 3, "address": "internal detail"}})
	change("tx_hashes", []string{strings.Repeat("c", 64), "internal detail"})
	r.f.set(id, "pending", "3.00")
	v := b.call("invoice", lookup, 200)
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), "internal detail") || v["coin"] != "BTC" || v["exception"] != "paid_partial" || v["required"] != float64(3) {
		t.Fatal("unexpected metadata")
	}
	r.f.set(id, "refunded", "10.00")
	if err := r.s.refresh(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	v = b.call("invoice", lookup, 200)
	if v["status"] != "failed" || v["refunded"] != true {
		t.Fatal("refunded invoice can fulfill")
	}
	row := b.call("overview", nil, 200)["invoices"].([]any)[0].(map[string]any)
	if row["Refunded"] != true || row["Status"] != "failed" || row["Receipt"] == nil {
		t.Fatal("unexpected overview")
	}
	b.call("refund", map[string]string{"invoice": id, "amount": "1", "coin": "BTC"}, 404)
	change("tx_hashes", []string{})
	b.call("invoice", lookup, 200)
	if b.call("overview", nil, 200)["invoices"].([]any)[0].(map[string]any)["Receipt"] != nil {
		t.Fatal("stale receipt")
	}
	for _, key := range []string{"store_id", "currency", "price", "order_id"} {
		r.f.mu.Lock()
		old := r.f.invoices[id][key]
		r.f.mu.Unlock()
		change(key, "wrong")
		b.call("invoice", lookup, 502)
		if err := r.s.refresh(t.Context(), id); err == nil {
			t.Fatal("mismatched payment accepted")
		}
		change(key, old)
	}
}

func TestStoreFinance(t *testing.T) {
	r, b := commerceRig(t)
	rates := b.call("rates", nil, 200)["rates"].(map[string]any)
	if len(rates) != 2 || rates["BTC_EUR"] != "100.50" {
		t.Fatal("invalid rate")
	}
	balance := b.call("balances", nil, 200)["balances"].([]any)[0].(map[string]any)
	if balance["Confirmed"] != "0.01" || balance["Available"] != true || balance["internal"] != nil {
		t.Fatal("incorrect balance")
	}
	b.store = "unowned"
	b.call("balances", nil, 404)
	b.call("rates", nil, 404)
	b.store = ""
	b.call("smtp-check", nil, 422)
	b.call("settings", map[string]any{"name": "Demo", "expiration": 30, "confirmations": 0}, 422)
	b.call("settings", map[string]any{"name": "Demo", "expiration": 30, "confirmations": 3, "hideFee": true}, 204)
	r.f.mu.Lock()
	cfg := r.f.stores["bs1"]["checkout_settings"].(map[string]any)
	r.f.mu.Unlock()
	if cfg["transaction_speed"] != float64(3) || cfg["show_recommended_fee"] != false || cfg["allow_anonymous_invoice_creation"] != false {
		t.Fatal("checkout policy")
	}
	if err := r.s.change(r.s.console.Users[0].Store, func(st *payStore) error { st.Settings.MailHost = "smtp.example.test"; return nil }); err != nil {
		t.Fatal(err)
	}
	b.call("smtp-check", nil, 422)
	r.s.console.SMTPHosts = []string{"smtp.example.test"}
	b.call("smtp-check", nil, 204)
	r.f.mu.Lock()
	r.f.down = true
	r.f.mu.Unlock()
	b.call("rates", nil, 502)
	if b.call("balances", nil, 200)["balances"].([]any)[0].(map[string]any)["Available"] != false {
		t.Fatal("offline should not display zero")
	}
}

func TestStaleConsoleTab(t *testing.T) {
	_, b := commerceRig(t)
	b.actor = "different"
	b.call("create", map[string]string{"order": "wrong", "amount": "1.00"}, 409)
	b.call("logout", nil, 409)
	b.actor = "owner"
	b.call("overview", nil, 200)
	b.call("logout", nil, 204)
}
