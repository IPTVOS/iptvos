package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConsoleAccess(t *testing.T) {
	r := newRig(t)
	const origin = "https://console.example.test"
	const path = "/console/api/"
	idFor := func(name string) string {
		k, _ := r.store(name)
		return strings.Split(strings.TrimPrefix(k, "ipk_"), ".")[0]
	}
	one, two := idFor("One"), idFor("Two")
	a, b, c := token(32), token(32), token(32)
	cfg := console{Origin: origin, Users: []operator{{"operator", hash(a), "admin", ""}, {"merchant", hash(b), "merchant", one}, {"other", hash(c), "merchant", two}}}
	file := filepath.Join(r.dir, "console.json")
	if cc, err := loadConsole(file); cc != nil || err != nil {
		t.Fatal("console must be opt-in")
	}
	raw, _ := json.Marshal(&cfg)
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cc, err := loadConsole(file)
	if err != nil {
		t.Fatal(err)
	}
	r.s.console = cc
	h := r.s.handler()
	var browser *http.Cookie
	request := func(action string, input any, want int) string {
		t.Helper()
		content, _ := json.Marshal(input)
		req := httptest.NewRequest("POST", origin+path+action, bytes.NewReader(content))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-11Pay", "console")
		req.Header.Set("Origin", origin)
		if browser != nil {
			req.AddCookie(browser)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: status %d, expected %d", action, w.Code, want)
		}
		if cookies := w.Result().Cookies(); len(cookies) > 0 {
			browser = cookies[0]
			if !browser.HttpOnly || !browser.Secure || browser.SameSite != http.SameSiteStrictMode || browser.Path != "/" {
				t.Fatal("unsafe cookie")
			}
		}
		return w.Body.String()
	}
	request("overview", nil, 401)
	request("login", map[string]string{"name": "operator", "code": b}, 401)
	login := func(name, code string) string {
		browser = nil
		return request("login", map[string]string{"name": name, "code": code}, 200)
	}
	if v := login("operator", a); !strings.Contains(v, two) || !strings.Contains(v, one) {
		t.Fatal("missing store")
	}
	op := browser
	request("create", nil, 404)
	request("wallet", nil, 404)
	if v := login("merchant", b); strings.Contains(v, two) || !strings.Contains(v, one) {
		t.Fatal("store scope")
	}
	merchant := browser
	request("pause", map[string]any{"store": one, "paused": true}, 404)
	invoice := map[string]string{"order": "example", "amount": "2.00", "store": two}
	request("create", invoice, 422)
	wallet := map[string]string{"coin": "BTC", "public": zpub}
	request("wallet", wallet, 422)
	wallet["public"] = ext("043587cf", 2)
	request("wallet", wallet, 204)
	wallet["public"] = ext("043587cf", 3)
	request("wallet", wallet, 422)
	var v paymentView
	if json.Unmarshal([]byte(request("create", invoice, 200)), &v) != nil || v.ID == "" || v.Currency != "EUR" {
		t.Fatal("no invoice")
	}
	f := map[string]string{"id": v.ID}
	if !strings.Contains(request("create", invoice, 200), v.ID) {
		t.Fatal("duplicate invoice")
	}
	invoice["amount"] = "3.00"
	request("create", invoice, 409)
	request("invoice", f, 200)
	if v := request("overview", nil, 200); strings.Contains(v, "tpub") || strings.Contains(v, "ipw_") || !strings.Contains(v, "example") {
		t.Fatal("unsafe overview")
	}
	if v := login("other", c); strings.Contains(v, "example") {
		t.Fatal("cross-store row")
	}
	request("invoice", f, 404)
	browser = op
	request("pause", map[string]any{"store": one, "paused": true}, 204)
	browser = merchant
	invoice["order"] = "different"
	request("create", invoice, 402)
	request("invoice", f, 200)
	req := httptest.NewRequest("POST", origin+path+"overview", nil)
	req.AddCookie(merchant)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal("unexpected origin accepted")
	}
	request("logout", nil, 204)
	browser = merchant
	request("overview", nil, 401)
	browser = op
	now := time.Now().Add(10 * time.Hour)
	r.s.now = func() time.Time { return now }
	request("overview", nil, 401)
}

func TestHistoricalInvoiceMetadata(t *testing.T) {
	r := newRig(t)
	st := payStore{ID: "history", Bitcart: "online"}
	rec := payRecord{Store: st.ID, Order: "previous", Final: true, Seen: "paid 12.00"}
	if err := r.s.j.put("store/history", st); err != nil {
		t.Fatal(err)
	}
	if err := r.s.j.put("pay/inv", rec); err != nil {
		t.Fatal(err)
	}
	row := map[string]any{"id": "inv", "price": "12.00", "currency": "USD", "created": "2026-01-10T12:30:45.000Z", "store_id": "another"}
	r.f.invoices["inv"] = row
	r.s.addDisplayFields(t.Context(), "pay/inv", st.ID)
	var got payRecord
	if !r.s.j.get("pay/inv", &got) || got != rec {
		t.Fatal("wrong store accepted")
	}
	r.f.mu.Lock()
	row["store_id"] = st.Bitcart
	r.f.mu.Unlock()
	r.s.addDisplayFields(t.Context(), "pay/inv", st.ID)
	rec.Amount = "12.00"
	rec.Currency = "USD"
	rec.Created = time.Date(2026, 1, 10, 12, 30, 45, 0, time.UTC).Unix()
	if !r.s.j.get("pay/inv", &got) || got != rec || len(r.s.j.list("out/")) != 0 {
		t.Fatal("historical invoice mismatch")
	}
}
