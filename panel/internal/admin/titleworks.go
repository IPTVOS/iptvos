package admin

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// One film or series in several languages: the titles of one film are
// versions of a work (store/titleworks.go). No title is changed by any of
// this; only what it is grouped with.
//
//	GET    /api/admin/titles/{id}/work          the title's work with every version → store.TitleWork
//	POST   /api/admin/titles/{id}/work          {same_as}: the title is a version of that title's film (Same title as…)
//	DELETE /api/admin/titles/{id}/work          the title is a film of its own (Separate)
//	PUT    /api/admin/titles/{id}/work/primary  the title is its work's primary version
//
// One title per film (Tools):
//
//	GET  /api/admin/tools/works              {preview, batches}: what a run would do, and the runs so far
//	POST /api/admin/tools/works              start a run → {batch}; the titles are grouped in the background
//	POST /api/admin/tools/works/{id}/undo    take a finished run back
func (h *Handler) registerTitleWorks(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/titles/{id}/work", h.protect(h.titleWork))
	mux.HandleFunc("POST /api/admin/titles/{id}/work", h.protect(h.joinWork))
	mux.HandleFunc("DELETE /api/admin/titles/{id}/work", h.protect(h.separateTitle))
	mux.HandleFunc("PUT /api/admin/titles/{id}/work/primary", h.protect(h.setWorkPrimary))
	p := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", next) }
	mux.HandleFunc("GET /api/admin/tools/works", p(h.worksTool))
	mux.HandleFunc("POST /api/admin/tools/works", p(h.startWorks))
	mux.HandleFunc("POST /api/admin/tools/works/{id}/undo", p(h.undoWorks))
}

func (h *Handler) titleWork(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	tw, err := h.st.TitleWork(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, tw)
}

// workChanged answers a change of a title's work with the work as it is now.
func (h *Handler) workChanged(w http.ResponseWriter, r *http.Request, id int64, err error, logKey string, args ...string) {
	switch {
	case errors.Is(err, store.ErrLibraryKind):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.title_work_kind")
		return
	case errors.Is(err, store.ErrInvalid):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.title_work_none")
		return
	case err != nil:
		h.fail(w, r, err)
		return
	}
	h.vod.Invalidate()
	h.log.Info(logKey, append([]string{"item", strconv.FormatInt(id, 10), "by", h.guard.PrincipalName(r)}, args...)...)
	h.titleWork(w, r)
}

func (h *Handler) joinWork(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in struct {
		SameAs int64 `json:"same_as"`
	}
	if err := decode(w, r, &in); err != nil || in.SameAs <= 0 || in.SameAs == id {
		h.badRequest(w, r, "same_as must be another title")
		return
	}
	h.workChanged(w, r, id, h.st.JoinWork(r.Context(), id, in.SameAs), "log.title_work_joined", "other", strconv.FormatInt(in.SameAs, 10))
}

func (h *Handler) separateTitle(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	h.workChanged(w, r, id, h.st.SeparateTitle(r.Context(), id), "log.title_work_separated")
}

func (h *Handler) setWorkPrimary(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	h.workChanged(w, r, id, h.st.SetWorkPrimary(r.Context(), id), "log.title_work_primary")
}

func (h *Handler) worksTool(w http.ResponseWriter, r *http.Request) {
	p, err := h.st.WorkPreview(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	b, err := h.st.WorkBatches(r.Context(), 10)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"preview": p, "batches": b})
}

func (h *Handler) startWorks(w http.ResponseWriter, r *http.Request) {
	id, err := h.vod.StartWorks(r.Context(), h.guard.PrincipalName(r))
	if errors.Is(err, store.ErrConflict) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.title_works_busy")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("log.title_works_started", "batch", strconv.FormatInt(id, 10), "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusAccepted, map[string]any{"batch": id})
}

func (h *Handler) undoWorks(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	err := h.vod.UndoWorks(r.Context(), id)
	if errors.Is(err, store.ErrConflict) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.title_works_busy")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("log.title_works_undone", "batch", strconv.FormatInt(id, 10), "by", h.guard.PrincipalName(r))
	w.WriteHeader(http.StatusAccepted)
}
