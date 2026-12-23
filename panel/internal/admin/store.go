package admin

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/hqlink"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// The IPTV OS store (Settings › IPTV OS store; the owner only; K-229 / plan 22
// WP4). The page reads the link and its entitlement from the panel itself; only
// a linked panel asks IPTV OS for the store (internal/hqlink/store.go). A panel
// that is not linked makes no request here (K-03, K-117). Buying is on the site
// (K-112): nothing here takes a payment.
//
//	GET  /api/admin/store                            the link, what runs here, and (linked) the store
//	POST /api/admin/store/modules/{id}/trial         starts the module's free trial on this panel
//	POST /api/admin/store/subscriptions/{id}/move    places a module that runs on no panel here
//
// "Refresh" is POST /api/admin/hq-link/report (the report and a new entitlement).
func (h *Handler) registerStore(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/store", h.guard.Protect("owner", h.storeView))
	mux.HandleFunc("POST /api/admin/store/modules/{id}/trial", h.guard.Protect("owner", h.storeTrial))
	mux.HandleFunc("POST /api/admin/store/subscriptions/{id}/move", h.guard.Protect("owner", h.storeMove))
}

// storePage is what the store page shows.
type storePage struct {
	Link      hqlink.Status     `json:"link"`      // the link and the entitlement (what runs here)
	Catalogue *hqlink.Catalogue `json:"catalogue"` // nil: not linked, or IPTV OS not reached and nothing kept
	Stale     bool              `json:"stale"`     // the catalogue is the last one kept: IPTV OS did not answer now
	Error     string            `json:"error,omitempty"`
}

// storeErrCode: the code the page shows for a store request that failed.
func storeErrCode(err error) string {
	var se *hqlink.StoreError
	switch {
	case errors.As(err, &se):
		return se.Code
	case errors.Is(err, hqlink.ErrNotLinked):
		return "not_linked"
	case errors.Is(err, hqlink.ErrUnreachable):
		return "hq_unreachable"
	}
	return "failed"
}

// storeState: the page; it asks IPTV OS only when the panel is linked.
func (h *Handler) storeState(ctx context.Context) storePage {
	p := storePage{Link: h.hqLink.Status()}
	if !p.Link.Linked || h.hqLink.ConfigError() != nil {
		return p
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	c, err := h.hqLink.Catalogue(ctx)
	if err != nil {
		p.Error = storeErrCode(err)
		if errors.Is(err, hqlink.ErrNotLinked) { // unlinked on the site meanwhile: the panel forgot the link
			p.Link = h.hqLink.Status()
			p.Error = "unlinked_remote"
			return p
		}
		if c = h.hqLink.LastCatalogue(); c != nil {
			p.Stale = true
		}
	}
	p.Catalogue = c
	return p
}

func (h *Handler) storeView(w http.ResponseWriter, r *http.Request) {
	if h.hqLinkOK(w, r) {
		httpx.JSON(w, http.StatusOK, h.storeState(r.Context()))
	}
}

// storeFailed answers a store action IPTV OS refused or did not answer. Never
// 401: that would sign the owner out of the panel.
func (h *Handler) storeFailed(w http.ResponseWriter, r *http.Request, err error) {
	status, code := http.StatusBadGateway, storeErrCode(err)
	var se *hqlink.StoreError
	switch {
	case errors.As(err, &se) && se.Status >= 400 && se.Status < 500 && se.Status != http.StatusUnauthorized:
		status = se.Status
	case errors.Is(err, hqlink.ErrNotLinked):
		status = http.StatusConflict
	}
	if code != "hq_unreachable" {
		h.log.Warn("log.hq_store_failed", "error", err.Error())
	}
	httpx.JSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": h.b.T(i18n.LangFrom(r.Context()), "error.hq_store_failed")}})
}

// storeAction runs a trial or a move, then fetches the new entitlement so the
// page shows the module running at once, and answers with the page.
func (h *Handler) storeAction(w http.ResponseWriter, r *http.Request, do func(context.Context, int64) error) {
	if !h.hqLinkOK(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := do(ctx, id); err != nil {
		h.storeFailed(w, r, err)
		return
	}
	if err := h.hqLink.RefreshEntitlement(ctx); err != nil && !errors.Is(err, hqlink.ErrNoKey) && !errors.Is(err, hqlink.ErrNotLinked) {
		h.log.Warn("log.hq_link_failed", "error", err.Error()) // shown on the page (link.entitlement.last_error)
	}
	httpx.JSON(w, http.StatusOK, h.storeState(r.Context()))
}

func (h *Handler) storeTrial(w http.ResponseWriter, r *http.Request) {
	h.storeAction(w, r, func(ctx context.Context, id int64) error { return h.hqLink.StartTrial(ctx, int(id)) })
}

func (h *Handler) storeMove(w http.ResponseWriter, r *http.Request) {
	h.storeAction(w, r, h.hqLink.MoveHere)
}
