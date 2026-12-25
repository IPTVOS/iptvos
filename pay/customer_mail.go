package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// A policy applies only to new, explicitly addressed invoices. Rotating the
// policy or SMTP configuration stops all work from its previous generation.
type buyerPolicy struct {
	Invoice, Receipt, Refund bool
	Generation               string
}

func (p buyerPolicy) enabled() bool { return p.Invoice || p.Receipt || p.Refund }

type buyerContact struct {
	Cipher     []byte
	Generation string
	PaidAt     int64
}
type mailAttempt struct {
	Kind, Invoice, State string
	Attempts             int
	Updated, Next        time.Time
}

func (c *console) buyerAllowed(st payStore) bool {
	if c == nil || !c.BuyerMail || st.Paused || !upstreamID.MatchString(st.Bitcart) || !validContact(st.Settings.Sender) {
		return false
	}
	for _, h := range c.SMTPHosts {
		if h != "" && strings.EqualFold(h, st.Settings.MailHost) {
			return true
		}
	}
	return false
}
func (c *console) buyerPreferences(s *server, principal operator, store string, r *http.Request) (any, error) {
	var in struct {
		proofFields
		Invoice, Receipt, Refund bool
		Generation               string
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	defer c.authMu.Unlock()
	if err := c.permission(s, principal, r, in.proofFields); err != nil {
		return nil, err
	}
	return nil, s.change(store, func(st *payStore) error {
		if st.Buyer.Generation != in.Generation {
			return &apiErr{409, "stale", "Mail settings changed. Refresh and try again."}
		}
		p := buyerPolicy{Invoice: in.Invoice, Receipt: in.Receipt, Refund: in.Refund, Generation: token(12)}
		if p.enabled() && !c.buyerAllowed(*st) {
			return bad("mail", "Connect an approved store mail server first.")
		}
		st.Buyer = p
		return nil
	})
}

func (s *server) customerContact(st *payStore, email, order string) (*buyerContact, error) {
	if !s.console.buyerAllowed(*st) || !st.Buyer.enabled() || st.Buyer.Generation == "" || !validContact(email) || strings.ContainsAny(email+order, "\x00\r\n") {
		return nil, bad("mail", "Check the buyer email and this store's delivery settings.")
	}
	box, err := s.box("buyer/" + st.ID + "/" + order)
	if err != nil {
		return nil, err
	}
	return &buyerContact{Generation: st.Buyer.Generation, Cipher: box.Seal(nil, nil, []byte(email), nil)}, nil
}

func (s *server) sameBuyer(rec payRecord, email string) bool {
	if rec.Buyer == nil {
		return email == ""
	}
	box, err := s.box("buyer/" + rec.Store + "/" + rec.Order)
	if err != nil {
		return false
	}
	raw, err := box.Open(nil, nil, rec.Buyer.Cipher, nil)
	return err == nil && same(string(raw), email)
}

// Only an authenticated store read can provide the merchant's own transport.
// Never persist credentials here or fall back to the platform account.
func (s *server) merchantSMTP(ctx context.Context, st payStore) (accountMailer, error) {
	var response struct {
		ID    string
		Email struct {
			Host, Address, User, Password string
			Port                          int
			Mode                          string `json:"auth_mode"`
		} `json:"email_settings"`
	}
	if err := s.b.do(ctx, http.MethodGet, "/stores/"+url.PathEscape(st.Bitcart), nil, &response); err != nil {
		return accountMailer{}, errUpstream
	}
	m := response.Email
	if response.ID != st.Bitcart || !strings.EqualFold(st.Settings.MailHost, m.Host) || m.Port != st.Settings.MailPort || m.Address != st.Settings.Sender || m.User == "" || m.Password == "" || !(m.Port == 465 && m.Mode == "ssl/tls" || m.Port == 587 && m.Mode == "starttls") {
		return accountMailer{}, errUpstream
	}
	return accountMailer{From: m.Address, Host: m.Host, Port: m.Port, User: m.User, Password: m.Password}, nil
}
func renderBuyer(d messageDraft, st payStore, rec payRecord, link, amount string) (messageDraft, error) {
	fields := strings.NewReplacer("{store}", st.Name, "{order}", rec.Order, "{amount}", amount, "{currency}", rec.Currency, "{link}", link)
	d.Subject = fields.Replace(d.Subject)
	d.Text = fields.Replace(d.Text)
	if strings.TrimSpace(d.Subject) == "" || len(d.Subject) > 512 || strings.ContainsAny(d.Subject, "\r\n\x00") || len(d.Text) > 24000 || strings.ContainsRune(d.Text, 0) {
		return messageDraft{}, errors.New("invalid rendered message")
	}
	return d, nil
}
func (s *server) previewBuyer(r *http.Request, st payStore) (any, error) {
	var d messageDraft
	if err := decodeConsole(r, &d); err != nil {
		return nil, err
	}
	if !validDraft(d) {
		return nil, bad("draft", "Check subject and message.")
	}
	result, err := renderBuyer(d, st, payRecord{Order: "SAMPLE-001", Currency: st.Currency}, "https://checkout.example.test/i/sample", "12.00")
	if err != nil {
		return nil, bad("draft", "Shorten the subject or message.")
	}
	return result, nil
}
func buyerEvent(st payStore, rec payRecord, id, kind string) (int64, string) {
	if rec.Buyer == nil || rec.Refunded || rec.Buyer.Generation != st.Buyer.Generation {
		return 0, ""
	}
	state, _, _ := strings.Cut(rec.Seen, " ")
	switch kind {
	case "Invoice":
		if st.Buyer.Invoice && state == "pending" {
			return rec.Created, rec.Amount
		}
	case "Receipt":
		if st.Buyer.Receipt && state == "paid" && rec.Exception != "failed_confirm" && rec.Exception != "paid_partial" {
			return rec.Buyer.PaidAt, rec.Amount
		}
	case "Refund":
		if st.Buyer.Refund && state == "paid" {
			for _, x := range st.Refunds {
				if x.Invoice == id && x.Transaction != "" && !x.Recorded.IsZero() {
					return x.Recorded.Unix(), x.Amount
				}
			}
		}
	}
	return 0, ""
}
func (s *server) buyerHistory(store string) []mailAttempt {
	rows := []mailAttempt{}
	for _, k := range s.j.list("buyerlog/" + store + "/") {
		var row mailAttempt
		if s.j.get(k, &row) {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Updated.After(rows[j].Updated) })
	return rows[:min(50, len(rows))]
}

type sendCustomer func(context.Context, accountMailer, letter) error

// One worker per process. The journal is exclusively locked across processes.
// Rebuild eligible jobs from the invoice and refund ledger after a restart.
// Persist an in-flight marker first. An interrupted SMTP transaction needs
// review rather than blind resubmission.
func (s *server) customerWorker(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.processCustomers(ctx, func(ctx context.Context, m accountMailer, msg letter) error { return m.sendSMTP(ctx, msg, true) })
		}
	}
}
func (s *server) processCustomers(ctx context.Context, send sendCustomer) {
	if s.console == nil || !s.console.BuyerMail {
		return
	}
	// Bound attempts per store per sweep. Serialise each store's sends, but
	// let independent sellers progress when one SMTP server is slow.
	stores := map[string]payStore{}
	batches := map[string][]func(){}
	var order []string
	for _, key := range s.j.list("pay/") {
		if ctx.Err() != nil {
			return
		}
		var rec payRecord
		if !s.j.get(key, &rec) || rec.Buyer == nil {
			continue
		}
		id := strings.TrimPrefix(key, "pay/")
		st, ok := stores[rec.Store]
		if !ok {
			s.j.get("store/"+rec.Store, &st)
			stores[rec.Store] = st
		}
		for _, kind := range []string{"Invoice", "Receipt", "Refund"} {
			k := "buyerlog/" + rec.Store + "/" + id + "/" + kind
			var job mailAttempt
			found := s.j.get(k, &job)
			if found && job.State != "Retry" {
				continue
			}
			at, amount := buyerEvent(st, rec, id, kind)
			if at == 0 || !s.console.buyerAllowed(st) || s.now().Unix() >= at+86400 {
				if found {
					job.State = "Stopped"
					job.Updated = s.now()
					job.Next = time.Time{}
					_ = s.j.put(k, job)
				}
				continue
			}
			if s.now().Before(job.Next) {
				continue
			}
			job.Invoice, job.Kind = id, kind
			if len(batches[rec.Store]) == 0 {
				order = append(order, rec.Store)
			}
			if len(batches[rec.Store]) < 3 {
				batches[rec.Store] = append(batches[rec.Store], func() {
					attemptCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
					defer cancel()
					s.deliverCustomer(attemptCtx, send, st, rec, k, job, amount)
				})
			}
		}
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, 4)
	for _, store := range order {
		select {
		case <-ctx.Done():
			return
		case slots <- struct{}{}:
		}
		wg.Go(func() {
			defer func() { <-slots }()
			for _, attempt := range batches[store] {
				if ctx.Err() != nil {
					return
				}
				attempt()
			}
		})
	}
}
func (s *server) deliverCustomer(ctx context.Context, send sendCustomer, st payStore, rec payRecord, k string, job mailAttempt, amount string) {
	job.Attempts++
	job.Next = time.Time{}
	finish := func(state string) {
		job.State = state
		job.Updated = s.now()
		if s.j.put(k, job) == nil {
			s.logAction("", st.ID, "buyer "+strings.ToLower(job.Kind), state)
		}
	}
	retry := func() {
		if job.Attempts >= 5 {
			finish("Failed")
			return
		}
		job.Next = s.now().Add(time.Minute * time.Duration(1<<(job.Attempts-1)))
		finish("Retry")
	}
	box, err := s.box("buyer/" + st.ID + "/" + rec.Order)
	if err != nil {
		finish("Failed")
		return
	}
	raw, err := box.Open(nil, nil, rec.Buyer.Cipher, nil)
	if err != nil || !validContact(string(raw)) {
		finish("Failed")
		return
	}
	source, err := s.checkInvoice(ctx, job.Invoice, &rec)
	if err != nil {
		retry()
		return
	}
	state, _, _ := strings.Cut(rec.Seen, " ")
	if source.ID != job.Invoice || states[source.Status] != state || source.Exception == "paid_partial" || source.Exception == "failed_confirm" {
		finish("Stopped")
		return
	}
	m, err := s.merchantSMTP(ctx, st)
	if err != nil {
		retry()
		return
	}
	var current payStore
	var payment payRecord
	if !s.j.get("store/"+st.ID, &current) || !s.j.get("pay/"+job.Invoice, &payment) || payment.Store != st.ID || current.Bitcart != st.Bitcart || current.Buyer.Generation != st.Buyer.Generation || !s.console.buyerAllowed(current) {
		finish("Stopped")
		return
	}
	at, currentAmount := buyerEvent(current, payment, job.Invoice, job.Kind)
	if at == 0 || currentAmount != amount || s.now().Unix() >= at+86400 {
		finish("Stopped")
		return
	}
	var draft messageDraft
	for _, d := range s.templates(st.ID) {
		if d.Kind == job.Kind {
			draft = d
		}
	}
	content, err := renderBuyer(draft, current, payment, s.cfg.CheckoutURL+"/i/"+url.PathEscape(job.Invoice), amount)
	if err != nil {
		finish("Failed")
		return
	}
	job.State = "Check delivery"
	job.Updated = s.now()
	if s.j.put(k, job) != nil {
		return
	}
	err = send(ctx, m, letter{To: string(raw), Subject: content.Subject, Text: content.Text})
	if errors.Is(err, errAmbiguousDelivery) {
		finish("Check delivery")
		return
	}
	if permanentSMTP(err) {
		finish("Failed")
		return
	}
	if err != nil {
		retry()
		return
	}
	finish("Accepted")
}
