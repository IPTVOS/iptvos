package admin

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// GET    /api/admin/categories            list (with stream counts)
// POST   /api/admin/categories            {name, category_type, sort_order?}
// PATCH  /api/admin/categories/{id}       {name?, sort_order?}
// DELETE /api/admin/categories/{id}       streams become uncategorized
// POST   /api/admin/categories/reorder    {ids: [...]} → sort_order = position
// GET    /api/admin/bouquets              list (with stream / user counts)
// GET    /api/admin/bouquets/{id}         includes stream_ids
// POST   /api/admin/bouquets              {name, stream_ids}
// PATCH  /api/admin/bouquets/{id}         {name?, stream_ids?}
// DELETE /api/admin/bouquets/{id}
func (h *Handler) registerCatalog(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/categories", h.protect(h.listCategories))
	mux.HandleFunc("POST /api/admin/categories", h.protect(h.createCategory))
	mux.HandleFunc("POST /api/admin/categories/reorder", h.protect(h.reorderCategories))
	mux.HandleFunc("PATCH /api/admin/categories/{id}", h.protect(h.updateCategory))
	mux.HandleFunc("DELETE /api/admin/categories/{id}", h.protect(h.deleteCategory))
	mux.HandleFunc("GET /api/admin/bouquets", h.protect(h.listBouquets))
	mux.HandleFunc("GET /api/admin/bouquets/{id}", h.protect(h.getBouquet))
	mux.HandleFunc("POST /api/admin/bouquets", h.protect(h.createBouquet))
	mux.HandleFunc("PATCH /api/admin/bouquets/{id}", h.protect(h.updateBouquet))
	mux.HandleFunc("DELETE /api/admin/bouquets/{id}", h.protect(h.deleteBouquet))
	mux.HandleFunc("POST /api/admin/import/upload", h.protect(h.importUpload))
	mux.HandleFunc("POST /api/admin/import/preview", h.protect(h.importPreview))
	mux.HandleFunc("POST /api/admin/import", h.protect(h.importRun))
	mux.HandleFunc("POST /api/admin/import/jobs/preview", h.protect(h.importJob(h.importPreview)))
	mux.HandleFunc("POST /api/admin/import/jobs/run", h.protect(h.importJob(h.importRun)))
	mux.HandleFunc("GET /api/admin/import/jobs/{id}", h.protect(h.importJobStatus))
}

func intID(r *http.Request) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	return id, err == nil && id > 0
}

// cleanName trims a name and refuses control characters (a channel name is
// printed into every subscriber's playlist: a line break would add entries).
func cleanName(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if strings.IndexFunc(s, func(c rune) bool { return c < 0x20 || c == 0x7f || c == 0x2028 || c == 0x2029 || c == 0x85 }) >= 0 {
		return s, false
	}
	return s, s != "" && utf8.RuneCountInString(s) <= 100
}

// ---- categories ----------------------------------------------------------------

func (h *Handler) listCategories(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListCategories(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// automatic categories: the titles their rule places now (from the cached catalogs)
	if h.vod != nil {
		now := time.Now()
		for i := range list {
			a := list[i].Auto
			if a == nil {
				continue
			}
			lib, err := h.vod.Library(r.Context(), a.Library)
			if err != nil {
				continue
			}
			items := lib.Items()
			n := 0
			for j := range items {
				if a.Match(&items[j], now) {
					n++
				}
			}
			list[i].ItemCount += n
		}
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) createCategory(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name      string `json:"name"`
		Type      string `json:"category_type"`
		SortOrder *int   `json:"sort_order"`
		IsAdult   bool   `json:"is_adult"`
		// "" = the language tag in the name ("DE | Movies"), else the panel's default
		Language string `json:"content_language"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	name, ok := cleanName(in.Name)
	if !ok {
		h.badRequest(w, r, "name is required (max 100 characters)")
		return
	}
	if in.Type == "" {
		in.Type = "live"
	}
	if in.Type != "live" && in.Type != "vod" && in.Type != "series" {
		h.badRequest(w, r, "category_type must be live, vod or series")
		return
	}
	if !vodparse.ValidLanguage(in.Language) {
		h.badRequest(w, r, "unknown content_language")
		return
	}
	if in.Language == "" {
		in.Language = h.contentLanguage(name)
	}
	c, err := h.st.CreateCategory(r.Context(), name, in.Type, in.SortOrder, in.IsAdult, in.Language)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, c)
}

func (h *Handler) updateCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	var in struct {
		Name      *string `json:"name"`
		SortOrder *int    `json:"sort_order"`
		IsAdult   *bool   `json:"is_adult"`
		Language  *string `json:"content_language"`
		// Live categories: how their channels' guide is shown (store.Category).
		EPGLanguage *string `json:"epg_language"`
		EPGFill     *int    `json:"epg_fill"`
		EPGFillText *string `json:"epg_fill_text"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if msg := h.guideLook(in.EPGLanguage, in.EPGFill, in.EPGFillText); msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	if in.Name != nil {
		n, ok := cleanName(*in.Name)
		if !ok {
			h.badRequest(w, r, "name is required (max 100 characters)")
			return
		}
		in.Name = &n
	}
	if in.Language != nil && !vodparse.ValidLanguage(*in.Language) {
		h.badRequest(w, r, "unknown content_language")
		return
	}
	c, requeued, err := h.st.UpdateCategory(r.Context(), id, in.Name, in.SortOrder, in.IsAdult, in.Language)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if in.EPGLanguage != nil || in.EPGFill != nil || in.EPGFillText != nil {
		if err := h.st.SetCategoryGuide(r.Context(), id, in.EPGLanguage, in.EPGFill, in.EPGFillText); err != nil {
			h.fail(w, r, err)
			return
		}
		c.EPGLanguage, c.EPGFill, c.EPGFillText = "", 0, "" // as stored:
		if list, err := h.st.ListCategories(r.Context()); err == nil {
			for _, o := range list {
				if o.ID == id {
					c.EPGLanguage, c.EPGFill, c.EPGFillText = o.EPGLanguage, o.EPGFill, o.EPGFillText
				}
			}
		}
	}
	if requeued > 0 && h.vod != nil {
		h.vod.Wake() // its titles' metadata again, in the new language
	}
	if in.IsAdult != nil {
		h.c.FlushAccessCache(r.Context()) // adult flag decides visibility for hide-mode lines
	}
	httpx.JSON(w, http.StatusOK, c)
}

// guideLook checks how a guide is to be shown ("" = fine): a language of two
// letters or none (one the panel does not keep, or no longer, changes
// nothing); the placeholder has blocks of up to 6 hours and a short text.
func (h *Handler) guideLook(lang *string, fill *int, text *string) string {
	switch {
	case lang != nil && *lang != "" && (len(*lang) != 2 || vodparse.ShortLanguage(*lang) != *lang):
		return "epg_language must be empty or a language of two letters"
	case fill != nil && (*fill < 0 || *fill > 6):
		return "epg_fill must be 0-6 hours"
	case text != nil && (utf8.RuneCountInString(*text) > 100 || strings.ContainsAny(*text, "\r\n")):
		return "epg_fill_text: one line of at most 100 characters"
	}
	return ""
}

func (h *Handler) deleteCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	if cats, err := h.st.ListCategories(r.Context()); err == nil {
		for _, c := range cats {
			if c.ID == id && c.Auto != nil { // the sync would make it again: switched off in its library instead
				httpx.Error(w, r, h.b, http.StatusConflict, "error.category_auto")
				return
			}
		}
	}
	if err := h.st.DeleteCategory(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	h.c.FlushAccessCache(r.Context()) // the category drops out of its bouquets (CASCADE)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) reorderCategories(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []int `json:"ids"`
	}
	if err := decode(w, r, &in); err != nil || len(in.IDs) == 0 {
		h.badRequest(w, r, "ids is required")
		return
	}
	if err := h.st.ReorderCategories(r.Context(), in.IDs); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- bouquets --------------------------------------------------------------------

func (h *Handler) listBouquets(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListBouquets(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	bqs := make([]*store.Bouquet, len(list))
	for i := range list {
		bqs[i] = &list[i]
	}
	h.countAutoTitles(r.Context(), bqs...)
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) getBouquet(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	b, err := h.st.GetBouquet(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.countAutoTitles(r.Context(), b)
	httpx.JSON(w, http.StatusOK, b)
}

type bouquetInput struct {
	Name        *string  `json:"name"`
	StreamIDs   *[]int64 `json:"stream_ids"`
	CategoryIDs *[]int   `json:"category_ids"` // whole categories (all their streams)
	LibraryIDs  *[]int   `json:"library_ids"`  // whole libraries (all their movies / series)
	// a new bouquet only: every package gets it, and so do the lines on those packages (packages are made of bouquets; one made later is in none otherwise)
	AllPackages bool `json:"all_packages"`
	// the content language of its films and series ("" = none): a line with it prefers that version of a film
	VODLanguage *string `json:"vod_language"`
}

func (h *Handler) saveBouquet(w http.ResponseWriter, r *http.Request, id int) {
	var in bouquetInput
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.Name != nil {
		n, ok := cleanName(*in.Name)
		if !ok {
			h.badRequest(w, r, "name is required (max 100 characters)")
			return
		}
		in.Name = &n
	} else if id == 0 {
		h.badRequest(w, r, "name is required")
		return
	}
	var ids []int64
	if in.StreamIDs != nil {
		ids = *in.StreamIDs
		if ids == nil {
			ids = []int64{}
		}
	}
	var cids []int
	if in.CategoryIDs != nil {
		cids = *in.CategoryIDs
		if cids == nil {
			cids = []int{}
		}
	}
	var lids []int
	if in.LibraryIDs != nil {
		lids = *in.LibraryIDs
		if lids == nil {
			lids = []int{}
		}
	}
	if in.VODLanguage != nil && !vodparse.ValidLanguage(*in.VODLanguage) {
		h.badRequest(w, r, "vod_language must be empty or a content language")
		return
	}
	b, err := h.st.SaveBouquet(r.Context(), id, in.Name, ids, cids, lids)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if in.VODLanguage != nil && *in.VODLanguage != b.VODLanguage {
		if err := h.st.SetBouquetVODLanguage(r.Context(), b.ID, *in.VODLanguage); err != nil {
			h.fail(w, r, err)
			return
		}
		b.VODLanguage = *in.VODLanguage
	}
	if id == 0 && in.AllPackages {
		if _, err := h.st.AddBouquetToAllPackages(r.Context(), b.ID); err != nil {
			h.fail(w, r, err) // the bouquet is there; the packages are edited on their page
			return
		}
	}
	h.c.FlushAccessCache(r.Context()) // entitlements changed
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, b)
}

func (h *Handler) createBouquet(w http.ResponseWriter, r *http.Request) { h.saveBouquet(w, r, 0) }

func (h *Handler) updateBouquet(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	h.saveBouquet(w, r, id)
}

func (h *Handler) deleteBouquet(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	if err := h.st.DeleteBouquet(r.Context(), id); err != nil {
		var inUse *store.BouquetInUseError
		if errors.As(err, &inUse) {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.bouquet_in_use",
				"lines", strconv.Itoa(inUse.Lines), "packages", strconv.Itoa(inUse.Packages))
			return
		}
		h.fail(w, r, err)
		return
	}
	h.c.FlushAccessCache(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

// contentLanguage is the content language a new movie / series category gets
// (#516): the language tag at the start of its name ("DE | Movies" → de-DE),
// else Settings › Default content language ("" = the library's language).
func (h *Handler) contentLanguage(name string) string {
	if l := vodparse.GroupLanguage(name); l != "" {
		return l
	}
	return h.defaultContentLanguage()
}

// defaultContentLanguage: Settings › Default content language ("" = the library's).
func (h *Handler) defaultContentLanguage() string {
	if h.set == nil {
		return ""
	}
	return h.set.Get().DefaultContentLanguage
}
