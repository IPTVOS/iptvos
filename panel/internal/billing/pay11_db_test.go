package billing

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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
	var hook, reportedRef, paid, exception atomic.Value
	exception.Store("")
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
			json.NewEncoder(w).Encode(payment{ID: "shared", OrderID: reportedRef.Load().(string), Amount: "3.00", Currency: "EUR", Status: status, Paid: amount, Exception: exception.Load().(string), CheckoutURL: "https://example.test/i/shared"})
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
	// Short, late or unmatched money closes the order for a person to look at,
	// also when it had expired, and the note survives further checks.
	expect := func(status, note string) {
		t.Helper()
		o, err := s.st.OrderByID(ctx, a.ID)
		if err != nil || o.Status != status || o.Error != note {
			t.Fatalf("order %q %q want %q %q: %v", o.Status, o.Error, status, note, err)
		}
		assertCredits(0)
	}
	recheck := func() {
		t.Helper()
		o, err := s.st.OrderByID(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.check(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range [][3]string{{"pending", "2.99", ""}, {"expired", "3.00", "paid_late"}, {"pending", "3.00", "review"}, {"expired", "3.00", "review"}} {
		if err := s.st.SetOrderStatus(ctx, a.ID, c[0], "partially paid: 1.00 / 3.00 EUR"); err != nil {
			t.Fatal(err)
		}
		paid.Store(c[1])
		exception.Store(c[2])
		recheck()
		expect("invalid", reviewNote)
		recheck()
		if code := invoke(secret); code != 204 {
			t.Fatalf("notification status %d", code)
		}
		expect("invalid", reviewNote)
	}
	// Another seller cannot change the operator's connection by its ID.
	data, _ = json.Marshal(pay11Input{Action: "disable", ID: op.ID, Revision: op.Revision + 1})
	foreign := httptest.NewRecorder()
	s.pay11Setup(foreign, httptest.NewRequest("POST", "/api/admin/billing/sell/11pay", strings.NewReader(string(data))), &seller)
	if foreign.Code != 409 {
		t.Fatalf("foreign connection %d", foreign.Code)
	}
	bad := httptest.NewRecorder()
	s.pay11Setup(bad, httptest.NewRequest("POST", "/api/admin/billing/sell/11pay", strings.NewReader("{")), &seller)
	if bad.Code != 400 {
		t.Fatalf("bad JSON %d", bad.Code)
	}
	if err := s.st.SetOrderStatus(ctx, a.ID, "pending", ""); err != nil {
		t.Fatal(err)
	}
	paid.Store("3.00")
	exception.Store("")
	// Webhooks and polls at the same time deliver once.
	fresh, err := s.st.OrderByID(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if code := invoke(secret); code != 204 {
				t.Errorf("notification status %d", code)
			}
		})
		wg.Go(func() {
			o := *fresh
			if err := s.check(ctx, &o); err != nil {
				t.Errorf("poll: %v", err)
			}
		})
	}
	wg.Wait()
	assertCredits(1)
	if code := invoke(secret); code != 204 {
		t.Fatalf("notification status %d", code)
	}
	assertCredits(1)
}

// A crash between storing the order and its payment must not hold a coupon or
// a reward balance for ever. An order with a payment is left to 11Pay.
func TestPay11RecoversInterruptedStart(t *testing.T) {
	s, pool := dbService(t)
	ctx := t.Context()
	for _, c := range []struct{ invoice, age, want string }{
		{"", "31 minutes", "failed"}, {"", "1 minute", "pending"}, {"pay_1", "31 minutes", "pending"},
	} {
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO orders (ref, kind, description, amount_cents, currency, method, invoice_id, pay11_connection, created_at)
			VALUES ($1, 'credits', 'test', 300, 'EUR', '11pay', $2, 'test', now()-$3::interval) RETURNING id`, randomToken(18), c.invoice, c.age).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if err := s.st.RecoverInvoiceStarts(ctx); err != nil {
			t.Fatal(err)
		}
		if o, err := s.st.OrderByID(ctx, id); err != nil || o.Status != c.want {
			t.Fatalf("%+v: %v %v", c, o, err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM orders WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
	}
}
