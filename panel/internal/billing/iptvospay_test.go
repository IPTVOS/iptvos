package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func paySign(secret string, at time.Time, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(m, "%d.", at.Unix())
	m.Write(body)
	return fmt.Sprintf("t=%d,v1=%s", at.Unix(), hex.EncodeToString(m.Sum(nil)))
}

func TestPaySignature(t *testing.T) {
	now, body := time.Unix(1_800_000_000, 0), []byte(`{"payment_id":"p1"}`)
	good := paySign("s", now, body)
	if !validPaySignature("s", body, good, now.Add(4*time.Minute)) {
		t.Fatal("valid signature refused")
	}
	for name, ok := range map[string]bool{
		"replayed later": validPaySignature("s", body, good, now.Add(6*time.Minute)),
		"from future":    validPaySignature("s", body, good, now.Add(-6*time.Minute)),
		"other secret":   validPaySignature("x", body, good, now),
		"other body":     validPaySignature("s", []byte(`{}`), good, now),
		"empty secret":   validPaySignature("", body, paySign("", now, body), now),
		"empty header":   validPaySignature("s", body, "", now),
		"moved time":     validPaySignature("s", body, fmt.Sprintf("t=%d,%s", now.Unix()+60, good[len("t=1800000000,"):]), now),
	} {
		if ok {
			t.Errorf("accepted: %s", name)
		}
	}
}

func TestMoneyCents(t *testing.T) {
	for in, want := range map[string]int{"0": 0, "12.5": 1250, "12.50": 1250, "0.29": 29, "19.99": 1999, "4.359": 435, "1.005": 100} {
		if got, err := moneyCents(in); err != nil || got != want {
			t.Errorf("%s: %d %v, want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "-1", "abc", "1e9", "1/3", "NaN", "99999999999999"} {
		if got, err := moneyCents(in); err == nil {
			t.Errorf("%q accepted as %d", in, got)
		}
	}
}

func TestPayStates(t *testing.T) {
	for _, c := range []struct{ status, paid, want, extra string }{
		{"pending", "", "New", "None"}, {"pending", "5.00", "New", "None"}, {"confirming", "10.00", "Processing", "None"},
		{"paid", "10.00", "Settled", "None"}, {"paid", "9.95", "Invalid", "Review"}, {"paid", "12.00", "Settled", "PaidOver"},
		{"expired", "0", "Expired", "None"}, {"expired", "4.00", "Expired", "PaidPartial"}, {"failed", "10.00", "Invalid", "None"},
	} {
		inv, err := (&payment{ID: "p", Status: c.status, Amount: "10.00", Paid: c.paid}).invoice()
		if err != nil || inv.Status != c.want || inv.AdditionalStatus != c.extra {
			t.Errorf("%s/%s: %+v %v", c.status, c.paid, inv, err)
		}
	}
	if _, err := (&payment{Status: "refunded?", Amount: "1"}).invoice(); err == nil {
		t.Error("unknown status accepted")
	}
}

// A payment that needs a person is told apart from an ordinary failure.
func TestPayReview(t *testing.T) {
	for _, status := range []string{"pending", "confirming", "paid", "expired", "failed"} {
		for _, exception := range []string{"review", "paid_late"} {
			inv, err := (&payment{ID: "p", Status: status, Amount: "3.00", Paid: "3.00", Exception: exception}).invoice()
			if err != nil || inv.Status != "Invalid" || inv.AdditionalStatus != "Review" {
				t.Fatalf("%s/%s: %+v %v", status, exception, inv, err)
			}
		}
	}
	inv, err := (&payment{ID: "p", Status: "failed", Amount: "3.00", Paid: "0"}).invoice()
	if err != nil || inv.Status != "Invalid" || inv.AdditionalStatus != "None" {
		t.Fatalf("%+v %v", inv, err)
	}
}

func TestPayClient(t *testing.T) {
	made := map[string]map[string]any{} // idempotency key -> request
	answer := `{"id":"p1","status":"pending","checkout_url":"https://pay/i/p1","order_id":"REF1","amount":"12.50","currency":"EUR"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer KEY" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"bad_key","message":"This key does not work"}}`))
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/store":
			_, _ = w.Write([]byte(`{"name":"My Store"}`))
		case "POST /v1/payments":
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			made[r.Header.Get("Idempotency-Key")] = in
			_, _ = w.Write([]byte(answer))
		case "GET /v1/payments/p1":
			_, _ = w.Write([]byte(`{"id":"p1","status":"paid","amount":"12.50","paid_amount":"13.10","currency":"EUR"}`))
		case "GET /v1/payments/p2":
			_, _ = w.Write([]byte(`{"id":"other","status":"paid","amount":"12.50","paid_amount":"12.50"}`))
		case "GET /v1/payments/p3":
			_, _ = w.Write([]byte(`<html>`))
		case "POST /v1/webhooks":
			_, _ = w.Write([]byte(`{"id":"wh1"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	var c gateway = &iptvosPay{base: srv.URL + "/", key: "KEY", hc: srv.Client()}

	if n, err := c.StoreName(ctx); err != nil || n != "My Store" {
		t.Fatalf("store: %q %v", n, err)
	}
	for range 2 { // the same order twice: one payment
		inv, err := c.CreateInvoice(ctx, 1250, "EUR", "REF1", "Gold", "a@b.c", "https://panel/order/REF1")
		if err != nil || inv.ID != "p1" || inv.Status != "New" || inv.CheckoutLink != "https://pay/i/p1" {
			t.Fatalf("create: %+v %v", inv, err)
		}
	}
	if len(made) != 1 || made["iptvos:REF1"]["amount"] != "12.50" || made["iptvos:REF1"]["customer_email"] != "a@b.c" {
		t.Fatalf("sent %v", made)
	}
	if _, err := c.CreateInvoice(ctx, 9900, "EUR", "REF1", "Gold", "", ""); err == nil {
		t.Fatal("another amount accepted")
	}
	if _, err := c.CreateInvoice(ctx, 1250, "EUR", "REF2", "Gold", "", ""); err == nil {
		t.Fatal("another order accepted")
	}
	if inv, err := c.Invoice(ctx, "p1"); err != nil || inv.Status != "Settled" || inv.AdditionalStatus != "PaidOver" {
		t.Fatalf("invoice: %+v %v", inv, err)
	}
	if n, err := c.PaidCents(ctx, "p1"); err != nil || n != 1310 {
		t.Fatalf("paid: %d %v", n, err)
	}
	for _, id := range []string{"p2", "p3", "p4"} { // another payment, not JSON, unknown
		if inv, err := c.Invoice(ctx, id); err == nil {
			t.Fatalf("%s accepted: %+v", id, inv)
		}
	}
	if id, err := c.CreateWebhook(ctx, "https://panel/hook", "s"); err != nil || id != "wh1" {
		t.Fatalf("webhook: %q %v", id, err)
	}
	if err := c.DeleteWebhook(ctx, "gone"); err != nil {
		t.Fatalf("delete of an unknown webhook: %v", err)
	}
	bad := &iptvosPay{base: srv.URL, key: "NO", hc: srv.Client()}
	if _, err := bad.StoreName(ctx); err == nil || err.Error() != "11Pay: This key does not work (HTTP 401)" {
		t.Fatalf("bad key: %v", err)
	}
}

func TestPay11ExactPrice(t *testing.T) {
	for _, v := range []string{"1.009", "0x100", "1p5", "10_2", "-1", "2e5", "1.0000000000000000000000000001"} {
		if _, err := invoiceCents(v); err == nil {
			t.Fatal("accepted malformed price")
		}
	}
	if n, err := invoiceCents("1.00000000"); err != nil || n != 100 {
		t.Fatal("price with trailing zeroes")
	}
}
