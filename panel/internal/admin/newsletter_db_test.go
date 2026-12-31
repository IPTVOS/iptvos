package admin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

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
