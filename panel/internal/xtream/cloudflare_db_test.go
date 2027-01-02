package xtream

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestBansBehindCloudflareModeOff runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL), the Cloudflare mode off. On a name the panel
// found proxied, a ban and the request limit go by the visitor Cloudflare
// names. A request from Cloudflare's networks for any other name names
// nobody the panel takes its word for: no visitor is banned on its say, no
// ban is written for Cloudflare's address, and such requests are held back
// by that address. A header from outside Cloudflare's networks counts for
// nothing.
func TestBansBehindCloudflareModeOff(t *testing.T) {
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
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	set.SetBanCheck(c.IPBanned)
	old := set.Get()
	if old.CFMode {
		t.Fatal("the Cloudflare mode is off until the operator switches it on")
	}
	t.Cleanup(func() {
		_, _ = set.Update(context.Background(), map[string]any{"bruteforce_max": float64(old.BruteforceMax), "api_per_minute": float64(old.APIPerMinute)})
	})
	if _, err := set.Update(ctx, map[string]any{"bruteforce_max": float64(3), "api_per_minute": float64(0)}); err != nil {
		t.Fatal(err)
	}
	clean := func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE username = 'cfmodeoff'`) }
	clean()
	t.Cleanup(clean)
	hash, err := auth.HashPassword("pw-cfmodeoff")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(ctx, store.NewUser{Username: "cfmodeoff", PasswordHash: hash, Status: "active", MaxConnections: 1}, nil); err != nil {
		t.Fatal(err)
	}
	h := New(&config.Config{SecretKey: "cfmodeoff-test-secret-0123456789"}, b, log, auth.NewService(st, c), st, c, set, nil, nil)
	mux := http.NewServeMux()
	h.Register(mux)

	if err := clientip.SetTrustedProxies("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientip.SetTrustedProxies("") })
	clientip.SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("104.16.0.0/13"), netip.MustParsePrefix("2606:4700::/32")})
	t.Cleanup(func() { clientip.SetEdgeNetworks(nil) })
	clientip.SetEdgeMode(false)
	clientip.SetEdgeHosts([]string{"panel.example.test"}, nil)
	t.Cleanup(func() { clientip.SetEdgeHosts(nil, nil) })

	const edge, edge6 = "104.16.0.9", "2606:4700::1"
	host := "panel.example.test"
	// ask sends a player API sign-in the way the local proxy passes it on:
	// hop is who connected to the server, visitor what CF-Connecting-IP says.
	// It returns the status and whether the line was signed in.
	ask := func(hop, visitor, user, password string) (int, bool) {
		r := httptest.NewRequest("GET", "/player_api.php?username="+user+"&password="+password, nil)
		r.RemoteAddr, r.Host = "127.0.0.1:40000", host
		r.Header.Set("X-Forwarded-For", hop)
		if visitor != "" {
			r.Header.Set("CF-Connecting-IP", visitor)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec.Code, strings.Contains(rec.Body.String(), `"auth":1`)
	}
	in := func(hop, visitor string) bool {
		_, ok := ask(hop, visitor, "cfmodeoff", "pw-cfmodeoff")
		return ok
	}
	const guesser, customer, customer6 = "198.51.100.66", "203.0.113.20", "2001:db8:5::20"
	if !in(edge, customer) {
		t.Fatal("a customer through Cloudflare cannot sign in")
	}

	// a visitor guesses passwords of other lines through Cloudflare until they are banned
	for range 3 {
		ask(edge, guesser, "cfguessed", "nope")
	}
	if !c.IPBanned(ctx, guesser) {
		t.Fatal("the guesser behind Cloudflare is not banned")
	}
	for _, ip := range []string{edge, edge6, customer} {
		if c.IPBanned(ctx, ip) {
			t.Fatalf("%s is banned for what another visitor did", ip)
		}
	}
	if code, ok := ask(edge, guesser, "cfmodeoff", "pw-cfmodeoff"); code != http.StatusForbidden || ok {
		t.Fatalf("the banned visitor gets %d", code)
	}
	// the other customers behind the same address of Cloudflare's go on
	if !in(edge, customer) {
		t.Fatal("another customer through the same Cloudflare address is refused")
	}
	if !in(edge6, customer6) {
		t.Fatal("a customer over IPv6 is refused")
	}

	// through Cloudflare's networks for a name that is not the panel's (anyone
	// can point a zone of their own at the server), or with a header that
	// names no visitor's address: the header counts for nothing. Nobody is
	// banned on its say, no ban is written for Cloudflare's address, and the
	// requests from that address that name nobody are held back
	const framed, edge2, edge3 = "203.0.113.200", "104.16.0.77", "104.16.0.78"
	host = "zone-of-someone.example.net"
	for range 3 {
		ask(edge2, framed, "cfguessed3", "nope")
	}
	if c.IPBanned(ctx, framed) || c.IPBanned(ctx, edge2) {
		t.Fatalf("a foreign name through Cloudflare: named visitor banned %v, Cloudflare's address banned %v", c.IPBanned(ctx, framed), c.IPBanned(ctx, edge2))
	}
	if code, ok := ask(edge2, framed, "cfmodeoff", "pw-cfmodeoff"); code != http.StatusTooManyRequests || ok {
		t.Fatalf("held back: %d", code)
	}
	host = "panel.example.test"
	for range 3 {
		ask(edge3, "10.0.0.5", "cfguessed4", "nope") // a private address in the header
	}
	if c.IPBanned(ctx, "10.0.0.5") || c.IPBanned(ctx, edge3) {
		t.Fatal("a header with a private address")
	}
	if code, _ := ask(edge3, "192.168.1.1", "cfmodeoff", "pw-cfmodeoff"); code != http.StatusTooManyRequests {
		t.Fatalf("held back, private header: %d", code)
	}
	// the customers Cloudflare names on the panel's own name go on through the same addresses
	if !in(edge2, framed) || !in(edge3, customer) {
		t.Fatal("named visitors through an address whose unnamed requests are held back")
	}
	// unnamed requests are limited by Cloudflare's address also without any wrong sign-in
	host = "zone-of-someone.example.net"
	const edge4 = "104.16.0.79"
	last := 0
	for range edgePerMinute + 3 {
		last, _ = ask(edge4, customer, "cfmodeoff", "pw-cfmodeoff")
	}
	if last != http.StatusTooManyRequests || c.IPBanned(ctx, edge4) {
		t.Fatalf("unnamed requests over the limit: %d", last)
	}
	host = "panel.example.test"

	// a made-up header from outside Cloudflare's networks: the ban is the sender's own
	const sender, named = "198.51.100.99", "203.0.113.77"
	for range 3 {
		ask(sender, named, "cfguessed2", "nope")
	}
	if c.IPBanned(ctx, named) || !c.IPBanned(ctx, sender) {
		t.Fatalf("a header from outside: named visitor banned %v, sender banned %v", c.IPBanned(ctx, named), c.IPBanned(ctx, sender))
	}
	if !in(edge, named) {
		t.Fatal("the visitor named in a header from outside is refused")
	}

	// the request limit counts each visitor behind Cloudflare apart
	if _, err := set.Update(ctx, map[string]any{"bruteforce_max": float64(0), "api_per_minute": float64(5)}); err != nil {
		t.Fatal(err)
	}
	const busy = "203.0.113.150"
	last = 0
	for range 8 {
		last, _ = ask(edge, busy, "cfmodeoff", "pw-cfmodeoff")
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("a visitor over the limit gets %d", last)
	}
	if !in(edge, customer) {
		t.Fatal("another customer behind the same address is refused once one is over the limit")
	}
}

// TestLinkBindingBehindCloudflare runs against a throwaway database: a
// playlist's links that are bound to the address that loaded it stay bound
// behind Cloudflare, to the visitor Cloudflare names – with the mode on, and
// with it off on a name the panel found proxied. The binding is skipped only
// for a request from Cloudflare's networks that names nobody while the mode
// is off: its address is Cloudflare's and changes.
func TestLinkBindingBehindCloudflare(t *testing.T) {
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
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	redis := miniredis.RunT(t)
	c, err := cache.New(ctx, cache.Options{Addr: redis.Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	old := set.Get()
	t.Cleanup(func() {
		_, _ = set.Update(context.Background(), map[string]any{"bind_token_ip": old.BindTokenIP, "playlist_links": old.PlaylistLinks,
			"token_ttl_hours": float64(old.TokenTTLHours), "playlist_per_hour": float64(old.PlaylistPerHour), "cf_mode": old.CFMode, "api_per_minute": float64(old.APIPerMinute)})
	})
	if _, err := set.Update(ctx, map[string]any{"bind_token_ip": true, "playlist_links": "play", "token_ttl_hours": float64(1), "playlist_per_hour": float64(0), "cf_mode": false, "api_per_minute": float64(0)}); err != nil {
		t.Fatal(err)
	}
	clean := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE username = 'cflinks'`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE stream_slug = 'cflinks-live'`)
	}
	clean()
	t.Cleanup(clean)
	if _, err := pool.Exec(ctx, `INSERT INTO streams (name, stream_slug, source_url, stream_type, sort_order) VALUES ('Bound', 'cflinks-live', 'http://203.0.113.20/a.ts', 'live', 0)`); err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("pw-cflinks")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(ctx, store.NewUser{Username: "cflinks", PasswordHash: hash, Status: "active", MaxConnections: 1}, nil); err != nil {
		t.Fatal(err)
	}
	h := New(&config.Config{SecretKey: "cflinks-test-secret-0123456789ab"}, b, log, auth.NewService(st, c), st, c, set, nil, nil)
	mux := http.NewServeMux()
	h.Register(mux)
	edges := []netip.Prefix{netip.MustParsePrefix("104.16.0.0/13")}
	clientip.SetEdgeNetworks(edges)
	clientip.SetEdgeHosts([]string{"panel.example.test"}, nil)
	if err := clientip.SetTrustedProxies("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		clientip.SetEdgeNetworks(nil)
		clientip.SetEdgeHosts(nil, nil)
		clientip.SetEdgeMode(false)
		_ = clientip.SetTrustedProxies("")
	})
	doms := domains.New(st, "")
	doms.SetNetwork(func(ip string) bool { return clientip.EdgeAddr(ip) }, nil)
	h.SetDomains(doms)
	// get asks through the local proxy: hop connected to it, visitor is what
	// a CF-Connecting-IP header names ("" = none)
	get := func(path, host, hop, visitor string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr, r.Host = "127.0.0.1:40000", host
		r.Header.Set("X-Forwarded-For", hop)
		if visitor != "" {
			r.Header.Set("CF-Connecting-IP", visitor)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec
	}
	playlist := func(host, hop, visitor string) string {
		t.Helper()
		body := get("/get.php?username=cflinks&password=pw-cflinks&type=m3u_plus", host, hop, visitor).Body.String()
		for _, l := range strings.Split(body, "\n") {
			if u, err := url.Parse(l); err == nil && strings.HasPrefix(u.Path, "/play/") {
				return u.Path
			}
		}
		t.Fatalf("no play link: %s", body)
		return ""
	}
	// there is no stream server here: a link that opens ends in another answer than 403
	opens := func(link, host, hop, visitor string) bool {
		return get(link, host, hop, visitor).Code != http.StatusForbidden
	}
	const own, foreign = "panel.example.test", "zone-of-someone.example.net"
	const edgeA, edgeB, home, other = "104.16.0.9", "104.17.3.3", "203.0.113.50", "203.0.113.51"

	for _, mode := range []bool{false, true} {
		if _, err := set.Update(ctx, map[string]any{"cf_mode": mode}); err != nil {
			t.Fatal(err)
		}
		clientip.SetEdgeMode(mode)
		link := playlist(own, edgeA, home)
		tok, _, _ := strings.Cut(strings.TrimPrefix(link, "/play/"), "/")
		if p, err := h.links.Open(tok); err != nil || p.Addr == "" {
			t.Fatalf("mode %v: the link of a visitor Cloudflare names is not bound: %+v %v", mode, p, err)
		}
		if !opens(link, own, edgeA, home) || !opens(link, own, edgeB, home) {
			t.Errorf("mode %v: the visitor's own link through another of Cloudflare's servers", mode)
		}
		if opens(link, own, edgeB, other) {
			t.Errorf("mode %v: another visitor opens a bound link", mode)
		}
		if opens(link, own, "198.51.100.77", home) {
			t.Errorf("mode %v: a header from outside Cloudflare's networks opens a bound link", mode)
		}
		// a request from Cloudflare's networks that names nobody
		if got := opens(link, own, edgeB, ""); got != !mode {
			t.Errorf("mode %v: a bound link from Cloudflare's address without a visitor opens: %v", mode, got)
		}
	}
	// mode off, a name that is not the panel's: nobody is named, the address
	// is Cloudflare's and changes – such a playlist's links are not bound
	if _, err := set.Update(ctx, map[string]any{"cf_mode": false}); err != nil {
		t.Fatal(err)
	}
	clientip.SetEdgeMode(false)
	loose := playlist(foreign, edgeA, home)
	tok, _, _ := strings.Cut(strings.TrimPrefix(loose, "/play/"), "/")
	if p, err := h.links.Open(tok); err != nil || p.Addr != "" {
		t.Fatalf("a playlist through Cloudflare that names nobody is bound to Cloudflare's address: %+v %v", p, err)
	}
	if !opens(loose, foreign, edgeB, other) {
		t.Error("its link through another of Cloudflare's servers")
	}
}
