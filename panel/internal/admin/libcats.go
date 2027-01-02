package admin

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Manual categories of library titles (series → category type 'series',
// movies → 'vod'; a title can be in several, one of them its main one, and
// stays in its automatic ones):
//
//	GET /api/admin/categories/{id}/titles       titles placed in the category
//	PUT /api/admin/categories/{id}/titles       {add: [item ids], remove: [item ids]} (add: also in this one)
//	PUT /api/admin/vod/items/{id}/category      {category_id} in this one alone (0 / null: automatic)
//	PUT /api/admin/vod/items/{id}/categories    {category_ids, main_id} exactly these (main_id 0: the first)
//	GET /api/admin/vod/titles?kind=&q=          titles of every library (picker; max 50)

const maxTitleBatch = 5000

func (h *Handler) registerLibraryCategories(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/categories/{id}/titles", h.protect(h.categoryTitles))
	mux.HandleFunc("PUT /api/admin/categories/{id}/titles", h.protect(h.setCategoryTitles))
	mux.HandleFunc("PUT /api/admin/vod/items/{id}/category", h.protect(h.setItemCategory))
	mux.HandleFunc("PUT /api/admin/vod/items/{id}/categories", h.protect(h.setItemCategories))
	mux.HandleFunc("GET /api/admin/vod/titles", h.protect(h.searchTitles))
	h.registerTitlePlaces(mux)
}

func (h *Handler) categoryTitles(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	list, err := h.st.CategoryTitles(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) setCategoryTitles(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	var in struct {
		Add    []int64 `json:"add"`
		Remove []int64 `json:"remove"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if len(in.Add)+len(in.Remove) > maxTitleBatch {
		h.badRequest(w, r, "too many titles")
		return
	}
	ctx := r.Context()
	var added, removed int64
	var err error
	if len(in.Remove) > 0 {
		if removed, err = h.st.RemoveFromCategory(ctx, id, in.Remove); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	if len(in.Add) > 0 {
		if added, err = h.st.ChangeItemsCategory(ctx, in.Add, id, store.CategoryAdd); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]int64{"added": added, "removed": removed})
}

func (h *Handler) setItemCategory(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		h.badRequest(w, r, "invalid id")
		return
	}
	var in struct {
		CategoryID *int `json:"category_id"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	cat := 0
	if in.CategoryID != nil {
		cat = *in.CategoryID
	}
	if cat < 0 {
		h.badRequest(w, r, "invalid category_id")
		return
	}
	n, err := h.st.SetItemsCategory(r.Context(), []int64{id}, cat)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if n == 0 && cat > 0 { // no such title, or a movie into a series category (or the other way round)
		h.badRequest(w, r, "the category type does not fit this title")
		return
	}
	cur, err := h.st.ItemCategory(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"category_id": cur})
}

const maxTitleCategories = 50

func (h *Handler) setItemCategories(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		h.badRequest(w, r, "invalid id")
		return
	}
	var in struct {
		CategoryIDs []int `json:"category_ids"`
		MainID      int   `json:"main_id"`
		FromIDs     []int `json:"from_ids"` // the categories the caller saw, the main one first; left out: not checked
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if len(in.CategoryIDs) > maxTitleCategories {
		h.badRequest(w, r, "too many categories")
		return
	}
	if err := h.st.SetItemCategories(r.Context(), id, in.FromIDs, in.CategoryIDs, in.MainID); err != nil {
		if errors.Is(err, store.ErrChangedMeanwhile) {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.changed_meanwhile")
			return
		}
		if errors.Is(err, store.ErrInvalid) { // no such title or category, a movie into a series category, a main one that is not among them
			h.badRequest(w, r, "the category type does not fit this title")
			return
		}
		h.fail(w, r, err)
		return
	}
	cats, err := h.st.ItemCategories(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"category_ids": cats})
}

func (h *Handler) searchTitles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	if kind != "movie" && kind != "series" {
		h.badRequest(w, r, "kind must be movie or series")
		return
	}
	list, err := h.st.SearchTitles(r.Context(), kind, strings.TrimSpace(q.Get("q")), 50)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}
