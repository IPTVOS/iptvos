package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// paymentPool answers like the monitor's payment command.
type paymentPool struct {
	now     func() time.Time
	bills   map[string]*testBill
	opened  int
	full    bool
	down    bool
	lose    bool // reserve, then lose the answer
	stopped bool // the scanner is behind
	network string
	views   int
	gone    bool // no process behind the socket
	address string
	held    map[string]bool // amounts that no free receiver takes
}

func (p *paymentPool) Apply(ctx context.Context, store, actor string, in poolCommand) (*poolSnapshot, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if p.gone {
		return nil, monitorDown
	}
	if p.down {
		return nil, io.EOF
	}
	net := p.net()
	if in.Action == "view" {
		p.views++
		slot := poolReceiver{Number: 1, State: "Available", Address: p.address}
		if p.full {
			slot.State = "Reserved"
		}
		return &poolSnapshot{Store: store, Mode: net.Name, Current: !p.stopped, Revision: 1, Slots: []poolReceiver{slot}}, nil
	}
	if in.Action != "payment" || actor != "gateway" || !strings.HasPrefix(in.Order, "pay-") || len(in.Order) != 32 {
		return nil, errNotFound
	}
	b := p.bills[in.Order]
	if b == nil {
		if in.Expected == "" {
			return nil, unknownOrder
		}
		if p.full {
			return nil, noReceiver
		}
		if p.held[in.Expected] {
			return nil, amountHeld
		}
		p.opened++
		at := p.now().Unix()
		b = &testBill{Order: in.Order, State: "Waiting", Address: "TReceiver", Expected: in.Expected, Received: "0", Due: in.Expected, Opened: at, Expires: at + 1800, Until: at + 2400}
		for _, a := range net.Assets {
			if a.Wire == in.Asset {
				b.Asset, b.Contract = a.Name, a.Contract
			}
		}
		p.bills[in.Order] = b
		if p.lose {
			return nil, io.EOF
		}
	}
	return &poolSnapshot{Store: store, Mode: net.Name, Now: p.now().Unix(), Current: !p.stopped, Bills: []testBill{*b}}, nil
}

func (p *paymentPool) net() *payNetwork {
	if p.network == "" {
		return networkNamed(shasta)
	}
	return networkNamed(p.network)
}

type tronRig struct {
	*rig
	// USDT and TRX at each price source. Empty means no answer.
	prices [2][2]string
	asked  int               // price requests at the first source
	other  map[string]string // ETH, BNB, USDC: both sources agree
	b      *consoleBrowser
	p      *paymentPool
	key    string
	now    time.Time
	told   chan string
}

func newTronRig(t *testing.T) *tronRig {
	r, b, _ := consoleRig(t)
	x := &tronRig{rig: r, b: b, now: time.Now().Truncate(time.Second), told: make(chan string, 20)}
	r.s.now = func() time.Time { return x.now }
	x.p = &paymentPool{now: r.s.now, bills: map[string]*testBill{}}
	c := r.s.console
	id := c.Users[0].Store
	c.Network, c.TronWatchStore, c.TronPayments, c.pool = "testnet", id, true, x.p
	b.h = r.s.handler()
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, q *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(q.Body).Decode(&in)
		x.told <- in["payment_id"]
	}))
	t.Cleanup(hook.Close)
	x.prices = [2][2]string{{"0.85", "0.25"}, {"0.851", "0.250100000000000000000000000001"}}
	sources := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case "/api/v3/simple/price":
			x.asked++
			var parts []string
			for i, coin := range []string{"tether", "tron"} {
				if v := x.prices[0][i]; v != "" {
					parts = append(parts, `"`+coin+`":{"eur":`+v+`}`)
				}
			}
			for coin, v := range x.other {
				parts = append(parts, `"`+pricedCoins[coin]+`":{"eur":`+v+`}`)
			}
			_, _ = io.WriteString(w, "{"+strings.Join(parts, ",")+"}")
		case "/v2/prices/ETH-EUR/spot", "/v2/prices/BNB-EUR/spot", "/v2/prices/USDC-EUR/spot":
			base := strings.Split(strings.Split(q.URL.Path, "/")[3], "-")[0]
			if x.other[base] == "" {
				w.WriteHeader(404)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"amount": x.other[base], "base": base, "currency": "EUR"}})
		case "/v2/prices/USDT-EUR/spot", "/v2/prices/TRX-EUR/spot":
			base, v := "USDT", x.prices[1][0]
			if strings.Contains(q.URL.Path, "TRX") {
				base, v = "TRX", x.prices[1][1]
			}
			if v == "" {
				w.WriteHeader(500)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"amount": v, "base": base, "currency": "EUR"}})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(sources.Close)
	r.s.priceHosts = [3]string{sources.URL, sources.URL, sources.URL}
	x.key = "ipk_" + id + "." + token(32)
	st := payStore{ID: id, Name: "Lab", Currency: "EUR", KeyHash: hash(x.key), Hooks: []webhook{{ID: "wh1", URL: hook.URL, Secret: strings.Repeat("s", 20)}}}
	if err := r.s.j.put("store/"+id, st); err != nil {
		t.Fatal(err)
	}
	return x
}

func (x *tronRig) open(order string) string {
	x.t.Helper()
	code, v := x.call("POST", "/v1/payments", x.key, "iptvos:"+order, orderFor(order))
	if code != 200 || v["status"] != "pending" || v["paid_amount"] != "0" || v["amount"] != "12.50" || v["order_id"] != order {
		x.t.Fatal(code, v)
	}
	id := v["id"].(string)
	if v["checkout_url"] != x.s.tronCheckout(id) || !billLink.MatchString(id) {
		x.t.Fatal(v)
	}
	return id
}
func realNow() time.Time                { return time.Now() }
func orderFor(id string) map[string]any { return order(id) }

func (x *tronRig) want(id, status, paid string) {
	x.t.Helper()
	code, v := x.call("GET", "/v1/payments/"+id, x.key, "", nil)
	if code != 200 || v["status"] != status || v["paid_amount"] != paid {
		x.t.Fatalf("got %d %v, wanted %s %s", code, v, status, paid)
	}
}
func (x *tronRig) bill(id string) *testBill { return x.p.bills[tronRef(id)] }

// hooks delivers what is due and counts the calls.
func (x *tronRig) hooks() int {
	x.s.sweep(context.Background())
	x.s.deliver(context.Background())
	n := len(x.told)
	for range n {
		<-x.told
	}
	return n
}
func (x *tronRig) choose(id, asset string, code int) map[string]any {
	x.t.Helper()
	return x.b.call("test-choose", map[string]string{"Link": id, "Asset": asset}, code)
}

func TestTronPaymentPaidOnce(t *testing.T) {
	x := newTronRig(t)
	id := x.open("A")
	if again := x.open("A"); again != id {
		t.Fatal("a repeated request opened another payment")
	}
	if len(x.f.invoices) != 0 || x.p.opened != 0 {
		t.Fatal("nothing may be reserved before a coin is chosen")
	}
	page := x.b.call("test-invoice", map[string]string{"Link": id}, 200)
	offers, _ := json.Marshal(page["Offers"])
	// 12.50 / 0.85 = 14.7058..., rounded up.
	if string(offers) != `[{"Amount":"14.71","Asset":"USDT","Network":"Shasta"},{"Amount":"50.00","Asset":"TRX","Network":"Shasta"}]` || page["Price"] != "12.50 EUR" {
		t.Fatal(page)
	}
	chosen := x.choose(id, "USDT", 200)
	if code, err := qrPNG("TReceiver"); err != nil || chosen["QR"] != code || page["QR"] != nil {
		t.Fatal("the code must hold the shown address, and nothing before a coin is chosen", err)
	}
	v := chosen["Bill"].(map[string]any)
	if v["Address"] != "TReceiver" || v["Expected"] != "14.71" || v["Order"] != "A" || v["Link"] != "" {
		t.Fatal(v)
	}
	// A second click, or another coin, stays on the first reservation.
	x.prices = [2][2]string{{"1", "1"}, {"1", "1"}}
	x.now = x.now.Add(2 * time.Minute)
	if v := x.choose(id, "TRX", 200)["Bill"].(map[string]any); v["Asset"] != "USDT" || v["Expected"] != "14.71" || x.p.opened != 1 {
		t.Fatal(v)
	}
	x.want(id, "pending", "0")
	if n := x.hooks(); n != 0 {
		t.Fatal("choosing a coin is no payment update", n)
	}

	b := x.bill(id)
	b.State, b.Exception, b.Received, b.Due = "Pending", "Underpayment", "7.355", "7.355"
	x.want(id, "pending", "6.25")
	if n := x.hooks(); n != 1 {
		t.Fatal("partial payment", n)
	}
	b.State, b.Exception, b.Received, b.Due, b.Address, b.Delivered = "Paid", "", "14.71", "", "", x.now.Unix()
	b.Transfers = []string{strings.Repeat("a", 64), strings.Repeat("b", 64)}
	x.want(id, "paid", "12.50")
	if n := x.hooks(); n != 1 {
		t.Fatal("paid", n)
	}
	if n := x.hooks(); n != 0 {
		t.Fatal("told twice", n)
	}
	var rec payRecord
	x.s.j.get("pay/"+id, &rec)
	if !rec.Final || rec.Coin != "USDT" || rec.Receipt == nil || !strings.Contains(rec.Receipt.Hashes, strings.Repeat("b", 64)) {
		t.Fatalf("%+v", rec)
	}
	page = x.b.call("test-invoice", map[string]string{"Link": id}, 200)
	if v := page["Bill"].(map[string]any); v["Transfers"] != nil || page["QR"] != nil || page["Redirect"] != "https://panel/o" {
		t.Fatal(page)
	}
}

func TestTronPaymentEndings(t *testing.T) {
	x := newTronRig(t)
	for _, c := range []struct{ order, state, exception, received, status, paid, kept string }{
		{"over", "Paid", "Overpayment", "15.71", "paid", "13.34", "paid_over"},
		{"part", "Expired", "Underpayment", "14.70", "expired", "12.49", "paid_partial"},
		{"late", "Expired", "Late payment", "14.71", "expired", "12.50", "paid_late"},
		{"review", "Review", "", "0", "failed", "0", "review"},
		{"none", "Expired", "", "0", "expired", "0", "none"},
		{"strange", "Something", "", "0", "failed", "0", "review"},
	} {
		id := x.open(c.order)
		x.choose(id, "USDT", 200)
		b := x.bill(id)
		b.State, b.Exception, b.Received = c.state, c.exception, c.received
		x.want(id, c.status, c.paid)
		if n := x.hooks(); n != 1 {
			t.Fatal(c.order, n)
		}
		_, v := x.call("GET", "/v1/payments/"+id, x.key, "", nil)
		if e, _ := v["exception"].(string); (e == c.kept) != (c.kept == "review" || c.kept == "paid_late") {
			t.Fatal(c.order, v)
		}
		var rec payRecord
		x.s.j.get("pay/"+id, &rec)
		if rec.Exception != c.kept || !rec.Final {
			t.Fatalf("%s: %+v", c.order, rec)
		}
	}
}

func TestTronPaymentWithoutChoiceExpires(t *testing.T) {
	x := newTronRig(t)
	id := x.open("A")
	x.now = x.now.Add(tronChoice)
	x.want(id, "expired", "0")
	v := x.choose(id, "USDT", 200)
	if v["Bill"].(map[string]any)["State"] != "Closed" || v["Offers"] != nil || x.p.opened != 0 {
		t.Fatal(v)
	}
	if n := x.hooks(); n != 1 {
		t.Fatal(n)
	}
}

func TestTronPaymentFailures(t *testing.T) {
	x := newTronRig(t)
	id := x.open("A")
	link := map[string]string{"Link": id}
	x.p.full = true
	x.choose(id, "USDT", 422)
	x.p.full = false
	x.choose(id, "BTC", 422)
	// The monitor reserved, the answer was lost: found again, not repeated.
	x.p.lose = true
	x.choose(id, "TRX", 502)
	x.p.lose = false
	if v := x.b.call("test-invoice", link, 200)["Bill"].(map[string]any); v["Asset"] != "TRX" || v["Address"] == "" || x.p.opened != 1 {
		t.Fatal(v)
	}
	// A silent or lagging monitor never changes a payment or shows an address.
	x.p.stopped = true
	if v := x.b.call("test-invoice", link, 200)["Bill"].(map[string]any); v["Address"] != "" {
		t.Fatal(v)
	}
	x.p.down = true
	if code, _ := x.call("GET", "/v1/payments/"+id, x.key, "", nil); code != 502 {
		t.Fatal(code)
	}
	x.now = x.now.Add(48 * time.Hour)
	if n := x.hooks(); n != 0 {
		t.Fatal("changed without evidence", n)
	}
	x.p.down, x.p.stopped = false, false
	// Another invoice under this reference is refused.
	x.bill(id).State, x.bill(id).Expected = "Paid", "1"
	if code, _ := x.call("GET", "/v1/payments/"+id, x.key, "", nil); code != 502 {
		t.Fatal(code)
	}
}

func TestTronPaymentPrices(t *testing.T) {
	x := newTronRig(t)
	id := x.open("A")
	link := map[string]string{"Link": id}
	offers := func() string {
		t.Helper()
		x.now = x.now.Add(61 * time.Second)
		raw, _ := json.Marshal(x.b.call("test-invoice", link, 200)["Offers"])
		return string(raw)
	}
	usdt, trx := `[{"Amount":"14.71","Asset":"USDT","Network":"Shasta"}]`, `[{"Amount":"50.00","Asset":"TRX","Network":"Shasta"}]`
	for _, c := range []struct {
		prices [2][2]string
		want   string
	}{
		{[2][2]string{{"0.01", "0.25"}, {"0.01", "0.25"}}, trx}, // a stablecoin off its peg
		{[2][2]string{{"-1", "0.25"}, {"0.85", "0.25"}}, trx},
		{[2][2]string{{"0.85", "0.25"}, {"0.85", "0.26"}}, usdt}, // sources disagree
		{[2][2]string{{"0.85", "0"}, {"0.86", "0.25"}}, usdt},
		{[2][2]string{{"0.85", "0.25"}, {}}, usdt}, // one silent: the last agreed price
		{[2][2]string{{"0.85", "0.25"}, {"0.9", "0.3"}}, "null"},
	} {
		x.prices = c.prices
		if got := offers(); got != c.want {
			t.Fatal(c, got)
		}
	}
	// An old price is not kept for ever.
	x.prices = [2][2]string{}
	x.now = x.now.Add(9 * time.Minute)
	if got := offers(); got != "null" {
		t.Fatal(got)
	}
	x.choose(id, "USDT", 503)
	if x.p.opened != 0 {
		t.Fatal("reserved without a price")
	}
}

func TestTronPaymentScope(t *testing.T) {
	x := newTronRig(t)
	id := x.open("A")
	if code, v := x.call("GET", "/v1/panel/store", x.key, "", nil); code != 200 || v["ready"] != true {
		t.Fatal(code, v)
	}
	x.b.call("test-choose", map[string]string{"Link": strings.Repeat("b", 48), "Asset": "TRX"}, 404)
	x.b.call("test-choose", map[string]string{"Link": id, "Asset": "TRX", "Amount": "1"}, 404)
	x.b.call("test-choose", map[string]string{"Link": id}, 404)
	// Switched off: open payments stay readable, new ones need a wallet again.
	x.s.console.TronPayments = false
	x.want(id, "pending", "0")
	x.b.call("test-choose", map[string]string{"Link": id, "Asset": "TRX"}, 404)
	if code, v := x.call("POST", "/v1/payments", x.key, "iptvos:B", order("B")); code != 422 {
		t.Fatal(code, v)
	}
	x.s.console.TronPayments = true
	x.s.console.pool = nil // no monitor belongs to this console
	if code, _ := x.call("POST", "/v1/payments", x.key, "iptvos:B", order("B")); code != 422 {
		t.Fatal("no monitor", code)
	}
}
