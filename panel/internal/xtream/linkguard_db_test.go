package xtream

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestStreamLinkProtection runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL): a playlist's stream links open only from the
// address that loaded it and only for the lifetime, when the operator
// switched that on – and always for the viewer who loaded it.
func TestStreamLinkProtection(t *testing.T) {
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
	if old.BindTokenIP {
		t.Fatal("the protection is off until the operator switches it on")
	}
	t.Cleanup(func() {
		_, _ = set.Update(context.Background(), map[string]any{"bind_token_ip": old.BindTokenIP, "playlist_links": old.PlaylistLinks,
			"token_ttl_hours": float64(old.TokenTTLHours), "playlist_per_hour": float64(old.PlaylistPerHour)})
	})
	configure := func(bind bool, links string) {
		t.Helper()
		if _, err := set.Update(ctx, map[string]any{"bind_token_ip": bind, "playlist_links": links, "token_ttl_hours": float64(1), "playlist_per_hour": float64(0)}); err != nil {
			t.Fatal(err)
		}
	}
	clean := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE username = 'linkguard'`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE stream_slug = 'linkguard-live'`)
	}
	clean()
	t.Cleanup(clean)
	var ch int64
	if err := pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url, stream_type, sort_order) VALUES ('Guarded', 'linkguard-live', 'http://203.0.113.20/a.ts', 'live', 0) RETURNING id`).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("pw-linkguard")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(ctx, store.NewUser{Username: "linkguard", PasswordHash: hash, Status: "active", MaxConnections: 1}, nil); err != nil {
		t.Fatal(err)
	}
	h := New(&config.Config{SecretKey: "linkguard-test-secret-0123456789"}, b, log, auth.NewService(st, c), st, c, set, nil, nil)
	mux := http.NewServeMux()
	h.Register(mux)
	get := func(path, ip string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = ip + ":40000"
		if strings.Contains(ip, ":") {
			r.RemoteAddr = "[" + ip + "]:40000"
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec
	}
	// playlist loads the playlist from ip and returns the channel's link and the guide's.
	playlist := func(ip string) (link, guide string) {
		t.Helper()
		body := get("/get.php?username=linkguard&password=pw-linkguard&type=m3u_plus", ip).Body.String()
		for _, l := range strings.Split(body, "\n") {
			if u, err := url.Parse(l); err == nil && strings.HasPrefix(u.Path, "/play/") {
				link = u.Path
			}
			if _, rest, ok := strings.Cut(l, `url-tvg="`); ok {
				guide, _, _ = strings.Cut(rest, `"`)
			}
		}
		if link == "" {
			t.Fatalf("no play link: %s", body)
		}
		return link, guide
	}
	// there is no stream server here: a link that opens ends in another answer than 403
	opens := func(link, ip string) bool { return get(link, ip).Code != http.StatusForbidden }
	const home, home6, other, other6 = "198.51.100.7", "2001:db8:1:2::7", "203.0.113.9", "2001:db8:9:9::9"

	configure(false, "play")
	plain, _ := playlist(home)
	if !opens(plain, other) {
		t.Fatal("protection off: a link opens from every address")
	}

	configure(true, "play")
	link, _ := playlist(home)
	if !opens(link, home) || opens(link, other) {
		t.Fatal("bound: only the address that loaded the playlist opens its links")
	}
	if !opens(plain, other) {
		t.Fatal("a link handed out before keeps working")
	}
	// a device with IPv4 and IPv6: the first address of the other kind belongs to the playlist
	if !opens(link, home6) || !opens(link, "2001:db8:1:2:ffff::1") || opens(link, other6) || !opens(link, home) {
		t.Fatal("the viewer's other address family")
	}
	link6, _ := playlist(home6)
	if !opens(link6, home) || opens(link6, other) || opens(link6, other6) {
		t.Fatal("a playlist loaded over IPv6")
	}

	// behind Cloudflare without Cloudflare mode the address is one of its
	// servers and changes: links are not bound, and a bound link that arrives
	// that way opens; everywhere else the binding holds
	const edgeA, edgeB = "192.0.2.10", "192.0.2.200"
	doms := domains.New(st, "")
	doms.SetNetwork(func(ip string) bool { return strings.HasPrefix(ip, "192.0.2.") }, nil)
	h.SetDomains(doms)
	viaEdge, _ := playlist(edgeA)
	if !opens(viaEdge, edgeB) || !opens(viaEdge, home) || !opens(link, edgeB) || opens(link, other) {
		t.Fatal("behind Cloudflare without Cloudflare mode")
	}
	et, _, _ := strings.Cut(strings.TrimPrefix(viaEdge, "/play/"), "/")
	ep, err := h.links.Open(et)
	if err != nil || ep.Issued == 0 || ep.Addr != "" {
		t.Fatalf("token of a playlist handed out behind Cloudflare: %+v %v", ep, err)
	}
	if !h.linkOpens(ctx, ep, edgeA, time.Now()) || !h.linkOpens(ctx, ep, edgeB, time.Now().Add(61*time.Minute)) {
		t.Fatal("what was opened in time may be opened again through another of its servers")
	}
	if _, err := set.Update(ctx, map[string]any{"cf_mode": true}); err != nil {
		t.Fatal(err)
	}
	if opens(link, edgeB) {
		t.Fatal("with Cloudflare mode the address is the viewer's own")
	}
	if _, err := set.Update(ctx, map[string]any{"cf_mode": false}); err != nil {
		t.Fatal(err)
	}

	// the lifetime: 1 h; a link opened in time may be opened again (seeking, reconnects)
	fresh, _ := playlist(home)
	tok, _, _ := strings.Cut(strings.TrimPrefix(fresh, "/play/"), "/")
	p, err := h.links.Open(tok)
	if err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(61 * time.Minute)
	redis.FlushAll()
	if h.linkOpens(ctx, p, home, later) {
		t.Fatal("an expired link opened")
	}
	if !h.linkOpens(ctx, p, home, time.Now()) || !h.linkOpens(ctx, p, home, later) || h.linkOpens(ctx, p, other, later) {
		t.Fatal("what was opened in time may be opened again, from an address the link opens for")
	}
	if !h.linkOpens(ctx, p, home6, later) || h.linkOpens(ctx, p, other6, later) {
		t.Fatal("what was opened in time over IPv4 may be opened again over the viewer's IPv6")
	}
	redis.FlushAll()

	// a remote title the panel passes on: the same for its link (there is no
	// such title here: a link that opens ends in another answer than 403)
	line, err := st.UserByUsername(ctx, "linkguard")
	if err != nil {
		t.Fatal(err)
	}
	from := httptest.NewRequest("GET", "/movie/linkguard/pw-linkguard/5.mkv", nil)
	from.RemoteAddr = home + ":40000"
	rel, err := url.Parse(h.relayLink(from, line, 5, 0, "mkv"))
	if err != nil {
		t.Fatal(err)
	}
	if !opens(rel.Path, home) || !opens(rel.Path, home6) || opens(rel.Path, other) {
		t.Fatal("a passed-on title opens only for the viewer it was handed to")
	}
	tok, _, _ = strings.Cut(strings.TrimPrefix(rel.Path, "/vodrelay/"), "/")
	rt, err := h.links.Open(tok)
	if err != nil {
		t.Fatal(err)
	}
	if now := time.Now().Unix(); rt.Issued%3600 != 0 || rt.Issued < now-1 || rt.Issued > now+3600 {
		t.Fatalf("the lifetime of a title's link starts with the next full hour: %d at %d", rt.Issued, now)
	}
	gone, seek := rt, rt
	gone.Issued = time.Now().Unix() - 3600
	seek.Issued = time.Now().Unix() - 3600 + 30
	if opens("/vodrelay/"+h.links.Seal(gone), home) {
		t.Fatal("an expired link of a title opened")
	}
	if !h.linkOpens(ctx, seek, home, time.Now()) || !h.linkOpens(ctx, seek, home, time.Now().Add(2*time.Hour)) {
		t.Fatal("seeking in a film that runs goes on after the end")
	}
	redis.FlushAll()

	// an app that seeks through /movie/… gets a new link each time: one entry
	// an hour, not one per seek
	start := time.Now()
	for i := 0; i < 200; i++ {
		at := start.Add(time.Duration(i) * 5 * time.Second)
		q := relayTerm(h.playlistTokenAt(from, line, at))
		q.Kind, q.ID = rt.Kind, rt.ID
		if !h.linkOpens(ctx, q, home, at) {
			t.Fatal("a seek in a film")
		}
	}
	if keys := redis.Keys(); len(keys) > 2 { // two: the test runs over a full hour
		t.Fatalf("%d entries for 200 seeks", len(keys))
	}
	redis.FlushAll()

	// however many titles a device opens: one entry per playlist, not kept
	// much longer than it can be asked for
	if _, err := set.Update(ctx, map[string]any{"token_ttl_hours": float64(720)}); err != nil {
		t.Fatal(err)
	}
	for id := int64(1); id <= 50; id++ {
		q := p
		q.ID = id
		if !h.linkOpens(ctx, q, home, time.Now()) || !h.linkOpens(ctx, q, home6, time.Now()) {
			t.Fatal("a link in its lifetime")
		}
	}
	if keys := redis.Keys(); len(keys) > 2 { // what was opened, and the address of the other kind
		t.Fatalf("%d entries for one playlist: %v", len(keys), keys)
	}

	// the operator shortens the lifetime: what was opened goes on, nothing else
	setTTL := func(hours int) {
		t.Helper()
		if _, err := set.Update(ctx, map[string]any{"token_ttl_hours": float64(hours)}); err != nil {
			t.Fatal(err)
		}
	}
	running, unopened := p, p
	running.ID, unopened.ID = 1, 51
	running.Issued -= 100 * 3600
	unopened.Issued = running.Issued
	if !h.linkOpens(ctx, running, home, time.Now()) || !h.linkOpens(ctx, running, home6, time.Now()) {
		t.Fatal("a link in its lifetime")
	}
	setTTL(1)
	if !h.linkOpens(ctx, running, home, time.Now()) || !h.linkOpens(ctx, running, home6, time.Now()) {
		t.Fatal("a shorter lifetime cuts off a film that runs")
	}
	if h.linkOpens(ctx, unopened, home, time.Now()) || h.linkOpens(ctx, running, other, time.Now()) || h.linkOpens(ctx, running, other6, time.Now()) {
		t.Fatal("a shorter lifetime, or the address, does not count")
	}
	// what was opened long before the end is not kept until then
	redis.FastForward(13 * time.Hour)
	if h.linkOpens(ctx, running, home, time.Now()) {
		t.Fatal("twelve hours later it is over")
	}
	setTTL(720)
	redis.FlushAll()
	lastDay := time.Unix(p.Issued, 0).Add(719 * time.Hour)
	if !h.linkOpens(ctx, p, home, lastDay) || !h.linkOpens(ctx, p, home, lastDay.Add(3*time.Hour)) {
		t.Fatal("opened on the last day: again after the end")
	}
	redis.FastForward(14 * time.Hour)
	if keys := redis.Keys(); len(keys) > 0 || h.linkOpens(ctx, p, home, lastDay.Add(14*time.Hour)) {
		t.Fatalf("twelve hours after the end it is over: %v", keys)
	}
	redis.FlushAll()

	// expiring links without the binding, and no user name in the guide's address
	configure(false, "token")
	expiring, guide := playlist(home)
	if !opens(expiring, other) {
		t.Fatal("expiring links are not bound to an address")
	}
	if strings.Contains(guide, "password") || !strings.Contains(guide, "/xmltv/") {
		t.Fatalf("guide address: %s", guide)
	}
	tok, _, _ = strings.Cut(strings.TrimPrefix(expiring, "/play/"), "/")
	if p, err = h.links.Open(tok); err != nil || p.Issued == 0 || p.Addr != "" {
		t.Fatalf("expiring token: %+v %v", p, err)
	}
	redis.FlushAll()
	if h.linkOpens(ctx, p, home, later) {
		t.Fatal("an expired link opened")
	}
	if !h.linkOpens(ctx, p, home, time.Now()) || !h.linkOpens(ctx, p, other, later) {
		t.Fatal("a link without an address, opened in time, may be opened again after the viewer's address changed")
	}
	// switched off again: no link is held back
	configure(false, "play")
	if !h.linkOpens(ctx, p, home, later) || !opens(link, other) {
		t.Fatal("the protection is off again")
	}
	_ = ch
}
