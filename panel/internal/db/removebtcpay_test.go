package db

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestRemoveBTCPayMigration (migration 0228): the BTCPay connections go, the
// orders stay, a storefront limited to BTCPay takes 11Pay (never an empty
// list, which would mean every method), and the exchange rates become
// automatic only where the owner never set up a currency.
func TestRemoveBTCPayMigration(t *testing.T) {
	base := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx, admin := testPool(t, PoolOptions{MaxConns: 2})
	for i, c := range []struct {
		currency, fx, fxLive string
		live                 int
	}{
		{"EUR", `{}`, `{}`, 6},
		{"USD", `{}`, `{"currencies":{}}`, 6},
		{"EUR", `{"USD":1.1}`, `{}`, 0},
		{"EUR", `{}`, `{"currencies":{"USD":{"live":true,"markup_pct":2}}}`, 1},
	} {
		name := "mig0228_" + strconv.Itoa(i) + "_" + strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
		if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`) })
		u, err := url.Parse(base)
		if err != nil {
			t.Fatal(err)
		}
		u.Path = "/" + name
		pool, err := Connect(ctx, PoolOptions{URL: u.String(), MaxConns: 2})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0227_btcpay_transition.sql"), "migrations"); err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{
			`INSERT INTO billing_config (id) VALUES (1) ON CONFLICT DO NOTHING`,
			`UPDATE billing_config SET server_url='https://pay.example.test', store_id='st1', api_key_enc='x'`,
			`INSERT INTO orders (ref, description, kind, method, status, amount_cents, currency) VALUES ('r1','x','credits','btcpay','paid',999,'EUR'), ('r2','x','credits','btcpay','pending',999,'EUR')`,
			`INSERT INTO storefronts (slug, name, pay_methods) VALUES ('a','a','{btcpay}'), ('b','b','{btcpay,11pay}'), ('c','c','{manual,btcpay}'), ('d','d','{}')`,
		} {
			if _, err := pool.Exec(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		if _, err := pool.Exec(ctx, `UPDATE billing_config SET currency=$1, fx=$2, fx_live=$3`, c.currency, c.fx, c.fxLive); err != nil {
			t.Fatal(err)
		}
		if _, err := MigrateFS(ctx, pool, migrationsUpTo(t, "0228_remove_btcpay.sql"), "migrations"); err != nil {
			t.Fatal(err)
		}
		var live, orders, left int
		var own bool
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM jsonb_each(COALESCE(fx_live->'currencies','{}')) e WHERE (e.value->>'live')::boolean),
			COALESCE(fx_live->'currencies' ? currency, false) FROM billing_config`).Scan(&live, &own); err != nil {
			t.Fatal(err)
		}
		if live != c.live || own {
			t.Errorf("%d: %d automatic currencies (own %v), want %d", i, live, own, c.live)
		}
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM orders WHERE method='btcpay'),
			(SELECT count(*) FROM information_schema.columns WHERE table_name IN ('billing_config','seller_billing')
			 AND column_name IN ('server_url','store_id','api_key_enc','webhook_id','webhook_secret_enc','btcpay_paused'))`).Scan(&orders, &left); err != nil {
			t.Fatal(err)
		}
		if orders != 2 || left != 0 {
			t.Errorf("%d: %d orders, want 2; %d BTCPay columns, want 0", i, orders, left)
		}
		var fronts string
		if err := pool.QueryRow(ctx, `SELECT string_agg(slug || '=' || array_to_string(pay_methods,'+'), ' ' ORDER BY slug) FROM storefronts WHERE slug IN ('a','b','c','d')`).Scan(&fronts); err != nil {
			t.Fatal(err)
		}
		// no rates yet: every storefront sold in the main currency, and still does
		var others int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM storefronts WHERE slug IN ('a','b','c','d') AND currency <> $1`, c.currency).Scan(&others); err != nil {
			t.Fatal(err)
		}
		if c.live == 6 && others != 0 {
			t.Errorf("%d: %d storefronts would change their currency with the first rates", i, others)
		}
		if want := "a=11pay b=11pay c=manual+11pay d="; fronts != want {
			t.Errorf("%d: %s, want %s", i, fronts, want)
		}
		pool.Close()
	}
}
