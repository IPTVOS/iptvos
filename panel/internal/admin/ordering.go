package admin

import (
	"net/http"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// Order of bouquets, categories and channels – and channel numbers – as the apps show them:
//
//	POST /api/admin/bouquets/reorder              {ids, reset_lines}  global bouquet order (reset_lines: drop the lines' own orders)
//	GET  /api/admin/categories/{id}/channels      channels of a category in their order, first channel number
//	PUT  /api/admin/categories/{id}/channels      {ids, number_start}
//	GET  /api/admin/lines/{id}/bouquet-order      the line's bouquets in its order (own: ordered by the line)
//	PUT  /api/admin/lines/{id}/bouquet-order      {ids} ([] = back to the global order)
func (h *Handler) registerOrdering(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/bouquets/reorder", h.protect(h.reorderBouquets))
	mux.HandleFunc("GET /api/admin/categories/{id}/channels", h.protect(h.categoryChannels))
	mux.HandleFunc("PUT /api/admin/categories/{id}/channels", h.protect(h.reorderCategoryChannels))
	mux.HandleFunc("GET /api/admin/lines/{id}/bouquet-order", h.guard.ProtectAny(h.lineBouquetOrder))
	mux.HandleFunc("PUT /api/admin/lines/{id}/bouquet-order", h.guard.ProtectAny(h.setLineBouquetOrder))
}

func (h *Handler) reorderBouquets(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs        []int `json:"ids"`
		ResetLines bool  `json:"reset_lines"`
	}
	if err := decode(w, r, &in); err != nil || len(in.IDs) == 0 {
		h.badRequest(w, r, "ids is required")
		return
	}
	if err := h.st.ReorderBouquets(r.Context(), in.IDs, in.ResetLines); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) categoryChannels(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		h.badRequest(w, r, "invalid id")
		return
	}
	list, err := h.st.CategoryChannels(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var start *int
	if cats, err := h.st.ListCategories(r.Context()); err == nil {
		for _, c := range cats {
			if c.ID == id {
				start = c.NumberStart
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"channels": list, "number_start": start})
}

func (h *Handler) reorderCategoryChannels(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		h.badRequest(w, r, "invalid id")
		return
	}
	var in struct {
		IDs         []int64 `json:"ids"`
		NumberStart *int    `json:"number_start"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.NumberStart != nil && (*in.NumberStart < 1 || *in.NumberStart > 999999) {
		h.badRequest(w, r, "number_start must be between 1 and 999999")
		return
	}
	if err := h.st.ReorderCategoryChannels(r.Context(), id, in.IDs, in.NumberStart); err != nil {
		h.fail(w, r, err)
		return
	}
	h.categoryChannels(w, r)
}

type orderedBouquet struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

func (h *Handler) lineBouquetOrder(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	ids, err := h.st.LineOwnBouquetOrder(r.Context(), u.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	own, _ := h.st.LineHasOwnOrder(r.Context(), u.ID)
	names := map[int]string{}
	if all, err := h.st.ListBouquets(r.Context()); err == nil {
		for _, b := range all {
			names[b.ID] = b.Name
		}
	}
	out := make([]orderedBouquet, 0, len(ids))
	for _, id := range ids {
		out = append(out, orderedBouquet{ID: id, Name: names[id]})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"own": own, "bouquets": out})
}

func (h *Handler) setLineBouquetOrder(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	var in struct {
		IDs []int `json:"ids"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if err := h.st.SetLineBouquetOrder(r.Context(), u.ID, in.IDs); err != nil {
		h.fail(w, r, err)
		return
	}
	_ = h.c.InvalidateUser(r.Context(), u)
	h.lineBouquetOrder(w, r)
}
