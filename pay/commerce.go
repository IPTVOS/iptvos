package main

import (
	"cmp"
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Discounts are selected by the merchant when invoicing a catalog item.
// Bitcart receives the final price. No promotional rules run in Checkout.
type promotion struct {
	Revision string
	Code     string
	Percent  int
	Product  string
	Ends     string // last valid UTC date, empty for no expiry
	Disabled bool
}
type sale struct {
	Items                         []basketLine `json:",omitempty"`
	File                          string       `json:",omitempty"`
	Category                      string       `json:",omitempty"`
	Quantity                      int          `json:",omitempty"`
	Product, Name, Original, Code string
	Percent                       int
}

var codePattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{1,31}$`)

func (s *server) discount(st payStore, r *http.Request) (any, error) {
	var p promotion
	if err := decodeConsole(r, &p); err != nil {
		return nil, err
	}
	p.Code = strings.ToUpper(strings.TrimSpace(p.Code))
	if !codePattern.MatchString(p.Code) || p.Percent < 1 || p.Percent > 99 {
		return nil, bad("discount", "Use a 2–32 character code and a percentage from 1 to 99.")
	}
	if p.Ends != "" {
		if _, err := time.Parse(time.DateOnly, p.Ends); err != nil {
			return nil, bad("date", "Choose a valid end date.")
		}
	}
	return nil, s.change(st.ID, func(cur *payStore) error {
		if cur.Paused {
			return errNotFound
		}
		if p.Product != "" {
			if _, ok := cur.item(p.Product); !ok {
				return errNotFound
			}
		}
		for i, d := range cur.Discounts {
			if d.Code == p.Code {
				if p.Revision == "" || p.Revision != d.Revision {
					return &apiErr{409, "discount_changed", "This discount already exists or has changed. Refresh and edit the latest version."}
				}
				p.Revision = token(12)
				cur.Discounts[i] = p
				return nil
			}
		}
		if p.Revision != "" {
			return errNotFound
		}
		p.Revision = token(12)
		if len(cur.Discounts) >= 200 {
			return bad("limit", "Discount limit reached.")
		}
		cur.Discounts = append(cur.Discounts, p)
		return nil
	})
}
func (st *payStore) item(id string) (catalogItem, bool) {
	for _, x := range st.Products {
		if x.ID == id {
			return x, true
		}
	}
	return catalogItem{}, false
}
func (st *payStore) quote(id, code string, now time.Time, quantity int) (sale, string, error) {
	x, ok := st.item(id)
	if !ok || x.Archived || !validPrice(x.Amount) {
		return sale{}, "", errNotFound
	}
	if quantity < 1 || quantity > 999 {
		return sale{}, "", bad("quantity", "Select between 1 and 999 units.")
	}
	line := sale{File: x.File, Category: x.Category, Quantity: quantity, Product: id, Name: x.Name, Original: x.Amount}
	if code != "" {
		for _, d := range st.Discounts {
			if d.Code == code && !d.Disabled && (d.Product == "" || d.Product == id) && (d.Ends == "" || d.Ends >= now.UTC().Format(time.DateOnly)) {
				line.Code, line.Percent = code, d.Percent
				break
			}
		}
		if line.Percent < 1 || line.Percent > 99 {
			return sale{}, "", bad("discount", "This discount is unavailable. Refresh the product.")
		}
	}
	price, _ := new(big.Rat).SetString(x.Amount)
	// Price has at most nine whole digits. Round the final price half up.
	price.Mul(price, big.NewRat(int64((100-line.Percent)*quantity), 100))
	amount := price.FloatString(2)
	if !validPrice(amount) {
		return sale{}, "", bad("price", "The order total must be between 0.01 and 999999999.99.")
	}
	return line, amount, nil
}

var decimalValue = regexp.MustCompile(`^-?[0-9]{1,30}(\.[0-9]{1,24})?$`)
var upstreamID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
var txID = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)

// Never fetch account-wide totals or return a wallet object to the client.
func (s *server) balances(ctx context.Context, st payStore) any {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	type row struct {
		Coin, Confirmed, Unconfirmed, Unmatured string
		Available                               bool
	}
	rows := []row{}
	for _, w := range st.Wallets {
		if w.Coin != "BTC" && w.Coin != "LTC" {
			continue
		}
		v := row{Coin: w.Coin}
		var result struct{ Confirmed, Unconfirmed, Unmatured string }
		if upstreamID.MatchString(w.ID) && s.b.do(ctx, http.MethodGet, "/wallets/"+w.ID+"/balance", nil, &result) == nil && decimalValue.MatchString(result.Confirmed) && decimalValue.MatchString(result.Unconfirmed) && decimalValue.MatchString(result.Unmatured) {
			v.Confirmed, v.Unconfirmed, v.Unmatured, v.Available = result.Confirmed, result.Unconfirmed, result.Unmatured, true
		}
		rows = append(rows, v)
	}
	return map[string]any{"balances": rows, "checked": s.now()}
}

func (s *server) rates(ctx context.Context, st payStore) (any, error) {
	if !upstreamID.MatchString(st.Bitcart) {
		return nil, bad("store", "Connect a wallet before checking this store’s rates.")
	}
	pairs := []string{"BTC_EUR", "BTC_USD", "LTC_EUR", "LTC_USD"}
	var result struct{ Rates []struct{ Rate string } }
	// An unavailable price source must not lock the owner out of switching it.
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	quotes := make(chan error, 1)
	go func() {
		quotes <- s.b.do(ctx, http.MethodGet, "/stores/"+st.Bitcart+"/rates?currencies="+url.QueryEscape(strings.Join(pairs, ",")), nil, &result)
	}()
	market := make(chan map[string]map[string]string, 1)
	go func() { market <- s.marketRates(ctx) }()
	raw, profileErr := s.rateRules(ctx, st.Bitcart)
	if err := <-quotes; err != nil || len(result.Rates) != len(pairs) {
		if profileErr != nil {
			return nil, errUpstream
		}
		result.Rates = nil
	}
	values := map[string]string{}
	for i, quote := range result.Rates {
		p := pairs[i]
		v := quote.Rate
		if decimalValue.MatchString(v) {
			if n, ok := new(big.Rat).SetString(v); ok && n.Sign() > 0 {
				values[p] = v
			}
		}
	}
	view := map[string]any{"rates": values, "checked": s.now(), "market": <-market}
	if profileErr == nil {
		if profile := identifyRates(raw); profile != nil {
			// Bitcart's own default is CoinGecko for every coin.
			view["sources"] = rateProfile{cmp.Or(strings.TrimPrefix(profile.BTC, "default"), "coingecko"), cmp.Or(strings.TrimPrefix(profile.LTC, "default"), "coingecko")}
			view["revision"] = hash(st.Bitcart + "\x00" + raw)
		} else {
			view["custom"] = true
		}
	}
	return view, nil
}

func (s *server) pingSMTP(ctx context.Context, st payStore) (any, error) {
	if !upstreamID.MatchString(st.Bitcart) || st.Settings.MailHost == "" {
		return nil, bad("smtp", "Save your server settings first.")
	}
	for _, host := range s.console.SMTPHosts {
		if !strings.EqualFold(host, st.Settings.MailHost) {
			continue
		}
		var connected bool
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := s.b.do(ctx, http.MethodGet, "/stores/"+st.Bitcart+"/ping", nil, &connected); err != nil || !connected {
			return nil, bad("smtp", "Connection failed. Check the host, port and sign-in details.")
		}
		return nil, nil
	}
	return nil, bad("host", "This SMTP host is not enabled.")
}

type invoiceDetail struct {
	*paymentView
	Product       *sale    `json:"product,omitempty"`
	Exception     string   `json:"exception,omitempty"`
	Refunded      bool     `json:"refunded,omitempty"`
	Coin          string   `json:"coin,omitempty"`
	Confirmations *int     `json:"confirmations,omitempty"`
	Required      int      `json:"required,omitempty"`
	Hashes        []string `json:"hashes,omitempty"`
	Seconds       *int     `json:"seconds,omitempty"`
}

// Whitelist the small subset of upstream metadata needed for reconciliation.
// Do not pass raw payment methods, buyer fields or callback URLs to a browser.
type receipt struct {
	Coin, Hashes string
}

func receiptFor(v *bcInvoice) *receipt {
	x := detail(v, nil, payRecord{})
	if len(x.Hashes) == 0 {
		return nil
	}
	return &receipt{Coin: x.Coin, Hashes: strings.Join(x.Hashes, ",")}
}
func detail(v *bcInvoice, view *paymentView, rec payRecord) invoiceDetail {
	out := invoiceDetail{paymentView: view, Product: rec.Sale, Refunded: v.Status == "refunded", Seconds: v.TimeLeft}
	switch v.Exception {
	case "paid_partial", "paid_over", "paid_late", "review", "failed_confirm":
		out.Exception = v.Exception
	}
	for _, id := range v.TxHashes {
		if txID.MatchString(id) && len(out.Hashes) < 32 {
			out.Hashes = append(out.Hashes, id)
		}
	}
	for _, raw := range v.Payments {
		var m struct {
			ID, Currency  string
			Confirmations *int
			Required      int `json:"required_confirmations"`
		}
		if json.Unmarshal(raw, &m) != nil || v.PaymentID == "" || m.ID != v.PaymentID {
			continue
		}
		coin := strings.ToUpper(m.Currency)
		if coin == "BTC" || coin == "LTC" || pricedCoins[coin] != "" {
			out.Coin = coin
			out.Confirmations = m.Confirmations
			out.Required = m.Required
		}
	}
	return out
}

func (s *server) checkInvoice(ctx context.Context, id string, rec *payRecord) (*bcInvoice, error) {
	if rec.Tron != nil {
		v, _, _, err := s.tronState(ctx, id, rec)
		return v, err
	}
	var st payStore
	if !s.j.get("store/"+rec.Store, &st) || st.Bitcart == "" {
		return nil, errUpstream
	}
	v, err := s.b.invoice(ctx, id)
	if err != nil || v.StoreID != st.Bitcart || rec.Amount != "" && !sameAmount(rec.Amount, v.Price) || rec.Currency != "" && rec.Currency != v.Currency || rec.UpstreamOrder != "" && rec.UpstreamOrder != v.OrderID {
		return nil, errUpstream
	}
	return v, nil
}
