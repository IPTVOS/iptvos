package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeBitcart answers like Bitcart 0.11.2 for the calls this service makes.
type fakeBitcart struct {
	loseWalletReply                           bool
	walletError, refuseInvoice, remotePending bool
	mu                                        sync.Mutex
	invoices                                  map[string]map[string]any
	wallets                                   []map[string]any
	stores                                    map[string]map[string]any
	down                                      bool
	noCoins                                   bool
	noRates                                   bool
	tronRates                                 []string
	sent                                      []string // every request body
}

func (f *fakeBitcart) set(id, status, sent string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.invoices[id]["status"], f.invoices[id]["sent_price"] = status, sent
}

func (f *fakeBitcart) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	f.sent = append(f.sent, string(raw))
	if f.down {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	var in map[string]any
	_ = json.Unmarshal(raw, &in)
	if r.Header.Get("Authorization") != "Bearer BT" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	out := map[string]any{}
	switch p := r.URL.Path; {
	case r.Method == "GET" && p == "/stores/count":
		_ = json.NewEncoder(w).Encode(len(f.stores))
		return
	case r.Method == "GET" && p == "/health/ready":
		out["status"] = "ok"
	case r.Method == "GET" && p == "/stores/bs1/rates" && r.URL.Query().Get("currencies") == "BTC_EUR,BTC_USD,LTC_EUR,LTC_USD":
		if f.noRates {
			w.WriteHeader(503)
			return
		}
		out["rates"] = []any{map[string]any{"rate": "100.50", "message": "internal detail"}, map[string]any{"rate": nil}, map[string]any{"rate": "15"}, map[string]any{"rate": "invalid"}}
	case r.Method == "GET" && p == "/stores/bs1/rates" && strings.HasPrefix(r.URL.Query().Get("currencies"), "USDT_"):
		rate := func(v string) any { return map[string]any{"rate": v} }
		if f.tronRates == nil {
			f.tronRates = []string{"0.85", "0.25"}
		}
		out["rates"] = []any{rate(f.tronRates[0]), rate(f.tronRates[1])}
	case r.Method == "GET" && (p == "/wallets/w1/balance" || p == "/wallets/w2/balance"):
		out = map[string]any{"confirmed": "0.01", "unconfirmed": "0.001", "unmatured": "0", "internal": "internal detail"}
	case r.Method == "GET" && p == "/stores/bs1/ping":
		_ = json.NewEncoder(w).Encode(true)
		return
	case r.Method == "GET" && p == "/invoices":
		if r.URL.Query().Get("query") != "store_id:bs1 status:pending status:paid status:confirmed status:unconfirmed" {
			w.WriteHeader(400)
			return
		}
		out["count"] = 0
		out["result"] = []any{}
		if f.remotePending {
			out["count"] = 1
		}
	case r.Method == "GET" && strings.HasPrefix(p, "/wallets/w"):
		for i, w := range f.wallets {
			id := fmt.Sprintf("w%d", i+1)
			if p == "/wallets/"+id {
				out = map[string]any{"id": id, "error": f.walletError, "xpub": w["xpub"], "currency": w["currency"]}
			}
		}
	case r.Method == "GET" && p == "/stores/bs1":
		out = map[string]any{"id": "bs1", "wallets": f.stores["bs1"]["wallets"], "checkout_settings": f.stores["bs1"]["checkout_settings"], "email_settings": f.stores["bs1"]["email_settings"]}
	case r.Method == "POST" && p == "/wallets":
		out["id"] = fmt.Sprintf("w%d", len(f.wallets)+1)
		f.wallets = append(f.wallets, in)
	case r.Method == "POST" && p == "/stores":
		id := fmt.Sprintf("bs%d", len(f.stores)+1)
		if cfg, ok := in["checkout_settings"].(map[string]any); ok {
			cfg["rate_rules"] = ""
		}
		f.stores[id], out["id"] = in, id
	case r.Method == "PATCH" && p == "/stores/bs1/rate_rules":
		var rules string
		if json.Unmarshal(raw, &rules) != nil {
			w.WriteHeader(422)
			return
		}
		f.stores["bs1"]["checkout_settings"].(map[string]any)["rate_rules"] = rules
		_ = json.NewEncoder(w).Encode("BTC_USD: sample")
		return
	case r.Method == "PATCH" && strings.HasPrefix(p, "/stores/"):
		for key, value := range in {
			f.stores[p[len("/stores/"):]][key] = value
		}
		if in["wallets"] != nil && f.loseWalletReply {
			w.WriteHeader(502)
			return
		}
	case r.Method == "POST" && strings.HasPrefix(p, "/invoices/order_id/"):
		if f.refuseInvoice {
			w.WriteHeader(422)
			return
		}
		ord := p[len("/invoices/order_id/"):]
		for _, v := range f.invoices {
			if v["order_id"] == ord && v["price"] == in["price"] {
				_ = json.NewEncoder(w).Encode(v)
				return
			}
		}
		pm := []any{map[string]any{}}
		if f.noCoins {
			pm = []any{}
		}
		id := fmt.Sprintf("inv%d", len(f.invoices)+1)
		out = map[string]any{"id": id, "store_id": in["store_id"], "order_id": ord, "status": "pending", "price": in["price"], "sent_price": "0.00", "currency": in["currency"], "payments": pm}
		if email, ok := in["buyer_email"]; ok {
			out["buyer_email"] = email
		}
		f.invoices[id] = out
	case r.Method == "GET" && f.invoices[strings.TrimPrefix(p, "/invoices/")] != nil:
		out = f.invoices[strings.TrimPrefix(p, "/invoices/")]
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(out)
}

func encode58(body []byte) string {
	h := sha256.Sum256(body)
	h = sha256.Sum256(h[:])
	n, m, s := new(big.Int).SetBytes(append(append([]byte{}, body...), h[:4]...)), new(big.Int), ""
	for n.Sign() > 0 {
		n.DivMod(n, big.NewInt(58), m)
		s = string(b58[m.Int64()]) + s
	}
	return s
}

func ext(version string, first byte) string {
	b := make([]byte, 78)
	fmt.Sscanf(version, "%x", new([]byte))
	for i := range 4 {
		fmt.Sscanf(version[i*2:i*2+2], "%02x", &b[i])
	}
	b[45], b[46] = first, 7
	return encode58(b)
}

var (
	zpub = ext("04b24746", 2)
	tron = encode58(append([]byte{0x41}, bytes.Repeat([]byte{9}, 20)...))
	evm  = "0x" + strings.Repeat("aB", 20)
)

type rig struct {
	t   *testing.T
	s   *server
	f   *fakeBitcart
	api *httptest.Server
	dir string
}

func newRig(t *testing.T) *rig {
	f := &fakeBitcart{invoices: map[string]map[string]any{}, stores: map[string]map[string]any{}}
	bs := httptest.NewServer(f)
	t.Cleanup(bs.Close)
	r := &rig{t: t, f: f, dir: t.TempDir()}
	j, err := openJournal(filepath.Join(r.dir, "journal"))
	if err != nil {
		t.Fatal(err)
	}
	b := newBitcart(bs.URL)
	b.token.Store("BT")
	r.s = &server{cfg: config{HookURL: "http://pay", CheckoutURL: "https://pay", AdminKey: "ADMIN", Coins: map[string]bool{"btc": true, "trx": true, "eth": true}, PrivateHooks: true},
		j: j, b: b, hook: "HOOK", hc: hookClient(true), now: time.Now, wake: make(chan struct{}, 1)}
	r.api = httptest.NewServer(r.s.handler())
	t.Cleanup(r.api.Close)
	return r
}

func (r *rig) call(method, path, key, idem string, in any) (int, map[string]any) {
	r.t.Helper()
	b, _ := json.Marshal(in)
	req, _ := http.NewRequest(method, r.api.URL+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+key)
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func code(m map[string]any) string {
	e, _ := m["error"].(map[string]any)
	c, _ := e["code"].(string)
	return c
}

func (r *rig) store(name string) (key, walletKey string) {
	r.t.Helper()
	_, c := r.call("POST", "/admin/v1/pairing-codes", "ADMIN", "", map[string]string{"ref": name})
	st, out := r.call("POST", "/v1/pair", "", "", map[string]any{"code": c["code"], "name": name, "currency": "EUR"})
	if st != 200 {
		r.t.Fatalf("pair: %d %v", st, out)
	}
	return out["key"].(string), out["wallet_key"].(string)
}

func order(id string) map[string]any {
	return map[string]any{"amount": "12.50", "currency": "EUR", "order_id": id, "description": "Gold", "redirect_url": "https://panel/o"}
}

func TestGuard(t *testing.T) {
	for _, c := range []struct{ kind, key string }{{"xpub", zpub}, {"xpub", ext("0488b21e", 3)}, {"xpub", " " + zpub + "\n"}, {"tron", tron}, {"evm", evm}} {
		if _, err := checkWalletKey(c.kind, c.key); err != nil {
			t.Errorf("%s refused: %v", c.kind, err)
		}
	}
	words := strings.TrimSpace(strings.Repeat("abandon ", 12))
	wif := encode58(append([]byte{0x80}, bytes.Repeat([]byte{5}, 32)...))
	wifC := encode58(append(append([]byte{0x80}, bytes.Repeat([]byte{5}, 32)...), 1))
	secret := []string{words, "two words", strings.Repeat("ab", 32), "0x" + strings.Repeat("ab", 32), wif, wifC, ext("0488ade4", 0), ext("04b2430c", 0), ext("0488b21e", 0), strings.Repeat("x", 600)}
	for _, kind := range []string{"xpub", "evm", "tron"} {
		for i, k := range secret {
			_, err := checkWalletKey(kind, k)
			if err == nil || strings.Contains(err.Error(), k) {
				t.Errorf("%s: secret %d: %v", kind, i, err)
			}
		}
	}
	for _, c := range []struct{ kind, key string }{{"xpub", ""}, {"xpub", zpub[:len(zpub)-1]}, {"xpub", evm}, {"tron", evm}, {"tron", tron[:33] + "1"}, {"evm", tron}, {"evm", evm[:41]}, {"other", evm}} {
		if _, err := checkWalletKey(c.kind, c.key); err == nil {
			t.Errorf("%s accepted %q", c.kind, c.key)
		}
	}
}

func TestSecretsNeverLeave(t *testing.T) {
	r := newRig(t)
	for _, c := range []*console{nil, {Network: "mainnet"}, {Network: "testnet"}} {
		r.s.console = c
		_, key := r.store("A")
		words := "legal winner thank year wave sausage worth useful legal winner thank yellow"
		st, out := r.call("PUT", "/v1/wallets", key, "", map[string]string{"coin": "BTC", "network": "bitcoin", "key": words})
		if st != 422 || code(out) != "secret_refused" || strings.Contains(fmt.Sprint(out), "sausage") {
			t.Fatalf("%d %v", st, out)
		}
		disk, _ := os.ReadFile(filepath.Join(r.dir, "journal"))
		if len(r.f.sent) != 0 || bytes.Contains(disk, []byte("sausage")) {
			t.Fatal("the phrase left the guard")
		}
	}
}

func TestPairing(t *testing.T) {
	r := newRig(t)
	if st, _ := r.call("POST", "/admin/v1/pairing-codes", "wrong", "", map[string]string{}); st != 401 {
		t.Fatalf("admin without key: %d", st)
	}
	_, c := r.call("POST", "/admin/v1/pairing-codes", "ADMIN", "", map[string]string{"ref": "x"})
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for range 10 { // one code, ten at once: one store
		wg.Go(func() {
			st, _ := r.call("POST", "/v1/pair", "", "", map[string]any{"code": strings.ToLower(c["code"].(string)), "name": "S", "currency": "EUR"})
			mu.Lock()
			defer mu.Unlock()
			if st == 200 {
				won++
			}
		})
	}
	wg.Wait()
	if won != 1 || len(r.s.j.list("store/")) != 1 {
		t.Fatalf("%d stores from one code", won)
	}
	_, c = r.call("POST", "/admin/v1/pairing-codes", "ADMIN", "", map[string]string{"ref": "x"})
	r.s.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if st, out := r.call("POST", "/v1/pair", "", "", map[string]any{"code": c["code"], "name": "S", "currency": "EUR"}); st != 422 {
		t.Fatalf("old code: %d %v", st, out)
	}
}

func TestStoresAreSeparate(t *testing.T) {
	r := newRig(t)
	a, aw := r.store("A")
	b, bw := r.store("B")
	if st, _ := r.call("PUT", "/v1/wallets", a, "", map[string]string{"coin": "BTC", "network": "bitcoin", "key": zpub}); st != 401 {
		t.Fatalf("the payment key changed a wallet: %d", st)
	}
	if st, _ := r.call("GET", "/v1/store", aw, "", nil); st != 401 {
		t.Fatalf("the wallet key opened the store: %d", st)
	}
	for _, k := range []string{aw, bw} {
		if st, out := r.call("PUT", "/v1/wallets", k, "", map[string]string{"coin": "BTC", "network": "bitcoin", "key": zpub}); st != 200 {
			t.Fatalf("%d %v", st, out)
		}
	}
	_, p := r.call("POST", "/v1/payments", a, "k1", order("1"))
	id := p["id"].(string)
	if st, _ := r.call("GET", "/v1/payments/"+id, a, "", nil); st != 200 {
		t.Fatalf("own payment: %d", st)
	}
	if st, _ := r.call("GET", "/v1/payments/"+id, b, "", nil); st != 404 {
		t.Fatalf("B reads A's payment: %d", st)
	}
	_, q := r.call("POST", "/v1/payments", b, "k1", order("1")) // the same key in another store is another payment
	if q["id"] == id {
		t.Fatal("two stores share a payment")
	}
	for _, k := range []string{"", "ipk_", a + "x", strings.Split(a, ".")[0] + "." + strings.Split(b, ".")[1]} {
		if st, _ := r.call("GET", "/v1/store", k, "", nil); st != 401 {
			t.Errorf("key %q: %d", k, st)
		}
	}
	disk, _ := os.ReadFile(filepath.Join(r.dir, "journal"))
	if bytes.Contains(disk, []byte(strings.Split(a, ".")[1])) {
		t.Fatal("the key is on disk in clear")
	}
}

func TestPayments(t *testing.T) {
	r := newRig(t)
	k, kw := r.store("A")
	if st, out := r.call("POST", "/v1/payments", k, "k", order("1")); st != 422 || code(out) != "no_wallet" {
		t.Fatalf("without wallet: %d %v", st, out)
	}
	r.call("PUT", "/v1/wallets", kw, "", map[string]string{"coin": "USDT", "network": "tron", "key": tron})
	if w := r.f.wallets[0]; w["currency"] != "trx" || w["contract"] != "USDT" || w["xpub"] != tron {
		t.Fatalf("wallet %v", w)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { r.call("POST", "/v1/payments", k, "k1", order("1")) })
	}
	wg.Wait()
	if len(r.f.invoices) != 1 {
		t.Fatalf("%d invoices for one order", len(r.f.invoices))
	}
	_, p := r.call("POST", "/v1/payments", k, "k1", order("1"))
	if p["status"] != "pending" || p["checkout_url"] != "https://pay/i/inv1" || p["order_id"] != "1" || p["amount"] != "12.50" {
		t.Fatalf("%v", p)
	}
	other := order("1")
	other["amount"] = "1.00"
	if st, out := r.call("POST", "/v1/payments", k, "k1", other); st != 409 {
		t.Fatalf("reused key: %d %v", st, out)
	}
	for _, a := range []any{"0", "0.00", "-1", "1e3", "1.234", "NaN", "", 12.5, "12,5"} {
		o := order("2")
		o["amount"] = a
		if st, _ := r.call("POST", "/v1/payments", k, "k2", o); st < 400 {
			t.Errorf("amount %v accepted", a)
		}
	}
	r.f.noCoins = true
	if st, out := r.call("POST", "/v1/payments", k, "k3", order("3")); st != 503 {
		t.Fatalf("no coin ready: %d %v", st, out)
	}
	r.f.noCoins, r.f.down = false, true
	if st, out := r.call("POST", "/v1/payments", k, "k4", order("4")); st != 502 {
		t.Fatalf("Bitcart down: %d %v", st, out)
	}
	r.f.down = false
	id := r.s.j.list("store/")[0][len("store/"):]
	_, nk := r.call("POST", "/admin/v1/stores/"+id+"/wallet-key", "ADMIN", "", nil)
	for key, want := range map[string]int{kw: 401, nk["wallet_key"].(string): 200} {
		if st, _ := r.call("PUT", "/v1/wallets", key, "", map[string]string{"coin": "USDT", "network": "tron", "key": tron}); st != want {
			t.Fatalf("after a new wallet key: %d, want %d", st, want)
		}
	}
	if st, _ := r.call("PUT", "/admin/v1/stores/"+id+"/paused", "ADMIN", "", map[string]bool{"paused": true}); st != 204 {
		t.Fatalf("pause: %d", st)
	}
	if st, _ := r.call("POST", "/v1/payments", k, "k5", order("5")); st != 402 {
		t.Fatalf("paused store: %d", st)
	}
	r.f.set("inv1", "complete", "12.50")
	if _, p := r.call("GET", "/v1/payments/inv1", k, "", nil); p["status"] != "paid" { // open orders still finish
		t.Fatalf("%v", p)
	}
}

func TestStates(t *testing.T) {
	r := newRig(t)
	for in, want := range map[string]string{"pending": "pending", "paid": "confirming", "confirmed": "confirming", "complete": "paid", "refunded": "failed", "expired": "expired", "invalid": "failed"} {
		if v, err := r.s.paymentView(&bcInvoice{Status: in}, ""); err != nil || v.Status != want {
			t.Errorf("%s: %v %v", in, v, err)
		}
	}
	if _, err := r.s.paymentView(&bcInvoice{Status: "new thing"}, ""); err == nil {
		t.Error("unknown status accepted")
	}
}

func TestWebhooks(t *testing.T) {
	r := newRig(t)
	k, kw := r.store("A")
	r.call("PUT", "/v1/wallets", kw, "", map[string]string{"coin": "BTC", "network": "bitcoin", "key": zpub})
	var mu sync.Mutex
	got, fail := 0, true
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		b, _ := io.ReadAll(q.Body)
		var at int64
		fmt.Sscanf(q.Header.Get("IPTVOS-Pay-Signature"), "t=%d,", &at)
		if q.Header.Get("IPTVOS-Pay-Signature") != sign("0123456789abcdef", time.Unix(at, 0), b) {
			t.Error("bad signature")
		}
		mu.Lock()
		defer mu.Unlock()
		if fail {
			w.WriteHeader(500)
			return
		}
		got++
	}))
	defer hook.Close()
	if st, out := r.call("POST", "/v1/webhooks", k, "", map[string]any{"url": hook.URL, "secret": "0123456789abcdef"}); st != 200 {
		t.Fatalf("%d %v", st, out)
	}
	r.call("POST", "/v1/payments", k, "k1", order("1"))
	ctx := context.Background()
	if st, _ := r.call("POST", "/hooks/bitcart/WRONG", "", "", map[string]string{"id": "inv1"}); st != 404 {
		t.Fatalf("wrong secret: %d", st)
	}
	r.call("POST", "/hooks/bitcart/HOOK", "", "", map[string]string{"id": "inv1", "status": "complete"}) // a lie: still pending
	if n := len(r.s.j.list("out/")); n != 0 {
		t.Fatalf("%d webhooks for no change", n)
	}
	r.f.set("inv1", "complete", "12.50")
	r.s.sweep(ctx) // Bitcart's call was lost: the sweep finds it
	r.s.deliver(ctx)
	if n := len(r.s.j.list("out/")); n != 1 || got != 0 {
		t.Fatalf("after a failure: %d waiting, %d received", n, got)
	}
	fail = false
	r.s.deliver(ctx) // not due yet
	if got != 0 {
		t.Fatal("repeated at once")
	}
	r.s.now = func() time.Time { return time.Now().Add(time.Minute) }
	r.s.deliver(ctx)
	r.s.sweep(ctx)
	r.s.deliver(ctx)
	if got != 1 || len(r.s.j.list("out/")) != 0 {
		t.Fatalf("received %d, waiting %d", got, len(r.s.j.list("out/")))
	}
}

func TestPublicOnly(t *testing.T) {
	for _, a := range []string{"127.0.0.1", "10.1.2.3", "172.18.0.2", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "::1", "fd00::1", "fe80::1", "::ffff:127.0.0.1", "64:ff9b::7f00:1", "224.0.0.1"} {
		if public(netip.MustParseAddr(a)) {
			t.Errorf("%s is not public", a)
		}
	}
	if !public(netip.MustParseAddr("1.1.1.1")) || !public(netip.MustParseAddr("2606:4700::1111")) {
		t.Error("public address refused")
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if _, err := hookClient(false).Get(srv.URL); err == nil {
		t.Error("connected to a private address")
	}
}

func TestJournal(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d", "journal")
	j, err := openJournal(p)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 50 {
		if err := j.put("a", i); err != nil {
			t.Fatal(err)
		}
	}
	_ = j.put("b", "x")
	_ = j.put("b", nil)
	if _, err := openJournal(p); err == nil {
		t.Fatal("opened twice")
	}
	_ = j.close()
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(`{"k":"a","v":9`) // power cut in the middle of a line
	f.Close()
	if j, err = openJournal(p); err != nil {
		t.Fatal(err)
	}
	var n int
	if !j.get("a", &n) || n != 49 || len(j.list("")) != 1 {
		t.Fatalf("a=%d %v", n, j.list(""))
	}
	_ = j.close()
	_ = os.WriteFile(p, []byte("broken\n{\"k\":\"a\",\"v\":1}\n"), 0o600)
	if _, err := openJournal(p); err == nil {
		t.Fatal("a damaged file was read as if whole")
	}
}

func TestBootstrap(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization")+" "+string(b))
		switch r.URL.Path {
		case "/users":
			_, _ = w.Write([]byte(`{"id":"u","token":"FULL"}`))
		case "/token":
			_, _ = w.Write([]byte(`{"id":"LIMITED","access_token":"LIMITED","tfa_required":false}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	tok, err := newBitcart(srv.URL).bootstrap(context.Background(), "a@b.c", "pw", "iptvos-pay")
	if err != nil || tok != "LIMITED" || len(seen) != 3 {
		t.Fatalf("%q %v %v", tok, err, seen)
	}
	if !strings.Contains(seen[1], `"disable_registration":true`) || !strings.Contains(seen[1], "Bearer FULL") || strings.Contains(seen[2], "server_management") || strings.Contains(seen[2], "payout") {
		t.Fatalf("%v", seen)
	}
}

func TestBootstrapAfterACut(t *testing.T) {
	ours := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/users":
			w.WriteHeader(422)
		case r.URL.Path == "/token" && r.Header.Get("Authorization") == "" && !ours:
			w.WriteHeader(401)
		default:
			_, _ = w.Write([]byte(`{"access_token":"T"}`))
		}
	}))
	defer srv.Close()
	if tok, err := newBitcart(srv.URL).bootstrap(context.Background(), "a@b.c", "pw", "h"); err != nil || tok != "T" {
		t.Fatalf("%q %v", tok, err)
	}
	ours = false
	if _, err := newBitcart(srv.URL).bootstrap(context.Background(), "a@b.c", "pw", "h"); bitcartStatus(err) != 401 {
		t.Fatalf("somebody else's Bitcart: %v", err)
	}
}

func TestInstallerReadiness(t *testing.T) {
	r := newRig(t)
	const path = "/admin/v1/ready"
	check := func(key string, want int) {
		t.Helper()
		st, out := r.call("POST", path, key, "", nil)
		if st != want || (want == 200 && (len(out) != 1 || out["status"] != "ready")) || (want == 503 && code(out) != "not_ready") {
			t.Fatalf("readiness status %d, want %d", st, want)
		}
	}
	check("", 401)
	r.s.b.token.Store("")
	check("ADMIN", 503)
	if st, _ := r.call("POST", "/admin/v1/pairing-codes", "ADMIN", "", map[string]string{}); st != 503 {
		t.Fatal("pairing before bootstrap")
	}
	if st, _ := r.call("GET", "/healthz", "", "", nil); st != 200 {
		t.Fatal("liveness during bootstrap")
	}
	for _, tc := range []struct {
		body         string
		status, want int
	}{
		{"0", 200, 200}, {"17", 200, 200}, {"null", 200, 503}, {"-1", 200, 503}, {"{}", 200, 503}, {"", 401, 503}, {"", 502, 503},
	} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Method != "GET" || req.URL.Path != "/stores/count" || req.Header.Get("Authorization") != "Bearer BT" {
				w.WriteHeader(403)
				return
			}
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		}))
		r.s.b.base = upstream.URL
		r.s.b.token.Store("BT")
		check("ADMIN", tc.want)
		upstream.Close()
	}
}

func TestPanelStore(t *testing.T) {
	r := newRig(t)
	key, owner := r.store("Example")
	if code, v := r.call("GET", "/v1/panel/store", key, "", nil); code != 200 || v["ready"] != false || len(v) != 3 {
		t.Fatal("unconfigured")
	}
	if code, _ := r.call("GET", "/v1/panel/store", owner, "", nil); code != 401 {
		t.Fatal("wallet key")
	}
	r.call("PUT", "/v1/wallets", owner, "", map[string]string{"coin": "BTC", "network": "bitcoin", "key": zpub})
	if code, v := r.call("GET", "/v1/panel/store", key, "", nil); code != 200 || v["ready"] != true || v["id"] == "" || len(v) != 3 {
		t.Fatal("ready")
	}
	url := "https://panel.example.test/hook"
	code, hook := r.call("POST", "/v1/webhooks", key, "", map[string]string{"url": url, "secret": token(32)})
	if code != 200 || hook["id"] == nil {
		t.Fatalf("hook %d", code)
	}
	for _, address := range []string{url, url + "/different"} {
		code, v := r.call("POST", "/v1/panel/check-webhook", key, "", map[string]any{"id": hook["id"], "url": address})
		if code != 200 || len(v) != 1 || v["matches"] != (address == url) {
			t.Fatalf("check %d", code)
		}
	}
	for _, scope := range []string{"panel", "read", "invoice"} {
		if (integration{Scope: scope, Expires: time.Now().Add(time.Hour)}).allows("GET /v1/panel/store", time.Now()) != (scope == "panel") {
			t.Fatal(scope)
		}
	}
}
