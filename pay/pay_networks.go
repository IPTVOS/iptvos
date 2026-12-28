package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/big"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// payNetwork is one network with its own monitor, ledger and receiver pool.
// Contracts are pinned here and in the monitor. They are never configured.
type payNetwork struct {
	Name   string // the monitor's mode, also stored with a quote
	Dir    string // folder of the monitor's socket
	EVM    bool
	Live   bool // real money, only with the main network console
	Assets []payAsset
}
type payAsset struct {
	Name     string // what the buyer sees
	Wire     string // what the monitor calls it
	Contract string
	Places   int // decimals of a price, about a cent or less
}

// step is the smallest change of a quote, when its amount is still held.
func (a payAsset) step() *big.Rat {
	if a.Places > 2 {
		return big.NewRat(1, 100000)
	}
	return big.NewRat(1, 100)
}

const (
	shasta   = "Shasta"
	tronMain = "TRON"
	// BTC and LTC are watched by Bitcart, which makes one address per invoice.
	viaBitcart = "Bitcart"
)

// An installation serves either the test networks or the main ones, never both.
var payNetworks = []payNetwork{
	{Name: shasta, Dir: "tron-watch", Assets: []payAsset{
		{"USDT", "TRC20", "TG3XXyExBkPp9nzdajDZsozEu4BkaSJozs", 2}, {"TRX", "TRX", "", 2}}},
	{Name: "Sepolia", Dir: "eth-watch", EVM: true, Assets: []payAsset{
		{"USDT", "USDT", "0x7169d38820dfd117c3fa1f22a697dba58d90ba06", 2},
		{"USDC", "USDC", "0x1c7d4b196cb0c7b01d743fbc6116a902379c7238", 2}, {"ETH", "ETH", "", 5}}},
	{Name: "BSC Testnet", Dir: "bsc-watch", EVM: true, Assets: []payAsset{
		{"USDT", "USDT", "0x337610d27c682e347c9cd60bd4b3b107c9d34ddd", 2},
		{"USDC", "USDC", "0x64544969ed7ebf5f083679233325356ebe738930", 2}, {"BNB", "BNB", "", 4}}},
	{Name: tronMain, Dir: "tron-watch", Live: true, Assets: []payAsset{
		{"USDT", "TRC20", "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t", 2}, {"TRX", "TRX", "", 2}}},
	{Name: "Ethereum", Dir: "eth-watch", EVM: true, Live: true, Assets: []payAsset{
		{"USDT", "USDT", "0xdac17f958d2ee523a2206206994597c13d831ec7", 2},
		{"USDC", "USDC", "0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48", 2}, {"ETH", "ETH", "", 5}}},
	{Name: "BSC", Dir: "bsc-watch", EVM: true, Live: true, Assets: []payAsset{
		{"USDT", "USDT", "0x55d398326f99059ff775485246999027b3197955", 2},
		{"USDC", "USDC", "0x8ac76a51cc950d9822d68b83fe1ad97b32cd580d", 2}, {"BNB", "BNB", "", 4}}},
}

func (c *console) live() bool { return c.Network == "mainnet" }

// firstNetwork is the TRON network of this installation. Its name may be left
// out, as in the records from before there was a second one.
func (c *console) firstNetwork() string {
	if c.live() {
		return tronMain
	}
	return shasta
}

// network finds one of this installation's networks. A test network does not
// exist for a live console, and the other way round.
func (c *console) network(name string) *payNetwork {
	if name == "" {
		name = c.firstNetwork()
	}
	if n := networkNamed(name); n != nil && n.Live == c.live() {
		return n
	}
	return nil
}

func networkNamed(name string) *payNetwork {
	for i := range payNetworks {
		if payNetworks[i].Name == name {
			return &payNetworks[i]
		}
	}
	return nil
}

func (n *payNetwork) asset(name string) *payAsset {
	if n == nil {
		return nil
	}
	for i := range n.Assets {
		if n.Assets[i].Name == name {
			return &n.Assets[i]
		}
	}
	return nil
}

func (n *payNetwork) wire(name string) bool {
	for _, a := range n.Assets {
		if a.Wire == name {
			return true
		}
	}
	return false
}

// owns reports whether a bill names a pinned contract of this network.
func (n *payNetwork) owns(b testBill) bool {
	a := n.asset(b.Asset)
	return a != nil && a.Contract == b.Contract
}

var evmAddress = regexp.MustCompile(`^0x[0-9a-fA-F]{40}$`)

func (n *payNetwork) address(raw string) bool {
	if n.EVM {
		return evmAddress.MatchString(raw)
	}
	addr, ok := base58Check(raw)
	return ok && len(raw) == 34 && len(addr) == 21 && addr[0] == 0x41
}

func (c *console) poolOf(network string) tronPool {
	if network == "" || network == c.firstNetwork() {
		return c.pool
	}
	return c.pools[network]
}

func (c *console) attachPools(dir string) error {
	for _, name := range c.WatchNetworks {
		n := c.network(name)
		if n == nil || name == "" || name == c.firstNetwork() || c.pools[name] != nil || c.TronWatchStore == "" {
			return errors.New("invalid WatchNetworks")
		}
		if c.pools == nil {
			c.pools = map[string]tronPool{}
		}
		c.pools[name] = watchSocket{filepath.Join(dir, n.Dir, "service.sock"), c.TronWatchStore, name}
	}
	return nil
}

func (c *console) networks() []string {
	var out []string
	for _, n := range payNetworks {
		if n.Live == c.live() && c.poolOf(n.Name) != nil {
			out = append(out, n.Name)
		}
	}
	return out
}

var usedElsewhere = bad("receiver_used", "This address already receives on another network. Use a separate wallet account for each network.")
var networksBusy = bad("pool_changed", "The other networks could not be checked. Try again in a few minutes.")

// usedOnAnother refuses an address that receives on another EVM network. The
// same key owns it everywhere, so a payment on the wrong network would
// otherwise settle the invoice of somebody else.
func (c *console) usedOnAnother(ctx context.Context, net *payNetwork, store, actor, address string) error {
	for _, name := range c.networks() {
		other := networkNamed(name)
		if !net.EVM || !other.EVM || other.Name == net.Name {
			continue
		}
		view, err := c.poolOf(name).Apply(ctx, store, actor, poolCommand{Action: "view"})
		if err != nil || view == nil || view.Store != store || view.Mode != name {
			return networksBusy
		}
		for _, slot := range view.Slots {
			if strings.EqualFold(slot.Address, address) {
				return usedElsewhere
			}
		}
	}
	return nil
}

// readyNetworks are those whose monitor is up to date and has a free receiver.
// A buyer is never offered a coin that nobody watches.
func (s *server) readyNetworks(ctx context.Context, store string) map[string]bool {
	s.readyMu.Lock()
	defer s.readyMu.Unlock()
	if now := s.now(); now.Sub(s.readyAt) >= 0 && now.Sub(s.readyAt) < s.readyFor && s.readyNets != nil {
		return s.readyNets
	}
	// The answer serves the other buyers too, also when this one leaves.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	valid := 10 * time.Second
	out := map[string]bool{}
	owners := map[string]string{} // address -> EVM network
	shared := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, name := range s.console.networks() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			view, err := s.console.poolOf(name).Apply(ctx, store, "gateway", poolCommand{Action: "view"})
			mu.Lock()
			defer mu.Unlock()
			if err != nil || view == nil || view.Store != store || view.Mode != name {
				valid = 2 * time.Second // ask again soon
				return
			}
			for _, slot := range view.Slots {
				if view.Current && slot.State == "Available" {
					out[name] = true
				}
				if address := strings.ToLower(slot.Address); networkNamed(name).EVM && address != "" {
					if other := owners[address]; other != "" && other != name {
						shared[name], shared[other] = true, true
					}
					owners[address] = name
				}
			}
		}()
	}
	wg.Wait()
	for name := range shared {
		slog.Error("a receiver is used on two networks", "network", name)
		delete(out, name)
	}
	s.readyNets, s.sharedNets, s.readyAt, s.readyFor = out, shared, s.now(), valid
	return out
}

// sharedNetwork reports whether an address there also receives on another
// network. Such a network is not offered, and not reserved either.
func (s *server) sharedNetwork(ctx context.Context, store, name string) bool {
	s.readyNetworks(ctx, store)
	s.readyMu.Lock()
	defer s.readyMu.Unlock()
	return s.sharedNets[name]
}

// bitcartCoins are the coins of the store's own Bitcart wallets.
func (s *server) bitcartCoins(st payStore) []string {
	var out []string
	if st.Bitcart != "" {
		for _, coin := range []string{"BTC", "LTC"} {
			for _, w := range st.Wallets {
				if strings.EqualFold(w.Coin, coin) {
					out = append(out, coin)
					break
				}
			}
		}
	}
	return out
}

const bitcartGrace = 10 * time.Minute

// bitcartRules applies the store's windows to a Bitcart invoice. Bitcart has
// one window and no late payment, so the paid time decides. Without that time
// a payment cannot count as punctual once the window is over.
func (s *server) bitcartRules(v *bcInvoice, opened int64) {
	if states[v.Status] != "confirming" && states[v.Status] != "paid" {
		return
	}
	at, err := time.Parse(time.RFC3339Nano, v.PaidDate)
	if err != nil {
		at = s.now()
	}
	if at.Unix() >= opened+int64(tronChoice/time.Second) {
		v.Status, v.Exception = "expired", "paid_late"
	}
}

func upstreamOrderOf(id string, st payStore) string { return st.ID + "-" + hash("choice/" + id)[:32] }

// chooseBitcart opens the one Bitcart invoice of this payment. Its order id
// follows from the payment, so a repeat finds the same invoice.
func (s *server) chooseBitcart(ctx context.Context, id string, rec *payRecord, st payStore, coin string) error {
	// Bitcart stops looking after this time. The buyer sees 30 minutes.
	req := map[string]any{"expiration": int((tronChoice + bitcartGrace) / time.Minute), "price": rec.Amount, "currency": rec.Currency, "store_id": st.Bitcart,
		"redirect_url": rec.Tron.Redirect, "notification_url": s.cfg.HookURL + "/hooks/bitcart/" + s.hook, "notes": ""}
	order := upstreamOrderOf(id, st)
	var v bcInvoice
	if err := s.b.do(ctx, http.MethodPost, "/invoices/order_id/"+order, req, &v); err != nil {
		slog.Warn("payment not created", "store", st.ID, "status", bitcartStatus(err))
		return errUpstream
	}
	if !upstreamID.MatchString(v.ID) || v.OrderID != order || v.StoreID != st.Bitcart || !sameAmount(v.Price, rec.Amount) || v.Currency != rec.Currency {
		return errors.New("Bitcart made another payment than asked for")
	}
	if bitcartMethod(&v, coin) == nil {
		return &apiErr{http.StatusServiceUnavailable, "no_coin_ready", "This coin is not ready right now. Choose another one"}
	}
	terms := *rec.Tron
	terms.Upstream = v.ID
	terms.Quote = &tronQuote{Network: viaBitcart, Asset: coin, At: s.now().Unix()}
	rec.Tron = &terms
	if err := s.j.put("upstream/"+v.ID, id); err != nil {
		return err
	}
	return s.j.put("pay/"+id, *rec)
}

// bitcartState reads that invoice in the terms of this payment.
func (s *server) bitcartState(ctx context.Context, id string, rec *payRecord) (*bcInvoice, *poolSnapshot, *testBill, error) {
	var st payStore
	if !s.j.get("store/"+rec.Store, &st) || st.Bitcart == "" {
		return nil, nil, nil, errUpstream
	}
	v, err := s.b.invoice(ctx, rec.Tron.Upstream)
	if err != nil || v.StoreID != st.Bitcart || !sameAmount(rec.Amount, v.Price) || v.Currency != rec.Currency || v.OrderID != upstreamOrderOf(id, st) {
		return nil, nil, nil, errUpstream
	}
	s.bitcartRules(v, rec.Tron.Quote.At)
	b, err := s.bitcartBill(v, rec)
	if err != nil {
		return nil, nil, nil, err
	}
	v.ID, v.Checkout = id, s.tronCheckout(id)
	return v, &poolSnapshot{Store: rec.Store, Mode: viaBitcart, Current: true, Now: s.now().Unix()}, b, nil
}

type bcMethod struct {
	ID, Currency, Amount string
	Address              string `json:"payment_address"`
	Lightning            bool
}

func bitcartMethod(v *bcInvoice, coin string) *bcMethod {
	for _, raw := range v.Payments {
		var m bcMethod
		if json.Unmarshal(raw, &m) == nil && !m.Lightning && strings.EqualFold(m.Currency, coin) && m.Address != "" && positive(m.Amount) != nil {
			return &m
		}
	}
	return nil
}

func (s *server) bitcartBill(v *bcInvoice, rec *payRecord) (*testBill, error) {
	coin := rec.Tron.Quote.Asset
	m := bitcartMethod(v, coin)
	state, known := states[v.Status]
	if m == nil || !known {
		return nil, errUpstream
	}
	now := s.now().Unix()
	b := &testBill{Asset: coin, Network: viaBitcart, Expected: m.Amount, Due: m.Amount, Received: "0", Opened: rec.Tron.Quote.At,
		Expires: rec.Tron.Quote.At + int64(tronChoice/time.Second), Until: rec.Tron.Quote.At + int64((tronChoice+bitcartGrace)/time.Second)}
	switch state {
	case "pending":
		b.State = "Waiting"
		if b.Expires <= now {
			b.State = "Monitoring"
			break
		}
		b.Address = m.Address
	case "confirming":
		b.State = "Received"
	case "paid":
		b.State = "Paid"
	case "expired":
		b.State = "Expired"
	default:
		b.State = "Review"
	}
	switch v.Exception {
	case "paid_partial":
		b.Exception, b.Due = "Underpayment", ""
		if left := remaining(m.Amount, v.SentAmount); left != "" && v.PaymentID == m.ID && b.State == "Waiting" {
			b.State, b.Due, b.Received = "Pending", left, v.SentAmount
		} else {
			b.Address = "" // paid in the other coin, or the rest is unknown
		}
	case "paid_over":
		b.Exception = "Overpayment"
	case "paid_late":
		b.Exception = "Late payment"
	}
	if b.State == "Received" || b.State == "Paid" {
		b.Received = m.Amount
		if positive(v.SentAmount) != nil && v.PaymentID == m.ID {
			b.Received = v.SentAmount
		}
	}
	return b, nil
}

func remaining(want, got string) string {
	w, g := positive(want), positive(got)
	if w == nil || g == nil || w.Cmp(g) <= 0 {
		return ""
	}
	return strings.TrimRight(strings.TrimRight(new(big.Rat).Sub(w, g).FloatString(8), "0"), ".")
}

// livePage turns the buyer's page of the test networks into the one for real
// payments. The script reads the attribute for its own texts.
func livePage(body []byte) []byte {
	for _, x := range [][2]string{
		{"<html ", `<html data-mainnet="true" `}, {"shasta.js", "pay.js"},
		{"<title>Test invoice", "<title>Payment"},
		{`<strong class="pill">Test network</strong>`, ""},
		{"Use test tokens only. Never send mainnet funds.", "Send only the coin and the network shown here. Other transfers can be lost."},
		{"11Pay test invoice · No real purchase or delivery.", "Payment page by 11Pay"},
		{"Test delivery", "Delivery"},
	} {
		body = bytes.ReplaceAll(body, []byte(x[0]), []byte(x[1]))
	}
	return body
}
