package adminauth

import (
	"net/http/httptest"
	"testing"
)

func TestConnectionAuditDoesNotCaptureBodies(t *testing.T) {
	for _, path := range []string{"/api/admin/billing/11pay", "/api/admin/billing/sell/11pay"} {
		if auditBodyAllowed(httptest.NewRequest("POST", path, nil)) {
			t.Fatal("connection body would be recorded")
		}
	}
}
