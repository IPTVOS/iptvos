package admin

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/requests"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
	"github.com/IPTVOS/iptvos/panel/internal/vod"
)

// Movies and Series: everything of a kind in one place – the library (files
// and remote titles) and the VOD streams (movies), each with its source –
// with a title's TMDB details.
//
//	GET  /api/admin/titles?kind=&library_id=&q=&state=&source=&sort=&page=   {titles, total, per_page, counts}
//	GET  /api/admin/titles/detail?item_id=  (or library_id=&tmdb_id=)  {details, item_id, library, place}
//	GET  /api/admin/titles/stats?kind=&library_id=&node_id=           the numbers above the list
//	GET  /api/admin/titles/unrated                                    {titles}: movies and series without an age rating
//	POST /api/admin/titles/bulk {kind, keys, action, …}               {done, failed, skipped, errors, failed_keys}
//	     action: refresh | category {category_id, mode: replace | add | remove | main} | library {library_id} | servers {server_ids} | delete
//	     check_files | delete_files (the faulty files; also files, titles_removed)
//	POST /api/admin/titles/bulk/preview {kind, keys, action: delete_files}   the same answer, nothing done
func (h *Handler) registerTitles(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/titles", h.protect(h.listTitles))
	mux.HandleFunc("GET /api/admin/titles/detail", h.protect(h.titleDetail))
	mux.HandleFunc("GET /api/admin/titles/stats", h.protect(h.titleStats))
	mux.HandleFunc("POST /api/admin/titles/bulk", h.guard.Protect("admin", h.titlesBulk))
	mux.HandleFunc("POST /api/admin/titles/bulk/preview", h.guard.Protect("admin", h.titlesBulkPreview))
	mux.HandleFunc("GET /api/admin/titles/metadata", h.protect(h.metadataQueue))
	mux.HandleFunc("GET /api/admin/titles/unrated", h.protect(h.unratedTitles))
	mux.HandleFunc("POST /api/admin/titles/metadata", h.guard.Protect("admin", h.queueMetadata))
	mux.HandleFunc("DELETE /api/admin/titles/metadata", h.guard.Protect("admin", h.stopMetadata))
	h.registerTitleEdit(mux)
	h.registerTitleWorks(mux)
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
	list, total, counts, err := h.st.TitlePage(r.Context(), tq)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.placeTitles(r.Context(), list)
	h.fillViewers(r.Context(), list) // lines watching each title now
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

// unratedTitles: what the age lock in a line's form does not know the age of.
func (h *Handler) unratedTitles(w http.ResponseWriter, r *http.Request) {
	n, err := h.st.UnratedTitles(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"titles": n})
}

// titleDetail: a title by its own id (item_id), as the library has it – no
// question to TMDB. By library and TMDB id: the library's title when it has
// one, else what TMDB knows about it (item_id 0).
func (h *Handler) titleDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	itemID, _ := strconv.ParseInt(r.URL.Query().Get("item_id"), 10, 64)
	libID, tmdbID, ok := titleArgs(r)
	if itemID <= 0 && !ok {
		h.badRequest(w, r, "item_id, or library_id and tmdb_id, are required")
		return
	}
	if itemID <= 0 {
		itemID = h.st.ItemIDFor(ctx, libID, tmdbID)
	}
	var it *store.VODItem
	if itemID > 0 {
		var err error
		if it, err = h.st.ItemByID(ctx, itemID); err != nil {
			h.fail(w, r, err)
			return
		}
		libID = it.LibraryID
	}
	lib, err := h.st.LibraryByID(ctx, libID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if lib.Adult { // the titles of Adult Content's libraries are not looked up
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.adult_blocked")
		return
	}
	out := map[string]any{"library": map[string]any{"id": lib.ID, "name": lib.Name, "kind": lib.Kind, "language": lib.Language},
		"item_id": itemID, "targets": []any{}}
	place := map[string]any{} // where players find it: categories, bouquets, the manual category, the best file
	if it == nil {
		c := h.vod.TMDB(ctx)
		if c == nil {
			h.tmdbFail(w, r, requests.ErrNoTMDB)
			return
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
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
		out["folder"] = vod.FolderName(d.Title, year, d.ID)
		out["details"] = map[string]any{"id": d.ID, "imdb_id": d.IMDB, "tvdb_id": d.TVDB, "title": d.Title, "original_title": d.OriginalTitle,
			"overview": d.Overview, "poster": d.Poster, "backdrop": d.Backdrop, "genres": d.Genres, "rating": d.Rating, "runtime": d.Runtime,
			"release_date": d.ReleaseDate, "actors": d.Actors, "director": d.Director, "trailer": d.Trailer, "seasons": d.Seasons}
	} else {
		released, actors, tmdb, tvdb := "", []string{}, 0, 0
		if it.ReleaseDate != nil {
			released = it.ReleaseDate.Format("2006-01-02")
		}
		if it.Actors != "" {
			actors = strings.Split(it.Actors, ", ")
		}
		if it.TMDB != nil {
			tmdb = *it.TMDB
		}
		if it.TVDB != nil {
			tvdb = *it.TVDB
		}
		seasons, _ := h.st.ItemSeasons(ctx, itemID)
		out["folder"] = vod.FolderName(it.Title, it.Year, tmdb)
		out["details"] = map[string]any{"id": tmdb, "imdb_id": it.IMDB, "tvdb_id": tvdb, "title": it.Title, "original_title": it.OriginalTitle,
			"overview": it.Overview, "poster": it.Poster, "backdrop": it.Backdrop, "genres": it.Genres, "rating": it.Rating, "runtime": it.Runtime,
			"release_date": released, "actors": actors, "director": it.Director, "trailer": it.Trailer, "seasons": seasons}
		if p, err := h.newPlacer(ctx); err == nil {
			place["categories"], place["bouquets"] = p.place(it, lib.Kind)
		}
		place["category_id"], _ = h.st.ItemCategory(ctx, itemID)
		place["category_ids"], _ = h.st.ItemCategories(ctx, itemID)
		if s, err := h.st.TitleStreams(ctx, []int64{itemID}); err == nil {
			if st, ok := s[itemID]; ok {
				place["stream"] = st
			}
		}
	}
	out["place"] = place
	httpx.JSON(w, http.StatusOK, out)
}

// titlesBulk: one action on many titles (keys from the list, "item:<id>";
// "<library>:<tmdb>" from before is understood). Each title is done on its
// own; failures are listed. VOD streams ("stream:<id>") are skipped: they
// are managed under Streams › VOD streams.
//
// check_files and delete_files (at most 500 titles) act on the titles' faulty
// files only; /bulk/preview says what delete_files would do, and does nothing.
func (h *Handler) titlesBulk(w http.ResponseWriter, r *http.Request) { h.bulkTitles(w, r, false) }

func (h *Handler) titlesBulkPreview(w http.ResponseWriter, r *http.Request) {
	h.bulkTitles(w, r, true)
}

const maxBulkFiles = 500

// faultyFiles: the stream engine's part in check_files and delete_files.
type faultyFiles interface {
	CheckFaultyVOD(ctx context.Context, items []int64) (streamlink.VODFaultyResult, error)
	DeleteFaultyVOD(ctx context.Context, items []int64, preview bool) (streamlink.VODFaultyResult, error)
}

func (h *Handler) bulkTitles(w http.ResponseWriter, r *http.Request, preview bool) {
	var in struct {
		Kind       string   `json:"kind"`
		Keys       []string `json:"keys"`
		Action     string   `json:"action"`
		CategoryID int      `json:"category_id"` // category: 0 = the automatic ones
		Mode       string   `json:"mode"`        // category: replace (default) | add | remove | main
		LibraryID  int      `json:"library_id"`
		ServerIDs  []int    `json:"server_ids"` // servers: none = the main server
	}
	if err := decode(w, r, &in); err != nil || (in.Kind != "movie" && in.Kind != "series") || len(in.Keys) == 0 || len(in.Keys) > 1000 {
		h.badRequest(w, r, "kind, action and 1 to 1000 keys are required")
		return
	}
	files := in.Action == "check_files" || in.Action == "delete_files"
	if files && len(in.Keys) > maxBulkFiles {
		h.badRequest(w, r, "at most 500 keys at once")
		return
	}
	if preview && in.Action != "delete_files" {
		h.badRequest(w, r, "only delete_files has a preview")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	var items []int64
	skipped := 0
	keyOf := map[int64]string{}
	for _, k := range in.Keys {
		var item int64
		if strings.HasPrefix(k, "stream:") {
			skipped++
			continue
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
			keyOf[item] = k
		}
	}
	if files {
		h.bulkFaulty(w, r, in.Action, items, keyOf, skipped, preview)
		return
	}
	done, failed := 0, 0
	errs, failedKeys := []string{}, []string{}
	each := func(f func(item int64) error) {
		for _, item := range items {
			if err := f(item); err != nil {
				failed++
				failedKeys = append(failedKeys, keyOf[item])
				if len(errs) < 20 {
					errs = append(errs, h.titleError(r, err))
				}
				continue
			}
			done++
		}
	}
	whole := func(n int64, err error) bool { // one statement for all of them
		if err != nil {
			h.titleFail(w, r, err)
			return false
		}
		done = int(n)
		return true
	}
	switch in.Action {
	case "refresh":
		each(func(item int64) error { _, err := h.st.ResetMetadata(ctx, item, 0, 0); return err })
		h.vod.Wake()
	case "category":
		mode := cmp.Or(in.Mode, store.CategoryReplace)
		if !slices.Contains([]string{store.CategoryReplace, store.CategoryAdd, store.CategoryRemove, store.CategoryMain}, mode) ||
			(in.CategoryID == 0 && mode != store.CategoryReplace) {
			h.badRequest(w, r, "unknown mode")
			return
		}
		if !whole(h.st.ChangeItemsCategory(ctx, items, in.CategoryID, mode)) {
			return
		}
		if in.CategoryID == 0 {
			done = len(items) // the ones that were automatic already are, too
		}
		skipped += len(items) - done // in it already, not in it, or of the other kind
	case "servers":
		if !h.knownServers(w, r, in.ServerIDs) || !whole(h.st.SetTitleServers(ctx, items, in.ServerIDs)) {
			return
		}
		skipped += len(items) - done // only files of their own
	case "library":
		each(func(item int64) error { return h.st.MoveTitle(ctx, item, in.LibraryID) })
	case "delete":
		each(func(item int64) error { return h.st.DeleteRemoteTitle(ctx, item) })
	default:
		h.badRequest(w, r, "unknown action")
		return
	}
	h.vod.Invalidate()
	h.log.Info("log.titles_bulk", "action", in.Action, "n", strconv.Itoa(done), "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, map[string]any{"done": done, "failed": failed, "skipped": skipped, "errors": errs, "failed_keys": failedKeys})
}

// bulkFaulty checks or deletes the titles' faulty files.
func (h *Handler) bulkFaulty(w http.ResponseWriter, r *http.Request, action string, items []int64, keyOf map[int64]string, skipped int, preview bool) {
	e, ok := h.engine2.(faultyFiles)
	if !ok {
		h.badRequest(w, r, "the stream engine is off")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	var res streamlink.VODFaultyResult
	var err error
	if action == "check_files" {
		res, err = e.CheckFaultyVOD(ctx, items)
	} else {
		res, err = e.DeleteFaultyVOD(ctx, items, preview)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	errs, failed := []string{}, []string{}
	for item, err := range res.Failed {
		failed = append(failed, keyOf[item])
		if msg := h.titleError(r, err); !slices.Contains(errs, msg) { // the same server's once
			errs = append(errs, msg)
		}
	}
	slices.Sort(errs)
	slices.Sort(failed)
	if !preview {
		if action == "delete_files" {
			h.vod.Invalidate()
		}
		h.log.Info("log.titles_bulk", "action", action, "n", strconv.Itoa(res.Done), "by", h.guard.PrincipalName(r))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"done": res.Done, "failed": len(failed), "skipped": skipped + res.Skipped, "errors": errs,
		"failed_keys": failed, "files": res.Files, "titles_removed": res.Removed})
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
