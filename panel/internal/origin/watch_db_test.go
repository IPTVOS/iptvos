package origin

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestLook: the look at the panel's own names tells the request handling
// which of them Cloudflare proxies and which resolve straight to a server;
// a name that does not resolve for once keeps what was known, a name never
// resolved is not known, and a stream server's or a switched-off name is
// none of the panel's.
func TestLook(t *testing.T) {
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
	ips := map[string][]string{"panel.example.org": {"104.16.0.9", "2606:4700::1"}, "look-cf.example.org": {"104.16.0.10"}, "look-half.example.org": {"104.16.0.9", "203.0.113.5"},
		"look-direct.example.org": {"203.0.113.5"}, "look-gone.example.org": nil, "look-off.example.org": {"104.16.0.9"}}
	for h := range ips {
		if h == "panel.example.org" {
			continue // PUBLIC_URL's
		}
		id, err := st.SaveDomain(ctx, 0, store.Domain{Host: h, Roles: []string{"login"}, Enabled: h != "look-off.example.org"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.DeleteDomain(context.Background(), id) })
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	s := New(set, st, nil, "https://panel.example.org/admin")
	s.resolve = func(_ context.Context, h string) []string { return ips[h] }
	t.Cleanup(func() { clientip.SetEdgeHosts(nil, nil) })
	if got, at := s.ProxiedNames(); got != nil || !at.IsZero() {
		t.Fatalf("before the first look: %v %v", got, at)
	}
	s.Look(ctx)
	check := func(when string, proxied, direct, unknown []string) {
		t.Helper()
		for _, h := range proxied {
			if !clientip.EdgeHost(h) || clientip.DirectHost(h) {
				t.Errorf("%s: %s is not known as proxied", when, h)
			}
		}
		for _, h := range direct {
			if clientip.EdgeHost(h) || !clientip.DirectHost(h) {
				t.Errorf("%s: %s is not known as not proxied", when, h)
			}
		}
		for _, h := range unknown {
			if clientip.EdgeHost(h) || clientip.DirectHost(h) {
				t.Errorf("%s: %s is known", when, h)
			}
		}
	}
	check("first look", []string{"panel.example.org", "look-cf.example.org"}, []string{"look-direct.example.org", "look-half.example.org"},
		[]string{"look-gone.example.org", "look-off.example.org", "stranger.example.net"})
	got, at := s.ProxiedNames()
	slices.Sort(got)
	if !slices.Equal(got, []string{"look-cf.example.org", "panel.example.org"}) || at.IsZero() {
		t.Fatalf("Main's proxied names: %v", got)
	}
	// a record switched at Cloudflare; a name that does not resolve for once keeps what was known
	ips["look-cf.example.org"], ips["look-direct.example.org"], ips["panel.example.org"] = []string{"203.0.113.5"}, []string{"104.16.0.12"}, nil
	s.Look(ctx)
	check("second look", []string{"panel.example.org", "look-direct.example.org"}, []string{"look-cf.example.org", "look-half.example.org"}, []string{"look-gone.example.org"})
	// a look that is cut short changes nothing
	gone, cancel := context.WithCancel(ctx)
	cancel()
	ips["look-cf.example.org"] = []string{"104.16.0.10"}
	s.Look(gone)
	check("a look cut short", []string{"panel.example.org"}, []string{"look-cf.example.org"}, nil)
}
