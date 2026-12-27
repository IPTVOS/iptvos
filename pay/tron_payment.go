package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// A TRON payment belongs to this gateway. The monitor watches the chain and
// decides whether it is paid. Bitcart takes no part in it.
// Testnet only: it follows the same switch as the receiver pool.
type tronTerms struct {
	Until    int64      `json:"until"` // a coin can be chosen until then
	Redirect string     `json:"redirect,omitempty"`
	Quote    *tronQuote `json:"quote,omitempty"`
}
type tronQuote struct {
	Asset    string `json:"asset"` // TRX or USDT
	Expected string `json:"expected"`
	Rate     string `json:"rate"` // price of one coin in the payment currency
	At       int64  `json:"at"`
}
type tronRate struct {
	usdt, trx *big.Rat
	at        time.Time
}

const tronChoice = 30 * time.Minute

var tronAssets = map[string]string{"USDT": "TRC20", "TRX": "TRX"}

func (s *server) tronPayments(st payStore) bool {
	c := s.console
	return c != nil && c.TronPayments && c.TronWatchStore != "" && c.poolAvailable(s, st)
}

// tronRef names the monitor's invoice. The buyer's link never appears there.
func tronRef(id string) string { return "pay-" + hash("tron/" + id)[:28] }

func (s *server) tronCheckout(id string) string {
	return s.console.Origin + "/console/shasta.html#" + id
}

// newTronPayment opens a payment without reserving a receiver. An abandoned
// checkout must not use up the pool.
func (s *server) newTronPayment(st *payStore, k, h, amount, currency, order, redirect string) (any, error) {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	now := s.now()
	rec := payRecord{Tron: &tronTerms{Until: now.Add(tronChoice).Unix(), Redirect: redirect}, Amount: amount, Currency: currency,
		Created: now.Unix(), Store: st.ID, Order: order, Hash: h}
	v := s.tronInvoice(id, &rec, nil)
	out, err := s.paymentView(v, order)
	if err != nil {
		return nil, err
	}
	rec.Seen, rec.Exception = out.Status+" "+out.Paid, v.Exception
	if err := s.j.putIndexed("pay/"+id, rec, k, id); err != nil {
		return nil, err
	}
	return out, nil
}

// tronBill reads the monitor's invoice, or opens it when quote is given.
func (s *server) tronBill(ctx context.Context, id string, rec *payRecord, quote *tronQuote) (*poolSnapshot, *testBill, error) {
	c := s.console
	if c == nil || c.pool == nil || c.Network != "testnet" || c.TronWatchStore != rec.Store {
		return nil, nil, errUpstream
	}
	in := poolCommand{Action: "payment", Order: tronRef(id)}
	want := rec.Tron.Quote
	if quote != nil {
		want = quote
		in.Asset, in.Expected = tronAssets[quote.Asset], quote.Expected
	}
	view, err := c.pool.Apply(ctx, rec.Store, "gateway", in)
	if err == unknownOrder || err == noReceiver {
		return nil, nil, err
	}
	if err != nil || view == nil || view.Store != rec.Store || view.Mode != "Shasta" || len(view.Bills) != 1 {
		return nil, nil, errUpstream
	}
	b := &view.Bills[0]
	if want == nil || b.Order != in.Order || b.Asset != want.Asset || !sameAmount(b.Expected, want.Expected) || !tronContract(*b) {
		slog.Error("tron invoice does not match its payment", "payment", id)
		return nil, nil, errUpstream
	}
	return view, b, nil
}

func tronContract(b testBill) bool {
	return b.Asset == "TRX" && b.Contract == "" || b.Asset == "USDT" && b.Contract == "TG3XXyExBkPp9nzdajDZsozEu4BkaSJozs"
}

// tronState is the payment's state and, once a coin is chosen, its invoice.
func (s *server) tronState(ctx context.Context, id string, rec *payRecord) (*bcInvoice, *poolSnapshot, *testBill, error) {
	if s.console == nil {
		return nil, nil, nil, errUpstream
	}
	if rec.Tron.Quote == nil {
		return s.tronInvoice(id, rec, nil), nil, nil, nil
	}
	view, b, err := s.tronBill(ctx, id, rec, nil)
	if err != nil && err != unknownOrder {
		return nil, nil, nil, err
	}
	return s.tronInvoice(id, rec, b), view, b, nil
}

// tronInvoice puts a TRON payment into the terms every other payment uses, so
// webhooks, reports and the API need no second path.
func (s *server) tronInvoice(id string, rec *payRecord, b *testBill) *bcInvoice {
	v := &bcInvoice{ID: id, Checkout: s.tronCheckout(id), Price: rec.Amount, Currency: rec.Currency, SentPrice: "0", Exception: "none", Status: "pending"}
	if b == nil {
		if s.now().Unix() >= rec.Tron.Until {
			v.Status = "expired"
		}
		return v
	}
	v.PaymentID = "tron"
	method, _ := json.Marshal(map[string]string{"id": "tron", "currency": b.Asset})
	v.Payments = []json.RawMessage{method}
	v.TxHashes = b.Transfers
	v.SentPrice = tronPaid(rec.Amount, b.Received, b.Expected)
	switch b.State {
	case "Waiting", "Monitoring", "Pending":
	case "Received":
		v.Status = "paid"
	case "Paid":
		v.Status = "complete"
	case "Expired":
		v.Status = "expired"
	default: // Review: a person has to look at the transfer
		v.Status = "invalid"
		v.Exception = "review"
	}
	if v.Status != "invalid" {
		switch b.Exception {
		case "Underpayment":
			v.Exception = "paid_partial"
		case "Overpayment":
			v.Exception = "paid_over"
		case "Late payment":
			v.Exception = "paid_late"
		}
	}
	return v
}

// tronPaid is the received share of the price, rounded down to a cent.
func tronPaid(price, received, expected string) string {
	p, ok1 := new(big.Rat).SetString(price)
	r, ok2 := new(big.Rat).SetString(received)
	e, ok3 := new(big.Rat).SetString(expected)
	if !ok1 || !ok2 || !ok3 || r.Sign() <= 0 || e.Sign() <= 0 {
		return "0"
	}
	r.Mul(r, p).Quo(r, e).Mul(r, big.NewRat(100, 1))
	return new(big.Rat).SetFrac(new(big.Int).Quo(r.Num(), r.Denom()), big.NewInt(100)).FloatString(2)
}

// tronAmount converts a price, rounded up to two decimals of the coin.
func tronAmount(price string, rate *big.Rat) (string, bool) {
	p, ok := new(big.Rat).SetString(price)
	if !ok || p.Sign() <= 0 || rate == nil || rate.Sign() <= 0 {
		return "", false
	}
	p.Quo(p, rate).Mul(p, big.NewRat(100, 1))
	n := new(big.Int).Add(p.Num(), new(big.Int).Sub(p.Denom(), big.NewInt(1)))
	out := new(big.Rat).SetFrac(n.Quo(n, p.Denom()), big.NewInt(100)).FloatString(2)
	return out, watchAmount.MatchString(out) && watchNonzero.MatchString(out)
}

var errNoPrice = &apiErr{http.StatusServiceUnavailable, "no_price", "Prices are not available right now. Try again in a few minutes"}

// tronRates reads both prices from two independent public sources. Bitcart
// only prices the coins that it runs itself. One wrong source must not sell an
// order for a fraction of its price: a coin on which they disagree by more
// than 2 % has no price, and so has a stablecoin far from its peg.
func (s *server) tronRates(ctx context.Context, currency string) (*tronRate, error) {
	var old *tronRate
	if v, ok := s.tronPrices.Load(currency); ok {
		old = v.(*tronRate)
		if s.now().Sub(old.at) < time.Minute {
			return old, nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	other := make(chan tronRate, 1)
	go func() { other <- s.coinbasePrices(ctx, currency) }()
	first := s.coingeckoPrices(ctx, currency)
	second := <-other
	out := &tronRate{usdt: agreed(first.usdt, second.usdt), trx: agreed(first.trx, second.trx), at: s.now()}
	peg := map[string][2]*big.Rat{"USD": {big.NewRat(9, 10), big.NewRat(11, 10)}, "EUR": {big.NewRat(1, 2), big.NewRat(3, 2)}}
	if p, ok := peg[currency]; ok && out.usdt != nil && (out.usdt.Cmp(p[0]) < 0 || out.usdt.Cmp(p[1]) > 0) {
		out.usdt = nil
	}
	if out.usdt == nil && out.trx == nil {
		// A short outage of a source keeps the last agreed price for 10 minutes.
		silent := first.usdt == nil && first.trx == nil || second.usdt == nil && second.trx == nil
		if silent && old != nil && s.now().Sub(old.at) < 10*time.Minute {
			return old, nil
		}
		return nil, errNoPrice
	}
	s.tronPrices.Store(currency, out)
	return out, nil
}

func agreed(a, b *big.Rat) *big.Rat {
	if a == nil || b == nil {
		return nil
	}
	gap := new(big.Rat).Sub(a, b)
	if gap.Abs(gap).Cmp(new(big.Rat).Mul(a, big.NewRat(2, 100))) > 0 {
		return nil
	}
	return a
}

func (s *server) price(ctx context.Context, link string, v any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return false
	}
	res, err := s.hc.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(v) == nil
}

// Coinbase sends some prices with 30 or more decimals.
var priceValue = regexp.MustCompile(`^[0-9]{1,12}(\.[0-9]{1,80})?$`)

func positive(raw string) *big.Rat {
	n, ok := new(big.Rat).SetString(raw)
	if !ok || !priceValue.MatchString(raw) || n.Sign() <= 0 {
		return nil
	}
	return n
}

func (s *server) coingeckoPrices(ctx context.Context, currency string) (out tronRate) {
	k := strings.ToLower(currency)
	var v map[string]map[string]json.Number
	if s.price(ctx, s.priceHosts[0]+"/api/v3/simple/price?ids=tether,tron&vs_currencies="+url.QueryEscape(k), &v) {
		out.usdt, out.trx = positive(v["tether"][k].String()), positive(v["tron"][k].String())
	}
	return out
}

func (s *server) coinbasePrices(ctx context.Context, currency string) (out tronRate) {
	for base, to := range map[string]**big.Rat{"USDT": &out.usdt, "TRX": &out.trx} {
		var v struct {
			Data struct{ Amount, Base, Currency string }
		}
		if s.price(ctx, s.priceHosts[1]+"/v2/prices/"+base+"-"+url.PathEscape(currency)+"/spot", &v) && v.Data.Base == base && v.Data.Currency == currency {
			*to = positive(v.Data.Amount)
		}
	}
	return out
}

func (r *tronRate) of(asset string) *big.Rat {
	if asset == "USDT" {
		return r.usdt
	}
	return r.trx
}

type tronOffer struct{ Asset, Amount string }
type tronView struct {
	Bill     testBill
	Current  bool
	Now      int64
	Merchant string
	Price    string
	Redirect string      `json:",omitempty"`
	Offers   []tronOffer `json:",omitempty"`
}

// tronPage serves the buyer's page. asset is empty for a plain refresh.
// Whoever holds the random link may choose a coin, never an amount.
func (s *server) tronPage(ctx context.Context, id, asset string) (any, error) {
	defer s.lock("pay/" + id)()
	var rec payRecord
	var st payStore
	if !s.j.get("pay/"+id, &rec) || rec.Tron == nil || !s.j.get("store/"+rec.Store, &st) {
		return nil, errNotFound
	}
	v, snap, b, err := s.tronState(ctx, id, &rec)
	if err != nil {
		return nil, err
	}
	if b == nil && v.Status == "pending" && asset != "" {
		if snap, b, err = s.chooseTron(ctx, id, &rec, st, asset); err != nil {
			return nil, err
		}
		v = s.tronInvoice(id, &rec, b)
	}
	view, err := s.paymentView(v, rec.Order)
	if err != nil {
		return nil, err
	}
	if err := s.recordUpdate(id, rec, v, view); err != nil {
		return nil, err
	}
	out := tronView{Now: s.now().Unix(), Current: true, Merchant: st.Name, Price: rec.Amount + " " + rec.Currency, Redirect: rec.Tron.Redirect}
	if b != nil {
		out.Current, out.Now = snap.Current, snap.Now
		out.Bill = buyerBill(*b, snap)
		out.Bill.Order = rec.Order
		return out, nil
	}
	out.Bill = testBill{Order: rec.Order, State: "Choose", Opened: rec.Created, Expires: rec.Tron.Until}
	if v.Status == "expired" {
		out.Bill.State = "Closed"
		return out, nil
	}
	if !s.tronPayments(st) {
		return out, nil // no offers: the page says that no coin is ready
	}
	rates, err := s.tronRates(ctx, rec.Currency)
	if err != nil {
		return out, nil
	}
	for _, a := range []string{"USDT", "TRX"} {
		if n, ok := tronAmount(rec.Amount, rates.of(a)); ok {
			out.Offers = append(out.Offers, tronOffer{a, n})
		}
	}
	return out, nil
}

// chooseTron fixes the quote and reserves a receiver. The caller holds the
// payment lock. The quote is stored first: if the answer is lost, the next
// request finds the same invoice instead of reserving a second address.
func (s *server) chooseTron(ctx context.Context, id string, rec *payRecord, st payStore, asset string) (*poolSnapshot, *testBill, error) {
	if tronAssets[asset] == "" {
		return nil, nil, bad("asset", "Choose USDT or TRX.")
	}
	if !s.tronPayments(st) {
		return nil, nil, bad("store_paused", "This store cannot take payments right now.")
	}
	rates, err := s.tronRates(ctx, rec.Currency)
	if err != nil {
		return nil, nil, err
	}
	expected, ok := tronAmount(rec.Amount, rates.of(asset))
	if !ok {
		return nil, nil, bad("asset", "This coin has no price right now. Choose the other one.")
	}
	quote := &tronQuote{Asset: asset, Expected: expected, Rate: rates.of(asset).FloatString(8), At: s.now().Unix()}
	before := rec.Tron.Quote
	terms := *rec.Tron
	terms.Quote = quote
	rec.Tron = &terms
	if err := s.j.put("pay/"+id, *rec); err != nil {
		return nil, nil, err
	}
	snap, b, err := s.tronBill(ctx, id, rec, quote)
	if err == noReceiver {
		// Definite: nothing was reserved.
		terms.Quote = before
		if err := s.j.put("pay/"+id, *rec); err != nil {
			return nil, nil, err
		}
	}
	return snap, b, err
}

func (c *console) tronChoose(s *server, r *http.Request) (any, error) {
	var in struct{ Link, Asset string }
	if !c.TronPayments || c.Network != "testnet" || decodeConsole(r, &in) != nil || !billLink.MatchString(in.Link) || in.Asset == "" {
		return nil, errNotFound
	}
	done, ok := c.reader()
	if !ok {
		return nil, errUpstream
	}
	defer done()
	return s.tronPage(r.Context(), in.Link, in.Asset)
}

func (c *console) reader() (func(), bool) {
	select {
	case c.billReaders <- struct{}{}:
		return func() { <-c.billReaders }, true
	default:
		return nil, false
	}
}

// An API payment of the pool's store. Console sales and hosted plans keep
// their Bitcart path.
func (s *server) tronOrder(st payStore, line *sale, recipient, idem string) bool {
	return line == nil && recipient == "" && !strings.HasPrefix(idem, "console/") && !strings.HasPrefix(idem, "hosted/") && s.tronPayments(st)
}
