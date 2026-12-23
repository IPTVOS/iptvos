package admin

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/hqlink"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// The IPTV OS account link (Settings › IPTV OS account; the owner only).
// Nothing here calls IPTV OS unless the owner presses a button: GET reads the
// panel's own state (internal/hqlink).
//
//	GET    /api/admin/hq-link          the link, an open code, what a linked panel sends
//	POST   /api/admin/hq-link/start    asks IPTV OS for a code (the panel then waits for the approval)
//	POST   /api/admin/hq-link/cancel   drops the open code
//	POST   /api/admin/hq-link/report   sends the report now and fetches the module entitlement (a linked panel)
//	DELETE /api/admin/hq-link          unlinks (IPTV OS revokes the panel's token)
func (h *Handler) registerHQLink(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/hq-link", h.guard.Protect("owner", h.hqLinkStatus))
	mux.HandleFunc("POST /api/admin/hq-link/start", h.guard.Protect("owner", h.hqLinkStart))
	mux.HandleFunc("POST /api/admin/hq-link/cancel", h.guard.Protect("owner", h.hqLinkCancel))
	mux.HandleFunc("POST /api/admin/hq-link/report", h.guard.Protect("owner", h.hqLinkReport))
	mux.HandleFunc("DELETE /api/admin/hq-link", h.guard.Protect("owner", h.hqLinkUnlink))
}

// SetHQLink gives the handler the account link.
func (h *Handler) SetHQLink(l *hqlink.Service) { h.hqLink = l }

func (h *Handler) hqLinkOK(w http.ResponseWriter, r *http.Request) bool {
	if h.hqLink == nil {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return false
	}
	return true
}

func (h *Handler) hqLinkStatus(w http.ResponseWriter, r *http.Request) {
	if h.hqLinkOK(w, r) {
		httpx.JSON(w, http.StatusOK, h.hqLink.Status())
	}
}

// hqLinkFailed: a call to IPTV OS that did not work – the page reads why from the status (last_error).
func (h *Handler) hqLinkFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.log.Warn("log.hq_link_failed", "error", err.Error())
	httpx.JSON(w, http.StatusBadGateway, map[string]any{"error": map[string]string{"code": "hq_link_failed", "message": h.b.T(i18n.LangFrom(r.Context()), "error.hq_link_failed")}})
}

func (h *Handler) hqLinkStart(w http.ResponseWriter, r *http.Request) {
	if !h.hqLinkOK(w, r) {
		return
	}
	if err := h.hqLink.ConfigError(); err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if _, err := h.hqLink.Start(ctx); err != nil {
		if errors.Is(err, hqlink.ErrLinked) || errors.Is(err, hqlink.ErrSuperseded) {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.conflict")
			return
		}
		h.hqLinkFailed(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, h.hqLink.Status())
}

func (h *Handler) hqLinkCancel(w http.ResponseWriter, r *http.Request) {
	if h.hqLinkOK(w, r) {
		h.hqLink.Cancel()
		httpx.JSON(w, http.StatusOK, h.hqLink.Status())
	}
}

func (h *Handler) hqLinkReport(w http.ResponseWriter, r *http.Request) {
	if !h.hqLinkOK(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := h.hqLink.ReportNow(ctx); err != nil {
		if errors.Is(err, hqlink.ErrNotLinked) {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.conflict")
			return
		}
		h.hqLinkFailed(w, r, err)
		return
	}
	// the modules too (the store's Refresh, WP4); a failure shows in the status (entitlement.last_error)
	if err := h.hqLink.RefreshEntitlement(ctx); err != nil && !errors.Is(err, hqlink.ErrNoKey) && !errors.Is(err, hqlink.ErrNotLinked) {
		h.log.Warn("log.hq_link_failed", "error", err.Error())
	}
	httpx.JSON(w, http.StatusOK, h.hqLink.Status())
}

func (h *Handler) hqLinkUnlink(w http.ResponseWriter, r *http.Request) {
	if !h.hqLinkOK(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	err := h.hqLink.Unlink(ctx)
	// unlinked here in any case; reached = false: the account still lists the panel until it is unlinked there
	httpx.JSON(w, http.StatusOK, map[string]any{"status": h.hqLink.Status(), "reached": err == nil})
}
