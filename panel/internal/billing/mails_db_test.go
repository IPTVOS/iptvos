package billing

import (
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/mailtpl"
	"github.com/IPTVOS/iptvos/panel/internal/store"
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
	// paid with another order meanwhile: nothing is left to finish
	u := e.line("paidsince", pkg, 1, inDays(3))
	left := e.renew(u, CheckoutRequest{PackageID: pkg})
	e.exec(`UPDATE orders SET created_at = now() - interval '12 hours' WHERE id = $1`, left.ID)
	e.confirm(e.renew(u, CheckoutRequest{PackageID: pkg}))
	e.s.recoverCheckouts(e.ctx)
	if got := box.to(e.c.Email); len(got) != 1 {
		t.Errorf("the line was renewed with another order: %q", got[1:])
	}
}
