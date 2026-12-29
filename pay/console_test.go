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
	request("display", map[string]string{"locale": "de-DE", "clock": "24", "zone": "other"}, 422)
	request("display", map[string]string{"locale": "de-DE", "clock": "24", "zone": "UTC"}, 200)
	if v := request("overview", nil, 200); !strings.Contains(v, `"locale":"de-DE"`) {
		t.Fatal("saved format missing")
	}
	request("pause", map[string]any{"store": one, "paused": true}, 404)
	invoice := map[string]string{"order": "example", "amount": "2.00", "store": two}
	request("create", invoice, 422)
	delete(invoice, "store")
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
	if v := request("overview", nil, 200); !strings.Contains(v, "tpub") || strings.Contains(v, "ipw_") || !strings.Contains(v, "example") {
		t.Fatal("unsafe overview")
	}
	if v := login("other", c); strings.Contains(v, "tpub") || strings.Contains(v, "example") || strings.Contains(v, `"locale":"de-DE"`) {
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

func TestMainnetSetup(t *testing.T) {
	r := newRig(t)
	const origin = "https://main.example.test"
	const assigned = "st1122334455667788"
	code := token(32)
	admin := token(32)
	c := console{Origin: origin, AllowSetup: true, Users: []operator{{"owner", hash(code), "merchant", assigned}, {"admin", hash(admin), "admin", ""}}}
	cfg := config{Coins: map[string]bool{"btc": true, "ltc": true}, CheckoutURL: "https://checkout.example.test"}
	write := func(path string) {
		raw, _ := json.Marshal(&c)
		if err := os.WriteFile(filepath.Join(r.dir, path), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("console-mainnet.json")
	if _, err := configuredConsole(r.dir, true, cfg); err == nil {
		t.Fatal("missing mainnet opt-in")
	}
	c.Network = "mainnet"
	write("console-mainnet.json")
	write("console.json")
	if _, err := configuredConsole(r.dir, false, cfg); err == nil {
		t.Fatal("testnet accepted live accounts")
	}
	r.s.cfg.Coins, r.s.cfg.PrivateHooks, r.s.cfg.CheckoutURL = cfg.Coins, cfg.PrivateHooks, cfg.CheckoutURL
	cc, err := configuredConsole(r.dir, true, cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.s.console = cc
	h := r.s.handler()
	page := httptest.NewRecorder()
	h.ServeHTTP(page, httptest.NewRequest("GET", origin+"/console/", nil))
	for _, name := range []string{"geist.woff2", "geist-mono.woff2"} {
		font := httptest.NewRecorder()
		h.ServeHTTP(font, httptest.NewRequest("GET", origin+"/console/fonts/"+name, nil))
		if font.Code != 200 || font.Header().Get("Content-Type") != "font/woff2" || !strings.HasPrefix(font.Body.String(), "wOF2") || !strings.Contains(font.Header().Get("Cache-Control"), "max-age") {
			t.Fatal("console font", name, font.Code)
		}
	}
	if !strings.Contains(page.Header().Get("Content-Security-Policy"), "font-src 'self'") {
		t.Fatal("the policy blocks the console fonts")
	}
	if !strings.Contains(page.Body.String(), `data-mainnet="true"`) || strings.Contains(page.Body.String(), "Testnet") {
		t.Fatal("wrong network")
	}
	var browser *http.Cookie
	request := func(action string, input any, want int) string {
		t.Helper()
		raw, _ := json.Marshal(input)
		req := httptest.NewRequest("POST", origin+"/console/api/"+action, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-11Pay", "console")
		req.Header.Set("Origin", origin)
		if browser != nil {
			req.AddCookie(browser)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: got %d want %d", action, w.Code, want)
		}
		if cookies := w.Result().Cookies(); len(cookies) > 0 {
			browser = cookies[0]
		}
		return w.Body.String()
	}
	setup := map[string]string{"name": "Shop", "currency": "EUR"}
	request("login", map[string]string{"name": "admin", "code": admin}, 200)
	request("setup", setup, 404)
	v := request("login", map[string]string{"name": "owner", "code": code}, 200)
	if !strings.Contains(v, `"setup":true`) {
		t.Fatal("missing setup")
	}
	request("setup", map[string]string{"name": "Shop", "currency": "BTC"}, 422)
	request("setup", map[string]string{"name": "Shop", "currency": "USD", "store": "other"}, 422)
	v = request("setup", setup, 200)
	if strings.Contains(v, "ipk_") || strings.Contains(v, "ipw_") || !strings.Contains(v, assigned) || !strings.Contains(v, `"setup":false`) {
		t.Fatal("unexpected store")
	}
	request("setup", setup, 409)
	for _, badKey := range []string{ext("043587cf", 2), ext("019da462", 2), ext("0488ade4", 0), "invalid"} {
		request("wallet", map[string]string{"coin": "BTC", "public": badKey}, 422)
	}
	request("wallet", map[string]string{"coin": "BTC", "public": zpub}, 204)
	request("wallet", map[string]string{"coin": "BTC", "public": ext("0488b21e", 3)}, 422)
	request("wallet", map[string]string{"coin": "LTC", "public": ext("043587cf", 2)}, 422)
	request("wallet", map[string]string{"coin": "LTC", "public": ext("019da462", 2)}, 204)
	v = request("create", map[string]string{"order": "demo-1", "amount": "3.00"}, 200)
	if !strings.Contains(v, cfg.CheckoutURL+"/i/") {
		t.Fatal("missing checkout link")
	}
}

func TestActivityBeyondPage(t *testing.T) {
	now := time.Date(2026, time.December, 26, 0, 3, 0, 0, time.UTC)
	rows := make([]consoleRow, 620)
	for i := range rows {
		rows[i] = consoleRow{Created: now.Unix() - int64(i%10), Status: "paid"}
	}
	rows = append(rows, consoleRow{Status: "confirming", Created: now.Add(-time.Hour).Unix()}, consoleRow{Status: "pending", Created: now.Add(-9 * 24 * time.Hour).Unix()}, consoleRow{})
	a := summarizeInvoices(rows, now, "")
	if a.Waiting != 2 || a.Paid != 620 || a.MissingDate != 1 || len(a.Minutes) != 3 || a.Minutes[now.Unix()/60] != 62 {
		t.Fatal("incomplete activity")
	}
}

func TestReceivedSums(t *testing.T) {
	now := time.Date(2026, time.December, 26, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) int64 { return now.Add(-d).Unix() }
	rows := []consoleRow{
		{Created: at(time.Minute), Status: "paid", Amount: "12.50", Currency: "EUR", Coin: "USDT"},
		{Created: at(time.Minute), Status: "paid", Amount: "0.1", Currency: "EUR", Coin: "USDT"},
		{Created: at(time.Hour), Status: "paid", Amount: "7", Currency: "EUR"},
		{Created: at(time.Hour), Status: "pending", Amount: "99.00", Currency: "EUR", Coin: "BTC"},
		{Created: at(time.Hour), Status: "paid", Amount: "99.00", Currency: "USD", Coin: "BTC"},
		{Created: at(30*24*time.Hour + time.Hour), Status: "paid", Amount: "5.00", Currency: "EUR", Coin: "BTC"},
		{Created: at(40 * 24 * time.Hour), Status: "paid", Amount: "5.00", Currency: "EUR", Coin: "BTC"},
		{Created: at(-time.Hour), Status: "paid", Amount: "5.00", Currency: "EUR", Coin: "BTC"},
	}
	a := summarizeInvoices(rows, now, "EUR")
	month := at(30*24*time.Hour + time.Hour)
	if len(a.Received) != 3 || a.Received["USDT"][at(time.Minute)/60] != (coinTotal{2, 1260}) || a.Received["Other"][at(time.Hour)/60] != (coinTotal{1, 700}) || len(a.Received["BTC"]) != 1 || a.Received["BTC"][month/60] != (coinTotal{1, 500}) {
		t.Fatal(a.Received)
	}
	if a = summarizeInvoices(rows, now, ""); len(a.Received) != 0 {
		t.Fatal("sums over several stores")
	}
	for in, want := range map[string]int64{"": 0, "x": 0, "-1": 0, "19.99": 1999, "1000000.00": 100000000, "1e99": 0} {
		if got := cents(in); got != want {
			t.Fatal(in, got)
		}
	}
}
