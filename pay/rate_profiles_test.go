package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMarketRates(t *testing.T) {
	r, b, _ := invitedOwner(t)
	now, asked, down := time.Now(), 0, false
	r.s.now = func() time.Time { return now }
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case "/api/v3/simple/price":
			asked++
			_, _ = w.Write([]byte(`{"bitcoin":{"usd":48547,"eur":45494.25},"litecoin":{"usd":-1}}`))
		case "/0/public/Ticker":
			if down {
				w.WriteHeader(500)
				return
			}
			_, _ = w.Write([]byte(`{"error":[],"result":{"XXBTZEUR":{"c":["45512.30000","0.1"]},"XLTCZEUR":{"c":["<b>","1"]}}}`))
		case "/v2/prices/BTC-EUR/spot":
			_, _ = w.Write([]byte(`{"data":{"amount":"45549.5","base":"BTC","currency":"EUR"}}`))
		case "/v2/prices/LTC-EUR/spot": // the answer of another pair
			_, _ = w.Write([]byte(`{"data":{"amount":"1","base":"BTC","currency":"EUR"}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	r.s.priceHosts = [3]string{h.URL, h.URL, h.URL}
	v := b.call("rates", nil, 200)
	m := v["market"].(map[string]any)
	at := func(source, pair string) any { return m[source].(map[string]any)[pair] }
	if at("coingecko", "BTC_EUR") != "45494.25" || at("coingecko", "LTC_USD") != nil || at("kraken", "BTC_EUR") != "45512.30000" ||
		at("kraken", "LTC_EUR") != nil || at("coinbase", "BTC_EUR") != "45549.5" || at("coinbase", "LTC_EUR") != nil {
		t.Fatal(m)
	}
	// A store without rules uses CoinGecko, and is told so.
	if s := v["sources"].(map[string]any); s["BTC"] != "coingecko" || s["LTC"] != "coingecko" {
		t.Fatal(s)
	}
	b.call("rates", nil, 200)
	if asked != 1 {
		t.Fatal("every page load asks the sources", asked)
	}
	now, down = now.Add(61*time.Second), true
	b.call("rates", nil, 200)
	now = now.Add(50 * time.Second) // a failed source is no reason to ask the others sooner
	v = b.call("rates", nil, 200)
	if m = v["market"].(map[string]any); asked != 2 || at("kraken", "BTC_EUR") != nil || at("coingecko", "BTC_EUR") == nil {
		t.Fatal(asked, m)
	}
}

func TestQuoteSources(t *testing.T) {
	r, b, pw := invitedOwner(t)
	v := b.call("rates", nil, 200)
	req := map[string]any{"revision": v["revision"], "btc": "kraken", "ltc": "default", "current": pw}
	b.call("rate-sources", req, 204)
	b.call("rate-sources", req, 409)
	cfg := func() map[string]any { return r.f.stores["bs1"]["checkout_settings"].(map[string]any) }
	want := "X_X = coingecko(X_X)\nBTC_EUR = kraken(BTC_EUR)\nBTC_USD = kraken(BTC_USD)"
	if cfg()["rate_rules"] != want {
		t.Fatal("wrong rules")
	}
	cfg()["confirmation_timeout"] = float64(13)
	b.call("settings", map[string]any{"name": "Demo", "expiration": 30, "confirmations": 3}, 204)
	if cfg()["rate_rules"] != want {
		t.Fatal("lost rate rules")
	}
	if cfg()["confirmation_timeout"] != float64(13) {
		t.Fatal("lost independent checkout settings")
	}
	req["btc"] = "BTC_USD = 1"
	b.call("rate-sources", req, 422)
	req["btc"] = "default"
	r.f.noRates = true
	fallback := b.call("rates", nil, 200)
	if len(fallback["rates"].(map[string]any)) != 0 || fallback["sources"] == nil {
		t.Fatal("cannot change an unavailable rate source")
	}
	req["revision"] = fallback["revision"]
	b.call("rate-sources", req, 204)
	if cfg()["rate_rules"] != "" {
		t.Fatal("failed to restore default")
	}
	cfg()["rate_rules"] = "X_X = custom(X_X)"
	v = b.call("rates", nil, 200)
	if v["custom"] != true || v["sources"] != nil || v["revision"] != nil {
		t.Fatal("custom overwritten")
	}
	b.call("rate-sources", req, 409)
}
