package admin

import (
	"net/http"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/altcha"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// ALTCHA statistics (Settings › Security › Protection):
//
//	GET /api/admin/settings/altcha?days=14   per day: puzzles, hard ones, passed, refused
func (h *Handler) registerAltcha(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/settings/altcha", h.guard.Protect("admin", h.altchaStats))
}

// SetAltcha plugs in the form protection.
func (h *Handler) SetAltcha(a *altcha.Service) { h.altcha = a }

func (h *Handler) altchaStats(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 40 {
		days = 14
	}
	out := []altcha.Day{}
	if h.altcha != nil {
		out = h.altcha.Stats(r.Context(), days)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"days": out, "enabled": h.altcha.Enabled()})
}
