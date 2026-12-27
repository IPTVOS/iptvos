package main

import (
	"math/big"
	"net/http"
	"regexp"
)

// Test-only invoice. There is no conversion to paymentView or Bitcart status.
type testBill struct {
	Order, Link, State, Reason, Asset, Address, Contract, Expected, Received string
	Exception, Due, Excess                                                   string
	Transfers                                                                []string `json:",omitempty"`
	Opened, Expires, Until, Delivered                                        int64
}

// A top-up may only request the unpaid balance in the original asset.
func validTopUp(b testBill) bool {
	if b.Exception != "Underpayment" || b.Delivered != 0 || b.Excess != "" {
		return false
	}
	for _, v := range []string{b.Expected, b.Received, b.Due} {
		if !watchAmount.MatchString(v) || !watchNonzero.MatchString(v) {
			return false
		}
	}
	expected, _ := new(big.Rat).SetString(b.Expected)
	received, _ := new(big.Rat).SetString(b.Received)
	due, _ := new(big.Rat).SetString(b.Due)
	return received.Add(received, due).Cmp(expected) == 0
}

var billLink = regexp.MustCompile(`^[0-9a-f]{48}$`)

// A buyer knows only the random fragment of one checkout link. Never accept
// an order ID, amount, store, or chain observation from this endpoint.
func (c *console) testInvoice(s *server, r *http.Request) (any, error) {
	var in struct{ Link string }
	if c.Network != "testnet" || c.TronWatchStore == "" || decodeConsole(r, &in) != nil || !billLink.MatchString(in.Link) {
		return nil, errNotFound
	}
	done, ok := c.reader()
	if !ok {
		return nil, errUpstream
	}
	defer done()
	if s.j.get("pay/"+in.Link, &payRecord{}) {
		return s.tronPage(r.Context(), in.Link, "")
	}
	var st payStore
	if !s.j.get("store/"+c.TronWatchStore, &st) || st.ID != c.TronWatchStore || !c.poolAvailable(s, st) {
		return nil, errNotFound
	}
	view, err := c.pool.Apply(r.Context(), st.ID, "checkout", poolCommand{Action: "checkout", Case: in.Link})
	if err != nil || view == nil || view.Store != st.ID || view.Mode != "Shasta" || len(view.Bills) != 1 {
		return nil, errNotFound
	}
	b := buyerBill(view.Bills[0], view)
	if !tronContract(b) {
		return nil, errNotFound
	}
	return struct {
		Bill     testBill
		Current  bool
		Now      int64
		Merchant string
	}{b, view.Current, view.Now, st.Name}, nil
}

// buyerBill hides everything a buyer must not see or act on.
func buyerBill(b testBill, view *poolSnapshot) testBill {
	b.Link, b.Reason, b.Transfers = "", "", nil
	if b.State == "Review" {
		b.Received, b.Exception, b.Excess = "", "", ""
	}
	if b.Exception == "Late payment" {
		b.Received, b.Excess = "", ""
	}
	fresh := b.State == "Waiting" && b.Delivered == 0 && b.Exception == "" &&
		(b.Received == "" || b.Received == "0") && (b.Due == "" || b.Due == b.Expected)
	if !view.Current || view.Now < b.Opened || view.Now >= b.Expires ||
		!(fresh || b.State == "Pending" && validTopUp(b)) {
		b.Address, b.Due = "", ""
	}
	return b
}
