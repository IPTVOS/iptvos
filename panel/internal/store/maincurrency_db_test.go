package store

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// The numbers of all prices stay when the main currency changes: the
// operator's storefronts that sold in it move along with their own prices,
// the resellers' minimums too; a rate counted from the old one is refused.
func TestSaveMainCurrency(t *testing.T) {
	base := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	// a database of its own: the test changes the one billing setup
	ctx := context.Background()
	admin, err := db.Connect(ctx, db.PoolOptions{URL: base, MaxConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	name := "maincur_" + strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(ctx, `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`) }()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	pool, err := db.Connect(ctx, db.PoolOptions{URL: u.String(), MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := New(pool)
	must := func(q string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return id
	}
	must(`UPDATE billing_config SET currency = 'EUR', fx = '{"GBP": 0.8}' RETURNING id`)
	plain := must(`INSERT INTO packages (name, duration_days, price_cents, min_prices) VALUES ('mc-a', 30, 999, '{"EUR": 800}') RETURNING id`)
	exact := must(`INSERT INTO packages (name, duration_days, price_cents, prices, min_prices) VALUES ('mc-b', 30, 999, '{"USD": 1600, "GBP": 700}', '{"EUR": 800, "USD": 900}') RETURNING id`)
	front := func(slug, cur string) int64 {
		return must(`INSERT INTO storefronts (slug, name, currency, periods) VALUES ($1, $1, $2, '{"line": {"5": {"1": {"EUR": 1299}, "3": {}}}}') RETURNING id`, slug, cur)
	}
	eur, gbp, none := front("mc-eur", "EUR"), front("mc-gbp", "GBP"), front("mc-try", "TRY")

	if err := st.SaveMainCurrency(ctx, "CHF", "USD", FXLive{}, nil); !errors.Is(err, ErrCurrencyChanged) {
		t.Fatalf("from a currency that is not the main one: %v", err)
	}
	if err := st.SaveMainCurrency(ctx, "EUR", "USD", FXLive{}, map[string]float64{"EUR": 0.9}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveFXLive(ctx, "EUR", FXLive{}, map[string]float64{"USD": 1.1}); !errors.Is(err, ErrCurrencyChanged) {
		t.Errorf("rates counted from the old main currency: %v", err)
	}
	if err := st.SaveFXLive(ctx, "USD", FXLive{}, map[string]float64{"EUR": 0.95}); err != nil {
		t.Error(err)
	}
	for _, c := range []struct {
		what, q string
		id      int64
		want    string
	}{
		{"package", `SELECT price_cents || ' ' || prices::text || ' ' || min_prices::text FROM packages WHERE id = $1`, plain, `999 {} {"EUR": 800, "USD": 800}`},
		{"package with an exact price", `SELECT price_cents || ' ' || prices::text || ' ' || min_prices::text FROM packages WHERE id = $1`, exact, `1600 {"GBP": 700} {"EUR": 800, "USD": 900}`},
		{"storefront in the main currency", `SELECT currency || ' ' || (periods#>>'{line,5}') FROM storefronts WHERE id = $1`, eur, `USD {"1": {"EUR": 1299, "USD": 1299}, "3": {}}`},
		{"storefront in another currency", `SELECT currency || ' ' || (periods#>>'{line,5}') FROM storefronts WHERE id = $1`, gbp, `GBP {"1": {"EUR": 1299}, "3": {}}`},
		{"storefront without a rate", `SELECT currency || ' ' || (periods#>>'{line,5}') FROM storefronts WHERE id = $1`, none, `USD {"1": {"EUR": 1299, "USD": 1299}, "3": {}}`},
	} {
		var got string
		if err := pool.QueryRow(ctx, c.q, c.id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: %s, want %s", c.what, got, c.want)
		}
	}
}
