package account

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestCancelOwnOrder: a customer closes an own unpaid manual order, never
// another customer's, and not twice.
func TestCancelOwnOrder(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	h := billedHandler(t)
	h.st = store.New(pool)
	h.bill = billing.New(h.st, nil, nil, nil, h.b, h.log, nil, "")
	customer := func(mail string) *store.Customer {
		if _, err := pool.Exec(ctx, `DELETE FROM customers WHERE email = $1`, mail); err != nil {
			t.Fatal(err)
		}
		c, err := h.st.CreateCustomer(ctx, mail, "", "x", "en", true, "198.51.100.8")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	me, other := customer("cancel-me@example.test"), customer("cancel-other@example.test")
	if _, err := pool.Exec(ctx, `DELETE FROM orders WHERE ref = 'cancel-own-order'`); err != nil {
		t.Fatal(err)
	}
	o, err := h.st.CreateOrder(ctx, &store.Order{Ref: "cancel-own-order", Kind: "line", LineKind: "line", Days: 30, AmountCents: 1000, Currency: "EUR", Method: "manual", CustomerID: &me.ID})
	if err != nil {
		t.Fatal(err)
	}
	cancel := func(c *store.Customer) int {
		r := httptest.NewRequest(http.MethodPost, "/api/account/orders/"+o.Ref+"/cancel", nil)
		r.SetPathValue("ref", o.Ref)
		w := httptest.NewRecorder()
		h.accountCancelOrder(w, r, &session{Customer: c})
		return w.Code
	}
	if c := cancel(other); c != http.StatusNotFound {
		t.Errorf("another customer: %d", c)
	}
	if c := cancel(me); c != http.StatusNoContent {
		t.Errorf("own order: %d", c)
	}
	if now, err := h.st.OrderByID(ctx, o.ID); err != nil || now.Status != "invalid" {
		t.Errorf("after the cancellation: %+v %v", now, err)
	}
	if c := cancel(me); c != http.StatusConflict {
		t.Errorf("twice: %d", c)
	}
}
