package admin

import (
	"net/http"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
)

// legacyUsageDays is the time the counts of Settings › Playlist & API
// security look back.
const legacyUsageDays = 30

// How often lines asked over the addresses of older panels
// (xtream/legacy.go), so the operator sees whether one is still needed:
//
//	GET /api/admin/settings/legacy-usage   {"days": 30, "uses": {"panel_api": 12, …}}
func (h *Handler) registerLegacyUsage(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/settings/legacy-usage", h.protect(h.legacyUsage))
}

func (h *Handler) legacyUsage(w http.ResponseWriter, r *http.Request) {
	uses := make(map[string]int64, len(settings.LegacyAPIs))
	for _, name := range settings.LegacyAPIs {
		n, err := h.c.Uses(r.Context(), settings.LegacyCounter(name), legacyUsageDays, time.Now())
		if err != nil {
			h.fail(w, r, err)
			return
		}
		uses[name] = n
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"days": legacyUsageDays, "uses": uses})
}
