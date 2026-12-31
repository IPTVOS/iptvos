package db

import (
	"context"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestLinkProtectionStartsOff: values of the link protection stored before it
// was enforced do not switch it on at the update; what the operator sets
// afterwards stays.
func TestLinkProtectionStartsOff(t *testing.T) {
	ctx, pool := testPool(t, PoolOptions{MaxConns: 2})
	if _, err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	set := settings.New(store.New(pool))
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	def := set.Get()
	put := func(bind, links, ttl string) {
		t.Helper()
		if _, err := pool.Exec(context.Background(), `INSERT INTO settings (key, value) VALUES ('bind_token_ip', $1), ('playlist_links', $2), ('token_ttl_hours', $3)
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, bind, links, ttl); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { put("false", "play", "24") })
	for _, c := range []struct {
		bind, links, ttl string
		wantLinks        string
		wantTTL          int
	}{
		{"true", "token", "2", "play", 24},
		{"false", "legacy", "24", "legacy", 24},
		{"true", "play", "168", "play", 168},
		{"true", "play", "", "play", 24},
	} {
		put(c.bind, c.links, c.ttl)
		if _, err := pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version LIKE '0256%'`); err != nil {
			t.Fatal(err)
		}
		if _, err := Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
		if err := set.Load(ctx); err != nil {
			t.Fatal(err)
		}
		if v := set.Get(); v.BindTokenIP || v.PlaylistLinks != c.wantLinks || v.TokenTTLHours != c.wantTTL {
			t.Errorf("stored %+v: bound %v, links %s, %d h", c, v.BindTokenIP, v.PlaylistLinks, v.TokenTTLHours)
		}
	}
	if def.BindTokenIP || def.PlaylistLinks != "play" || def.TokenTTLHours != 24 {
		t.Errorf("a new panel: bound %v, links %s, %d h", def.BindTokenIP, def.PlaylistLinks, def.TokenTTLHours)
	}
	// switched on afterwards: it stays on
	put("true", "token", "2")
	if _, err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if v := set.Get(); !v.BindTokenIP || v.PlaylistLinks != "token" || v.TokenTTLHours != 2 {
		t.Errorf("switched on after the update: bound %v, links %s, %d h", v.BindTokenIP, v.PlaylistLinks, v.TokenTTLHours)
	}
}
