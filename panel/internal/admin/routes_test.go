package admin

import (
	"net/http"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
)

// Registering every admin route must not panic (conflicting patterns).
func TestRoutesRegister(t *testing.T) {
	mux := http.NewServeMux()
	(&Handler{guard: &adminauth.Service{}}).Register(mux)
}
