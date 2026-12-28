package billing

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestBTCPayTransition(t *testing.T) {
	s, pool := dbService(t)
	ctx := t.Context()
	cfg, err := s.st.BillingConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	old := *cfg
	defer func() {
		if _, err := pool.Exec(ctx, `UPDATE billing_config SET btcpay_paused=$1 WHERE id=1`, old.BTCPayPaused); err != nil {
			t.Error(err)
		}
		if err := s.st.SaveBillingConfig(ctx, &old); err != nil {
			t.Error(err)
		}
	}()
	var seller int64
	if err := pool.QueryRow(ctx, `INSERT INTO admins(username,email,password,role,group_id) VALUES($1,$1||'@example.test','x','reseller',(SELECT min(id) FROM reseller_groups)) RETURNING id`, "drain"+strings.ToLower(randomToken(5))).Scan(&seller); err != nil {
		t.Fatal(err)
	}
	endpoint := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/stores/legacy/invoices":
			io.WriteString(w, `{"id":"existing","status":"New","checkoutLink":"https://example.test/i/existing"}`)
		case "GET /api/v1/stores/legacy/invoices/existing":
			io.WriteString(w, `{"id":"existing","status":"Settled"}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer endpoint.Close()
	s.hc = endpoint.Client()
	secret := randomToken(32)
	cfg.ServerURL, cfg.StoreID = endpoint.URL, "legacy"
	cfg.APIKeyEnc, cfg.WebhookSecretEnc = s.box.Seal(randomToken(32)), s.box.Seal(secret)
	cfg.CreditsEnabled, cfg.ManualEnabled, cfg.RenewEnabled = true, true, true
	if err := s.st.SaveBillingConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	reseller := *cfg
	reseller.ServerURL = "https://example.test"
	if err := s.st.SaveSellerBillingConfig(ctx, seller, &reseller); err != nil {
		t.Fatal(err)
	}
	offers := func(active bool) {
		t.Helper()
		onlyLegacy := s.OfferIn(ctx, &store.Storefront{Status: "published", PayMethods: []string{"btcpay"}})
		if onlyLegacy.RenewEnabled != active {
			t.Fatal("renewal offered without a payment method")
		}
		for _, owner := range []*int64{nil, &seller} {
			shop := s.OfferIn(ctx, &store.Storefront{OwnerID: owner, PayMethods: []string{"btcpay", "manual"}})
			if shop.BTCPay != active || !shop.Manual {
				t.Fatal("storefront methods changed unexpectedly")
			}
			off := s.OfferFor(ctx, owner)
			if off.BTCPay != active || !off.Manual {
				t.Fatal("checkout methods changed unexpectedly")
			}
		}
	}
	offers(true)
	newOrder := func() *store.Order {
		return &store.Order{Kind: "credits", AccountID: &seller, Credits: 100, AmountCents: 300, Currency: "EUR", Ref: randomToken(18)}
	}
	open := func() (*store.Order, error) {
		return s.open(ctx, newOrder(), "credits", Pay{Method: "btcpay"}, func(string) string { return "" })
	}
	order, err := open()
	if err != nil || order.InvoiceID != "existing" {
		t.Fatalf("open legacy invoice: %v", err)
	}
	orphan := newOrder()
	orphan.SellerID = &seller
	if _, err := s.st.CreateOrder(ctx, orphan); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE orders SET created_at=now()-interval '4 days' WHERE ref=$1`, orphan.Ref); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE billing_config SET btcpay_paused=true WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := s.st.SaveBillingConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	offers(false)
	if _, err := open(); !errors.Is(err, ErrMethod) {
		t.Fatal("legacy checkout accepted")
	}
	for _, method := range []string{"", "btcpay", "manual"} {
		o := newOrder()
		o.Method = method
		_, err := s.st.CreateOrder(ctx, o)
		if method == "manual" && err != nil || method != "manual" && !errors.Is(err, store.ErrBTCPayPaused) {
			t.Fatal("transaction guard", method, err)
		}
	}
	report := func(want int) {
		t.Helper()
		var paused bool
		var pending, bySeller, missing, stale int
		if err := pool.QueryRow(ctx, `SELECT paused,pending,pending_reseller,missing_invoice,outside_poll_window FROM btcpay_transition`).Scan(&paused, &pending, &bySeller, &missing, &stale); err != nil {
			t.Fatal(err)
		}
		if !paused || pending != want || bySeller != 1 || missing != 1 || stale != 1 {
			t.Fatal("incorrect transition counts")
		}
	}
	report(2)
	for range 2 {
		body := `{"type":"InvoiceSettled","invoiceId":"existing"}`
		r := httptest.NewRequest("POST", WebhookPath, strings.NewReader(body))
		r.Header.Set("BTCPay-Sig", sign(secret, []byte(body)))
		w := httptest.NewRecorder()
		s.Webhook(w, r)
		if w.Code != http.StatusOK {
			t.Fatal("legacy notification refused", w.Code)
		}
		report(1)
	}
	var grants int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM credit_log WHERE order_id=$1 AND reason='purchase' AND delta>0`, order.ID).Scan(&grants); err != nil || grants != 1 {
		t.Fatal("expected exactly one credit", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE billing_config SET btcpay_paused=false WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	offers(true)
	// If checkout saw an old offer, it still cannot insert while a pause
	// is in flight. Exercise the actual lock with a second DB connection.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE billing_config SET btcpay_paused=true WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	if _, err = s.st.CreateOrder(wait, newOrder()); err == nil || wait.Err() != context.DeadlineExceeded {
		t.Fatal("stale offer bypassed pause lock")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	report(1)
}
