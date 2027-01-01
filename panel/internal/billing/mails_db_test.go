package billing

import (
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/mailtpl"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// outbox keeps the e-mails sent, by address (subject and text).
type outbox struct {
	mu   sync.Mutex
	list map[string][]string
}

func (o *outbox) to(addr string) []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.list[addr]...)
}

func (e *sales) mails() *outbox {
	e.t.Helper()
	o := &outbox{list: map[string][]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ To, Subject, Body string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		o.mu.Lock()
		o.list[in.To] = append(o.list[in.To], in.Subject+"\n"+html.UnescapeString(in.Body))
		o.mu.Unlock()
		_, _ = io.WriteString(w, `{"success":true,"data":{"emails":[{"email":"1","status":"sent"}]}}`)
	}))
	e.t.Cleanup(srv.Close)
	e.s.mail = mailer.New(mailer.Config{Provider: "plunk", Host: srv.URL, APIKey: "k", From: "Shop <shop@example.test>"})
	e.s.tpl = mailtpl.New(e.s.st, e.s.b, e.s.set)
	return o
}

// TestMailAddresses: without PUBLIC_URL the e-mails use the address the team
// opens the panel under; a new line is reached under the login domain.
func TestMailAddresses(t *testing.T) {
	e := newSales(t)
	box := e.mails()
	if _, err := e.s.set.Update(e.ctx, map[string]any{"panel_url": "http://203.0.113.7:8080"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.s.set.Update(e.ctx, map[string]any{"panel_url": ""}) })
	e.exec(`UPDATE billing_config SET reminder_days = 7 WHERE id = 1`)
	e.exec(`UPDATE customers SET email_verified = true WHERE id = $1`, e.c.ID)
	pkg := e.pkg("Month", 30, 1, 1000, 0)
	e.line("remindme", pkg, 1, inDays(3))
	e.s.sendReminders(e.ctx)
	if got := box.to(e.c.Email); len(got) != 1 || !strings.Contains(got[0], "http://203.0.113.7:8080/account/lines/") {
		t.Errorf("reminder: %q", got)
	}
	buy := func() string {
		t.Helper()
		before := len(box.to(e.c.Email))
		o, err := e.s.ShopOrder(e.ctx, e.c, CheckoutRequest{Kind: "line", PackageID: pkg}, Pay{Method: "manual"}, "https://shop.example.test", "198.51.100.9")
		if err != nil {
			t.Fatal(err)
		}
		e.confirm(o)
		for range 100 {
			if got := box.to(e.c.Email); len(got) > before {
				return got[len(got)-1]
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("no e-mail with the access data")
		return ""
	}
	if m := buy(); !strings.Contains(m, "Server: <a href=\"http://203.0.113.7:8080") || !strings.Contains(m, "http://203.0.113.7:8080/playlist/") || !strings.Contains(m, "http://203.0.113.7:8080/account") {
		t.Errorf("access data: %q", m)
	}
	e.s.SetLoginURL(func() string { return "https://login.example.test" })
	if m := buy(); !strings.Contains(m, "Server: <a href=\"https://login.example.test") || !strings.Contains(m, "http://203.0.113.7:8080/account") {
		t.Errorf("access data with a login domain: %q", m)
	}
}

// TestRecoverRenewal: a renewal left unpaid gets the one e-mail of an
// abandoned checkout, like the order of a new line, with a coupon only where
// the coupon applies.
func TestRecoverRenewal(t *testing.T) {
	e := newSales(t)
	box := e.mails()
	e.s.publicURL = "https://panel.example.test"
	pkg := e.pkg("Month", 30, 1, 1000, 0)
	e.exec(`DELETE FROM coupons`)
	if _, err := e.s.st.SaveCoupon(e.ctx, 0, store.Coupon{Code: "BACK10", Kind: "percent", Value: 10, Scope: "shop", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	var opts store.ShopOptions
	opts.Recovery.Enabled, opts.Recovery.Hours, opts.Recovery.Coupon = true, 6, "BACK10"
	if err := e.s.st.SaveShopOptions(e.ctx, opts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.s.st.SaveShopOptions(e.ctx, store.ShopOptions{}) })
	o := e.renew(e.line("comeback", pkg, 1, inDays(3)), CheckoutRequest{PackageID: pkg})
	e.exec(`UPDATE orders SET created_at = now() - interval '12 hours' WHERE id = $1`, o.ID)
	e.s.recoverCheckouts(e.ctx)
	e.s.recoverCheckouts(e.ctx)
	got := box.to(e.c.Email)
	if len(got) != 1 || !strings.Contains(got[0], "https://panel.example.test/account?order="+o.Ref) {
		t.Fatalf("e-mails: %q", got)
	}
	if strings.Contains(got[0], "BACK10") {
		t.Errorf("a coupon for new lines offered for a renewal: %q", got[0])
	}
	// more orders of a shop that sends no reminders than one read takes: the next customer's still gets its own
	var other int64
	if err := e.s.st.Pool().QueryRow(e.ctx, `INSERT INTO orders (ref, kind, status, method, amount_cents, currency, description, customer_id, email, seller_id, created_at)
		SELECT 'recover-other-' || g, 'line', 'pending', 'manual', 100, 'EUR', 'x', $1, 'other@example.com', (SELECT id FROM admins ORDER BY id LIMIT 1), now() - interval '20 hours'
		FROM generate_series(1, 60) g RETURNING id`, e.c.ID).Scan(&other); err != nil {
		t.Fatal(err)
	}
	next := e.renew(e.line("behind", pkg, 1, inDays(3)), CheckoutRequest{PackageID: pkg})
	e.exec(`UPDATE orders SET created_at = now() - interval '12 hours' WHERE id = $1`, next.ID)
	e.s.recoverCheckouts(e.ctx)
	if got = box.to(e.c.Email); len(got) != 2 {
		t.Fatalf("behind 60 orders of another shop: %d e-mails, want 2", len(got))
	}
	e.exec(`DELETE FROM orders WHERE ref LIKE 'recover-other-%'`)
	// paid with another order meanwhile: nothing is left to finish
	u := e.line("paidsince", pkg, 1, inDays(3))
	left := e.renew(u, CheckoutRequest{PackageID: pkg})
	e.exec(`UPDATE orders SET created_at = now() - interval '12 hours' WHERE id = $1`, left.ID)
	e.confirm(e.renew(u, CheckoutRequest{PackageID: pkg}))
	e.s.recoverCheckouts(e.ctx)
	if got := box.to(e.c.Email); len(got) != 2 {
		t.Errorf("the line was renewed with another order: %q", got[2:])
	}
}

// TestReminderLink: the reminder says "renew it here" only for a line that
// is renewed here, or in the other shop that bills it.
func TestReminderLink(t *testing.T) {
	e := newSales(t)
	box := e.mails()
	e.s.publicURL = "https://panel.example.test"
	e.exec(`UPDATE billing_config SET reminder_days = 7 WHERE id = 1`)
	e.exec(`UPDATE customers SET email_verified = true WHERE id = $1`, e.c.ID)
	pkg := e.pkg("Month", 30, 1, 1000, 0)
	own, billed := e.line("ownline", pkg, 1, inDays(3)), e.line("billedline", pkg, 1, inDays(3))
	e.exec(`UPDATE users SET external_ref = 'whmcs-1' WHERE id = $1`, billed.ID)
	rs := e.restreamLineOf("restreamline", e.restream(5, 2000), 5, 3)
	e.exec(`UPDATE billing_config SET restream_enabled = false WHERE id = 1`)
	find := func(name string) string {
		t.Helper()
		for _, m := range box.to(e.c.Email) {
			if strings.Contains(m, name) {
				return m
			}
		}
		t.Fatalf("no reminder for %s: %q", name, box.to(e.c.Email))
		return ""
	}
	e.s.sendReminders(e.ctx)
	if m := find(own.Username); !strings.Contains(m, "?renew=1") {
		t.Errorf("a line renewed here: %q", m)
	}
	for _, u := range []*store.User{billed, rs} {
		if m := find(u.Username); strings.Contains(m, "?renew=1") || strings.Contains(m, "Renew it in time here") {
			t.Errorf("%s cannot be renewed here: %q", u.Username, m)
		}
	}
	// the operator's storefront sells through another shop
	f, err := e.s.st.CreateStorefront(e.ctx, &store.Storefront{Slug: "ext" + randomString(8, userChars), Name: "Shop", ThemeID: "clean", DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.exec(`DELETE FROM storefronts WHERE id = $1`, f.ID) })
	e.exec(`UPDATE storefronts SET status = 'published', options = '{"order_via": {"mode": "external", "external": {"url": "https://shop.example.test", "renew_url": "https://shop.example.test/clientarea"}}}' WHERE id = $1`, f.ID)
	e.s.fronts = storefront.NewResolver(e.s.st)
	there := e.line("thereline", pkg, 1, inDays(4))
	e.s.sendReminders(e.ctx)
	if m := find(there.Username); !strings.Contains(m, "https://shop.example.test/clientarea") || strings.Contains(m, "?renew=1") {
		t.Errorf("a line the other shop renews: %q", m)
	}
}

// TestMailCustomerName: the customer's name and address stand in every
// e-mail whose template asks for them.
func TestMailCustomerName(t *testing.T) {
	e := newSales(t)
	box := e.mails()
	e.exec(`UPDATE customers SET name = 'Alex Example', email_verified = true WHERE id = $1`, e.c.ID)
	e.exec(`UPDATE billing_config SET reminder_days = 7 WHERE id = 1`)
	for _, key := range []string{"line", "reminder", "recover"} {
		d := mailtpl.ByKey(key)
		if err := e.s.tpl.Save(e.ctx, d, "en", mailtpl.Content{Subject: key, Body: "Hello {{customer.name}} ({{customer.email}})"}, "test"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.s.tpl.Reset(e.ctx, d, "en") })
	}
	var opts store.ShopOptions
	opts.Recovery.Enabled, opts.Recovery.Hours = true, 6
	if err := e.s.st.SaveShopOptions(e.ctx, opts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.s.st.SaveShopOptions(e.ctx, store.ShopOptions{}) })
	pkg := e.pkg("Month", 30, 1, 1000, 0)
	e.line("remindname", pkg, 1, inDays(3))
	e.s.sendReminders(e.ctx)
	order := func() *store.Order {
		t.Helper()
		o, err := e.s.ShopOrder(e.ctx, e.c, CheckoutRequest{Kind: "line", PackageID: pkg}, Pay{Method: "manual"}, "https://shop.example.test", "198.51.100.9")
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	o := order()
	e.exec(`UPDATE orders SET created_at = now() - interval '12 hours' WHERE id = $1`, o.ID)
	e.s.recoverCheckouts(e.ctx)
	o = e.confirm(order())
	e.s.mailLine(e.ctx, o, e.user(*o.UserID))
	got := map[string]string{}
	for _, m := range box.to(e.c.Email) {
		subject, body, _ := strings.Cut(m, "\n")
		got[subject] = body
	}
	for _, key := range []string{"line", "reminder", "recover"} {
		if !strings.Contains(got[key], "Hello Alex Example (") || !strings.Contains(got[key], e.c.Email) {
			t.Errorf("%s: %q", key, got[key])
		}
	}
}

// TestReminderAgain: one reminder per step, one only for a line that comes
// into several at once, and none twice for what was sent before the steps.
func TestReminderAgain(t *testing.T) {
	e := newSales(t)
	box := e.mails()
	e.exec(`UPDATE customers SET email_verified = true WHERE id = $1`, e.c.ID)
	set, err := e.s.SaveSetup(e.ctx, SetupInput{ReminderDays: 7, ReminderAgain: []int{1, 3, 3, 14}})
	if err != nil || !slices.Equal(set.ReminderAgain, []int{3, 1}) {
		t.Fatal(set, err)
	}
	if set, err = e.s.SaveSetup(e.ctx, SetupInput{ReminderDays: 7}); err != nil || !slices.Equal(set.ReminderAgain, []int{3, 1}) {
		t.Fatal("not sent, not kept:", set, err)
	}
	if _, err := e.s.SaveSetup(e.ctx, SetupInput{ReminderDays: 7, ReminderAgain: []int{0}}); err == nil {
		t.Error("0 days taken")
	}
	t.Cleanup(func() { e.exec(`UPDATE billing_config SET reminder_days = 3, reminder_again = '{}' WHERE id = 1`) })
	pkg := e.pkg("Month", 30, 1, 1000, 0)
	l := e.line("againline", pkg, 1, inDays(6))
	count := func(want int, what string) {
		t.Helper()
		e.s.sendReminders(e.ctx)
		e.s.sendReminders(e.ctx)
		n := 0
		for _, m := range box.to(e.c.Email) {
			if strings.Contains(m, l.Username) {
				n++
			}
		}
		if n != want {
			t.Errorf("%s: %d reminders, want %d", what, n, want)
		}
	}
	// days pass: the expiry comes nearer, and what was sent lies further back
	pass := func(days int) {
		e.exec(`UPDATE renewal_reminders SET exp_date = exp_date - make_interval(days => $2), sent_at = sent_at - make_interval(days => $2) WHERE user_id = $1`, l.ID, days)
		e.exec(`UPDATE users SET exp_date = exp_date - make_interval(days => $2) WHERE id = $1`, l.ID, days)
	}
	count(1, "6 days left")
	pass(2)
	count(1, "4 days left")
	pass(2)
	count(2, "2 days left")
	pass(1)
	e.exec(`UPDATE users SET exp_date = exp_date - interval '1 hour' WHERE id = $1`, l.ID)
	e.exec(`UPDATE renewal_reminders SET exp_date = exp_date - interval '1 hour', sent_at = sent_at - interval '1 hour' WHERE user_id = $1`, l.ID)
	count(3, "under a day left")
	late := inDays(1).Add(-time.Hour)
	l = e.line("lateline", pkg, 1, &late)
	count(1, "inside every step at once")
}
