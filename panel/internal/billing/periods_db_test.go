package billing

import (
	"context"
	"strconv"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// A storefront sells each package for the periods it picks, at its own
// price or the automatic one; the checkout takes only those periods and the
// order's period sets the line's expiry (calendar months). Restream periods
// take the package's own discount tiers.
func TestCheckoutPeriods(t *testing.T) {
	s, pool := dbService(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `UPDATE billing_config SET manual_enabled = true, shop_enabled = true, renew_enabled = true, restream_enabled = true, currency = 'EUR', price_round = '99' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var month, rs int
	if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, max_connections, enabled, in_shop, price_cents, extra_conn_cents, extra_conn_max)
		VALUES ('Month', 30, 1, true, true, 1000, 300, 2) RETURNING id`).Scan(&month); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO restream_packages (name, max_connections, price_cents, enabled, in_shop, period_discounts)
		VALUES ('Restream 50', 50, 5000, true, true, '{"3": 10}') RETURNING id`).Scan(&rs); err != nil {
		t.Fatal(err)
	}
	c, err := s.st.CreateCustomer(ctx, "periods@example.test", "", "x", "en", true, "198.51.100.9")
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.Itoa(month)
	if _, err := pool.Exec(ctx, `DELETE FROM storefronts WHERE slug = 'periods-test'`); err != nil {
		t.Fatal(err)
	}
	f, err := s.st.CreateStorefront(ctx, &store.Storefront{Slug: "periods-test", Name: "Periods", Status: "published", Currency: "EUR", DefaultLang: "en", Langs: []string{"en"}})
	if err != nil {
		t.Fatal(err)
	}
	f.Periods = store.SFOfferPeriods{Line: store.SFPeriods{id: {"1": {}, "3": {"EUR": 2500}, "12": {}}}, Restream: store.SFPeriods{strconv.Itoa(rs): {"1": {}, "6": {}}}}
	ctx = storefront.With(ctx, f)

	list, err := s.PackagesIn(ctx, f)
	if err != nil || len(list) != 1 || len(list[0].Periods) != 3 {
		t.Fatalf("packages: %+v %v", list, err)
	}
	if p := list[0].Periods; p[0].PriceCents != 1000 || p[1].PriceCents != 2500 || p[2].PriceCents != 11999 || p[1].FullCents != 3000 {
		t.Errorf("periods: %+v", p)
	}
	q, err := s.Quote(ctx, c, nil, CheckoutRequest{Kind: "line", PackageID: month, Months: 3, Extra: 1})
	if err != nil || q.Total != 2500+900 || q.Months != 3 {
		t.Errorf("3 months with an extra connection (3 × 3.00): %+v %v", q, err)
	}
	if _, err := s.Quote(ctx, c, nil, CheckoutRequest{Kind: "line", PackageID: month, Months: 6}); err == nil {
		t.Error("a period the storefront does not sell was priced")
	}
	if q, err := s.Quote(ctx, c, nil, CheckoutRequest{Kind: "line", PackageID: month}); err != nil || q.Total != 1000 {
		t.Errorf("no period asked: the first: %+v %v", q, err)
	}
	o, err := s.ShopOrder(ctx, c, CheckoutRequest{Kind: "line", PackageID: month, Months: 12}, Pay{Method: "manual"}, "https://shop.example.test", "198.51.100.9")
	if err != nil {
		t.Fatal(err)
	}
	if o.Months != 12 || o.AmountCents != 11999 || o.Description != "Month · 12 months" {
		t.Errorf("order: months %d, amount %d, %q", o.Months, o.AmountCents, o.Description)
	}

	// restream: the picked periods, the package's tiers
	rl, err := s.RestreamPackagesIn(ctx, f)
	if err != nil || len(rl) != 1 || len(rl[0].Periods) != 2 || rl[0].Periods[1].PriceCents != 27000 || rl[0].Periods[1].Discount != 10 {
		t.Fatalf("restream: %+v %v", rl, err)
	}
	if q, err := s.Quote(ctx, c, nil, CheckoutRequest{Kind: "restream", PackageID: rs, Months: 6}); err != nil || q.Total != 27000 {
		t.Errorf("restream 6 months: %+v %v", q, err)
	}
	if _, err := s.Quote(ctx, c, nil, CheckoutRequest{Kind: "restream", PackageID: rs, Months: 3}); err == nil {
		t.Error("a restream period the storefront does not sell was priced")
	}
}
