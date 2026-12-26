package billing

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestPay11Isolation(t *testing.T) {
	s, pool := dbService(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `TRUNCATE pay11_connections`); err != nil {
		t.Fatal(err)
	}
	var seller int64
	if err := pool.QueryRow(ctx, `INSERT INTO admins(username,email,password,role,group_id) VALUES($1,$1||'@example.test','x','reseller',(SELECT min(id) FROM reseller_groups)) RETURNING id`, "shop"+strings.ToLower(randomToken(5))).Scan(&seller); err != nil {
		t.Fatal(err)
	}
	var hook, reportedRef, paid atomic.Value
	endpoint := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/panel/store":
			id, _, _ := strings.Cut(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ipk_"), ".")
			json.NewEncoder(w).Encode(map[string]any{"id": id, "name": "Demo", "ready": true})
		case "/v1/panel/check-webhook":
			io.WriteString(w, `{"matches":true}`)
		case "/v1/webhooks":
			var in struct{ Secret string }
			json.NewDecoder(r.Body).Decode(&in)
			hook.Store(in.Secret)
			io.WriteString(w, `{"id":"wh1"}`)
		case "/v1/payments", "/v1/payments/shared":
			if r.Method == "POST" {
				var in payment
				json.NewDecoder(r.Body).Decode(&in)
				reportedRef.Store(in.OrderID)
			}
			status, amount := "pending", "0"
			if v := paid.Load(); v != nil {
				status, amount = "paid", v.(string)
			}
			json.NewEncoder(w).Encode(payment{ID: "shared", OrderID: reportedRef.Load().(string), Amount: "3.00", Currency: "EUR", Status: status, Paid: amount, CheckoutURL: "https://example.test/i/shared"})
		default:
			w.WriteHeader(404)
		}
	}))
	defer endpoint.Close()
	s.publicURL = "https://panel.example.test"
	s.sellerHC = endpoint.Client()
	transport := s.sellerHC.Transport.(*http.Transport)
	dial := (&net.Dialer{}).DialContext
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return dial(ctx, network, endpoint.Listener.Addr().String())
	}
	transport.TLSClientConfig.ServerName = "example.com"
	connect := func(seller *int64, n string) *store.Pay11Connection {
		t.Helper()
		cur := &store.Pay11Connection{SellerID: seller}
		in := pay11Input{Action: "connect", Key: "ipk_st" + strings.Repeat(n, 16) + "." + randomToken(32), Origin: "https://pay.example.test"}
		v, err := s.updatePay11(ctx, cur, in)
		if err != nil || v.Enabled || s.pay11Available(ctx, seller) {
			t.Fatalf("opt in %v", err)
		}
		raw, _ := json.Marshal(v)
		if strings.Contains(string(raw), v.KeyEnc) || strings.Contains(string(raw), in.Key) {
			t.Fatal("credential in response")
		}
		v, err = s.updatePay11(ctx, v, pay11Input{Action: "enable", ID: v.ID, Revision: v.Revision})
		if err != nil || !v.Enabled || hook.Load() == nil {
			t.Fatalf("enable %v", err)
		}
		return v
	}
	op := connect(nil, "a")
	secret := hook.Load().(string)
	data, _ := json.Marshal(pay11Input{Action: "disable", ID: op.ID, Revision: op.Revision})
	s.pay11Setup(httptest.NewRecorder(), httptest.NewRequest("HEAD", "/api/admin/billing/11pay", strings.NewReader(string(data))), nil)
	if !s.pay11Available(ctx, nil) {
		t.Fatal("read disabled payments")
	}
	reseller := connect(&seller, "b")
	if op.ID == reseller.ID {
		t.Fatal("shared store")
	}
	account := seller
	create := func(seller *int64) *store.Order {
		t.Helper()
		buyer := seller
		if seller == nil {
			buyer = &account
		}
		o, err := s.open(ctx, &store.Order{Kind: "credits", AccountID: buyer, Credits: 100, AmountCents: 300, Currency: "EUR", SellerID: seller}, "credits", Pay{Method: "11pay"}, func(string) string { return "" })
		if err != nil || o.InvoiceID != "shared" || o.Ref != reportedRef.Load() || o.Method != "11pay" {
			t.Fatalf("order %v", err)
		}
		return o
	}
	for _, owner := range []*int64{nil, &seller} {
		if s.offerCurrency(ctx, owner, "USDT").Pay11 || !s.offerCurrency(ctx, owner, "EUR").Pay11 {
			t.Fatal("storefront currency")
		}
	}
	// Pausing the legacy gateway must not suspend either 11Pay store.
	if _, err := pool.Exec(ctx, `UPDATE billing_config SET btcpay_paused=true WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := pool.Exec(ctx, `UPDATE billing_config SET btcpay_paused=false WHERE id=1`); err != nil {
			t.Error(err)
		}
	}()
	a := create(nil)
	b := create(&seller)
	if _, err := pool.Exec(ctx, `UPDATE billing_config SET btcpay_paused=false WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if a.Pay11Connection != op.ID || b.Pay11Connection != reseller.ID {
		t.Fatal("wrong routing")
	}
	if _, err := s.st.OrderByInvoice(ctx, nil, "shared"); err == nil {
		t.Fatal("legacy matched 11Pay")
	}
	legacy, err := s.st.CreateOrder(ctx, &store.Order{Kind: "credits", Method: "btcpay", Ref: randomToken(18), Currency: "EUR", AmountCents: 300})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.st.SetOrderInvoice(ctx, legacy.ID, "shared", ""); err != nil {
		t.Fatal(err)
	}
	if got, err := s.st.OrderByInvoice(ctx, nil, "shared"); err != nil || got.ID != legacy.ID {
		t.Fatal("legacy order lost")
	}
	if _, err = s.updatePay11(ctx, op, pay11Input{Action: "disable", ID: op.ID, Revision: op.Revision}); err != nil {
		t.Fatal(err)
	}
	if s.Offer(ctx).Pay11 || !s.OfferFor(ctx, &seller).Pay11 {
		t.Fatal("seller state")
	}
	if _, err = s.updatePay11(ctx, op, pay11Input{Action: "enable", ID: op.ID, Revision: op.Revision}); err == nil {
		t.Fatal("stale activation")
	}
	if err = s.check(ctx, a); err == nil {
		t.Fatal("wrong order accepted")
	}
	failed := *b
	failed.Status = "failed"
	if err := s.retryDelivery(ctx, &failed); err == nil {
		t.Fatal("pending invoice retried")
	}
	failed.InvoiceID = ""
	if err := s.retryDelivery(ctx, &failed); err == nil {
		t.Fatal("missing invoice retried")
	}
	reportedRef.Store(a.Ref)
	if err = s.check(ctx, a); err != nil {
		t.Fatal(err)
	}
	invoke := func(sig string) int {
		body := `{"type":"payment.updated","payment_id":"shared"}`
		r := httptest.NewRequest("POST", pay11HookPath+op.ID, strings.NewReader(body))
		r.SetPathValue("connection", op.ID)
		r.Header.Set(PaySignatureHeader, paySign(sig, time.Now(), []byte(body)))
		w := httptest.NewRecorder()
		s.pay11Webhook(w, r)
		return w.Code
	}
	if invoke(hook.Load().(string)) != 401 || invoke(secret) != 204 {
		t.Fatal("wrong webhook scope")
	}

	assertCredits := func(want int) {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM credit_log WHERE account_id=$1 AND order_id=$2 AND reason='purchase' AND delta>0`, seller, a.ID).Scan(&n); err != nil || n != want {
			t.Fatalf("purchase rows %d want %d: %v", n, want, err)
		}
	}
	paid.Store("2.99")
	if err := s.check(ctx, a); err == nil {
		t.Fatal("short payment")
	}
	assertCredits(0)
	paid.Store("3.00")
	for range 2 {
		if code := invoke(secret); code != 204 {
			t.Fatalf("notification status %d", code)
		}
		assertCredits(1)
	}
}
