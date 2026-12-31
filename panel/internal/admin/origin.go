package admin

import (
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/origin"
)

// Origin protection (Settings › Security › Origin protection):
//
//	GET  /api/admin/origin            Cloudflare networks, this request
//	GET  /api/admin/origin/leaks      leak check
func (h *Handler) registerOrigin(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/origin", h.guard.Protect("admin", h.getOrigin))
	mux.HandleFunc("GET /api/admin/origin/leaks", h.guard.Protect("admin", h.originLeaks))
}

// SetOrigin plugs in the origin protection.
func (h *Handler) SetOrigin(o *origin.Service) { h.origin = o }

func (h *Handler) getOrigin(w http.ResponseWriter, r *http.Request) {
	ranges, updated := h.origin.Ranges()
	var upd any
	if !updated.IsZero() {
		upd = updated
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"cf_ranges": len(ranges), "cf_updated": upd,
		"via_cloudflare": httpx.ViaEdge(r), "cf_unused": !h.set.Get().CFMode && h.origin.IsCloudflare(httpx.ClientIP(r)), "your_ip": httpx.ClientIP(r),
	})
}

func (h *Handler) originLeaks(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]any{"findings": h.origin.Leaks(r.Context()), "main_ips": h.origin.MainIPs(r.Context())})
}
