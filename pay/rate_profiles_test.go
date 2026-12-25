package main

import "testing"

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
	b.call("settings", map[string]any{"name": "Demo", "expiration": 30, "confirmations": 3}, 204)
	if cfg()["rate_rules"] != want {
		t.Fatal("lost rate rules")
	}
	req["btc"] = "BTC_USD = 1"
	b.call("rate-sources", req, 422)
	req["btc"] = "default"
	req["revision"] = b.call("rates", nil, 200)["revision"]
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
