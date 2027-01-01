package billing

import (
	"errors"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestNothingToPayNeedsNoMethod: an order a coupon pays in full is delivered
// though no payment method is on; what costs something still needs one.
func TestNothingToPayNeedsNoMethod(t *testing.T) {
	e := newSales(t)
	e.exec(`UPDATE billing_config SET manual_enabled = false WHERE id = 1`)
	t.Cleanup(func() { e.exec(`UPDATE billing_config SET manual_enabled = true WHERE id = 1`) })
	pkg := e.pkg("Any", 30, 1, 1000, 0)
	e.exec(`DELETE FROM coupons`)
	for code, pct := range map[string]int{"ALL100": 100, "HALF50": 50} {
		if _, err := e.s.st.SaveCoupon(e.ctx, 0, store.Coupon{Code: code, Kind: "percent", Value: pct, Scope: "all", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	u := e.line("freebie", pkg, 1, inDays(3))
	open := func(coupon string) (*store.Order, error) {
		return e.s.open(e.ctx, &store.Order{Kind: "renew", UserID: &u.ID, PackageID: &pkg, Days: 30, AmountCents: 1000, Currency: "EUR", CustomerID: &e.c.ID},
			"renew", Pay{Coupon: coupon}, func(string) string { return "" })
	}
	if _, err := open("HALF50"); !errors.Is(err, ErrMethod) {
		t.Errorf("half the price: %v", err)
	}
	o, err := open("ALL100")
	if err != nil || o.Status != "paid" || o.Method != "free" {
		t.Fatalf("paid by the coupon: %+v %v", o, err)
	}
	if got := e.user(u.ID); got.ExpDate.Before(*inDays(32)) {
		t.Errorf("not extended: %s", got.ExpDate)
	}
}
