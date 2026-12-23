package httpx

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// TestV1ErrorCodes: under /api/v1/ errors carry the stable code, elsewhere
// the panel's message key as before.
func TestV1ErrorCodes(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path, key string
		status    int
		want      string
	}{
		{"/api/v1/lines", "error.insufficient_credits", 409, CodeInsufficientCredits},
		{"/api/v1/lines/3", "error.api_key_scope", 403, CodeScopeMissing},
		{"/api/v1/lines", "error.external_ref_taken", 409, CodeExternalRefTaken},
		{"/api/v1/lines", "error.username_taken", 409, CodeUsernameTaken},
		{"/api/v1/lines/3", "error.reseller_line_fields", 403, CodeForbidden}, // not listed: by status
		{"/api/v1/lines/3", "error.whatever", 404, CodeNotFound},
		{"/api/v1/ping", "error.unknown_thing", 400, CodeBadRequest},
		{"/api/admin/lines", "error.insufficient_credits", 409, "error.insufficient_credits"},
		{"/api/v1", "error.not_found", 404, "error.not_found"}, // not under /api/v1/
	} {
		w := httptest.NewRecorder()
		Error(w, httptest.NewRequest("GET", c.path, nil), b, c.status, c.key)
		var body errorBody
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if w.Code != c.status || body.Error.Code != c.want || body.Error.Message == "" {
			t.Errorf("%s %s: %d %+v, want %d %s", c.path, c.key, w.Code, body.Error, c.status, c.want)
		}
	}
}
