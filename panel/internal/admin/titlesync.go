package admin

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/titlesync"
)

// Title sync (channel names follow the provider):
//
//	POST /api/admin/providers/{id}/title-sync                    sync now (one playlist download)
//	GET  /api/admin/streams/{id}/name-history                    the channel's name changes
//	POST /api/admin/streams/{id}/name-history/{change}/restore   name before the change, title sync off
func (h *Handler) registerTitleSync(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/providers/{id}/title-sync", h.protect(h.titleSyncNow))
	mux.HandleFunc("GET /api/admin/streams/{id}/name-history", h.protect(h.nameHistory))
	mux.HandleFunc("POST /api/admin/streams/{id}/name-history/{change}/restore", h.protect(h.restoreName))
}

// SetTitleSync enables title sync.
func (h *Handler) SetTitleSync(t *titlesync.Service) { h.titleSync = t }

func (h *Handler) titleSyncNow(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || h.titleSync == nil {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	res, err := h.titleSync.Sync(r.Context(), id)
	if errors.Is(err, titlesync.ErrProviderOff) {
		h.badRequest(w, r, "the provider is disabled")
		return
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			h.fail(w, r, err)
			return
		}
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.provider_fetch", "detail", err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

func (h *Handler) nameHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	list, err := h.st.NameHistory(r.Context(), id, 50)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) restoreName(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	change, err := strconv.ParseInt(r.PathValue("change"), 10, 64)
	if !ok || err != nil {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	s, err := h.st.RestoreName(r.Context(), id, change)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, s)
}
