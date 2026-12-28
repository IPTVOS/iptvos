package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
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
	for _, c := range []struct {
		name, pay11 string
		up          bool
	}{
		{"no payment server", "", true},
		{"answers", server("/healthz", 200), true},
		{"down", server("/healthz", 502), false},
	} {
		if got := paymentsUp(context.Background(), c.pay11); got != c.up {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
