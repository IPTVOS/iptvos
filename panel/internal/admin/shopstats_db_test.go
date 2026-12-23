package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/analytics"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestShopStatsSites runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL): the shop's report adds up the sites the
// switcher names, and the orders and the revenue it shows are those of the
// same storefronts – the shop of before is the default storefront and the
// orders without one; revenue is per currency, paid amounts first.
func TestShopStatsSites(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 8})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	clean := func() {
		for _, q := range []string{`DELETE FROM orders WHERE ref LIKE 'an-test-%'`, `DELETE FROM storefronts WHERE slug = 'an-north'`,
			`DELETE FROM hits WHERE site IN ('shop', 'sf:an-north')`, `DELETE FROM hit_sessions WHERE site IN ('shop', 'sf:an-north')`} {
			if _, err := pool.Exec(context.Background(), q); err != nil {
				t.Fatal(err)
			}
		}
	}
	clean()
	t.Cleanup(clean)

	north, err := st.CreateStorefront(ctx, &store.Storefront{Slug: "an-north", Name: "North", ThemeID: "clean", DefaultLang: "en", Langs: []string{"en"}, Currency: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	var def *int64
	if f, err := st.DefaultStorefront(ctx); err == nil && f != nil {
		def = &f.ID
	}
	order := func(ref string, front *int64, status string, cents int, paidCents *int, currency string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO orders (ref, kind, status, description, amount_cents, paid_cents, currency, storefront_id, paid_at)
			VALUES ($1, 'line', $2, 'test', $3, $4, $5, $6, CASE WHEN $2 = 'paid' THEN now() - interval '1 hour' END)`, "an-test-"+ref, status, cents, paidCents, currency, front); err != nil {
			t.Fatal(err)
		}
	}
	lower := 800
	order("a", nil, "paid", 1000, nil, "EUR")          // the shop of before: no storefront
	order("b", def, "paid", 2000, nil, "EUR")          // the default storefront (or none again)
	order("c", &north.ID, "paid", 1500, nil, "USD")    // North, in dollars
	order("d", &north.ID, "paid", 900, &lower, "EUR")  // North, in euros: what was paid counts
	order("e", &north.ID, "pending", 5000, nil, "USD") // not paid: no order of the report

	an := analytics.New(pool, "shop", nil)
	an.Extras = ShopExtras(st)
	now := time.Now()
	for _, h := range []analytics.Hit{
		{At: now.Add(-50 * time.Minute), Site: "shop", Visitor: "s1", Path: "/shop", Country: "DE"},
		{At: now.Add(-40 * time.Minute), Site: "sf:an-north", Visitor: "n1", Path: "/", Country: "US"},
		{At: now.Add(-30 * time.Minute), Site: "sf:an-north", Visitor: "n2", Path: "/pricing", Country: "US"},
	} {
		if _, err := an.Record(ctx, h); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := i18n.Load("en")
	h := &Handler{st: st, an: an, set: settings.New(st), b: b}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/admin/shop/analytics", h.shopAnalytics)
	mux.HandleFunc("GET /api/admin/shop/analytics/{part}", h.shopAnalytics)
	get := func(url string) (int, *analytics.Report, string) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
		var rep analytics.Report
		if w.Code == http.StatusOK && strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
			if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
				t.Fatalf("%s: %v", url, err)
			}
		}
		return w.Code, &rep, w.Body.String()
	}
	money := func(rep *analytics.Report) string {
		var out []string
		for _, c := range rep.Conversions {
			out = append(out, c.Key+c.Currency+"="+strconv.Itoa(c.Count)+"/"+strconv.Itoa(int(c.Cents)))
		}
		return strings.Join(out, " ")
	}

	// every storefront: three sessions, four paid orders, the revenue per currency
	code, rep, body := get("/api/admin/shop/analytics?range=7d")
	if code != 200 {
		t.Fatalf("all: %d %s", code, body)
	}
	if rep.Site != "all" || rep.Totals.Sessions != 3 || rep.Totals.Visitors != 3 {
		t.Errorf("all: site %q totals %+v", rep.Site, rep.Totals)
	}
	if got := money(rep); got != "orders=4/0 revenueEUR=3/3800 revenueUSD=1/1500" {
		t.Errorf("all: %s", got)
	}
	names := map[string]string{}
	for _, o := range rep.Sites {
		names[o.Key] = o.Name
	}
	if _, ok := names["all"]; !ok || names["sf:an-north"] != "North" || rep.Sites[0].Key != "all" {
		t.Errorf("the switcher's sites: %+v", rep.Sites)
	}
	if _, ok := names["shop"]; !ok {
		t.Errorf("the shop is no site of the switcher: %+v", rep.Sites)
	}
	// the shop alone: its visitor and its two orders
	if code, rep, body = get("/api/admin/shop/analytics?range=7d&site=shop"); code != 200 || rep.Totals.Sessions != 1 || money(rep) != "orders=2/0 revenueEUR=2/3000" {
		t.Errorf("shop: %d %+v %s %s", code, rep.Totals, money(rep), body)
	}
	// one storefront: its visitors, its orders, both of its currencies
	if code, rep, body = get("/api/admin/shop/analytics?range=7d&site=sf:an-north"); code != 200 || rep.Totals.Sessions != 2 || money(rep) != "orders=2/0 revenueEUR=1/800 revenueUSD=1/1500" {
		t.Errorf("North: %d %+v %s %s", code, rep.Totals, money(rep), body)
	}
	if len(rep.Location["country"]) != 1 || rep.Location["country"][0].Key != "US" {
		t.Errorf("North's countries: %+v", rep.Location)
	}
	// an unknown site and an unknown range are bad requests
	for _, url := range []string{"/api/admin/shop/analytics?site=sf:nowhere", "/api/admin/shop/analytics?range=fortnight", "/api/admin/shop/analytics/list?dim=shoe-size"} {
		if code, _, body := get(url); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", url, code, body)
		}
	}
	// the full list and the export
	if code, _, body := get("/api/admin/shop/analytics/list?range=7d&dim=page&limit=2"); code != 200 || !strings.Contains(body, `"total":3`) {
		t.Errorf("list: %d %s", code, body)
	}
	if code, _, body := get("/api/admin/shop/analytics/export?range=7d&dim=country"); code != 200 || !strings.HasPrefix(body, "country,visitors,sessions,page_views\nUS,2,2,2\nDE,1,1,1\n") {
		t.Errorf("export: %d %s", code, body)
	}
}
