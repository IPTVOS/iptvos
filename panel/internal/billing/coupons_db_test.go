package billing

import (
	"errors"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestCouponCurrencyOnCreditPacks: a coupon with a fixed amount works on a
// credit pack in its own currency only, in the price shown and in the order.
func TestCouponCurrencyOnCreditPacks(t *testing.T) {
	e := newSales(t)
	e.exec(`UPDATE billing_config SET credits_enabled = true WHERE id = 1`)
	buyer := e.reseller()
	name, credits, price := "Fifty", credit.Whole(50), 5000
	pack, err := e.s.st.SaveCreditPack(e.ctx, nil, 0, store.CreditPackInput{Name: &name, Credits: &credits, PriceCents: &price})
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`DELETE FROM coupons`)
	for _, c := range []store.Coupon{
		{Code: "USD20", Kind: "fixed", Value: 2000, Scope: "all", Enabled: true, Currency: "USD"},
		{Code: "EUR20", Kind: "fixed", Value: 2000, Scope: "all", Enabled: true, Currency: "EUR"},
		{Code: "BASE20", Kind: "fixed", Value: 2000, Scope: "all", Enabled: true},
	} {
		if _, err := e.s.st.SaveCoupon(e.ctx, 0, c); err != nil {
			t.Fatal(err)
		}
	}
	for code, valid := range map[string]bool{"USD20": false, "EUR20": true, "BASE20": true} {
		if q := e.s.QuoteCoupon(e.ctx, code, "credits", pack.ID, store.Order{AccountID: &buyer}); q.Valid != valid {
			t.Errorf("%s on a pack in EUR: %+v", code, q)
		}
		o, err := e.s.BuyCredits(e.ctx, buyer, nil, pack.ID, Pay{Method: "manual", Coupon: code}, "https://panel.example.test", "198.51.100.9")
		if valid && (err != nil || o.AmountCents != 3000) || !valid && !errors.Is(err, ErrCoupon) {
			t.Errorf("%s in an order in EUR: %+v, %v", code, o, err)
		}
	}
}
