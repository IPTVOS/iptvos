package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// A TRON payment belongs to this gateway. The monitor watches the chain and
// decides whether it is paid. Bitcart only supplies the exchange rate.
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

// tronRates reads both prices through the store's own rate source. A wrong
// source must not sell an order for a fraction of its price, so a stablecoin
// far from its peg counts as no price.
func (s *server) tronRates(ctx context.Context, st payStore, currency string) (*tronRate, error) {
	key := st.ID + "/" + currency
	if v, ok := s.tronPrices.Load(key); ok && s.now().Sub(v.(*tronRate).at) < time.Minute {
		return v.(*tronRate), nil
	}
	noPrice := &apiErr{http.StatusServiceUnavailable, "no_price", "Prices are not available right now. Try again in a few minutes"}
	if !upstreamID.MatchString(st.Bitcart) {
		return nil, noPrice
	}
	var result struct{ Rates []struct{ Rate string } }
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err := s.b.do(ctx, http.MethodGet, "/stores/"+st.Bitcart+"/rates?currencies="+url.QueryEscape("USDT_"+currency+",TRX_"+currency), nil, &result); err != nil || len(result.Rates) != 2 {
		return nil, noPrice
	}
	out := &tronRate{at: s.now()}
	for i, to := range []**big.Rat{&out.usdt, &out.trx} {
		raw := result.Rates[i].Rate
		if n, ok := new(big.Rat).SetString(raw); ok && decimalValue.MatchString(raw) && n.Sign() > 0 {
			*to = n
		}
	}
	peg := map[string][2]*big.Rat{"USD": {big.NewRat(9, 10), big.NewRat(11, 10)}, "EUR": {big.NewRat(1, 2), big.NewRat(3, 2)}}
	if p, ok := peg[currency]; ok && out.usdt != nil && (out.usdt.Cmp(p[0]) < 0 || out.usdt.Cmp(p[1]) > 0) {
		out.usdt = nil
	}
	if out.usdt == nil && out.trx == nil {
		return nil, noPrice
	}
	s.tronPrices.Store(key, out)
	return out, nil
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
	rates, err := s.tronRates(ctx, st, rec.Currency)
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
	rates, err := s.tronRates(ctx, st, rec.Currency)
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
