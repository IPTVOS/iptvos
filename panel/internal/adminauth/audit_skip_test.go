package adminauth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestAuditSkipsChecks: a request that only checks input is not a change.
func TestAuditSkipsChecks(t *testing.T) {
	for pattern, skip := range map[string]bool{
		"POST /api/admin/playout/check":  true, // sent with every edit of a custom channel's list
		"POST /api/admin/playout":        false,
		"POST /api/admin/streams":        false,
		"POST /api/admin/import/preview": true,
		// typed text filled in for an invented line, with every key stroke
		"POST /api/admin/access-text/{lang}/preview": true,
		"PUT /api/admin/access-text/{lang}":          false,
	} {
		var got string
		mux := http.NewServeMux()
		mux.HandleFunc(pattern, func(_ http.ResponseWriter, r *http.Request) {
			resource, verb, _ := actionOf(r)
			got = resource + "." + verb
		})
		method, path, _ := strings.Cut(strings.ReplaceAll(pattern, "{lang}", "en"), " ")
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, path, nil))
		if got == "" || auditSkip[got] != skip {
			t.Errorf("%s: %s, skipped %v, want %v", pattern, got, auditSkip[got], skip)
		}
	}
}
