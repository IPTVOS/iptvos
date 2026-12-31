package billing

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestRewardsInBaseCurrency: the balance is in the base currency, so an order
// in another one is converted with its rate, for the share as for the minimum
// of a first order; without a rate there is no reward.
func TestRewardsInBaseCurrency(t *testing.T) {
	e := newSales(t)
	e.exec(`UPDATE billing_config SET fx = '{"TRY": 50}' WHERE id = 1`)
	cfg := store.RewardConfig{Enabled: true, LoyaltyPercent: 5, ReferrerCents: 300, ReferredCents: 200, MinOrderCents: 2500, SharePercent: 10}
	if err := e.s.st.SaveRewardConfig(e.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = e.s.st.SaveRewardConfig(e.ctx, store.RewardConfig{})
		e.exec(`UPDATE billing_config SET fx = '{}' WHERE id = 1`)
	})
	// shown in it too, whatever the storefront sells in
	if rw := e.s.RewardsOf(e.ctx, e.c); rw.Currency != "EUR" {
		t.Errorf("the balance is shown in %q", rw.Currency)
	}
	friend, err := e.s.st.CreateCustomer(e.ctx, "friend@example.test", "", "x", "en", true, "198.51.100.10")
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE customers SET referred_by = $1 WHERE id = $2`, e.c.ID, friend.ID)
	pay := func(cents int, currency string) (friendGot, inviterGot int) {
		t.Helper()
		of := func(id int64) int { return e.num(`SELECT reward_cents FROM customers WHERE id = $1`, id) }
		f, i := of(friend.ID), of(e.c.ID)
		o, err := e.s.st.CreateOrder(e.ctx, &store.Order{Ref: randomToken(18), Kind: "line", LineKind: "line", AmountCents: cents, Currency: currency, Method: "manual", CustomerID: &friend.ID})
		if err != nil {
			t.Fatal(err)
		}
		e.exec(`UPDATE orders SET status = 'paid' WHERE id = $1`, o.ID)
		e.s.rewardPaid(e.ctx, o)
		return of(friend.ID) - f, of(e.c.ID) - i
	}
	for _, c := range []struct {
		name            string
		cents           int
		currency        string
		friend, inviter int
	}{
		{"first order below the minimum", 100000, "TRY", 100, 0}, // 1000 TRY = 20 EUR < 25 EUR; 5 %
		{"a later order", 100000, "TRY", 100, 200},               // the inviter's 10 %
		{"in the base currency", 1000, "EUR", 50, 100},
		{"no rate", 100000, "GBP", 0, 0},
	} {
		if f, i := pay(c.cents, c.currency); f != c.friend || i != c.inviter {
			t.Errorf("%s: friend %d, inviter %d cents; want %d, %d", c.name, f, i, c.friend, c.inviter)
		}
	}
	e.exec(`DELETE FROM orders WHERE customer_id = $1`, friend.ID)
	if f, i := pay(150000, "TRY"); f != 150+200 || i != 300 { // 30 EUR reach the minimum
		t.Errorf("first order above the minimum: friend %d, inviter %d cents", f, i)
	}
}
