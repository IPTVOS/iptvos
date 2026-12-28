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
	"sort"
	"strings"
	"sync"
	"time"
)

// A payment with a coin choice belongs to this gateway. The buyer picks a coin
// and a network. A monitor then watches the chain and decides whether it is
// paid, or Bitcart does so for BTC and LTC. The names here say TRON because it
// was the first network, and the journal keeps that key.
// It follows the same switch as the receiver pool.
type tronTerms struct {
	Until    int64      `json:"until"` // a coin can be chosen until then
	Redirect string     `json:"redirect,omitempty"`
	Quote    *tronQuote `json:"quote,omitempty"`
	Upstream string     `json:"upstream,omitempty"` // Bitcart invoice of a BTC or LTC choice
}
type tronQuote struct {
	Network  string `json:"network,omitempty"` // empty means the first one
	Asset    string `json:"asset"`
	Expected string `json:"expected,omitempty"`
	Rate     string `json:"rate,omitempty"` // price of one coin in the payment currency
	At       int64  `json:"at"`
}
type tronRate struct {
	coins map[string]*big.Rat
	at    time.Time
}

const tronChoice = 30 * time.Minute

// Coin -> its id at CoinGecko. Coinbase uses the same symbols as we do.
var pricedCoins = map[string]string{"USDT": "tether", "USDC": "usd-coin", "TRX": "tron", "ETH": "ethereum", "BNB": "binancecoin"}

func (s *server) tronPayments(st payStore) bool {
	c := s.console
	return c != nil && c.TronPayments && c.TronWatchStore != "" && c.poolAvailable(s, st)
}

// tronRef names the monitor's invoice. The buyer's link never appears there.
func tronRef(id string) string { return "pay-" + hash("tron/" + id)[:28] }

func (s *server) tronCheckout(id string) string {
	page := "shasta.html"
	if s.console.live() {
		page = "pay.html"
	}
	return s.console.Origin + "/console/" + page + "#" + id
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
	if c == nil || c.TronWatchStore != rec.Store {
		return nil, nil, errUpstream
	}
	in := poolCommand{Action: "payment", Order: tronRef(id)}
	want := rec.Tron.Quote
	if quote != nil {
		want = quote
	}
	if want == nil {
		return nil, nil, errUpstream
	}
	net := c.network(want.Network)
	pool, asset := c.poolOf(want.Network), net.asset(want.Asset)
	if pool == nil || asset == nil {
		return nil, nil, errUpstream
	}
	if quote != nil {
		in.Asset, in.Expected = asset.Wire, quote.Expected
	}
	view, err := pool.Apply(ctx, rec.Store, "gateway", in)
	if err == unknownOrder || err == noReceiver || err == amountHeld || err == monitorDown {
		return nil, nil, err
	}
	if err != nil || view == nil || view.Store != rec.Store || view.Mode != net.Name || len(view.Bills) != 1 {
		return nil, nil, errUpstream
	}
	b := &view.Bills[0]
	if b.Order != in.Order || b.Asset != want.Asset || !sameAmount(b.Expected, want.Expected) || !net.owns(*b) {
		slog.Error("tron invoice does not match its payment", "payment", id)
		return nil, nil, errUpstream
	}
	b.Network = net.Name
	return view, b, nil
}

// tronState is the payment's state and, once a coin is chosen, its invoice.
func (s *server) tronState(ctx context.Context, id string, rec *payRecord) (*bcInvoice, *poolSnapshot, *testBill, error) {
	if s.console == nil {
		return nil, nil, nil, errUpstream
	}
	if rec.Tron.Quote == nil {
		return s.tronInvoice(id, rec, nil), nil, nil, nil
	}
	if rec.Tron.Quote.Network == viaBitcart {
		return s.bitcartState(ctx, id, rec)
	}
	view, b, err := s.tronBill(ctx, id, rec, nil)
	if err == monitorDown {
		err = errUpstream
	}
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

// tronAmount converts a price, rounded up to so many decimals of the coin.
func tronAmount(price string, rate *big.Rat, places int) (string, bool) {
	p, ok := new(big.Rat).SetString(price)
	if !ok || p.Sign() <= 0 || rate == nil || rate.Sign() <= 0 {
		return "", false
	}
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(places)), nil)
	p.Quo(p, rate).Mul(p, new(big.Rat).SetInt(scale))
	n := new(big.Int).Add(p.Num(), new(big.Int).Sub(p.Denom(), big.NewInt(1)))
	out := new(big.Rat).SetFrac(n.Quo(n, p.Denom()), scale).FloatString(places)
	return out, watchAmount.MatchString(out) && watchNonzero.MatchString(out)
}

var errNoPrice = &apiErr{http.StatusServiceUnavailable, "no_price", "Prices are not available right now. Try again in a few minutes"}

// tronRates reads the prices from two independent public sources. Bitcart
// only prices the coins that it runs itself. One wrong source must not sell an
// order for a fraction of its price: a coin on which they disagree by more
// than 2 % has no price, and so has a stablecoin far from its peg.
func (s *server) tronRates(ctx context.Context, currency string) (*tronRate, error) {
	// One question at a time for everybody, and a short memory for failures.
	s.pricesMu.Lock()
	defer s.pricesMu.Unlock()
	var old *tronRate
	if at, ok := s.noPrices[currency]; ok && s.now().Sub(at) < 10*time.Second {
		return nil, errNoPrice
	}
	if v, ok := s.tronPrices.Load(currency); ok {
		old = v.(*tronRate)
		if s.now().Sub(old.at) < time.Minute {
			return old, nil
		}
	}
	// The answer serves the other buyers too, also when this one leaves.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	other := make(chan tronRate, 1)
	go func() { other <- s.coinbasePrices(ctx, currency) }()
	first := s.coingeckoPrices(ctx, currency)
	second := <-other
	out := &tronRate{coins: map[string]*big.Rat{}, at: s.now()}
	peg := map[string][2]*big.Rat{"USD": {big.NewRat(9, 10), big.NewRat(11, 10)}, "EUR": {big.NewRat(1, 2), big.NewRat(3, 2)}}
	for coin := range pricedCoins {
		v := agreed(first.coins[coin], second.coins[coin])
		p, pegged := peg[currency]
		if v == nil || pegged && strings.HasPrefix(coin, "USD") && (v.Cmp(p[0]) < 0 || v.Cmp(p[1]) > 0) {
			continue
		}
		out.coins[coin] = v
	}
	if len(out.coins) == 0 {
		// A short outage of a source keeps the last agreed price for 10 minutes.
		silent := len(first.coins) == 0 || len(second.coins) == 0
		if silent && old != nil && s.now().Sub(old.at) < 10*time.Minute {
			return old, nil
		}
		if s.noPrices == nil || len(s.noPrices) > 200 {
			s.noPrices = map[string]time.Time{}
		}
		s.noPrices[currency] = s.now()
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

func (s *server) coingeckoPrices(ctx context.Context, currency string) tronRate {
	k := strings.ToLower(currency)
	out := tronRate{coins: map[string]*big.Rat{}}
	var ids []string
	for _, id := range pricedCoins {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var v map[string]map[string]json.Number
	if s.price(ctx, s.priceHosts[0]+"/api/v3/simple/price?ids="+strings.Join(ids, ",")+"&vs_currencies="+url.QueryEscape(k), &v) {
		for coin, id := range pricedCoins {
			if p := positive(v[id][k].String()); p != nil {
				out.coins[coin] = p
			}
		}
	}
	return out
}

func (s *server) coinbasePrices(ctx context.Context, currency string) tronRate {
	out := tronRate{coins: map[string]*big.Rat{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for base := range pricedCoins {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var v struct {
				Data struct{ Amount, Base, Currency string }
			}
			if s.price(ctx, s.priceHosts[1]+"/v2/prices/"+base+"-"+url.PathEscape(currency)+"/spot", &v) && v.Data.Base == base && v.Data.Currency == currency {
				if p := positive(v.Data.Amount); p != nil {
					mu.Lock()
					out.coins[base] = p
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	return out
}

type tronOffer struct {
	Asset, Amount string
	Network       string // empty amount: Bitcart prices the coin when it is chosen
}
type tronView struct {
	Bill     testBill
	Current  bool
	Now      int64
	Merchant string
	Price    string
	Redirect string      `json:",omitempty"`
	Offers   []tronOffer `json:",omitempty"`
	QR       string      `json:",omitempty"` // the address alone, which every wallet can scan
}

// tronPage serves the buyer's page. asset is empty for a plain refresh.
// Whoever holds the random link may choose a coin, never an amount.
func (s *server) tronPage(ctx context.Context, id, network, asset string) (any, error) {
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
		if network == viaBitcart {
			if err := s.chooseCoin(ctx, id, &rec, st, asset); err != nil {
				return nil, err
			}
			if v, snap, b, err = s.bitcartState(ctx, id, &rec); err != nil {
				return nil, err
			}
		} else {
			if snap, b, err = s.chooseTron(ctx, id, &rec, st, network, asset); err != nil {
				return nil, err
			}
			v = s.tronInvoice(id, &rec, b)
		}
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
		if out.Bill = *b; snap.Mode != viaBitcart {
			out.Bill = buyerBill(*b, snap)
		}
		out.Bill.Order = rec.Order
		if out.Bill.Address != "" {
			out.QR = s.addressQR(out.Bill.Address)
		}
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
	ready := s.readyNetworks(ctx, st.ID)
	if len(ready) > 0 {
		if rates, err := s.tronRates(ctx, rec.Currency); err == nil {
			for _, n := range payNetworks {
				for _, a := range n.Assets {
					if amount, ok := tronAmount(rec.Amount, rates.coins[a.Name], a.Places); ok && ready[n.Name] && st.takes(n.Name, a.Name) {
						out.Offers = append(out.Offers, tronOffer{a.Name, amount, n.Name})
					}
				}
			}
		}
	}
	for _, coin := range s.bitcartCoins(st) {
		out.Offers = append(out.Offers, tronOffer{coin, "", viaBitcart})
	}
	return out, nil
}

// chooseTron fixes the quote and reserves a receiver. The caller holds the
// payment lock. The quote is stored first: if the answer is lost, the next
// request finds the same invoice instead of reserving a second address.
func (s *server) chooseTron(ctx context.Context, id string, rec *payRecord, st payStore, network, asset string) (*poolSnapshot, *testBill, error) {
	net := s.console.network(network)
	coin := net.asset(asset)
	if coin == nil || s.console.poolOf(net.Name) == nil || !st.takes(net.Name, asset) {
		return nil, nil, bad("asset", "Choose one of the offered coins.")
	}
	if !s.tronPayments(st) {
		return nil, nil, bad("store_paused", "This store cannot take payments right now.")
	}
	rates, err := s.tronRates(ctx, rec.Currency)
	if err != nil {
		return nil, nil, err
	}
	expected, ok := tronAmount(rec.Amount, rates.coins[asset], coin.Places)
	if !ok {
		return nil, nil, bad("asset", "This coin has no price right now. Choose the other one.")
	}
	if s.sharedNetwork(ctx, st.ID, net.Name) {
		return nil, nil, monitorDown
	}
	before := rec.Tron.Quote
	terms := *rec.Tron
	rec.Tron = &terms
	var snap *poolSnapshot
	var b *testBill
	// An unpaid invoice keeps its amount off an address for a day. The next
	// buyer of the same product then pays a cent more, but at most 2 %.
	for n := range int64(quoteSteps) {
		amount, ok := raised(expected, *coin, n)
		if !ok {
			break
		}
		terms.Quote = &tronQuote{Network: net.Name, Asset: asset, Expected: amount, Rate: rates.coins[asset].FloatString(8), At: s.now().Unix()}
		if err := s.j.put("pay/"+id, *rec); err != nil {
			return nil, nil, err
		}
		if snap, b, err = s.tronBill(ctx, id, rec, terms.Quote); err != amountHeld {
			break
		}
	}
	if err == noReceiver || err == amountHeld || err == monitorDown {
		// Definite: nothing was reserved.
		terms.Quote = before
		if err := s.j.put("pay/"+id, *rec); err != nil {
			return nil, nil, err
		}
	}
	return snap, b, err
}

const quoteSteps = 40

// raised adds n steps to a quote. The first step is always allowed.
func raised(expected string, a payAsset, n int64) (string, bool) {
	if n == 0 {
		return expected, true
	}
	base, ok := new(big.Rat).SetString(expected)
	if !ok {
		return "", false
	}
	more := new(big.Rat).Mul(a.step(), big.NewRat(n, 1))
	if n > 1 && new(big.Rat).Mul(more, big.NewRat(50, 1)).Cmp(base) > 0 {
		return "", false
	}
	places := a.Places
	if places > 2 {
		places = 5
	}
	out := base.Add(base, more).FloatString(places)
	return out, watchAmount.MatchString(out)
}

func (s *server) chooseCoin(ctx context.Context, id string, rec *payRecord, st payStore, coin string) error {
	if !s.tronPayments(st) {
		return bad("store_paused", "This store cannot take payments right now.")
	}
	for _, known := range s.bitcartCoins(st) {
		if known == coin {
			return s.chooseBitcart(ctx, id, rec, st, coin)
		}
	}
	return bad("asset", "Choose one of the offered coins.")
}

func (c *console) tronChoose(s *server, r *http.Request) (any, error) {
	var in struct{ Link, Network, Asset string }
	if !c.TronPayments || c.pool == nil || decodeConsole(r, &in) != nil || !billLink.MatchString(in.Link) || in.Asset == "" {
		return nil, errNotFound
	}
	done, ok := c.buyer(in.Link)
	if !ok {
		return nil, errUpstream
	}
	defer done()
	return s.tronPage(r.Context(), in.Link, in.Network, in.Asset)
}

// buyer admits a few requests per payment link, so that one link cannot use up
// the page for everybody else.
func (c *console) buyer(link string) (func(), bool) {
	c.buyersMu.Lock()
	defer c.buyersMu.Unlock()
	if c.buyers == nil {
		c.buyers = map[string]int{}
	}
	if c.buyers[link] >= 4 || len(c.buyers) >= 512 {
		return nil, false
	}
	c.buyers[link]++
	return func() {
		c.buyersMu.Lock()
		defer c.buyersMu.Unlock()
		if c.buyers[link]--; c.buyers[link] <= 0 {
			delete(c.buyers, link)
		}
	}, true
}

// reader admits lookups of console test invoices. Their links are not known
// here, so a guess costs a question to every monitor.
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
