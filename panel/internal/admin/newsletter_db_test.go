package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func newsHandler(t *testing.T) *Handler {
	t.Helper()
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st = store.New(pool)
	h.set = settings.New(h.st)
	h.cfg = &config.Config{SecretKey: strings.Repeat("k", 32)}
	return h
}

// TestNewsletterMailServerDown: a newsletter whose e-mails all fail pauses
// instead of counting as sent, and going on reaches everybody.
func TestNewsletterMailServerDown(t *testing.T) {
	h := newsHandler(t)
	ctx := context.Background()
	var up atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !up.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, `{"success":true,"data":{"emails":[{"email":"1","status":"sent"}]}}`)
	}))
	defer srv.Close()
	h.mail = mailer.New(mailer.Config{Provider: "plunk", Host: srv.URL, APIKey: "k", From: "Shop <shop@example.test>"})
	pool := h.st.Pool()
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM customers WHERE email LIKE 'news-down-%'`) }
	clean()
	t.Cleanup(clean)
	for i := range 2 {
		if _, err := pool.Exec(ctx, `INSERT INTO customers (email, name, password_hash, lang, email_verified, news_ok) VALUES ($1, '', 'x', 'fr', true, true)`, "news-down-"+strconv.Itoa(i)+"@example.test"); err != nil {
			t.Fatal(err)
		}
	}
	n, err := h.st.SaveNewsletter(ctx, 0, store.NewsletterInput{Subject: "New", Body: "Hello", Lang: "fr", Format: "text", Audience: "all"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM newsletters WHERE id = $1`, n.ID) })
	round := func() *store.Newsletter {
		t.Helper()
		h.sendNewsletters(ctx)
		h.sendNewsletters(ctx) // the round that would finish it
		n, err := h.st.NewsletterByID(ctx, n.ID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := h.st.StartNewsletter(ctx, n.ID, "https://panel.example.test"); err != nil {
		t.Fatal(err)
	}
	if got := round(); got.State != "paused" || got.Sent != 0 || got.PauseReason == "" {
		t.Errorf("the mail server is down: %s, %d sent, reason %q", got.State, got.Sent, got.PauseReason)
	}
	up.Store(true)
	_ = h.st.StartNewsletter(ctx, n.ID, "")
	if got := round(); got.State != "sent" || got.Sent != 2 || got.Failed != 0 {
		t.Errorf("after going on: %s, %d sent, %d failed", got.State, got.Sent, got.Failed)
	}
}

// newsShop is a panel whose mail server answers by address: answer returns the
// HTTP status (0: the connection ends without an answer) and body.
type newsShop struct {
	*Handler
	t     *testing.T
	id    int64
	mu    sync.Mutex
	calls map[string]int
}

const newsTaken = `{"success":true,"data":{"emails":[{"email":"1","status":"sent"}]}}`
const newsRefused = `{"success":false,"error":{"message":"invalid","errors":[{"field":"to","message":"no such address"}]}}`

func newNewsShop(t *testing.T, addresses []string, answer func(to string, call int) (int, string)) *newsShop {
	t.Helper()
	s := &newsShop{Handler: newsHandler(t), t: t, calls: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ To string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		to, _, _ := strings.Cut(in.To, "@")
		s.mu.Lock()
		s.calls[to]++
		status, body := answer(to, s.calls[to])
		s.mu.Unlock()
		if status == 0 {
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	s.mail = mailer.New(mailer.Config{Provider: "plunk", Host: srv.URL, APIKey: "k", From: "Shop <shop@example.test>"})
	ctx, pool := context.Background(), s.st.Pool()
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM customers WHERE email LIKE '%@news.example.test'`) }
	clean()
	t.Cleanup(clean)
	for i, a := range addresses {
		if _, err := pool.Exec(ctx, `INSERT INTO customers (email, name, password_hash, lang, email_verified, news_ok, last_login_at) VALUES ($1, '', 'x', 'es', true, true, now() - $2 * interval '1 minute')`, a+"@news.example.test", i); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.st.SaveNewsletter(ctx, 0, store.NewsletterInput{Subject: "New", Body: "Hello", Lang: "es", Format: "text", Audience: "all"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	s.id = n.ID
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM newsletters WHERE id = $1`, n.ID) })
	return s
}

// resume presses Send or Resume and works until nothing is left to do now.
func (s *newsShop) resume() *store.Newsletter {
	s.t.Helper()
	ctx := context.Background()
	if err := s.st.StartNewsletter(ctx, s.id, "https://panel.example.test"); err != nil {
		s.t.Fatal(err)
	}
	return s.work()
}

func (s *newsShop) work() *store.Newsletter {
	s.t.Helper()
	ctx := context.Background()
	for range 3 {
		s.sendNewsletters(ctx)
	}
	n, err := s.st.NewsletterByID(ctx, s.id)
	if err != nil {
		s.t.Fatal(err)
	}
	return n
}

// TestNewsletterFailedOnesLast: addresses that fail at the front hold nobody
// up, and are tried once more at most.
func TestNewsletterFailedOnesLast(t *testing.T) {
	s := newNewsShop(t, []string{"bad1", "bad2", "bad3", "bad4", "bad5", "good1", "good2"}, func(to string, _ int) (int, string) {
		if strings.HasPrefix(to, "bad") {
			return 500, `{}`
		}
		return 200, newsTaken
	})
	if n := s.resume(); n.State != "paused" || n.Failed != 5 {
		t.Fatalf("five errors in a row: %s, %d failed", n.State, n.Failed)
	}
	n := s.resume()
	if n.Sent != 2 || s.calls["good1"] != 1 || s.calls["good2"] != 1 {
		t.Errorf("after going on: %d sent", n.Sent)
	}
	for range 3 {
		if n.State == "paused" {
			n = s.resume()
		}
	}
	if n.State != "sent" || n.Sent != 2 || n.Failed != 5 {
		t.Errorf("in the end: %s, %d sent, %d failed", n.State, n.Sent, n.Failed)
	}
	for to, c := range s.calls {
		if c > 2 {
			t.Errorf("%s: %d attempts", to, c)
		}
	}
}

// TestNewsletterRefusedAddresses: once somebody got it, addresses that take
// no mail neither pause it nor are tried again.
func TestNewsletterRefusedAddresses(t *testing.T) {
	s := newNewsShop(t, []string{"good", "no1", "no2", "no3", "no4", "no5", "no6"}, func(to string, _ int) (int, string) {
		if to == "good" {
			return 200, newsTaken
		}
		return 422, newsRefused
	})
	n := s.resume()
	if n.State != "sent" || n.Sent != 1 || n.Failed != 6 {
		t.Errorf("%s, %d sent, %d failed, %s", n.State, n.Sent, n.Failed, n.PauseReason)
	}
	for to, c := range s.calls {
		if c != 1 {
			t.Errorf("%s: %d attempts", to, c)
		}
	}
}

// TestNewsletterEverybodyRefused: refusals only may be the mail server's
// setup. It pauses, and going on tries everybody again; when they really take
// no mail it ends.
func TestNewsletterEverybodyRefused(t *testing.T) {
	for _, repaired := range []bool{true, false} {
		answer := http.StatusUnprocessableEntity
		s := newNewsShop(t, []string{"a", "b", "c", "d", "e", "f"}, func(string, int) (int, string) {
			if answer == http.StatusOK {
				return answer, newsTaken
			}
			return answer, newsRefused
		})
		if n := s.resume(); n.State != "paused" || n.Failed != 5 || n.PauseReason == "" {
			t.Fatalf("five refused, nobody got it: %s, %d failed", n.State, n.Failed)
		}
		want, failed := 0, 6
		if repaired {
			answer, want, failed = http.StatusOK, 6, 0
		}
		if n := s.resume(); n.State != "sent" || n.Sent != want || n.Failed != failed {
			t.Errorf("going on (repaired %v): %s, %d sent, %d failed", repaired, n.State, n.Sent, n.Failed)
		}
	}
}

// TestNewsletterUnclear: sent, but the answer was lost: not sent again, and listed.
func TestNewsletterUnclear(t *testing.T) {
	s := newNewsShop(t, []string{"a", "lost", "later"}, func(to string, call int) (int, string) {
		switch {
		case to == "lost":
			return 0, ""
		case to == "later" && call == 1:
			return 500, `{}`
		}
		return 200, newsTaken
	})
	ctx := context.Background()
	if n := s.resume(); n.State != "sending" || n.Sent != 1 || n.Failed != 2 || n.NextTryAt == nil {
		t.Fatalf("%s, %d sent, %d failed, next %v", n.State, n.Sent, n.Failed, n.NextTryAt)
	}
	if err := s.st.PauseNewsletter(ctx, s.id, ""); err != nil {
		t.Fatal(err)
	}
	if n := s.resume(); n.State != "sent" || n.Sent != 2 || n.Failed != 1 {
		t.Errorf("%s, %d sent, %d failed", n.State, n.Sent, n.Failed)
	}
	if s.calls["lost"] != 1 || s.calls["later"] != 2 || s.calls["a"] != 1 {
		t.Errorf("attempts: %v", s.calls)
	}
	st, err := s.st.NewsletterStats(ctx, s.id)
	if err != nil || st.Unclear != 1 || st.Refused != 0 || st.Failed != 1 {
		t.Errorf("numbers: %+v, %v", st, err)
	}
	list, err := s.st.NewsletterUnsent(ctx, s.id)
	if err != nil || len(list) != 1 || list[0].Email != "lost@news.example.test" || list[0].State != "unclear" {
		t.Errorf("list: %+v, %v", list, err)
	}
}

// TestNewsletterServerDownTwice: going on while the mail server is still down
// uses up nobody's tries.
func TestNewsletterServerDownTwice(t *testing.T) {
	up := false
	s := newNewsShop(t, []string{"a", "b"}, func(string, int) (int, string) {
		if up {
			return 200, newsTaken
		}
		return 503, `down`
	})
	for range 3 {
		if n := s.resume(); n.State != "paused" {
			t.Fatalf("the mail server is down: %s", n.State)
		}
	}
	up = true
	if n := s.resume(); n.State != "sent" || n.Sent != 2 || n.Failed != 0 {
		t.Errorf("%s, %d sent, %d failed", n.State, n.Sent, n.Failed)
	}
}

// TestNewsletterCustomerDeleted: a customer deleted during the round is left
// out, whether before or while the e-mail goes out.
func TestNewsletterCustomerDeleted(t *testing.T) {
	ctx := context.Background()
	var s *newsShop
	s = newNewsShop(t, []string{"a", "b", "c", "d"}, func(to string, _ int) (int, string) {
		if to == "a" {
			if _, err := s.st.Pool().Exec(ctx, `DELETE FROM customers WHERE email IN ('a@news.example.test', 'b@news.example.test')`); err != nil {
				t.Error(err)
			}
		}
		return 200, newsTaken
	})
	n := s.resume()
	if n.State != "sent" || n.PauseReason != "" || s.calls["b"] != 0 || s.calls["c"] != 1 || s.calls["d"] != 1 {
		t.Errorf("%s, reason %q, sent to %v", n.State, n.PauseReason, s.calls)
	}
}

// TestNewsletterPanelStops: an e-mail under way when the panel stops is
// finished and recorded; nobody else gets one.
func TestNewsletterPanelStops(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	s := newNewsShop(t, []string{"a", "b"}, func(string, int) (int, string) {
		stop()
		time.Sleep(100 * time.Millisecond)
		return 200, newsTaken
	})
	if err := s.st.StartNewsletter(ctx, s.id, "https://panel.example.test"); err != nil {
		t.Fatal(err)
	}
	s.sendNewsletters(ctx)
	st, err := s.st.NewsletterStats(context.Background(), s.id)
	if err != nil || st.Sent != 1 || st.Failed != 0 || s.calls["b"] != 0 {
		t.Errorf("%+v, %v, sent to %v", st, err, s.calls)
	}
}

// TestNewsletterPanelKilled: whom an e-mail was going to when the panel
// ended is unclear: listed, not sent to again.
func TestNewsletterPanelKilled(t *testing.T) {
	s := newNewsShop(t, []string{"a", "b"}, func(string, int) (int, string) { return 200, newsTaken })
	ctx := context.Background()
	if err := s.st.StartNewsletter(ctx, s.id, "https://panel.example.test"); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := s.st.Pool().QueryRow(ctx, `SELECT id FROM customers WHERE email = 'a@news.example.test'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.st.ClaimNewsSend(ctx, s.id, id); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if st, _ := s.st.NewsletterStats(ctx, s.id); st.Failed != 0 {
		t.Errorf("under way counts as failed: %+v", st)
	}
	n := s.work()
	st, err := s.st.NewsletterStats(ctx, s.id)
	if err != nil || n.State != "sent" || n.Sent != 1 || n.Failed != 1 || st.Unclear != 1 || s.calls["a"] != 0 || s.calls["b"] != 1 {
		t.Errorf("%s, %+v, sent to %v", n.State, st, s.calls)
	}
}

// TestNewsletterTextLinks: the full stop behind an address is not part of it.
func TestNewsletterTextLinks(t *testing.T) {
	h := newsHandler(t)
	n := &store.Newsletter{Subject: "x", Format: "text", Body: `See https://shop.example.test/plans?a=1&b=2. Or (https://shop.example.test/help), "https://shop.example.test/faq"!`}
	msg := h.newsMessage(n, store.NewsRecipient{Email: "a@example.test", Lang: "en"}, "https://p.example.test", "https://p.example.test/u", "")
	for _, want := range []string{`href="https://shop.example.test/plans?a=1&amp;b=2" `, `href="https://shop.example.test/help" `, `href="https://shop.example.test/faq" `, `</a>), &#34;<a `} {
		if !strings.Contains(msg.HTML, want) {
			t.Errorf("no %s in %s", want, msg.HTML[strings.Index(msg.HTML, "See"):])
		}
	}
}

// TestNewsletterAudienceTried: "Tried, never bought" leaves out who bought,
// also when the paid line has ended or is gone.
func TestNewsletterAudienceTried(t *testing.T) {
	h := newsHandler(t)
	ctx, pool := context.Background(), h.st.Pool()
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM customers WHERE email LIKE 'news-tried-%'`) }
	clean()
	t.Cleanup(clean)
	add := func(name string, lines ...string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO customers (email, name, password_hash, lang, email_verified, news_ok) VALUES ($1, '', 'x', 'tr', true, true) RETURNING id`,
			"news-tried-"+name+"@example.test").Scan(&id); err != nil {
			t.Fatal(err)
		}
		for i, kind := range lines {
			if _, err := pool.Exec(ctx, `INSERT INTO users (username, password, status, exp_date, max_connections, is_trial, customer_id) VALUES ($1, 'x', 'active', now() - interval '3 days', 1, $2, $3)`,
				"newstried"+name+strconv.Itoa(i), kind == "trial", id); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM users WHERE username LIKE 'newstried%'`) })
	add("only", "trial")
	add("bought", "trial", "paid")
	gone := add("gone", "trial")
	if _, err := pool.Exec(ctx, `INSERT INTO orders (ref, kind, status, customer_id, description, amount_cents, currency) VALUES ('news-tried-gone', 'line', 'paid', $1, '', 1000, 'EUR')`, gone); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM orders WHERE ref = 'news-tried-gone'`) })
	if n, err := h.st.NewsAudience(ctx, "tr", "trial"); err != nil || n != 1 {
		t.Errorf("tried, never bought: %d customers (%v), want 1", n, err)
	}
	if n, err := h.st.NewsAudience(ctx, "tr", "expired"); err != nil || n != 1 {
		t.Errorf("lines expired: %d customers (%v), want 1", n, err)
	}
}
