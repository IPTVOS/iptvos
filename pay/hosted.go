package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// A hosted installation has exactly one dedicated collection store. The
// default self-hosted installation never creates a subscription or invoice.
const hostedPrice = "9.00"
const hostMarker = "deployment/hosted"

type subscription struct {
	Store        string
	Revision     int64
	Until        time.Time
	Anchor       int
	Pending      string // opaque order reference, reserved before contacting Bitcart
	ClosedReview string
	LastInvoice  string
	Review       bool
}

type planView struct {
	State    string `json:"state"`
	Revision int64  `json:"revision"`
	Until    int64  `json:"until,omitempty"`
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
	Pending  bool   `json:"pending"`
	Review   bool   `json:"review"`
	Checkout string `json:"checkout,omitempty"`
}

var errPlanChanged = &apiErr{409, "plan_changed", "Subscription changed. Refresh before continuing."}
var errPlanInactive = &apiErr{402, "subscription_required", "An active hosted plan is required for new payments."}
var errPlanConfig = errors.New("hosted billing requires the original dedicated EUR collection store")

func (s *server) configureHosted(id string) error {
	var previous string
	if s.j.get(hostMarker, &previous) {
		if previous != id || id == "" {
			return errPlanConfig
		}
	} else if len(s.j.list(hostMarker)) != 0 || len(s.j.list("plan/")) != 0 {
		return errPlanConfig
	}
	if id == "" {
		return nil
	}
	var collector payStore
	if !s.j.get("store/"+id, &collector) || collector.ID != id || collector.Currency != "EUR" || collector.Parent != "" || collector.Bitcart == "" || len(collector.Wallets) == 0 || !strings.HasPrefix(s.cfg.CheckoutURL, "https://") {
		return errPlanConfig
	}
	if previous == "" {
		// Never silently convert an existing multi-tenant installation.
		if len(s.j.list("store/")) != 1 || len(s.j.list("plan/")) != 0 {
			return errPlanConfig
		}
		if err := s.j.put(hostMarker, id); err != nil {
			return err
		}
	}
	s.collector = id
	return nil
}

func (s *server) metered(id string) bool { return s.collector != "" && id != s.collector }
func (s *server) plan(id string) subscription {
	var p subscription
	if s.j.get("plan/"+id, &p) && p.Store == id {
		return p
	}
	return subscription{Store: id}
}
func (s *server) canInvoice(id string) bool {
	return !s.metered(id) || s.now().Before(s.plan(id).Until)
}
func (p subscription) view(s *server, owner bool) planView {
	v := planView{State: "inactive", Amount: hostedPrice, Currency: "EUR", Revision: p.Revision, Pending: p.Pending != "", Review: p.Review}
	if !p.Until.IsZero() {
		v.State = "expired"
		if s.now().Before(p.Until) {
			v.State = "active"
		}
		v.Until = p.Until.Unix()
	}
	if owner && v.Pending && !p.Review {
		if id, _, ok := p.invoice(s); ok {
			v.Checkout = s.cfg.CheckoutURL + "/i/" + id
		}
	}
	return v
}
func (p subscription) invoice(s *server) (string, payRecord, bool) {
	var id string
	var rec payRecord
	idem := hash("hosted/" + p.Pending)
	ok := p.Pending != "" && s.j.get("order/"+s.collector+"/"+idem, &id) && upstreamID.MatchString(id) &&
		s.j.get("pay/"+id, &rec) && rec.Store == s.collector && rec.Order == p.Pending && rec.UpstreamOrder == s.collector+"-"+idem[:32] && rec.Currency == "EUR" && sameAmount(rec.Amount, hostedPrice)
	return id, rec, ok
}

// Clamp short months without losing the original billing day (Jan 31,
// Feb 28, Mar 31). A lapsed store begins a new term when payment is verified.
func (p *subscription) extend(now time.Time) {
	start := p.Until.UTC()
	if !start.After(now) {
		start = now.UTC()
		p.Anchor = start.Day()
	}
	y, m, _ := start.Date()
	day := min(p.Anchor, time.Date(y, m+2, 0, 0, 0, 0, 0, time.UTC).Day())
	p.Until = time.Date(y, m+1, day, start.Hour(), start.Minute(), start.Second(), start.Nanosecond(), time.UTC)
}

func (s *server) hostedAction(r *http.Request, id string) (any, error) {
	var in struct{ Revision *int64 }
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if in.Revision == nil || *in.Revision < 0 {
		return nil, errPlanChanged
	}
	return s.reconcilePlan(r.Context(), id, r.PathValue("action") == "plan-invoice", *in.Revision)
}

// Serialize per target outside the payment and journal locks. Retrying a
// lost reply reuses the same durable order and can never purchase two terms.
func (s *server) reconcilePlan(ctx context.Context, id string, issue bool, revision int64) (any, error) {
	var st payStore
	if !s.metered(id) || !s.j.get("store/"+id, &st) || st.ID != id {
		return nil, errNotFound
	}
	if _, busyNow := s.planWriters.LoadOrStore(id, true); busyNow {
		return nil, busy
	}
	defer s.planWriters.Delete(id)
	p := s.plan(id)
	if revision < 0 || p.Revision != revision {
		return nil, errPlanChanged
	}
	if p.Review && issue {
		return p.view(s, true), nil
	}
	if issue && st.Paused {
		return nil, bad("paused", "The operator has paused this store.")
	}
	save := func() error {
		p.Revision++
		return s.j.put("plan/"+id, p)
	}
	if p.Pending == "" {
		if !issue {
			return p.view(s, true), nil
		}
		p.Pending = "sub-" + token(24)
		if err := save(); err != nil {
			return nil, err
		}
	}
	invoice, rec, ok := p.invoice(s)
	if !ok {
		if !issue {
			return p.view(s, true), nil
		}
		var collector payStore
		if !s.j.get("store/"+s.collector, &collector) || collector.ID != s.collector || collector.Currency != "EUR" {
			return nil, errPlanConfig
		}
		body, _ := json.Marshal(map[string]string{"amount": hostedPrice, "currency": "EUR", "order_id": p.Pending, "description": "11Pay hosted store - one month"})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/payments", strings.NewReader(string(body)))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Idempotency-Key", "hosted/"+p.Pending)
		if _, err = s.createPayment(req, &collector); err != nil {
			return nil, err
		}
		invoice, rec, ok = p.invoice(s)
		if !ok {
			return nil, errUpstream
		}
	}
	// Re-read the original Bitcart invoice. Never use a browser result, a
	// webhook payload, or the store's own invoice for subscription access.
	upstream, err := s.checkInvoice(ctx, invoice, &rec)
	if err != nil {
		return nil, err
	}
	wasReview := p.Review
	p.Review = false
	switch upstream.Status {
	case "pending", "paid", "unconfirmed", "confirmed":
		if wasReview {
			if err := save(); err != nil {
				return nil, err
			}
		}
		return p.view(s, true), nil
	case "complete":
		if (upstream.Exception != "" && upstream.Exception != "none") || !sameAmount(upstream.SentPrice, hostedPrice) || invoice == p.LastInvoice {
			p.Review = true
		} else {
			p.extend(s.now())
			p.LastInvoice = invoice
			p.Pending = ""
		}
	case "invalid", "expired":
		if sameAmount(upstream.SentPrice, "0") {
			p.Pending = ""
		} else {
			p.Review = true
		}
	default:
		p.Review = true
	}
	if p.Review && wasReview {
		return p.view(s, true), nil
	}
	if err := save(); err != nil {
		return nil, err
	}
	return p.view(s, true), nil
}

// No automatic billing. Reconcile only invoices an owner already opened.
func (s *server) hostedWorker(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.reconcileHosted(ctx)
		}
	}
}
func (s *server) reconcileHosted(ctx context.Context) {
	if s.collector == "" {
		return
	}
	for _, k := range s.j.list("plan/") {
		if ctx.Err() != nil {
			return
		}
		id := strings.TrimPrefix(k, "plan/")
		p := s.plan(id)
		if p.Pending != "" && !p.Review {
			// The regular sweep refreshes unsettled records. Re-read only a
			// terminal payment here. No subscription I/O stalls webhook delivery.
			if _, rec, found := p.invoice(s); found && (rec.Final || strings.HasPrefix(rec.Seen, "paid ") || strings.HasPrefix(rec.Seen, "expired ") || strings.HasPrefix(rec.Seen, "failed ")) {
				_, _ = s.reconcilePlan(ctx, id, false, p.Revision)
			}
		}
	}
}

// The operator may clear a resolved exception, never grant time or return
// funds here. A fresh exact settlement must use the normal activation path.
func (c *console) closeReview(s *server, scope, a operator, r *http.Request) (any, error) {
	if scope.Role != "admin" || s.collector == "" {
		return nil, errNotFound
	}
	var in struct {
		proofFields
		Store, Invoice string
		Revision       int64
		Resolved       bool
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !in.Resolved || in.Revision < 1 || !s.metered(in.Store) {
		return nil, errPlanChanged
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	err := c.permission(s, a, r, in.proofFields)
	c.authMu.Unlock()
	if err != nil {
		return nil, err
	}
	if _, ok := s.planWriters.LoadOrStore(in.Store, true); ok {
		return nil, busy
	}
	defer s.planWriters.Delete(in.Store)
	p := s.plan(in.Store)
	invoice, rec, ok := p.invoice(s)
	if !ok || invoice != in.Invoice || !p.Review || p.Revision != in.Revision {
		return nil, errPlanChanged
	}
	v, err := s.checkInvoice(r.Context(), invoice, &rec)
	if err != nil {
		return nil, err
	}
	switch v.Status {
	case "expired", "invalid", "refunded":
	case "complete":
		if (v.Exception == "" || v.Exception == "none") && sameAmount(v.SentPrice, hostedPrice) {
			return nil, errPlanChanged
		}
	default:
		return nil, errPlanChanged
	}
	if !c.sessionActive(s, a, r) {
		return nil, denied
	}
	p.ClosedReview = invoice
	p.Pending = ""
	p.Review = false
	p.Revision++
	if err = s.j.put("plan/"+p.Store, p); err != nil {
		return nil, err
	}
	s.logAction(a.Name, p.Store, "subscription-review", "Closed without activation")
	return nil, nil
}
