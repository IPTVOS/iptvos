package admin

import (
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/restream"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Restream suspects (team):
//
//	GET  /api/admin/restream[?all=1]          lines that look like a restream (all = with the ignored ones)
//	POST /api/admin/restream/run              score now (database and Redis only)
//	POST /api/admin/restream/{id}/ignore      {ignored} mark a line as fine (or not)
func (h *Handler) registerRestream(mux *http.ServeMux) {
	admin := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", f) }
	mux.HandleFunc("GET /api/admin/restream", h.protect(h.listRestream)) // every role reads the list
	mux.HandleFunc("POST /api/admin/restream/run", admin(h.runRestream))
	mux.HandleFunc("POST /api/admin/restream/{id}/ignore", admin(h.ignoreRestream))
}

// SetRestream enables the restream detection.
func (h *Handler) SetRestream(r *restream.Service) { h.restream = r }

func (h *Handler) listRestream(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.RestreamSuspects(r.Context(), r.URL.Query().Get("all") == "1")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) runRestream(w http.ResponseWriter, r *http.Request) {
	if h.restream == nil {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	if err := h.restream.Evaluate(r.Context()); err != nil {
		h.fail(w, r, err)
		return
	}
	h.listRestream(w, r)
}

func (h *Handler) ignoreRestream(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in struct {
		Ignored bool `json:"ignored"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if err := h.st.SetRestreamIgnored(r.Context(), id, in.Ignored); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
