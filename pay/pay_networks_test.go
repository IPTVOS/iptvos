package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/ecdsa"
	"golang.org/x/crypto/sha3"
)

// newChoiceRig has all three test networks and a store with BTC and LTC.
func newChoiceRig(t *testing.T) (*tronRig, map[string]*paymentPool) {
	x := newTronRig(t)
	x.other = map[string]string{"ETH": "1480.19", "BNB": "435.2", "USDC": "0.93"}
	pools := map[string]*paymentPool{shasta: x.p}
	x.s.console.pools = map[string]tronPool{}
	for _, name := range []string{"Sepolia", "BSC Testnet"} {
		pools[name] = &paymentPool{now: x.s.now, bills: map[string]*testBill{}, network: name}
		x.s.console.pools[name] = pools[name]
	}
	var st payStore
	id := x.s.console.Users[0].Store
	x.s.j.get("store/"+id, &st)
	st.Bitcart, st.Wallets = "bs1", []wallet{{ID: "w1", Coin: "btc"}, {ID: "w2", Coin: "ltc"}}
	if err := x.s.j.put("store/"+id, st); err != nil {
		t.Fatal(err)
	}
	x.f.methods = []any{
		map[string]any{"id": "m1", "currency": "btc", "amount": "0.00012500", "payment_address": "tb1qbtc", "lightning": false},
		map[string]any{"id": "m2", "currency": "ltc", "amount": "0.15000000", "payment_address": "tltc1qltc", "lightning": false}}
	return x, pools
}

func (x *tronRig) pick(id, network, asset string, code int) map[string]any {
	x.t.Helper()
	v := x.b.call("test-choose", map[string]string{"Link": id, "Network": network, "Asset": asset}, code)
	b, _ := v["Bill"].(map[string]any)
	return b
}

func (x *tronRig) offers(id string) string {
	x.t.Helper()
	var out []string
	list, _ := x.b.call("test-invoice", map[string]string{"Link": id}, 200)["Offers"].([]any)
	for _, o := range list {
		m := o.(map[string]any)
		out = append(out, fmt.Sprintf("%v/%v %v", m["Network"], m["Asset"], m["Amount"]))
	}
	return strings.Join(out, ", ")
}

func TestChoiceOffersOnlyReadyNetworks(t *testing.T) {
	x, pools := newChoiceRig(t)
	id := x.open("A")
	sha, eth := "Shasta/USDT 14.71, Shasta/TRX 50.00", "Sepolia/USDT 14.71, Sepolia/USDC 13.45, Sepolia/ETH 0.00845"
	bsc, btc := "BSC Testnet/USDT 14.71, BSC Testnet/USDC 13.45, BSC Testnet/BNB 0.0288", "Bitcart/BTC , Bitcart/LTC "
	if got := x.offers(id); got != strings.Join([]string{sha, eth, bsc, btc}, ", ") {
		t.Fatal(got)
	}
	x.offers(id)
	if pools["Sepolia"].views != 1 {
		t.Fatal("every page load asks the monitors", pools["Sepolia"].views)
	}
	pools["Sepolia"].stopped, pools[shasta].down, pools["BSC Testnet"].full = true, true, true
	x.now = x.now.Add(11 * time.Second)
	if got := x.offers(id); got != btc {
		t.Fatal(got)
	}
	pools["BSC Testnet"].full = false
	x.now = x.now.Add(11 * time.Second)
	if got := x.offers(id); got != bsc+", "+btc {
		t.Fatal(got)
	}
}

func TestChoicePaidOnEachNetwork(t *testing.T) {
	x, pools := newChoiceRig(t)
	for i, c := range []struct{ network, asset, expected, contract string }{
		{"Sepolia", "ETH", "0.00845", ""}, {"Sepolia", "USDC", "13.45", "0x1c7d4b196cb0c7b01d743fbc6116a902379c7238"},
		{"BSC Testnet", "BNB", "0.0288", ""}, {"BSC Testnet", "USDT", "14.71", "0x337610d27c682e347c9cd60bd4b3b107c9d34ddd"},
	} {
		id := x.open(fmt.Sprint("O", i))
		b := x.pick(id, c.network, c.asset, 200)
		if b["Expected"] != c.expected || b["Contract"] != c.contract || b["Network"] != c.network || b["Address"] != "TReceiver" {
			t.Fatal(b)
		}
		// Another network or coin cannot follow the first choice.
		if b := x.pick(id, shasta, "TRX", 200); b["Network"] != c.network || b["Asset"] != c.asset || x.p.opened != 0 {
			t.Fatal(b)
		}
		bill := pools[c.network].bills[tronRef(id)]
		bill.State, bill.Received, bill.Transfers = "Paid", bill.Expected, []string{strings.Repeat("a", 64)}
		x.want(id, "paid", "12.50")
		if n := x.hooks(); n != 1 {
			t.Fatal(n)
		}
		var rec payRecord
		if x.s.j.get("pay/"+id, &rec); rec.Coin != c.asset || !rec.Final || rec.Receipt == nil {
			t.Fatalf("%+v", rec)
		}
	}
	// A bill with another contract is not this payment.
	id := x.open("fake")
	x.pick(id, "BSC Testnet", "USDC", 200)
	pools["BSC Testnet"].bills[tronRef(id)].Contract = "0x" + strings.Repeat("1", 40)
	if code, _ := x.call("GET", "/v1/payments/"+id, x.key, "", nil); code != 502 {
		t.Fatal(code)
	}
}

func TestChoiceSeenBeforeFinality(t *testing.T) {
	x, pools := newChoiceRig(t)
	id := x.open("A")
	x.pick(id, "Sepolia", "ETH", 200)
	b := pools["Sepolia"].bills[tronRef(id)]
	b.Seen, b.Address = true, ""
	v := x.b.call("test-invoice", map[string]string{"Link": id}, 200)["Bill"].(map[string]any)
	if v["Seen"] != true || v["Address"] != "" || v["State"] != "Waiting" {
		t.Fatal(v)
	}
	x.want(id, "pending", "0") // no receipt before finality
	if n := x.hooks(); n != 0 {
		t.Fatal(n)
	}
}

func TestChoiceRefusesUnknownCoins(t *testing.T) {
	x, pools := newChoiceRig(t)
	id := x.open("A")
	for _, c := range [][2]string{{"Sepolia", "TRX"}, {"Sepolia", "BNB"}, {"BSC Testnet", "ETH"}, {"Ethereum", "ETH"}, {"BSC", "BNB"}, {"Bitcart", "USDT"}, {"Bitcart", "XMR"}, {shasta, "TRC20"}} {
		x.pick(id, c[0], c[1], 422)
	}
	for _, p := range pools {
		if p.opened != 0 {
			t.Fatal("reserved")
		}
	}
	if len(x.f.invoices) != 0 {
		t.Fatal("invoice opened")
	}
	// A failed choice leaves the others open.
	pools["Sepolia"].full = true
	x.pick(id, "Sepolia", "ETH", 422)
	x.f.down = true
	x.pick(id, viaBitcart, "BTC", 502)
	x.f.down = false
	if b := x.pick(id, "BSC Testnet", "BNB", 200); b["Asset"] != "BNB" {
		t.Fatal(b)
	}
}

func (x *tronRig) upstream(id string) string {
	var rec payRecord
	x.s.j.get("pay/"+id, &rec)
	return rec.Tron.Upstream
}

func (x *tronRig) bitcart(id string, set map[string]any) {
	x.f.mu.Lock()
	defer x.f.mu.Unlock()
	for k, v := range set {
		x.f.invoices[x.upstream(id)][k] = v
	}
}

func TestChoiceBitcoin(t *testing.T) {
	x, _ := newChoiceRig(t)
	id := x.open("A")
	x.pick(id, viaBitcart, "BTC", 200)
	page := func() map[string]any {
		return x.b.call("test-invoice", map[string]string{"Link": id}, 200)["Bill"].(map[string]any)
	}
	if b := page(); b["Address"] != "tb1qbtc" || b["Expected"] != "0.00012500" || b["Asset"] != "BTC" || b["State"] != "Waiting" || b["Order"] != "A" {
		t.Fatal(b)
	}
	x.pick(id, viaBitcart, "LTC", 200) // stays on the first choice
	x.pick(id, shasta, "TRX", 200)
	if len(x.f.invoices) != 1 || x.p.opened != 0 || page()["Asset"] != "BTC" {
		t.Fatal("a second invoice was opened")
	}
	code, v := x.call("GET", "/v1/payments/"+id, x.key, "", nil)
	if code != 200 || v["id"] != id || v["checkout_url"] != "https://console.example.test/console/shasta.html#"+id {
		t.Fatal(code, v)
	}
	x.bitcart(id, map[string]any{"exception_status": "paid_partial", "sent_amount": "0.00005", "sent_price": "5.00", "payment_id": "m1"})
	if b := page(); b["State"] != "Pending" || b["Due"] != "0.000075" || b["Address"] != "tb1qbtc" {
		t.Fatal(b)
	}
	x.bitcart(id, map[string]any{"payment_id": "m2"}) // the part came in the other coin
	if b := page(); b["Address"] != "" || b["Due"] != "" {
		t.Fatal(b)
	}
	x.hooks()
	// Bitcart's hook names its own invoice. The shop hears of this payment.
	x.bitcart(id, map[string]any{"status": "complete", "exception_status": "none", "sent_price": "12.50", "sent_amount": "0.000125", "payment_id": "m1"})
	if code, _ := x.call("POST", "/hooks/bitcart/"+x.s.hook, "", "", map[string]any{"id": x.upstream(id)}); code >= 300 {
		t.Fatal(code)
	}
	x.want(id, "paid", "12.50")
	if n := x.hooks(); n != 1 {
		t.Fatal(n)
	}
	if n := x.hooks(); n != 0 {
		t.Fatal("told twice")
	}
	if b := page(); b["State"] != "Paid" || b["Address"] != "" && b["State"] != "Paid" {
		t.Fatal(b)
	}
}

func TestChoiceBitcoinEndings(t *testing.T) {
	x, _ := newChoiceRig(t)
	for _, c := range []struct {
		set    map[string]any
		status string
		state  string
	}{
		{map[string]any{"status": "expired"}, "expired", "Expired"},
		{map[string]any{"status": "complete", "paid_date": "LATE"}, "expired", "Expired"},
		{map[string]any{"status": "paid", "paid_date": "LATE"}, "expired", "Expired"},
		{map[string]any{"status": "invalid", "exception_status": "failed_confirm"}, "failed", "Review"},
		{map[string]any{"status": "paid"}, "confirming", "Received"},
		{map[string]any{"status": "complete", "paid_date": "INTIME"}, "paid", "Paid"},
	} {
		id := x.open(fmt.Sprint(c.set))
		x.pick(id, viaBitcart, "LTC", 200)
		for _, r := range []struct {
			name string
			at   time.Duration
		}{{"LATE", 30 * time.Minute}, {"INTIME", 30*time.Minute - time.Second}} {
			if c.set["paid_date"] == r.name {
				c.set["paid_date"] = x.now.Add(r.at).Format(time.RFC3339Nano)
			}
		}
		x.bitcart(id, c.set)
		x.want(id, c.status, "0.00")
		b := x.b.call("test-invoice", map[string]string{"Link": id}, 200)["Bill"].(map[string]any)
		if b["State"] != c.state || b["Address"] != "" {
			t.Fatal(c, b)
		}
	}
	// 30 minutes to pay, then 10 more in which Bitcart still looks.
	id := x.open("window")
	x.pick(id, viaBitcart, "BTC", 200)
	if !strings.Contains(x.f.sent[len(x.f.sent)-1]+strings.Join(x.f.sent, ""), `"expiration":40`) {
		t.Fatal("no expiration sent")
	}
	x.now = x.now.Add(30 * time.Minute)
	if b := x.b.call("test-invoice", map[string]string{"Link": id}, 200)["Bill"].(map[string]any); b["State"] != "Monitoring" || b["Address"] != "" {
		t.Fatal(b)
	}
	// Paid now, and Bitcart does not say when: never delivered unseen.
	x.bitcart(id, map[string]any{"status": "complete", "sent_price": "12.50"})
	if code, v := x.call("GET", "/v1/payments/"+id, x.key, "", nil); code != 200 || v["status"] != "expired" || v["exception"] != "paid_late" {
		t.Fatal(code, v)
	}
	// Another invoice in its place is refused.
	for _, set := range []map[string]any{{"price": "1.00"}, {"store_id": "bs9"}, {"order_id": "x"}, {"currency": "USD"}} {
		id := x.open("bad" + fmt.Sprint(set))
		x.pick(id, viaBitcart, "BTC", 200)
		x.bitcart(id, set)
		if code, _ := x.call("GET", "/v1/payments/"+id, x.key, "", nil); code != 502 {
			t.Fatal(set, code)
		}
	}
}

func TestWatchNetworksConfiguration(t *testing.T) {
	st := "st1111111111111111"
	for _, c := range []struct {
		names []string
		store string
		ok    bool
	}{{[]string{"Sepolia", "BSC Testnet"}, st, true}, {nil, st, true}, {[]string{"Ethereum"}, st, false}, {[]string{"BSC"}, st, false},
		{[]string{"Sepolia", "Sepolia"}, st, false}, {[]string{"Shasta"}, st, false}, {[]string{""}, st, false}, {[]string{"Sepolia"}, "", false}} {
		con := console{Network: "testnet", TronWatchStore: c.store, WatchNetworks: c.names}
		if err := con.attachWatch(t.TempDir()); (err == nil) != c.ok {
			t.Fatal(c, err)
		}
	}
	for _, c := range []struct {
		network string
		names   []string
		ok      bool
	}{{"mainnet", []string{"Ethereum", "BSC"}, true}, {"mainnet", []string{"Sepolia"}, false}, {"mainnet", []string{"TRON"}, false}, {"mainnet", []string{"Ethereum", "BSC Testnet"}, false}, {"", nil, false}} {
		con := console{Network: c.network, TronWatchStore: st, WatchNetworks: c.names}
		if err := con.attachWatch(t.TempDir()); (err == nil) != c.ok {
			t.Fatal(c, err)
		}
	}
}

// The contracts must be the ones that the monitor accepts.
func TestPinnedContractsMatchMonitor(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "notes", "lab", "tron_pool", "evm.py"))
	if err != nil {
		t.Skip("the monitor is in another repository")
	}
	tron, err := os.ReadFile(filepath.Join("..", "..", "notes", "lab", "tron_pool", "watch.py"))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range payNetworks {
		if !n.EVM {
			_, part, ok := strings.Cut(string(tron), `"`+n.Name+`": (`)
			if part, _, _ = strings.Cut(part, ")"); !ok || !strings.Contains(part, `"`+n.asset("USDT").Contract+`"`) {
				t.Fatal(n.Name)
			}
			continue
		}
		_, part, ok := strings.Cut(string(raw), `"`+n.Name+`": dict(`)
		part, _, _ = strings.Cut(part, "}),")
		for _, a := range n.Assets {
			if !ok || a.Contract != "" && !strings.Contains(part, `"`+a.Name+`": ("`+a.Contract+`"`) || a.Contract == "" && !strings.Contains(part, `coin="`+a.Name+`"`) {
				t.Fatal(n.Name, a)
			}
		}
	}
}

func TestReceiverProofEthereum(t *testing.T) {
	key, err := btcec.NewPrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	defer key.Zero()
	h := sha3.NewLegacyKeccak256()
	h.Write(key.PubKey().SerializeUncompressed()[1:])
	addr := "0x" + hex.EncodeToString(h.Sum(nil)[12:])
	c := console{Origin: "https://console.example.test", TronWatchStore: "st1111111111111111"}
	slot := poolReceiver{Number: 1, Address: addr, Deadline: 1300, Challenge: "00112233445566778899aabbccddeeff"}
	message := c.receiverMessage(&poolSnapshot{Mode: "BSC Testnet", Store: c.TronWatchStore}, slot, 1000)
	if !strings.Contains(message, "(BSC testnet)") {
		t.Fatal(message)
	}
	sign := func(name string) string {
		h.Reset()
		fmt.Fprintf(h, "\x19%s Signed Message:\n%d%s", name, len(message), message)
		compact := ecdsa.SignCompact(key, h.Sum(nil), false)
		return "0x" + hex.EncodeToString(append(compact[1:], compact[0]))
	}
	net, sig := networkNamed("BSC Testnet"), sign("Ethereum")
	if !receiverSigned(net, addr, message, sig) || !receiverSigned(net, "0x"+strings.ToUpper(addr[2:]), message, sig) {
		t.Fatal("valid proof rejected")
	}
	other := c.receiverMessage(&poolSnapshot{Mode: "Sepolia", Store: c.TronWatchStore}, slot, 1000)
	if receiverSigned(net, addr, message, sign("TRON")) || receiverSigned(net, addr, other, sig) || receiverSigned(net, evm, message, sig) || receiverSigned(networkNamed(shasta), addr, message, sig) {
		t.Fatal("wrong proof accepted")
	}
	slot.Address = tron
	if c.receiverMessage(&poolSnapshot{Mode: "Sepolia", Store: c.TronWatchStore}, slot, 1000) != "" {
		t.Fatal("a TRON address on Ethereum")
	}
	if c.receiverMessage(&poolSnapshot{Store: c.TronWatchStore}, slot, 1000) != "" {
		t.Fatal("no network")
	}
}

func TestChoiceWhenAMonitorIsDown(t *testing.T) {
	x, pools := newChoiceRig(t)
	id := x.open("A")
	x.offers(id) // Sepolia is still offered from the cache
	pools["Sepolia"].gone = true
	x.pick(id, "Sepolia", "ETH", 503)
	if b := x.pick(id, "BSC Testnet", "BNB", 200); b["Asset"] != "BNB" {
		t.Fatal("locked to a network that is down", b)
	}
	// Once reserved, silence never releases the choice.
	pools["BSC Testnet"].gone = true
	x.b.call("test-choose", map[string]string{"Link": id, "Network": viaBitcart, "Asset": "BTC"}, 502)
}

func TestOneAddressPerEVMNetwork(t *testing.T) {
	x, pools := newChoiceRig(t)
	c, id := x.s.console, x.s.console.Users[0].Store
	pools["Sepolia"].address = "0x" + strings.Repeat("aB", 20)
	ctx := context.Background()
	same := "0x" + strings.Repeat("Ab", 20)
	bsc := networkNamed("BSC Testnet")
	if err := c.usedOnAnother(ctx, bsc, id, "owner", same); err != usedElsewhere {
		t.Fatal(err)
	}
	if err := c.usedOnAnother(ctx, networkNamed("Sepolia"), id, "owner", same); err != nil {
		t.Fatal("its own network", err)
	}
	if err := c.usedOnAnother(ctx, bsc, id, "owner", evm[:40]+"11"); err != nil {
		t.Fatal(err)
	}
	pools["Sepolia"].gone = true
	if err := c.usedOnAnother(ctx, bsc, id, "owner", same); err != networksBusy {
		t.Fatal(err)
	}
	// A ledger filled by hand can still share one. Neither network is offered.
	pools["Sepolia"].gone, pools["BSC Testnet"].address = false, same
	if got := x.offers(x.open("A")); strings.Contains(got, "Sepolia") || strings.Contains(got, "BSC") || !strings.Contains(got, shasta) {
		t.Fatal(got)
	}
}

func TestBuyersDoNotBlockEachOther(t *testing.T) {
	x, _ := newChoiceRig(t)
	a, b := x.open("A"), x.open("B")
	for range 4 { // stuck requests of one link, and of unknown links
		if _, ok := x.s.console.buyer(a); !ok {
			t.Fatal("refused too early")
		}
		x.s.console.reader()
	}
	x.b.call("test-invoice", map[string]string{"Link": a}, 502)
	x.b.call("test-invoice", map[string]string{"Link": b}, 200)
	done, _ := x.s.console.buyer(b)
	done()
	if x.s.console.buyers[b] != 0 || len(x.s.console.buyers) != 1 {
		t.Fatal(x.s.console.buyers)
	}
	// Missing prices are asked for once, not once per page load.
	x.prices, x.other = [2][2]string{}, nil
	before := x.asked
	x.now = x.now.Add(11 * time.Minute)
	for range 5 {
		x.offers(b)
	}
	if x.asked-before != 1 {
		t.Fatal("price requests", x.asked-before)
	}
}

// newLiveRig is the same store on the main networks.
func newLiveRig(t *testing.T) (*tronRig, map[string]*paymentPool) {
	x, _ := newChoiceRig(t)
	c := x.s.console
	c.Network, c.pools = "mainnet", map[string]tronPool{}
	pools := map[string]*paymentPool{}
	for _, name := range []string{tronMain, "Ethereum", "BSC"} {
		pools[name] = &paymentPool{now: x.s.now, bills: map[string]*testBill{}, network: name}
		c.pools[name] = pools[name]
	}
	c.pool = pools[tronMain]
	delete(c.pools, tronMain)
	x.b.h = x.s.handler()
	return x, pools
}

func TestMainNetworksPayment(t *testing.T) {
	x, pools := newLiveRig(t)
	id := x.open("A")
	want := "TRON/USDT 14.71, TRON/TRX 50.00, Ethereum/USDT 14.71, Ethereum/USDC 13.45, Ethereum/ETH 0.00845, " +
		"BSC/USDT 14.71, BSC/USDC 13.45, BSC/BNB 0.0288, Bitcart/BTC , Bitcart/LTC "
	if got := x.offers(id); got != want {
		t.Fatal(got)
	}
	if link := x.s.tronCheckout(id); !strings.HasSuffix(link, "/console/pay.html#"+id) {
		t.Fatal(link)
	}
	// Test networks do not exist here.
	for _, name := range []string{shasta, "Sepolia", "BSC Testnet"} {
		x.pick(id, name, "USDT", 422)
	}
	for i, c := range []struct{ network, asset, contract string }{
		{tronMain, "USDT", "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t"}, {"Ethereum", "USDT", "0xdac17f958d2ee523a2206206994597c13d831ec7"},
		{"BSC", "USDC", "0x8ac76a51cc950d9822d68b83fe1ad97b32cd580d"}, {"BSC", "BNB", ""},
	} {
		id := x.open(fmt.Sprint("L", i))
		if b := x.pick(id, c.network, c.asset, 200); b["Network"] != c.network || b["Contract"] != c.contract {
			t.Fatal(b)
		}
		bill := pools[c.network].bills[tronRef(id)]
		bill.State, bill.Received, bill.Transfers = "Paid", bill.Expected, []string{strings.Repeat("a", 64)}
		x.want(id, "paid", "12.50")
	}
	// A quote of a test network never settles on a live console.
	var rec payRecord
	x.s.j.get("pay/"+id, &rec)
	for _, name := range []string{shasta, "Sepolia"} {
		rec.Tron.Quote = &tronQuote{Network: name, Asset: "USDT", Expected: "14.71", At: 1}
		if err := x.s.j.put("pay/"+id, rec); err != nil {
			t.Fatal(err)
		}
		if code, _ := x.call("GET", "/v1/payments/"+id, x.key, "", nil); code != 502 {
			t.Fatal(name, code)
		}
	}
}

func TestMainNetworksPages(t *testing.T) {
	x, _ := newLiveRig(t)
	get := func(file string) (int, string) {
		w := httptest.NewRecorder()
		x.b.h.ServeHTTP(w, httptest.NewRequest("GET", "https://console.example.test/console/"+file, nil))
		return w.Code, w.Body.String()
	}
	code, page := get("pay.html")
	if code != 200 || !strings.Contains(page, `data-mainnet="true"`) || !strings.Contains(page, `src="pay.js"`) || strings.Contains(strings.ToLower(page), "test network") ||
		strings.Contains(page, "Test ") || strings.Contains(page, "test tokens") || strings.Contains(page, "mainnet funds") {
		t.Fatal(code, page)
	}
	if code, _ := get("pay.js"); code != 200 {
		t.Fatal(code)
	}
	if code, _ := get("shasta.html"); code != 404 {
		t.Fatal(code)
	}
	x.b.call("test-invoice", map[string]string{"Link": strings.Repeat("c", 48)}, 404)
	c := x.s.console
	message := c.receiverMessage(&poolSnapshot{Mode: "BSC", Store: c.TronWatchStore},
		poolReceiver{Number: 1, Address: "0x" + strings.Repeat("1", 40), Deadline: 1300, Challenge: "00112233445566778899aabbccddeeff"}, 1000)
	if !strings.Contains(message, "(BSC main network)") {
		t.Fatal(message)
	}
	// A proof made for a test network is worthless here.
	if c.receiverMessage(&poolSnapshot{Mode: "BSC Testnet", Store: c.TronWatchStore},
		poolReceiver{Number: 1, Address: "0x" + strings.Repeat("1", 40), Deadline: 1300, Challenge: "00112233445566778899aabbccddeeff"}, 1000) != "" {
		t.Fatal("test proof")
	}
}

func TestMainNetworksRefuseTestInvoices(t *testing.T) {
	x, pools := newLiveRig(t)
	c := x.s.console
	code := token(32)
	c.Users[0].Digest = hash(code)
	x.b.call("login", map[string]string{"name": c.Users[0].Name, "code": code}, 200)
	x.b.store = c.Users[0].Store
	for _, action := range []string{"invoice", "quickInvoice", "track"} {
		x.b.call("pool-change", poolCommand{Action: action, Revision: 1, Order: "A1", Asset: "TRX", Expected: "5"}, 422)
	}
	if len(pools[tronMain].bills) != 0 {
		t.Fatal("reserved")
	}
}

func TestAbortedRequestHidesNoCoins(t *testing.T) {
	x, _ := newChoiceRig(t)
	st := x.s.console.Users[0].Store
	gone, leave := context.WithCancel(context.Background())
	leave()
	if got := x.s.readyNetworks(gone, st); len(got) != 3 {
		t.Fatal(got)
	}
}

func TestReadyAsksAgainSoonAfterAnError(t *testing.T) {
	x, pools := newChoiceRig(t)
	st, ctx := x.s.console.Users[0].Store, context.Background()
	pools["Sepolia"].down = true
	if got := x.s.readyNetworks(ctx, st); len(got) != 2 {
		t.Fatal(got)
	}
	pools["Sepolia"].down = false
	x.now = x.now.Add(3 * time.Second)
	if got := x.s.readyNetworks(ctx, st); len(got) != 3 {
		t.Fatal(got)
	}
}

func TestHeldAmountCostsACentMore(t *testing.T) {
	x, pools := newChoiceRig(t)
	x.p.held = map[string]bool{"14.71": true, "14.72": true}
	id := x.open("A")
	if b := x.pick(id, shasta, "USDT", 200); b["Expected"] != "14.73" || b["Due"] != "14.73" {
		t.Fatal(b)
	}
	b := x.bill(id)
	b.State, b.Received, b.Transfers = "Paid", b.Expected, []string{strings.Repeat("a", 64)}
	x.want(id, "paid", "12.50") // the price itself did not change
	// At most two per cent, and then the choice is open again.
	x.p.held = map[string]bool{}
	for i := range 60 {
		x.p.held[fmt.Sprintf("%.2f", 14.71+float64(i)/100)] = true
	}
	id = x.open("B")
	x.pick(id, shasta, "USDT", 422)
	var rec payRecord
	if x.s.j.get("pay/"+id, &rec); rec.Tron.Quote != nil {
		t.Fatal(rec.Tron.Quote)
	}
	pools["BSC Testnet"].held = map[string]bool{"0.0288": true}
	if b := x.pick(id, "BSC Testnet", "BNB", 200); b["Expected"] != "0.02881" {
		t.Fatal(b)
	}
	for _, c := range []struct {
		expected string
		n        int64
		want     string
	}{{"0.02", 1, "0.03"}, {"0.02", 2, ""}, {"5.00", 10, "5.10"}, {"5.00", 11, ""}} {
		if got, ok := raised(c.expected, payAsset{Places: 2}, c.n); ok != (c.want != "") || ok && got != c.want {
			t.Fatal(c, got, ok)
		}
	}
}

func TestSharedAddressCannotBeReserved(t *testing.T) {
	x, pools := newChoiceRig(t)
	same := "0x" + strings.Repeat("a", 40)
	pools["Sepolia"].address, pools["BSC Testnet"].address = same, strings.ToUpper(same[:2])+strings.ToUpper(same[2:])
	id := x.open("A")
	x.pick(id, "Sepolia", "ETH", 503) // a request that the page would not send
	if pools["Sepolia"].opened != 0 {
		t.Fatal("reserved")
	}
	x.pick(id, shasta, "TRX", 200)
}

// The webhook server of one store hangs. Another store must not notice.
func TestSlowWebhookDelaysOnlyItsStore(t *testing.T) {
	r := newRig(t)
	stop := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { <-stop }))
	defer slow.Close()
	defer close(stop)
	told := make(chan bool, 1)
	quick := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { told <- true }))
	defer quick.Close()
	put := func(k string, v any) {
		if err := r.s.j.put(k, v); err != nil {
			t.Fatal(err)
		}
	}
	put("store/a", payStore{ID: "a", Hooks: []webhook{{ID: "h", URL: slow.URL, Secret: "x"}}})
	put("store/b", payStore{ID: "b", Hooks: []webhook{{ID: "h", URL: quick.URL, Secret: "x"}}})
	for i := range 100 {
		put(fmt.Sprint("out/a", i), delivery{Store: "a", Hook: "h", Payment: fmt.Sprint("p", i)})
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.s.deliver(ctx)
	time.Sleep(200 * time.Millisecond) // the first store already waits
	put("out/b", delivery{Store: "b", Hook: "h", Payment: "q"})
	start := time.Now()
	r.s.deliver(ctx)
	select {
	case <-told:
	default:
		t.Fatal("not told")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatal(d)
	}
}
