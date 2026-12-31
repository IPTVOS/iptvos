package adminauth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestAPIKeyBadJSON: a request that is no JSON gets an error, not an empty 200.
func TestAPIKeyBadJSON(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{b: b}
	for name, h := range map[string]http.HandlerFunc{"create": s.createAPIKey, "update": s.updateAPIKey} {
		r := httptest.NewRequest("POST", "/api/auth/keys/1", strings.NewReader(`{"name":`))
		r.SetPathValue("id", "1")
		r = r.WithContext(WithPrincipal(r.Context(), &Principal{Role: "owner", Admin: &store.Admin{ID: 1}}))
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "error.bad_request") {
			t.Errorf("%s: %d %q", name, w.Code, w.Body)
		}
	}
}
