package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func TestValidSignature(t *testing.T) {
	body := []byte(`{"type":"InvoiceSettled","invoiceId":"abc"}`)
	if !validSignature("s3cret", body, sign("s3cret", body)) {
		t.Fatal("valid signature refused")
	}
	for _, h := range []string{"", "sha256=", "sha256=zz", sign("other", body), strings.TrimPrefix(sign("s3cret", body), "sha256=")} {
		if validSignature("s3cret", body, h) {
			t.Fatalf("accepted %q", h)
		}
	}
	if validSignature("", body, sign("", body)) {
		t.Fatal("empty secret accepted")
	}
}

func TestFormatAmount(t *testing.T) {
	for cents, want := range map[int]string{0: "0.00", 5: "0.05", 999: "9.99", 1000: "10.00", 123456: "1234.56"} {
		if got := FormatAmount(cents); got != want {
			t.Errorf("%d: %s, want %s", cents, got, want)
		}
	}
}

func TestClient(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token KEY" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"unauthenticated","message":"Authentication is required"}`))
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/stores/st1/invoices":
			_ = json.NewDecoder(r.Body).Decode(&got)
			_, _ = w.Write([]byte(`{"id":"inv1","status":"New","checkoutLink":"https://pay/i/inv1","amount":"12.50","currency":"EUR"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/stores/st1/invoices/inv1":
			_, _ = w.Write([]byte(`{"id":"inv1","status":"Settled"}`))
		case r.URL.Path == "/api/v1/stores/st1":
			_, _ = w.Write([]byte(`{"id":"st1","name":"My Store"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/stores/st1/webhooks":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`[{"path":"url","message":"The url must be https"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c := &btcpay{base: srv.URL + "/", store: "st1", key: "KEY", hc: srv.Client()}

	inv, err := c.CreateInvoice(ctx, 1250, "EUR", "REF1", "Gold – 30 days", "a@b.c", "https://panel/shop/order/REF1")
	if err != nil || inv.ID != "inv1" || inv.CheckoutLink != "https://pay/i/inv1" {
		t.Fatalf("create: %+v %v", inv, err)
	}
	if got["amount"] != "12.50" || got["currency"] != "EUR" {
		t.Fatalf("sent %v", got)
	}
	meta := got["metadata"].(map[string]any)
	if meta["orderId"] != "REF1" || meta["buyerEmail"] != "a@b.c" {
		t.Fatalf("metadata %v", meta)
	}
	if inv, err := c.Invoice(ctx, "inv1"); err != nil || inv.Status != "Settled" {
		t.Fatalf("get: %+v %v", inv, err)
	}
	if name, err := c.StoreName(ctx); err != nil || name != "My Store" {
		t.Fatalf("store: %q %v", name, err)
	}
	if _, err := c.CreateWebhook(ctx, "http://x", "s"); err == nil || !strings.Contains(err.Error(), "url The url must be https") {
		t.Fatalf("field error: %v", err)
	}
	bad := &btcpay{base: srv.URL, store: "st1", key: "WRONG", hc: srv.Client()}
	if _, err := bad.StoreName(ctx); err == nil || !strings.Contains(err.Error(), "Authentication is required") {
		t.Fatalf("auth error: %v", err)
	}
	if err := c.DeleteWebhook(ctx, "gone"); err != nil {
		t.Fatalf("delete of a missing webhook: %v", err)
	}
}

func TestPaidCents(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/stores/st1/invoices/inv1/payment-methods" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// 0.0002 BTC at 50000 = 10.00, plus 0.5 LTC at 25.01 = 12.505 → 22.50
		_, _ = w.Write([]byte(`[{"rate":"50000","paymentMethodPaid":"0.0002"},{"rate":"25.01","paymentMethodPaid":"0.5"},{"rate":"1","paymentMethodPaid":"x"}]`))
	}))
	defer srv.Close()
	c := &btcpay{base: srv.URL, store: "st1", key: "KEY", hc: srv.Client()}
	got, err := c.PaidCents(context.Background(), "inv1")
	if err != nil || got != 2250 {
		t.Fatalf("PaidCents = %d, %v; want 2250", got, err)
	}
}

func TestServerURL(t *testing.T) {
	for raw, want := range map[string]string{"": "", " https://pay.example.com/ ": "https://pay.example.com", "http://pay.example.com/btc": "http://pay.example.com/btc"} {
		if got, err := serverURL(raw, true); err != nil || got != want {
			t.Errorf("serverURL(%q) = %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"ftp://pay.example.com", "https://pay.example.com/x?", "https://pay.example.com/x?a=1", "https://pay.example.com/#",
		"https://u:p@pay.example.com", "https://", "pay.example.com"} {
		if _, err := serverURL(raw, false); err == nil {
			t.Errorf("serverURL(%q) accepted", raw)
		}
	}
	// A reseller's store must be public; the operator's may run next to the panel.
	for _, raw := range []string{"http://127.0.0.1:23000", "http://localhost", "http://10.0.0.5", "http://169.254.169.254", "http://btcpay.internal"} {
		if _, err := serverURL(raw, true); err == nil {
			t.Errorf("seller serverURL(%q) accepted", raw)
		}
	}
	if _, err := serverURL("http://btcpayserver:49392", false); err != nil {
		t.Errorf("operator URL refused: %v", err)
	}
}

func TestWebLink(t *testing.T) {
	for raw, want := range map[string]bool{"https://pay/i/inv1": true, "HTTP://pay/i": true, "javascript:alert(1)": false, "data:text/html,x": false, "//pay/i": false, "": false} {
		if webLink(raw) != want {
			t.Errorf("webLink(%q) = %v", raw, !want)
		}
	}
}
