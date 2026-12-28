package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestPaymentsUp(t *testing.T) {
	server := func(path string, code int) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != path {
				t.Errorf("asked %s, wanted %s", r.URL.Path, path)
			}
			w.WriteHeader(code)
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	btc, btcDown := server("/api/v1/health", 200), server("/api/v1/health", 503)
	pay, payDown := server("/healthz", 200), server("/healthz", 502)
	for _, c := range []struct {
		name, btcpay string
		paused       bool
		pay11        string
		up           bool
	}{
		{"no payment server", "", false, "", true},
		{"both answer", btc, false, pay, true},
		{"BTCPay down", btcDown, false, pay, false},
		{"paused BTCPay does not count", btcDown, true, pay, true},
		{"11Pay down", btc, false, payDown, false},
		{"only 11Pay", "", false, payDown, false},
	} {
		bc := &store.BillingConfig{ServerURL: c.btcpay, BTCPayPaused: c.paused}
		if got := paymentsUp(context.Background(), bc, c.pay11); got != c.up {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
