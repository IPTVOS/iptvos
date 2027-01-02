package admin

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/tmdb"
)

//	GET/POST /api/admin/vod/libraries, PATCH/DELETE …/{id}, POST …/{id}/refresh-metadata
//	GET /api/admin/vod/items?library_id=&q=&filter=&sort=&page=, GET …/{id}, POST …/{id}/refresh {tmdb_id}
//	manual categories of titles: see libcats.go
//	GET/PUT /api/admin/vod/tmdb, GET /api/admin/vod/tmdb/search?q=&kind=&year=

func (h *Handler) registerVOD(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/vod/libraries", h.protect(h.listLibraries))
	mux.HandleFunc("POST /api/admin/vod/libraries", h.protect(h.saveLibrary))
	mux.HandleFunc("PATCH /api/admin/vod/libraries/{id}", h.protect(h.saveLibrary))
	mux.HandleFunc("DELETE /api/admin/vod/libraries/{id}", h.protect(h.deleteLibrary))
	mux.HandleFunc("POST /api/admin/vod/libraries/{id}/refresh-metadata", h.protect(h.refreshLibraryMetadata))
	mux.HandleFunc("POST /api/admin/vod/libraries/{id}/titles", h.protect(h.addRemoteTitles)) // a remote library's movies / series (URLs)
	mux.HandleFunc("DELETE /api/admin/vod/items/{id}", h.protect(h.deleteRemoteTitle))

	mux.HandleFunc("GET /api/admin/vod/items", h.protect(h.listItems))
	mux.HandleFunc("GET /api/admin/vod/items/{id}", h.protect(h.getItem))
	mux.HandleFunc("POST /api/admin/vod/items/{id}/refresh", h.protect(h.refreshItem))
	mux.HandleFunc("GET /api/admin/vod/recent", h.protect(h.recentItems))

	mux.HandleFunc("GET /api/admin/vod/tmdb", h.protect(h.tmdbStatus))
	mux.HandleFunc("PUT /api/admin/vod/tmdb", h.guard.Protect("admin", h.setTMDB))
	mux.HandleFunc("GET /api/admin/vod/tmdb/search", h.protect(h.tmdbSearch))
	h.registerTitleSources(mux)
	h.registerLibraryCategories(mux)
}

// ---- libraries -------------------------------------------------------------------------

func (h *Handler) listLibraries(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListLibraries(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) saveLibrary(w http.ResponseWriter, r *http.Request) {
	id := 0
	if r.Method == http.MethodPatch {
		var ok bool
		if id, ok = intID(r); !ok {
			h.fail(w, r, store.ErrNotFound)
			return
		}
	}
	var in struct {
		Name       *string `json:"name"`
		Kind       *string `json:"kind"`
		Source     *string `json:"source"`      // on creation: remote (URLs, migration 0124; the stream servers' imports land there)
		RemoteMode *string `json:"remote_mode"` // direct | relay (through the panel)
		Language   *string `json:"language"`
		Prefix     *string `json:"prefix"`
		Enabled    *bool   `json:"enabled"`
		SortOrder  *int    `json:"sort_order"`
		BouquetIDs *[]int  `json:"bouquet_ids"`
		// automatic categories for the players (vod/autocats.go)
		CatMode   *string            `json:"cat_mode"` // genre | years | genre_years | off
		CatSmart  *[]string          `json:"cat_smart"`
		CatYears  *[]store.YearRange `json:"cat_years"`
		CatPrefix *bool              `json:"cat_prefix"`
		CatGenres *int               `json:"cat_genres"` // genre categories per title; 0 = all
		CatMin    *int               `json:"cat_min"`    // titles a genre needs for a category
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || len(n) > 80 {
			h.badRequest(w, r, "name is required (max 80 characters)")
			return
		}
		in.Name = &n
	}
	if id == 0 && (in.Name == nil || in.Kind == nil || (*in.Kind != "movie" && *in.Kind != "series")) {
		h.badRequest(w, r, "name and kind (movie | series) are required")
		return
	}
	if in.Source != nil && *in.Source != "" && *in.Source != "remote" {
		h.badRequest(w, r, "source must be remote") // folders on the 1.x servers are gone
		return
	}
	if id == 0 {
		remote := "remote"
		in.Source = &remote
	}
	if in.RemoteMode != nil && *in.RemoteMode != "" && *in.RemoteMode != "direct" && *in.RemoteMode != "relay" {
		h.badRequest(w, r, "remote_mode must be direct or relay")
		return
	}
	if in.CatMode != nil && !slices.Contains([]string{"genre", "years", "genre_years", "off"}, *in.CatMode) {
		h.badRequest(w, r, "cat_mode must be genre, years, genre_years or off")
		return
	}
	if in.CatGenres != nil && (*in.CatGenres < 0 || *in.CatGenres > 10) {
		h.badRequest(w, r, "cat_genres must be 0 to 10")
		return
	}
	if in.CatMin != nil && (*in.CatMin < 1 || *in.CatMin > 1000) {
		h.badRequest(w, r, "cat_min must be 1 to 1000")
		return
	}
	if in.CatSmart != nil {
		for _, row := range *in.CatSmart {
			if !slices.Contains(store.SmartRows, row) {
				h.badRequest(w, r, "unknown smart row "+row)
				return
			}
		}
	}
	if in.CatYears != nil {
		if len(*in.CatYears) > 30 {
			h.badRequest(w, r, "at most 30 year ranges")
			return
		}
		for i, y := range *in.CatYears {
			label := strings.TrimSpace(y.Label)
			if label == "" || len(label) > 40 || y.From < 0 || y.To < 0 || (y.From > 0 && y.To > 0 && y.From > y.To) || y.From > 3000 || y.To > 3000 {
				h.badRequest(w, r, "a year range needs a label and from ≤ to (0 = open)")
				return
			}
			(*in.CatYears)[i].Label = label
		}
	}
	if in.Language != nil && (len(*in.Language) < 2 || len(*in.Language) > 10) {
		h.badRequest(w, r, "language must look like de-DE")
		return
	}
	if id > 0 && in.Enabled != nil && *in.Enabled { // the libraries Adult Content made stay off (store.DisableAdultLibraries)
		if l, err := h.st.LibraryByID(r.Context(), id); err == nil && l.Adult {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.adult_library_off")
			return
		}
	}
	lib, err := h.st.SaveLibrary(r.Context(), id, store.LibraryInput{Name: in.Name, Kind: in.Kind, Source: in.Source, RemoteMode: in.RemoteMode, Language: in.Language,
		Prefix: in.Prefix, Enabled: in.Enabled, SortOrder: in.SortOrder, BouquetIDs: in.BouquetIDs,
		CatMode: in.CatMode, CatSmart: in.CatSmart, CatYears: in.CatYears, CatPrefix: in.CatPrefix, CatGenres: in.CatGenres, CatMin: in.CatMin})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.vod.Invalidate()
	h.vod.WakeAutoCategories() // the categories follow the setting (and a new library gets its own)
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, lib)
}

func (h *Handler) deleteLibrary(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	if err := h.st.DeleteLibrary(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	_ = h.st.DeleteAutoCategoriesOf(r.Context(), id) // its automatic categories go with it
	h.vod.Invalidate()
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) refreshLibraryMetadata(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	n, err := h.st.ResetMetadata(r.Context(), 0, id, 0)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.vod.Wake()
	httpx.JSON(w, http.StatusAccepted, map[string]int64{"queued": n})
}

// ---- items ---------------------------------------------------------------------------------

func (h *Handler) listItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lib, _ := strconv.Atoi(q.Get("library_id"))
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	const per = 48
	list, total, err := h.st.SearchItems(r.Context(), lib, strings.TrimSpace(q.Get("q")), q.Get("filter"), q.Get("sort"), per, (page-1)*per)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": list, "total": total, "page": page, "per_page": per,
		"metadata_processed": h.vod.MetadataProcessed()})
}

func (h *Handler) getItem(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	it, err := h.st.ItemByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	files, err := h.st.ItemFiles(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if !canSeeSources(r) { // the links carry provider logins; by_hand still says that one was edited
		for i := range files {
			f := &files[i]
			if !strings.HasPrefix(f.SourceURL, "engine://") {
				f.SourceURL = ""
			}
			f.PlaylistURL, f.Referer = "", ""
		}
	}
	eps, err := h.st.ItemEpisodes(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	cat, _ := h.st.ItemCategory(r.Context(), id) // main manual category (nil: automatic genre category)
	cats, _ := h.st.ItemCategories(r.Context(), id)
	// edited by hand (titleedit.go): what was found for the operator's own fields, the seasons' own
	// details, and the language the texts are in
	own, _ := h.st.ItemOwn(r.Context(), id)
	seasons, _ := h.st.ItemSeasonDetails(r.Context(), id)
	seasonList := make([]store.Season, 0, len(seasons))
	for _, s := range seasons {
		seasonList = append(seasonList, s)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"item": it, "files": files, "episodes": eps, "category_id": cat, "category_ids": cats,
		"found": own.Found, "seasons": seasonList, "language": h.st.ItemLanguage(r.Context(), id)})
}

func (h *Handler) refreshItem(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in struct {
		TMDB int `json:"tmdb_id"` // > 0: fix the match to this TMDB id
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if _, err := h.st.ResetMetadata(r.Context(), id, 0, in.TMDB); err != nil {
		h.fail(w, r, err)
		return
	}
	h.vod.Wake()
	httpx.JSON(w, http.StatusAccepted, map[string]bool{"queued": true})
}

// ---- TMDB -------------------------------------------------------------------------------------

func (h *Handler) tmdbStatus(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]any{"configured": h.vod.TMDBConfigured(r.Context())})
}

func (h *Handler) setTMDB(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key string `json:"key"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := h.vod.SetTMDBKey(ctx, in.Key); err != nil {
		if errors.Is(err, tmdb.ErrUnauthorized) {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.tmdb_key_invalid")
			return
		}
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.tmdb_unreachable", "detail", err.Error())
		return
	}
	h.log.Info("log.tmdb_key_set", "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, map[string]any{"configured": in.Key != ""})
}

func (h *Handler) tmdbSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c := h.vod.TMDB(r.Context())
	if c == nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.tmdb_key_missing")
		return
	}
	year, _ := strconv.Atoi(q.Get("year"))
	lang := q.Get("language")
	if lang == "" {
		lang = h.metadataLanguage(r.Context(), q.Get("kind"), "en-US")
	}
	res, err := c.Lookup(r.Context(), strings.TrimSpace(q.Get("q")), year, q.Get("kind") == "series", lang)
	if err != nil {
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.tmdb_unreachable", "detail", err.Error())
		return
	}
	type hit struct {
		ID       int    `json:"id"`
		Title    string `json:"title"`
		Year     int    `json:"year"`
		Poster   string `json:"poster"`
		Overview string `json:"overview"`
	}
	out := []hit{}
	for i, x := range res {
		if i >= 12 {
			break
		}
		out = append(out, hit{x.ID, x.DisplayTitle(), x.Year(), x.PosterURL(), x.Overview})
	}
	httpx.JSON(w, http.StatusOK, out)
}

// metadataLanguage is the language the libraries of a kind fetch metadata
// in (the first enabled one), def when there is none.
func (h *Handler) metadataLanguage(ctx context.Context, kind, def string) string {
	if kind != "series" {
		kind = "movie"
	}
	if lang, err := h.st.LibraryLanguage(ctx, kind); err == nil && lang != "" {
		return lang
	}
	return def
}

func (h *Handler) recentItems(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.RecentItems(r.Context(), 12)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}
