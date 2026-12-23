package admin

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/requests"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod"
)

// Movies and Series: everything of a kind in one place – the library (files
// and remote titles) and the VOD streams (movies), each with its source –
// with a title's TMDB details.
//
//	GET  /api/admin/titles?kind=&library_id=&q=&state=&source=&sort=&page=   {titles, total, per_page, counts}
//	GET  /api/admin/titles/detail?library_id=&tmdb_id=                 {details, item_id, library, folder, targets, place}
//	GET  /api/admin/titles/stats?kind=&library_id=&node_id=           the numbers above the list
//	POST /api/admin/titles/bulk {kind, keys, action}                  {done, failed, errors}
func (h *Handler) registerTitles(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/titles", h.protect(h.listTitles))
	mux.HandleFunc("GET /api/admin/titles/detail", h.protect(h.titleDetail))
	mux.HandleFunc("GET /api/admin/titles/stats", h.protect(h.titleStats))
	mux.HandleFunc("POST /api/admin/titles/bulk", h.guard.Protect("admin", h.titlesBulk))
	mux.HandleFunc("GET /api/admin/titles/metadata", h.protect(h.metadataQueue))
	mux.HandleFunc("POST /api/admin/titles/metadata", h.guard.Protect("admin", h.queueMetadata))
	mux.HandleFunc("DELETE /api/admin/titles/metadata", h.guard.Protect("admin", h.stopMetadata))
}

// titleQuery reads the list's filters (kind is required).
func titleQuery(r *http.Request) (store.TitleQuery, bool) {
	q := r.URL.Query()
	kind := q.Get("kind")
	lib, _ := strconv.Atoi(q.Get("library_id"))
	nodeID, _ := strconv.Atoi(q.Get("node_id"))
	return store.TitleQuery{Kind: kind, LibraryID: lib, NodeID: nodeID, Q: strings.TrimSpace(q.Get("q")), State: q.Get("state"), Res: q.Get("res"), Sort: q.Get("sort"),
			Source: q.Get("source")},
		kind == "movie" || kind == "series"
}

func (h *Handler) listTitles(w http.ResponseWriter, r *http.Request) {
	tq, ok := titleQuery(r)
	if !ok {
		h.badRequest(w, r, "kind must be movie or series")
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	titlesPerPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if titlesPerPage != 24 && titlesPerPage != 96 && titlesPerPage != 200 {
		titlesPerPage = 48
	}
	tq.Limit, tq.Offset = titlesPerPage, (page-1)*titlesPerPage
	list, total, err := h.st.Titles(r.Context(), tq)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.placeTitles(r.Context(), list)
	h.fillViewers(r.Context(), list) // lines watching each title now
	counts, err := h.st.TitleCounts(r.Context(), tq)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"titles": list, "total": total, "per_page": titlesPerPage, "counts": counts})
}

// titleArgs reads library_id and tmdb_id.
func titleArgs(r *http.Request) (int, int, bool) {
	lib, err1 := strconv.Atoi(r.URL.Query().Get("library_id"))
	tm, err2 := strconv.Atoi(r.URL.Query().Get("tmdb_id"))
	return lib, tm, err1 == nil && err2 == nil && lib > 0 && tm > 0
}

func (h *Handler) titleStats(w http.ResponseWriter, r *http.Request) {
	tq, ok := titleQuery(r)
	if !ok {
		h.badRequest(w, r, "kind must be movie or series")
		return
	}
	tq.Q, tq.State, tq.Res = "", "", ""
	st, err := h.st.TitleStats(r.Context(), tq)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, st)
}

func (h *Handler) titleDetail(w http.ResponseWriter, r *http.Request) {
	libID, tmdbID, ok := titleArgs(r)
	if !ok {
		h.badRequest(w, r, "library_id and tmdb_id are required")
		return
	}
	lib, err := h.st.LibraryByID(r.Context(), libID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if lib.Adult { // the titles of Adult Content's libraries are not looked up
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.adult_blocked")
		return
	}
	c := h.vod.TMDB(r.Context())
	if c == nil {
		h.tmdbFail(w, r, requests.ErrNoTMDB)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	d, err := c.Details(ctx, tmdbID, lib.Kind == "series", lib.Language)
	if err != nil {
		h.tmdbFail(w, r, err)
		return
	}
	var year *int
	if len(d.ReleaseDate) >= 4 {
		if y, err := strconv.Atoi(d.ReleaseDate[:4]); err == nil {
			year = &y
		}
	}
	roots, _ := h.st.ListRoots(r.Context())
	targets := []map[string]any{} // where the title's files go: the library's folders
	for _, rt := range roots {
		if rt.LibraryID == lib.ID {
			targets = append(targets, map[string]any{"node_id": rt.NodeID, "node_name": rt.NodeName, "root": rt.Root})
		}
	}
	itemID := h.st.ItemIDFor(r.Context(), libID, tmdbID)
	place := map[string]any{} // where players find it: categories, bouquets, the manual category, the best file
	if itemID > 0 && h.vod != nil {
		if p, err := h.newPlacer(r.Context()); err == nil {
			if c, err := h.vod.Library(r.Context(), libID); err == nil {
				if it, ok := c.Item(itemID); ok {
					place["categories"], place["bouquets"] = p.place(it, lib.Kind)
				}
			}
		}
		place["category_id"], _ = h.st.ItemCategory(r.Context(), itemID)
		if s, err := h.st.TitleStreams(r.Context(), []int64{itemID}); err == nil {
			if st, ok := s[itemID]; ok {
				place["stream"] = st
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"folder":  vod.FolderName(d.Title, year, d.ID),
		"targets": targets,
		"details": map[string]any{"id": d.ID, "imdb_id": d.IMDB, "tvdb_id": d.TVDB, "title": d.Title, "original_title": d.OriginalTitle,
			"overview": d.Overview, "poster": d.Poster, "backdrop": d.Backdrop, "genres": d.Genres, "rating": d.Rating, "runtime": d.Runtime,
			"release_date": d.ReleaseDate, "actors": d.Actors, "director": d.Director, "trailer": d.Trailer, "seasons": d.Seasons},
		"library": map[string]any{"id": lib.ID, "name": lib.Name, "kind": lib.Kind, "language": lib.Language},
		"item_id": itemID,
		"place":   place,
	})
}

// titlesBulk: one action on many titles (keys from the list: "<library>:<tmdb>"
// or "item:<id>"). Actions: refresh (metadata). Each title is done on its
// own; failures are listed.
func (h *Handler) titlesBulk(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind   string   `json:"kind"`
		Keys   []string `json:"keys"`
		Action string   `json:"action"`
	}
	if err := decode(w, r, &in); err != nil || (in.Kind != "movie" && in.Kind != "series") || len(in.Keys) == 0 || len(in.Keys) > 1000 {
		h.badRequest(w, r, "kind, action and 1 to 1000 keys are required")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	var items []int64
	for _, k := range in.Keys {
		var item int64
		if strings.HasPrefix(k, "stream:") {
			continue // a VOD stream: managed under Streams › VOD streams
		}
		if id, ok := strings.CutPrefix(k, "item:"); ok {
			item, _ = strconv.ParseInt(id, 10, 64)
		} else if l, t, ok := strings.Cut(k, ":"); ok {
			lib, _ := strconv.Atoi(l)
			tmdb, _ := strconv.Atoi(t)
			item = h.st.ItemIDFor(ctx, lib, tmdb)
		}
		if item > 0 {
			items = append(items, item)
		}
	}
	done, failed := 0, 0
	errs := []string{}
	fail := func(err error) {
		failed++
		if len(errs) < 20 {
			errs = append(errs, err.Error())
		}
	}
	switch in.Action {
	case "refresh":
		for _, item := range items {
			if _, err := h.st.ResetMetadata(ctx, item, 0, 0); err != nil {
				fail(err)
				continue
			}
			done++
		}
		h.vod.Wake()
	default:
		h.badRequest(w, r, "unknown action")
		return
	}
	h.log.Info("log.titles_bulk", "action", in.Action, "n", strconv.Itoa(done), "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, map[string]any{"done": done, "failed": failed, "errors": errs})
}

// TMDB scans by hand (#516). A new title gets its metadata once by itself
// (part of every import and folder scan); these fetch it again.
//
//	GET    /api/admin/titles/metadata?kind=movie   → {queued, new, rate}
//	POST   /api/admin/titles/metadata {kind, scope: missing|all} → {queued}
//	DELETE /api/admin/titles/metadata?kind=movie   → {stopped}

func titleKind(k string) bool { return k == "movie" || k == "series" }

func (h *Handler) metadataQueue(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if !titleKind(kind) {
		h.badRequest(w, r, "kind must be movie or series")
		return
	}
	q, err := h.st.MetadataQueueOf(r.Context(), kind)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	rate, _ := h.vod.Limits()
	httpx.JSON(w, http.StatusOK, map[string]any{"queued": q.Queued, "new": q.New, "rate": rate})
}

func (h *Handler) queueMetadata(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind  string `json:"kind"`
		Scope string `json:"scope"`
	}
	if err := decode(w, r, &in); err != nil || !titleKind(in.Kind) || (in.Scope != store.MetadataMissing && in.Scope != store.MetadataAll) {
		h.badRequest(w, r, "kind (movie, series) and scope (missing, all) are required")
		return
	}
	if !h.vod.TMDBConfigured(r.Context()) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.tmdb_key_missing")
		return
	}
	n, err := h.st.QueueMetadata(r.Context(), in.Kind, in.Scope)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.vod.Wake()
	httpx.JSON(w, http.StatusOK, map[string]int64{"queued": n})
}

func (h *Handler) stopMetadata(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if !titleKind(kind) {
		h.badRequest(w, r, "kind must be movie or series")
		return
	}
	n, err := h.st.StopMetadataQueue(r.Context(), kind)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.vod.Invalidate()
	httpx.JSON(w, http.StatusOK, map[string]int64{"stopped": n})
}
