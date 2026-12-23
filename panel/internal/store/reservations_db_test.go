package store_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestConcurrentReservationLifecycle(t *testing.T) {
	st, pool, ctx := sfDB(t)
	var customer int64
	var coupon int
	if err := pool.QueryRow(ctx, `INSERT INTO customers(email,password_hash,reward_cents) VALUES('buyer@example.test','fixture',500) RETURNING id`).Scan(&customer); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO coupons(code,kind,value,max_uses) VALUES('SINGLE','percent',10,1) RETURNING id`).Scan(&coupon); err != nil {
		t.Fatal(err)
	}
	type result struct {
		o   *store.Order
		err error
	}
	results := make(chan result, 4)
	for i := range 4 {
		go func() {
			o, err := st.CreateOrder(ctx, &store.Order{Ref: fmt.Sprintf("fixture-order-%d", i), Kind: "line", LineKind: "line", Days: 30, AmountCents: 500, Currency: "EUR", Method: "manual", CouponID: &coupon, CustomerID: &customer, RewardCents: 200})
			results <- result{o, err}
		}()
	}
	var winner *store.Order
	for range 4 {
		r := <-results
		if errors.Is(r.err, store.ErrCouponUnavailable) {
			continue
		}
		if r.err != nil || winner != nil {
			t.Fatalf("reservation count or error: %v", r.err)
		}
		winner = r.o
	}
	if winner == nil {
		t.Fatal("no reservation")
	}
	check := func(want int) {
		var balance int
		if err := pool.QueryRow(ctx, "SELECT reward_cents FROM customers WHERE id=$1", customer).Scan(&balance); err != nil || balance != want {
			t.Fatalf("balance %d want %d: %v", balance, want, err)
		}
	}
	check(300)
	errs := make(chan error, 4)
	for range 4 {
		go func() { errs <- st.CloseUnpaidOrder(ctx, winner.ID, "expired", "") }()
	}
	for range 4 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	check(500)
}
