package account

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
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

// TestRestreamRenewalPackages: on the panel's own address a restream line is
// offered the packages of the storefront that renews it, at its prices: the
// amount shown is the amount charged.
func TestRestreamRenewalPackages(t *testing.T) {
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
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	id := func(q string, args ...any) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec(`UPDATE billing_config SET manual_enabled = true, restream_enabled = true, currency = 'EUR', price_round = '' WHERE id = 1`)
	sold := id(`INSERT INTO restream_packages (name, max_connections, price_cents, enabled, in_shop) VALUES ('Sold', 10, 1000, true, true) RETURNING id`)
	other := id(`INSERT INTO restream_packages (name, max_connections, price_cents, enabled, in_shop) VALUES ('Not here', 10, 1000, true, true) RETURNING id`)
	f, err := h.st.CreateStorefront(ctx, &store.Storefront{Slug: "restream-renewal", Name: "Shop", ThemeID: "clean", DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR",
		RestreamPackageIDs: []int{sold}, PriceAdjustPct: 50})
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE storefronts SET status = 'published' WHERE id = $1`, f.ID)
	name := "restreamrenewal"
	exec(`DELETE FROM users WHERE username = $1`, name)
	exp := time.Now().Add(72 * time.Hour)
	u, err := h.st.CreateUser(ctx, store.NewUser{Username: name, PasswordHash: "x", Status: "active", MaxConnections: 10, Kind: "restream", RestreamPackageID: &sold, ExpDate: &exp}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		exec(`DELETE FROM users WHERE id = $1`, u.ID)
		exec(`DELETE FROM storefronts WHERE id = $1`, f.ID)
		exec(`DELETE FROM restream_packages WHERE id = ANY($1)`, []int{sold, other})
	})
	h.bill.SetStorefronts(storefront.NewResolver(h.st))

	w := httptest.NewRecorder()
	h.accountPackages(w, httptest.NewRequest(http.MethodGet, "/api/account/lines/1/packages", nil), nil, u)
	var list []shopPackageView
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != sold || len(list[0].Periods) == 0 {
		t.Fatalf("packages: %s", w.Body)
	}
	p := list[0].Periods[0]
	q, err := h.bill.Quote(ctx, nil, u, billing.CheckoutRequest{PackageID: sold, Months: p.Months})
	if err != nil || q.Total != p.PriceCents {
		t.Errorf("shown %d, charged %+v (%v)", p.PriceCents, q, err)
	}
}
