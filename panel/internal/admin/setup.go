package admin

import (
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// The setup checklist of a new panel (the dashboard's card, the owner's and
// the admins'): the steps to the first stream in the order they build on each
// other – categories, bouquets, provider, streams, package, line, a test
// play – ticked off from what the panel has.
//
//	GET /api/admin/setup  {categories, bouquets, providers, channels, packages, lines, played}
//
// played: a line watched something once – the statistics note it within five
// minutes.
func (h *Handler) setupState(w http.ResponseWriter, r *http.Request) {
	c, err := h.st.SetupCounts(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"categories": c.Categories, "bouquets": c.Bouquets, "providers": c.Providers,
		"channels": c.Channels, "packages": c.Packages, "lines": c.Lines, "played": c.Played,
	})
}
