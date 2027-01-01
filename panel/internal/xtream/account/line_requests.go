package account

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/requests"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

// Title requests and problem reports of lines (apps, web player); the
// credentials as in player_api.php.
//
//	GET  /api/line/lookup?q=&kind=movie|series&language=de   TMDB search with availability
//	GET  /api/line/suggest?kind=&language=&source=trending|new|new_shows|new_seasons|popular   TMDB lists with availability
//	GET  /api/line/requests                                  own requests
//	GET  /api/line/requests/languages?kind=movie|series      the languages a title can be requested in
//	POST /api/line/requests   kind, tmdb_id, language, note
//	POST /api/line/reports    target (channel | movie | series | episode), id (XC stream / series id), reason, message
func (h *Handler) registerLineRequests(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/line/lookup", h.lineAPI(h.lineLookup))
	mux.HandleFunc("GET /api/line/suggest", h.lineAPI(h.lineSuggest))
	mux.HandleFunc("GET /api/line/requests", h.lineAPI(h.lineRequests))
	mux.HandleFunc("GET /api/line/requests/languages", h.lineAPI(h.lineRequestLanguages))
	mux.HandleFunc("POST /api/line/requests", h.lineAPI(h.lineCreateRequest))
	mux.HandleFunc("POST /api/line/reports", h.lineAPI(h.lineReport))
}

// SetRequests plugs in title requests and reports (off without).
func (h *Handler) SetRequests(r *requests.Service) { h.req = r }

func (h *Handler) lineAPI(next func(http.ResponseWriter, *http.Request, *store.User)) http.HandlerFunc {
	return h.xc.LineAuth(func(w http.ResponseWriter, r *http.Request, u *store.User) {
		if h.req == nil {
			http.NotFound(w, r)
			return
		}
		next(w, r, u)
	})
}

func lineRequester(u *store.User) requests.Requester {
	return requests.Requester{Kind: "line", ID: u.ID, Name: u.Username}
}

func (h *Handler) lineError(w http.ResponseWriter, r *http.Request, err error) {
	keys := map[error]string{requests.ErrDisabled: "error.requests_disabled", requests.ErrLimit: "error.requests_limit",
		requests.ErrDuplicate: "error.request_duplicate", requests.ErrAvailable: "error.request_available",
		requests.ErrNoLibrary: "error.request_no_library", requests.ErrBadReason: "error.bad_request",
		requests.ErrBadMessage: "error.bad_request", requests.ErrNoTMDB: "error.requests_disabled"}
	for e, k := range keys {
		if errors.Is(err, e) {
			httpx.Error(w, r, h.b, http.StatusBadRequest, k, "detail", err.Error())
			return
		}
	}
	h.authError(w, r, err)
}

func (h *Handler) lineRequestLanguages(w http.ResponseWriter, r *http.Request, _ *store.User) {
	kind := r.Form.Get("kind")
	if kind != "series" {
		kind = "movie"
	}
	out := []string{}
	for _, lang := range h.b.Supported() {
		ok, err := h.req.HasLibrary(r.Context(), kind, lang)
		if err != nil {
			h.lineError(w, r, err)
			return
		}
		if ok {
			out = append(out, lang)
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) lineLookup(w http.ResponseWriter, r *http.Request, _ *store.User) {
	kind := r.Form.Get("kind")
	if kind != "series" {
		kind = "movie"
	}
	lang := strings.ToLower(r.Form.Get("language"))
	if len(lang) != 2 {
		lang = "de"
	}
	hits, err := h.req.Lookup(r.Context(), strings.TrimSpace(r.Form.Get("q")), kind, lang)
	if err != nil {
		h.lineError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, hits)
}

func (h *Handler) lineSuggest(w http.ResponseWriter, r *http.Request, _ *store.User) {
	kind := r.Form.Get("kind")
	if kind != "series" {
		kind = "movie"
	}
	lang := strings.ToLower(r.Form.Get("language"))
	if len(lang) != 2 {
		lang = "de"
	}
	hits, err := h.req.Suggest(r.Context(), kind, lang, r.Form.Get("source"), false)
	if errors.Is(err, requests.ErrBadSource) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	if err != nil {
		h.lineError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, hits)
}

func (h *Handler) lineRequests(w http.ResponseWriter, r *http.Request, u *store.User) {
	h.req.RefreshAvailable(r.Context()) // titles added since: their approved requests are available
	list, err := h.st.ListRequests(r.Context(), "", "line", []int64{u.ID}, 100)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) lineCreateRequest(w http.ResponseWriter, r *http.Request, u *store.User) {
	kind := r.Form.Get("kind")
	id, _ := strconv.Atoi(r.Form.Get("tmdb_id"))
	lang := strings.ToLower(r.Form.Get("language"))
	if (kind != "movie" && kind != "series") || id <= 0 || len(lang) != 2 {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", "kind, tmdb_id and language are required")
		return
	}
	req, err := h.req.Create(r.Context(), lineRequester(u), kind, id, lang, r.Form.Get("note"))
	if err != nil {
		h.lineError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, req)
}

// lineReport accepts XC ids: channel stream_id, VOD stream_id (movie),
// series_id and episode ids as the apps know them.
func (h *Handler) lineReport(w http.ResponseWriter, r *http.Request, u *store.User) {
	target := r.Form.Get("target")
	raw, _ := strconv.ParseInt(r.Form.Get("id"), 10, 64)
	var id *int64
	kind := target
	switch {
	case target == "movie":
		var v int64
		kind, v = h.xc.ReportedFilm(r.Context(), u, raw)
		id = &v
	case target == "episode" && raw > xtream.EpisodeOffset:
		v := raw - xtream.EpisodeOffset
		id = &v
	case raw > 0:
		id = &raw
	}
	rep, err := h.req.Report(r.Context(), lineRequester(u), kind, id, strings.TrimSpace(r.Form.Get("name")), r.Form.Get("reason"), r.Form.Get("message"))
	if err != nil {
		h.lineError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"id": rep.ID, "status": rep.Status})
}
