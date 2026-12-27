package main

import (
	"net/http"
	"regexp"
)

// Test-only invoice. There is no conversion to paymentView or Bitcart status.
type testBill struct {
	Order, Link, State, Reason, Asset, Address, Contract, Expected, Received string
	Opened, Expires, Until, Delivered                                        int64
}

var billLink = regexp.MustCompile(`^[0-9a-f]{48}$`)

// A buyer knows only the random fragment of one checkout link. Never accept
// an order ID, amount, store, or chain observation from this endpoint.
func (c *console) testInvoice(s *server, r *http.Request) (any, error) {
	var in struct{ Link string }
	if c.Network != "testnet" || c.TronWatchStore == "" || decodeConsole(r, &in) != nil || !billLink.MatchString(in.Link) {
		return nil, errNotFound
	}
	select {
	case c.billReaders <- struct{}{}:
		defer func() { <-c.billReaders }()
	default:
		return nil, errUpstream
	}
	var st payStore
	if !s.j.get("store/"+c.TronWatchStore, &st) || st.ID != c.TronWatchStore || !c.poolAvailable(s, st) {
		return nil, errNotFound
	}
	view, err := c.pool.Apply(r.Context(), st.ID, "checkout", poolCommand{Action: "checkout", Case: in.Link})
	if err != nil || view == nil || view.Store != st.ID || view.Mode != "Shasta" || len(view.Bills) != 1 {
		return nil, errNotFound
	}
	b := view.Bills[0]
	b.Link, b.Reason = "", ""
	if b.State == "Review" {
		b.Received = ""
	}
	if !view.Current || view.Now < b.Opened || view.Now >= b.Expires || b.State != "Waiting" {
		b.Address = ""
	}
	if b.Asset != "TRX" && b.Asset != "USDT" || b.Asset == "USDT" && b.Contract != "TG3XXyExBkPp9nzdajDZsozEu4BkaSJozs" {
		return nil, errNotFound
	}
	return struct {
		Bill     testBill
		Current  bool
		Now      int64
		Merchant string
	}{b, view.Current, view.Now, st.Name}, nil
}
