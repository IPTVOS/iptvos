package account

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
	"github.com/IPTVOS/iptvos/panel/internal/words"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

type endedLines []int64

func (e *endedLines) EndLine(line int64) { *e = append(*e, line) }

// selfPanel is a customer area with one line signed in by its login
// (IPTVOS_TEST_DATABASE_URL).
type selfPanel struct {
	*testing.T
	h      *Handler
	mux    *http.ServeMux
	c      *cache.Cache
	pool   *pgxpool.Pool
	u      *store.User
	ended  endedLines
	cookie *http.Cookie
}

func newSelfPanel(t *testing.T) *selfPanel {
	t.Helper()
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
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute, ConnWindow: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, as := &config.Config{SecretKey: "0123456789abcdef0123456789abcdef"}, auth.NewService(st, c)
	p := &selfPanel{T: t, c: c, pool: pool, mux: http.NewServeMux()}
	p.h = New(xtream.New(cfg, b, log, as, st, c, set, nil, nil), cfg, b, log, as, st, c, set)
	p.h.SetStreamEngine(&p.ended)
	p.h.Register(p.mux)
	hash, err := auth.HashPassword("first-password")
	if err != nil {
		t.Fatal(err)
	}
	if p.u, err = st.CreateUser(ctx, store.NewUser{Username: "self" + words.Digits(9), PasswordHash: hash, Status: "active", MaxConnections: 2}, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = st.DeleteUser(context.Background(), p.u.ID) })
	if w := p.do("POST", "/api/account/login", `{"username":"`+p.u.Username+`","password":"first-password"}`); w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	return p
}

// do sends a request as the page does and keeps the cookie it is given.
func (p *selfPanel) do(method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Requested-With", "iptvos")
	if p.cookie != nil {
		r.AddCookie(p.cookie)
	}
	w := httptest.NewRecorder()
	p.mux.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		p.cookie = c
	}
	return w
}

func (p *selfPanel) line(action string) string {
	return "/api/account/lines/" + strconv.FormatInt(p.u.ID, 10) + action
}

// A line's login that changes its password stays signed in: the page shows
// the new access data.
func TestSelfPasswordKeepsTheSession(t *testing.T) {
	p := newSelfPanel(t)
	w := p.do("POST", p.line("/password"), `{}`)
	var got struct {
		Password string `json:"password"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK || len(got.Password) != 12 {
		t.Fatalf("new password: %d %v", w.Code, err)
	}
	if w := p.do("GET", p.line(""), ""); w.Code != http.StatusOK {
		t.Errorf("the line's page after the change: %d", w.Code)
	}
}

// 64 characters are allowed, but bcrypt takes 72 bytes: a longer one is the
// customer's to change, not an error of the panel.
func TestSelfPasswordTooManyBytes(t *testing.T) {
	p := newSelfPanel(t)
	if w := p.do("POST", p.line("/password"), `{"password":"`+strings.Repeat("ü", 40)+`"}`); w.Code != http.StatusBadRequest {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if w := p.do("POST", p.line("/password"), `{"password":"`+strings.Repeat("ü", 36)+`"}`); w.Code != http.StatusOK {
		t.Errorf("72 bytes: %d %s", w.Code, w.Body)
	}
}

// Disconnect all devices ends the line's sessions on the stream servers and
// the titles the panel passes on, and nobody else's.
func TestSelfDisconnectEndsSessions(t *testing.T) {
	p := newSelfPanel(t)
	ctx := context.Background()
	mine, other := cache.VODSession{Tag: "mine", UserID: p.u.ID, IP: "198.51.100.4", ItemID: 1}, cache.VODSession{Tag: "other", UserID: p.u.ID + 1, IP: "198.51.100.5", ItemID: 1}
	for _, s := range []cache.VODSession{mine, other} {
		if err := p.c.StartVODSession(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if w := p.do("POST", p.line("/disconnect"), ``); w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(p.ended) != 1 || p.ended[0] != p.u.ID {
		t.Errorf("ended on the stream servers: %v, want line %d", p.ended, p.u.ID)
	}
	if ended, err := p.c.VODEnded(ctx, []string{"mine", "other"}); err != nil || !ended["mine"] || ended["other"] {
		t.Errorf("ended titles: %v %v", ended, err)
	}
}

// The cookie outlives the session's idle time: an active customer stays
// signed in as long as the panel says.
func TestCookieOutlivesTheIdleTime(t *testing.T) {
	p := newSelfPanel(t)
	if longest := 24 * time.Hour; time.Duration(p.cookie.MaxAge)*time.Second <= longest {
		t.Errorf("the cookie ends after %d s, the idle time may be %v from the last request", p.cookie.MaxAge, longest)
	}
}

// Signing in with a box's portal key is no failed attempt, however often;
// wrong keys are limited.
func TestDeviceSignInCountsWrongKeysOnly(t *testing.T) {
	p := newSelfPanel(t)
	ctx, d := context.Background(), words.Digits(6)
	mac := "00:1A:79:" + d[:2] + ":" + d[2:4] + ":" + d[4:]
	box, err := p.h.st.CreateUser(ctx, store.NewUser{Username: "box" + words.Digits(9), Status: "active", MaxConnections: 1, Kind: "mag", MACs: []string{mac}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = p.h.st.DeleteUser(context.Background(), box.ID) })
	key, err := p.h.st.EnsurePortalToken(ctx, box)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/account/login", nil)
	for i := range 2 * portalKeyTries {
		if p.h.accountByDevice(r, mac, key) == nil {
			t.Fatalf("sign-in %d refused", i+1)
		}
	}
	wrong := strings.Repeat("0", len(key))
	for range portalKeyTries {
		if p.h.accountByDevice(r, mac, wrong) != nil {
			t.Fatal("a wrong key signs in")
		}
	}
	if p.h.accountByDevice(r, mac, key) != nil {
		t.Error("no limit after wrong keys")
	}
}

// TestNewsletterUnsubscribeOnce: the one-click form of the mail program and
// the page of the link count one customer once; both answer that it is done.
func TestNewsletterUnsubscribeOnce(t *testing.T) {
	p := newSelfPanel(t)
	ctx := context.Background()
	c, err := p.h.st.CreateCustomer(ctx, "news-once-"+words.Digits(9)+"@example.test", "", "x", "en", true, "198.51.100.9")
	if err != nil {
		t.Fatal(err)
	}
	n, err := p.h.st.SaveNewsletter(ctx, 0, store.NewsletterInput{Subject: "New", Body: "Hello", Format: "text", Audience: "all"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = p.h.st.DeleteNewsletter(context.Background(), n.ID)
		_, _ = p.h.st.Pool().Exec(context.Background(), `DELETE FROM customers WHERE id = $1`, c.ID)
	})
	if err := p.h.st.SetCustomerNews(ctx, c.ID, true); err != nil {
		t.Fatal(err)
	}
	tok, err := p.h.st.CustomerNewsToken(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if w := p.do("POST", "/api/account/news/unsubscribe?t="+tok+"&n="+strconv.FormatInt(n.ID, 10), ""); w.Code != http.StatusNoContent {
			t.Fatalf("unsubscribe: %d %s", w.Code, w.Body)
		}
	}
	if n, err = p.h.st.NewsletterByID(ctx, n.ID); err != nil || n.Unsubscribed != 1 {
		t.Errorf("%d unsubscribed (%v), want 1", n.Unsubscribed, err)
	}
	if w := p.do("POST", "/api/account/news/unsubscribe?t=nobody", ""); w.Code != http.StatusNotFound {
		t.Errorf("an unknown link: %d", w.Code)
	}
}

// TestRenewalPaymentMethods: a reseller's line is renewed with the payment
// methods and coupons of that reseller, also on the panel's own address.
func TestRenewalPaymentMethods(t *testing.T) {
	p := newSelfPanel(t)
	ctx, pool := context.Background(), p.h.st.Pool()
	p.h.bill = billing.New(p.h.st, p.c, nil, p.h.set, p.h.b, p.h.log, nil, "")
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE billing_config SET manual_enabled = false WHERE id = 1`)
	var seller int64
	if err := pool.QueryRow(ctx, `INSERT INTO admins (username, email, password, role, group_id) VALUES ($1, $1 || '@example.test', 'x', 'reseller', (SELECT min(id) FROM reseller_groups)) RETURNING id`,
		"pay"+words.Digits(9)).Scan(&seller); err != nil {
		t.Fatal(err)
	}
	if err := p.h.st.SaveSellerBillingConfig(ctx, seller, &store.BillingConfig{Currency: "EUR", ManualEnabled: true, SellerShop: true}); err != nil {
		t.Fatal(err)
	}
	f, err := p.h.st.CreateStorefront(ctx, &store.Storefront{Slug: "pay" + words.Digits(9), Name: "Shop", OwnerID: &seller, ThemeID: "clean", DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE storefronts SET status = 'published' WHERE id = $1`, f.ID)
	if _, err := p.h.st.SaveCoupon(ctx, 0, store.Coupon{Code: "PAY" + words.Digits(9), Kind: "percent", Value: 10, Scope: "all", Enabled: true, OwnerID: &seller}); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE users SET owner_id = $1, exp_date = now() + interval '5 days' WHERE id = $2`, seller, p.u.ID)
	t.Cleanup(func() {
		exec(`UPDATE users SET owner_id = NULL WHERE id = $1`, p.u.ID)
		exec(`DELETE FROM storefronts WHERE id = $1`, f.ID)
		exec(`DELETE FROM coupons WHERE owner_id = $1`, seller)
		exec(`DELETE FROM admins WHERE id = $1`, seller)
	})
	p.h.bill.SetStorefronts(storefront.NewResolver(p.h.st))
	_ = p.c.DropUser(ctx, p.u)
	w := p.do("GET", "/api/account/lines/"+strconv.FormatInt(p.u.ID, 10), "")
	var me struct {
		CanRenew bool `json:"can_renew"`
		Pay      struct {
			Pay11   bool `json:"pay11"`
			Manual  bool `json:"manual"`
			Coupons bool `json:"coupons"`
			Rewards bool `json:"rewards"`
		} `json:"pay"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	if !me.CanRenew || !me.Pay.Manual || me.Pay.Pay11 || !me.Pay.Coupons || me.Pay.Rewards {
		t.Errorf("a reseller's line: %s", w.Body)
	}
}

// TestResellerPacksCurrency: the reseller page of a storefront that sells in
// another currency names the currency the credit packs are charged in.
func TestResellerPacksCurrency(t *testing.T) {
	p := newSelfPanel(t)
	p.h.bill = billing.New(p.h.st, p.c, nil, p.h.set, p.h.b, p.h.log, nil, "")
	if _, err := p.h.st.Pool().Exec(context.Background(), `UPDATE billing_config SET currency = 'EUR' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/shop", nil)
	r = r.WithContext(storefront.With(r.Context(), &store.Storefront{ID: 1, Currency: "USD", Status: "published"}))
	if got := p.h.resellerOffer(r)["currency"]; got != "EUR" {
		t.Errorf("credit packs in %v, want EUR", got)
	}
}

// The customer sets the content language of the line: a content language or
// "" (from the provider), nothing else; limited per day, and on record.
func TestSelfLanguage(t *testing.T) {
	p := newSelfPanel(t)
	ctx := context.Background()
	lang := func() string {
		u, err := p.h.st.UserByID(ctx, p.u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return u.VODLanguage
	}
	var me struct {
		VODLanguage string `json:"vod_language"`
		VODListing  string `json:"vod_listing"`
	}
	set := func(q string, args ...any) {
		t.Helper()
		if _, err := p.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
		_ = p.c.DropUser(ctx, p.u)
	}
	// a line that lists every language on its own, and a restream line: the language decides nothing there and is not taken
	if w := p.do("PUT", p.line("/language"), `{"vod_language":"en-US"}`); w.Code != http.StatusConflict || lang() != "" || !strings.Contains(w.Body.String(), "every language") {
		t.Fatalf("a line with each language: %d %s, the line has %q", w.Code, w.Body, lang())
	}
	if w := p.do("GET", p.line(""), ""); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &me) != nil || me.VODListing != "each" {
		t.Fatalf("the line's page: %d %s", w.Code, w.Body)
	}
	set(`UPDATE users SET vod_listing = 'work', kind = 'restream' WHERE id = $1`, p.u.ID)
	if w := p.do("PUT", p.line("/language"), `{"vod_language":"en-US"}`); w.Code != http.StatusConflict || lang() != "" {
		t.Fatalf("a restream line: %d %s, the line has %q", w.Code, w.Body, lang())
	}
	// the page offers the language to a line that lists a title once
	set(`UPDATE users SET kind = 'line' WHERE id = $1`, p.u.ID)
	if w := p.do("PUT", p.line("/language"), `{"vod_language":"en-US"}`); w.Code != http.StatusOK || lang() != "en-US" {
		t.Fatalf("set: %d %s, the line has %q", w.Code, w.Body, lang())
	}
	if w := p.do("GET", p.line(""), ""); json.Unmarshal(w.Body.Bytes(), &me) != nil || me.VODListing != "work" || me.VODLanguage != "en-US" {
		t.Fatalf("a line with one per title: %s", w.Body)
	}
	for _, bad := range []string{`{"vod_language":"xx"}`, `{"vod_language":"en"}`, `{}`, `{"vod_listing":"work"}`} {
		if w := p.do("PUT", p.line("/language"), bad); w.Code != http.StatusBadRequest || lang() != "en-US" {
			t.Errorf("%s: %d, the line has %q", bad, w.Code, lang())
		}
	}
	// another line is not this customer's
	if w := p.do("PUT", "/api/account/lines/"+strconv.FormatInt(p.u.ID+1, 10)+"/language", `{"vod_language":"de-DE"}`); w.Code != http.StatusNotFound {
		t.Errorf("another line: %d", w.Code)
	}
	if w := p.do("PUT", p.line("/language"), `{"vod_language":""}`); w.Code != http.StatusOK || lang() != "" {
		t.Fatalf("from the provider: %d %s, the line has %q", w.Code, w.Body, lang())
	}
	// on record, with who and what
	// (the two changes are written on their own, in any order)
	var details string
	for i := 0; i < 50 && !strings.Contains(details, `"to": "en-US"`); i++ {
		time.Sleep(20 * time.Millisecond)
		_ = p.pool.QueryRow(ctx, `SELECT coalesce(string_agg(details::text, ' '), '') FROM audit_log WHERE action = 'lines.vod_language' AND target_id = $1 AND role = 'customer' AND actor = $2`, strconv.FormatInt(p.u.ID, 10), "line:"+p.u.Username).Scan(&details)
	}
	if !strings.Contains(details, `"to": "en-US"`) {
		t.Errorf("audit entry: %q", details)
	}
	// saving what is set already is no change; twenty changes a day are the limit
	for i := 0; i < 5; i++ {
		if w := p.do("PUT", p.line("/language"), `{"vod_language":""}`); w.Code != http.StatusOK {
			t.Fatalf("the same value again: %d", w.Code)
		}
	}
	code := 0
	for i := 0; i < 19; i++ {
		code = p.do("PUT", p.line("/language"), `{"vod_language":"`+[]string{"de-DE", "fr-FR"}[i%2]+`"}`).Code
	}
	if code != http.StatusTooManyRequests || lang() != "fr-FR" {
		t.Errorf("the 21st change: %d, the line has %q", code, lang())
	}
}
