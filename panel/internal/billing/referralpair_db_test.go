package billing

import (
	"sync"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestReferralOfOrdersSettledTogether: when a friend's first two orders are
// paid before the reward is worked out, the first one still brings the
// inviter's reward, once, and the other counts as a later order.
func TestReferralOfOrdersSettledTogether(t *testing.T) {
	e := newSales(t)
	cfg := store.RewardConfig{Enabled: true, ReferrerCents: 300, ReferredCents: 200, SharePercent: 10}
	if err := e.s.st.SaveRewardConfig(e.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.s.st.SaveRewardConfig(e.ctx, store.RewardConfig{}) })
	friend, err := e.s.st.CreateCustomer(e.ctx, "pair@example.test", "", "x", "en", true, "198.51.100.11")
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE customers SET referred_by = $1 WHERE id = $2`, e.c.ID, friend.ID)
	var orders []*store.Order
	for range 2 {
		o, err := e.s.st.CreateOrder(e.ctx, &store.Order{Ref: randomToken(18), Kind: "line", LineKind: "line", AmountCents: 1000, Currency: "EUR", Method: "manual", CustomerID: &friend.ID})
		if err != nil {
			t.Fatal(err)
		}
		e.exec(`UPDATE orders SET status = 'paid', paid_at = now() WHERE id = $1`, o.ID)
		orders = append(orders, o)
	}
	var wg sync.WaitGroup
	for _, o := range append(orders, orders...) { // the webhook and the check both see them
		wg.Go(func() { e.s.rewardPaid(e.ctx, o) })
	}
	wg.Wait()
	of := func(id int64) int { return e.num(`SELECT reward_cents FROM customers WHERE id = $1`, id) }
	if f, i := of(friend.ID), of(e.c.ID); f != 200 || i != 300+100 {
		t.Errorf("friend %d, inviter %d cents; want 200, 400", f, i)
	}
}
