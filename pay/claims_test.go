package main

import (
	"bytes"
	"encoding/json"
	"github.com/btcsuite/btcd/btcutil/bech32"
	"strings"
	"testing"
)

func TestRefundAddress(t *testing.T) {
	r, b := commerceRig(t)
	guest := &consoleBrowser{t: t, h: b.h}
	id := b.call("create", map[string]string{"order": "sample", "amount": "5.00"}, 200)["id"].(string)
	r.f.set(id, "complete", "5.00")
	if err := r.s.refresh(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	b.call("refund", map[string]string{"invoice": id, "coin": "BTC", "amount": "1.00"}, 204)
	req := map[string]string{"invoice": id}
	link := func() string {
		_, raw, _ := strings.Cut(b.call("claim-link", req, 200)["link"].(string), "#")
		return raw
	}
	old, raw := link(), link()
	guest.call("claim-status", map[string]string{"link": old}, 404)
	private := map[string]string{"link": raw}
	if guest.call("claim-status", private, 200)["status"] != "requested" {
		t.Fatal("wrong state")
	}
	words, _ := bech32.ConvertBits(bytes.Repeat([]byte{1}, 20), 8, 5, true)
	addr, _ := bech32.Encode("bc", append([]byte{0}, words...))
	if validDestination(addr, "ltc") || validDestination(addr, "tb") || validDestination(addr+"x", "bc") {
		t.Fatal("network or checksum")
	}
	private["address"] = "invalid"
	guest.call("claim-submit", private, 422)
	private["address"] = addr
	guest.call("claim-submit", private, 204)
	guest.call("claim-submit", private, 422)
	if b.call("claim-view", req, 200)["address"] != addr {
		t.Fatal("wrong destination")
	}
	for _, v := range []any{b.call("overview", nil, 200), guest.call("claim-status", map[string]string{"link": raw}, 200)} {
		data, _ := json.Marshal(v)
		if strings.Contains(string(data), addr) || strings.Contains(string(data), raw) {
			t.Fatal("unexpected disclosure")
		}
	}
	b.call("claim-revoke", req, 204)
	guest.call("claim-status", private, 404)
	private["link"] = link()
	guest.call("claim-submit", private, 204)
	b.call("refund", map[string]string{"invoice": id, "transaction": strings.Repeat("a", 64)}, 204)
	if guest.call("claim-status", private, 200)["status"] != "recorded" || b.call("claim-view", req, 200)["address"] != nil {
		t.Fatal("record transfer")
	}
}

func TestOriginalRefundCoinAndClosure(t *testing.T) {
	r, b := commerceRig(t)
	id := b.call("create", map[string]string{"order": "example", "amount": "2.00"}, 200)["id"].(string)
	var pay payRecord
	key := "pay/" + id
	r.s.j.get(key, &pay)
	pay.Seen, pay.Coin = "paid 2", "LTC"
	if err := r.s.j.put(key, pay); err != nil {
		t.Fatal(err)
	}
	req := map[string]string{"invoice": id}
	b.call("refund", map[string]string{"invoice": id, "amount": "1", "coin": "BTC"}, 422)
	b.call("refund", map[string]string{"invoice": id, "amount": "1", "coin": "LTC"}, 204)
	b.call("claim-link", req, 200)
	pay.Refunded = true
	if err := r.s.j.put(key, pay); err != nil {
		t.Fatal(err)
	}
	if b.call("claim-view", req, 200)["closed"] != true {
		t.Fatal("request not closed")
	}
	r.s.cleanupClaims()
	if b.call("claim-view", req, 200)["open"] != false {
		t.Fatal("closed request retained")
	}
	b.call("claim-revoke", req, 204)
}
