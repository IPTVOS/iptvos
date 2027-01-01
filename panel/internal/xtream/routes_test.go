package xtream

import (
	"net/http"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/web"
)

// Conflicting ServeMux patterns panic at start-up: register the public
// routes of the player API, the pages and payments on one mux.
func TestRoutesRegister(t *testing.T) {
	mux := http.NewServeMux()
	(&Handler{}).Register(mux)
	web.Register(mux)
	(&billing.Service{}).Register(mux, nil)
}
