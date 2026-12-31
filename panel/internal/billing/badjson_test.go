package billing

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/config"
)

// TestBillingBadJSON: a request that is no JSON gets an error, not an empty 200.
func TestBillingBadJSON(t *testing.T) {
	s, _ := dbService(t)
	guard, err := adminauth.New(&config.Config{AdminToken: "test-token", AdminTokenFrom: "any", SecretKey: strings.Repeat("k", 32)}, s.st, nil, s.b, s.log, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.registerRewards(mux, guard)
	s.registerShopOptions(mux, guard)
	for _, to := range []string{"PUT /api/admin/billing/rewards", "POST /api/admin/customers/1/rewards", "PUT /api/admin/billing/shop-options"} {
		method, path, _ := strings.Cut(to, " ")
		r := httptest.NewRequest(method, path, strings.NewReader("{"))
		r.Header.Set("Authorization", "Bearer test-token")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "error") {
			t.Errorf("%s: %d %q", to, w.Code, w.Body)
		}
	}
}
