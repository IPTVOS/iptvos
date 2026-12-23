package store_test

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestWaitingOrders: the menu's count beside Orders is a seller's orders still
// waiting – manual payments to confirm and payments in progress, not paid
// ones; the operator's and each reseller's counted apart.
func TestWaitingOrders(t *testing.T) {
	st, pool, ctx := sfDB(t)
	seller := account(t, ctx, pool, "mpo-seller", "reseller", nil, 100)
	var pkgID int
	if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, credits, price_cents, in_shop) VALUES ('Month', 30, 4, 1000, true) RETURNING id`).Scan(&pkgID); err != nil {
		t.Fatal(err)
	}
	add := func(ref, method string, sellerID *int64) *store.Order {
		o, err := st.CreateOrder(ctx, &store.Order{Ref: ref, Kind: "line", LineKind: "line", PackageID: &pkgID, Days: 30, Credits: 4,
			AmountCents: 1000, Currency: "EUR", Email: "buyer@example.com", Method: method, SellerID: sellerID, BySeller: sellerID != nil})
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	add("mpo-1", "manual", nil)
	add("mpo-2", "manual", nil)
	paid := add("mpo-3", "manual", nil)
	add("mpo-4", "btcpay", nil)
	add("mpo-5", "manual", &seller)
	if _, err := pool.Exec(ctx, `UPDATE orders SET status = 'paid' WHERE id = $1`, paid.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := st.WaitingOrders(ctx, nil); err != nil || n != 3 {
		t.Fatalf("operator's orders waiting: %d %v (want 3: two manual, one BTCPay in progress)", n, err)
	}
	if n, err := st.WaitingOrders(ctx, &seller); err != nil || n != 1 {
		t.Fatalf("reseller's orders waiting: %d %v (want 1)", n, err)
	}
}
