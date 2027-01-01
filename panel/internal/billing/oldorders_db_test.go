package billing

import (
	"context"
	"errors"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestOldOpenOrders: an 11Pay order still open after 72 hours is checked on
// and, when nothing came in 30 days, closed after a last check; its coupon
// and the balance it held are free again.
func TestOldOpenOrders(t *testing.T) {
	e := newSales(t)
	e.exec(`DELETE FROM coupons`)
	cp, err := e.s.st.SaveCoupon(e.ctx, 0, store.Coupon{Code: "ONCE", Kind: "percent", Value: 50, Scope: "all", MaxUses: 1, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	add := func(age string) int64 {
		t.Helper()
		return int64(e.num(`INSERT INTO orders (ref, kind, description, amount_cents, currency, method, invoice_id, pay11_connection, customer_id, created_at)
			VALUES ($1, 'line', 'test', 300, 'EUR', '11pay', $1, 'test', $2, now() - $3::interval) RETURNING id`, randomToken(18), e.c.ID, age))
	}
	fresh, older, noAnswer, paid, last, silent, gone := add("1 day"), add("5 days"), add("31 days"), add("31 days"), add("31 days"), add("40 days"), add("31 days")
	e.exec(`UPDATE orders SET coupon_id = $2 WHERE id = $1`, last, cp.ID)
	e.exec(`UPDATE customers SET reward_cents = 0 WHERE id = $1`, e.c.ID)
	e.exec(`INSERT INTO reward_log (customer_id, delta, balance, reason, order_id) VALUES ($1, -200, 0, 'spent', $2)`, e.c.ID, last)
	checked := map[int64]bool{}
	e.s.checkOld(e.ctx, func(_ context.Context, o *store.Order) error {
		checked[o.ID] = true
		switch o.ID {
		case noAnswer, silent:
			return errors.New("no answer")
		case gone:
			return ErrNotConfigured
		case paid:
			e.exec(`UPDATE orders SET status = 'paid' WHERE id = $1`, paid)
		}
		return nil
	})
	if checked[fresh] || len(checked) != 6 {
		t.Errorf("checked: %v", checked)
	}
	for id, want := range map[int64]string{fresh: "pending", older: "pending", noAnswer: "pending", paid: "paid", last: "expired", silent: "expired", gone: "expired"} {
		if o, err := e.s.st.OrderByID(e.ctx, id); err != nil || o.Status != want {
			t.Errorf("order %d: %+v %v, want %s", id, o, err, want)
		}
	}
	if n := e.num(`SELECT reward_cents FROM customers WHERE id = $1`, e.c.ID); n != 200 {
		t.Errorf("reward balance %d, want the 200 back", n)
	}
	if _, err := e.s.st.CreateOrder(e.ctx, &store.Order{Ref: randomToken(18), Kind: "line", LineKind: "line", AmountCents: 150, Currency: "EUR", Method: "manual", CustomerID: &e.c.ID, CouponID: &cp.ID}); err != nil {
		t.Errorf("the coupon is still held: %v", err)
	}
}
