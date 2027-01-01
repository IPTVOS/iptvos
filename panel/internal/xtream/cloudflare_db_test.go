package xtream

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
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
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestBansBehindCloudflareModeOff runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL): with a domain behind Cloudflare and the
// Cloudflare mode off, a ban and the request limit hit the visitor who
// earned them – not Cloudflare's address, which every other customer has
// too – and nobody gets another visitor banned with a made-up header.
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

	const edge, edge6 = "104.16.0.9", "2606:4700::1"
	// ask sends a player API sign-in the way the local proxy passes it on:
	// hop is who connected to the server, visitor what CF-Connecting-IP says.
	// It returns the status and whether the line was signed in.
	ask := func(hop, visitor, user, password string) (int, bool) {
		r := httptest.NewRequest("GET", "/player_api.php?username="+user+"&password="+password, nil)
		r.RemoteAddr = "127.0.0.1:40000"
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

	// a made-up header from outside Cloudflare's networks: the ban is the sender's own
	const forger, victim = "198.51.100.99", "203.0.113.77"
	for range 3 {
		ask(forger, victim, "cfguessed2", "nope")
	}
	if c.IPBanned(ctx, victim) || !c.IPBanned(ctx, forger) {
		t.Fatalf("forged header: victim banned %v, sender banned %v", c.IPBanned(ctx, victim), c.IPBanned(ctx, forger))
	}
	if !in(edge, victim) {
		t.Fatal("the visitor named in a forged header is refused")
	}

	// the request limit counts each visitor behind Cloudflare apart
	if _, err := set.Update(ctx, map[string]any{"bruteforce_max": float64(0), "api_per_minute": float64(5)}); err != nil {
		t.Fatal(err)
	}
	const busy = "203.0.113.150"
	last := 0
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

// TestGuideBehindCloudflare: a guide that cannot begin within Cloudflare's
// time limit does not end as its error 524: the player behind Cloudflare is
// asked to come back before the limit, the guide goes on being made, and the
// next request gets it.
func TestGuideBehindCloudflare(t *testing.T) {
	r := newXMLTVRig(t)
	one := r.channel("one", 0)
	r.show(one, "One-now", time.Now())
	clientip.SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("104.16.0.0/13")})
	t.Cleanup(func() { clientip.SetEdgeNetworks(nil) })
	defer func(d time.Duration) { edgeWait = d }(edgeWait)
	edgeWait = 50 * time.Millisecond
	for range guideRenders { // every place is taken: the guide cannot begin
		r.h.guides.slots <- struct{}{}
	}
	u := r.line("a", one)
	ask := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "http://panel.example.com/xmltv.php", nil)
		req.RemoteAddr = "104.16.0.9:40000"
		req.Header.Set("CF-Connecting-IP", "203.0.113.8")
		w := httptest.NewRecorder()
		r.h.xmltvFor(w, req, u)
		return w
	}
	start := time.Now()
	if w := ask(); w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" || time.Since(start) > guideWait/2 {
		t.Fatalf("behind Cloudflare: %d %v after %s", w.Code, w.Header(), time.Since(start))
	}
	for range guideRenders {
		<-r.h.guides.slots
	}
	edgeWait = 10 * time.Second
	if w := ask(); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "One-now") {
		t.Fatalf("coming back: %d", w.Code)
	}
}
