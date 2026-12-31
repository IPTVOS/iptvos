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
