package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestWalletRotation(t *testing.T) {
	r, b, pw := invitedOwner(t)
	c := r.s.console
	store := c.Users[0].Store
	var before payStore
	r.s.j.get("store/"+store, &before)
	key := ext("04b24746", 3)
	in := map[string]string{"coin": "BTC", "store": store, "public": key}
	b.call("wallet-preview", in, 404)
	c.WalletRotation = true
	in["public"] = zpub
	b.call("wallet-preview", in, 422)
	in["public"] = key
	preview := b.call("wallet-preview", in, 200)
	if preview["next"] != key || preview["old"] != zpub {
		t.Fatal("preview")
	}
	in["revision"] = preview["revision"].(string)
	in["confirm"] = key[len(key)-6:]
	b.call("replace-wallet", in, 422)
	in["current"] = pw
	in["confirm"] = "wrong"
	b.call("replace-wallet", in, 409)
	in["confirm"] = key[len(key)-6:]
	gate := r.s.paymentGate(store)
	gate.RLock()
	b.call("replace-wallet", in, 429)
	gate.RUnlock()
	r.f.loseWalletReply = true
	b.call("replace-wallet", in, 409)
	if r.s.checkFunding(&before) != errWalletPending {
		t.Fatal("new payments allowed")
	}
	v := b.call("overview", nil, 200)
	raw, _ := json.Marshal(v)
	if !strings.Contains(string(raw), key) || !strings.Contains(string(raw), zpub) || v["walletPending"] == nil || len(v["receiverHistory"].([]any)) != 1 {
		t.Fatal("pending wallet view")
	}
	order := map[string]string{"order": "synthetic", "amount": "2.00"}
	b.call("create", order, 409)
	b.call("replace-wallet", in, 409)
	delete(in, "revision")
	delete(in, "public")
	b.call("recover-wallet", in, 204)
	if r.s.checkFunding(&before) != errWalletChanged {
		t.Fatal("stale caller accepted")
	}
	var after payStore
	r.s.j.get("store/"+store, &after)
	if after.Move != nil || after.Wallets[0].Key != key || len(r.f.wallets) != 2 || r.f.wallets[0]["xpub"] != zpub {
		t.Fatal("recovery did not preserve old wallet")
	}
	// Both keys stay readable, newest first, with the person who did it.
	rows := b.call("overview", nil, 200)["receiverHistory"].([]any)
	last, first := rows[0].(map[string]any), rows[1].(map[string]any)
	if len(rows) != 2 || last["Old"] != zpub || last["New"] != key || last["By"] != c.Users[0].Name || first["New"] != zpub || first["Old"] != nil {
		t.Fatal(rows)
	}
	b.call("recover-wallet", in, 409)
	b.call("create", order, 200)
	b.call("wallet-preview", map[string]string{"store": store, "coin": "BTC", "public": zpub}, 409)
}

func TestWalletRotationChecksPendingAndRevision(t *testing.T) {
	r, b, pw := invitedOwner(t)
	c := r.s.console
	c.WalletRotation = true
	store := c.Users[0].Store
	key := ext("04b24746", 3)
	in := map[string]string{"coin": "BTC", "store": store, "public": key}
	p := b.call("wallet-preview", in, 200)
	in["current"], in["revision"], in["confirm"] = pw, p["revision"].(string), key[len(key)-6:]
	k := "order/" + store + "/unfinished"
	if err := r.s.j.put(k, map[string]int{"created": 1}); err != nil {
		t.Fatal(err)
	}
	b.call("replace-wallet", in, 409)
	if err := r.s.j.putIndexed("pay/synthetic", payRecord{Store: store, Seen: "confirming 1"}, k, "synthetic"); err != nil {
		t.Fatal(err)
	}
	b.call("replace-wallet", in, 409)
	if err := r.s.j.put("pay/synthetic", payRecord{Store: store, Seen: "paid 1"}); err != nil {
		t.Fatal(err)
	}
	good := in["revision"]
	in["revision"] = "stale"
	b.call("replace-wallet", in, 409)
	in["revision"] = good
	b.call("replace-wallet", in, 204)
	if len(r.f.wallets) != 2 {
		t.Fatal("unexpected upstream writes")
	}
}

func TestWalletRotationUpstreamChecks(t *testing.T) {
	r, b, pw := invitedOwner(t)
	c := r.s.console
	c.WalletRotation = true
	store := c.Users[0].Store
	key := ext("04b24746", 3)
	in := map[string]string{"coin": "BTC", "store": store, "public": key}
	r.f.refuseInvoice = true
	b.call("create", map[string]string{"order": "refused", "amount": "1.00"}, 422)
	if len(r.s.j.list("order/"+store+"/")) != 0 {
		t.Fatal("rejection locked store")
	}
	r.f.remotePending = true
	b.call("wallet-preview", in, 409)
	r.f.remotePending = false
	p := b.call("wallet-preview", in, 200)
	in["current"], in["revision"], in["confirm"] = pw, p["revision"].(string), key[len(key)-6:]
	r.f.walletError = true
	b.call("replace-wallet", in, 409)
	if r.f.stores["bs1"]["wallets"].([]any)[0] != "w1" {
		t.Fatal("unavailable wallet activated")
	}
	r.f.walletError = false
	c.WalletRotation = false
	b.call("recover-wallet", in, 204)
	if r.f.stores["bs1"]["wallets"].([]any)[0] != "w2" {
		t.Fatal("recovery did not finish")
	}
}

func TestWalletRotationPolicy(t *testing.T) {
	r := newRig(t)
	_, owner := r.store("Example")
	r.s.console = &console{Network: "mainnet", WalletRotation: true}
	w := map[string]string{"coin": "BTC", "network": "bitcoin", "key": zpub}
	for i := 0; i < 2; i++ {
		if code, _ := r.call("PUT", "/v1/wallets", owner, "", w); code != 200 {
			t.Fatalf("enroll %d", code)
		}
	}
	w["key"] = ext("04b24746", 3)
	if code, _ := r.call("PUT", "/v1/wallets", owner, "", w); code != 422 {
		t.Fatalf("replace %d", code)
	}
	if code, _ := r.call("DELETE", "/v1/wallets/BTC/bitcoin", owner, "", nil); code != 422 {
		t.Fatalf("remove %d", code)
	}
}

func TestWalletRotationLitecoin(t *testing.T) {
	r, b, pw := invitedOwner(t)
	c := r.s.console
	r.s.cfg.Coins["ltc"] = true
	c.WalletRotation = true
	store := c.Users[0].Store
	b.call("wallet", map[string]string{"coin": "LTC", "public": ext("019da462", 2)}, 204)
	key := ext("019da462", 3)
	in := map[string]string{"coin": "LTC", "store": store, "public": key}
	v := b.call("wallet-preview", in, 200)
	in["current"], in["revision"], in["confirm"] = pw, v["revision"].(string), key[len(key)-6:]
	b.call("replace-wallet", in, 204)
	var st payStore
	if !r.s.j.get("store/"+store, &st) || len(st.Wallets) != 2 || st.Wallets[0].Key != zpub || st.Wallets[1].Key != key {
		t.Fatal("changed wrong network")
	}
}

func TestWalletEnrollmentRecovery(t *testing.T) {
	r, b, pw := invitedOwner(t)
	c := r.s.console
	c.WalletRotation = true
	r.s.cfg.Coins["ltc"] = true
	r.f.loseWalletReply = true
	key := ext("019da462", 2)
	b.call("wallet", map[string]string{"coin": "LTC", "public": key}, 409)
	b.call("create", map[string]string{"order": "demo", "amount": "2.00"}, 409)
	b.call("recover-wallet", map[string]string{"coin": "LTC", "store": c.Users[0].Store, "current": pw, "confirm": key[len(key)-6:]}, 204)
	b.call("create", map[string]string{"order": "demo", "amount": "2.00"}, 200)
}

func TestRetryRestartsWalletHold(t *testing.T) {
	r, b, _ := invitedOwner(t)
	r.s.console.WalletRotation = true
	store := r.s.console.Users[0].Store
	now := r.s.now()
	r.s.now = func() time.Time { return now }
	r.f.down = true
	order := map[string]string{"order": "retry", "amount": "2.00"}
	b.call("create", order, 502)
	now = now.Add(6 * time.Minute)
	if err := r.s.checkOrders(store); err != nil {
		t.Fatal(err)
	}
	b.call("create", order, 502)
	r.f.down = false
	in := map[string]string{"coin": "BTC", "store": store, "public": ext("04b24746", 3)}
	b.call("wallet-preview", in, 409)
	now = now.Add(6 * time.Minute)
	b.call("wallet-preview", in, 200)
}
