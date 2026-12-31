package adminauth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestAuditSkipsChecks: a request that only checks input is not a change.
func TestAuditSkipsChecks(t *testing.T) {
	for pattern, skip := range map[string]bool{
		"POST /api/admin/playout/check":  true, // sent with every edit of a custom channel's list
		"POST /api/admin/playout":        false,
		"POST /api/admin/streams":        false,
		"POST /api/admin/import/preview": true,
	} {
		var got string
		mux := http.NewServeMux()
		mux.HandleFunc(pattern, func(_ http.ResponseWriter, r *http.Request) {
			resource, verb, _ := actionOf(r)
			got = resource + "." + verb
		})
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", pattern[len("POST "):], nil))
		if got == "" || auditSkip[got] != skip {
			t.Errorf("%s: %s, skipped %v, want %v", pattern, got, auditSkip[got], skip)
		}
	}
}
