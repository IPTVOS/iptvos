package origin

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestLeaks: every domain is in the result, whatever it points to, and so
// are the channels Main serves viewers for.
func TestLeaks(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	if err := st.SetSetting(ctx, "dns_main_ip", "203.0.113.5"); err != nil {
		t.Fatal(err)
	}
	ips := map[string][]string{"proxied.example.com": {"104.16.0.9"}, "direct.example.com": {"203.0.113.5"}, "other.example.com": {"198.51.100.4"}, "gone.example.com": nil}
	for h := range ips {
		if _, err := st.SaveDomain(ctx, 0, store.Domain{Host: h, Roles: []string{"login"}, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	s := New(set, st, nil, "")
	s.resolve = func(_ context.Context, h string) []string { return ips[h] }
	streams := 3
	s.SetMainStreams(func() int { return streams })
	has := func(key, arg, val string) bool {
		return slices.ContainsFunc(s.Leaks(ctx), func(f Finding) bool { return f.Key == key && f.Args[arg] == val })
	}
	for key, host := range map[string]string{"domain_proxied": "proxied.example.com", "domain_direct": "direct.example.com",
		"domain_elsewhere": "other.example.com", "domain_unresolved": "gone.example.com"} {
		if !has(key, "host", host) {
			t.Errorf("no %s for %s: %+v", key, host, s.Leaks(ctx))
		}
	}
	if !has("streams_on_main", "count", "3") {
		t.Error("the channels on Main are missing")
	}
	if streams = 0; has("streams_on_main", "count", "0") {
		t.Error("no channel on Main is no finding")
	}
	// the binding of playlist links needs Cloudflare mode when viewers come through Cloudflare
	t.Cleanup(func() {
		_, _ = set.Update(context.Background(), map[string]any{"bind_token_ip": false, "cf_mode": false})
	})
	for _, c := range []struct{ bind, mode, want bool }{{true, false, true}, {true, true, false}, {false, false, false}} {
		if _, err := set.Update(ctx, map[string]any{"bind_token_ip": c.bind, "cf_mode": c.mode}); err != nil {
			t.Fatal(err)
		}
		if has("bind_without_cf_mode", "", "") != c.want {
			t.Errorf("binding %v, Cloudflare mode %v: %+v", c.bind, c.mode, s.Leaks(ctx))
		}
	}
}
