package admin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/opensubtitles"
	"github.com/IPTVOS/iptvos/panel/internal/subtitles"
)

// Subtitles for movies and episodes after their import (package subtitles).
//
// The connection to OpenSubtitles (Settings › Integrations, the settings right):
//
//	GET  /api/admin/integrations/opensubtitles        the connection, without its secrets
//	PUT  /api/admin/integrations/opensubtitles        {api_key, username, password, remove, languages, auto, libraries, budget, reserve, machine}
//	POST /api/admin/integrations/opensubtitles/test   signs in and asks what the account may download
//
// A title's subtitles (the library right):
//
//	GET    /api/admin/titles/{id}/subtitles?episode=       the added ones, what is looked for, what adding one does
//	POST   /api/admin/titles/{id}/subtitles/search         {episode_id, lang, machine}: the service's files (costs no download)
//	POST   /api/admin/titles/{id}/subtitles/take           {episode_id, file_id}: one of the last search
//	POST   /api/admin/titles/{id}/subtitles/upload         ?episode=&language=&forced=&hearing=&name=, the .srt or .vtt as the body
//	POST   /api/admin/titles/{id}/subtitles/season         {season, languages}: every episode that lacks one, queued
//	DELETE /api/admin/titles/{id}/subtitles/{sub}
func (h *Handler) registerSubtitles(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/integrations/opensubtitles", h.protect(h.subsConnection))
	mux.HandleFunc("PUT /api/admin/integrations/opensubtitles", h.guard.Protect("admin", h.subsSave))
	mux.HandleFunc("POST /api/admin/integrations/opensubtitles/test", h.guard.Protect("admin", h.subsTest))
	mux.HandleFunc("GET /api/admin/titles/{id}/subtitles", h.protect(h.titleSubs))
	mux.HandleFunc("POST /api/admin/titles/{id}/subtitles/search", h.protect(h.titleSubsSearch))
	mux.HandleFunc("POST /api/admin/titles/{id}/subtitles/take", h.protect(h.titleSubsTake))
	mux.HandleFunc("POST /api/admin/titles/{id}/subtitles/upload", h.protect(h.titleSubsUpload))
	mux.HandleFunc("POST /api/admin/titles/{id}/subtitles/season", h.protect(h.titleSubsSeason))
	mux.HandleFunc("DELETE /api/admin/titles/{id}/subtitles/{sub}", h.protect(h.titleSubsDelete))
}

// SetSubtitles plugs in the subtitles; needUpdate names the home server of a
// title's file whose agent cannot take added subtitles yet ("": none).
func (h *Handler) SetSubtitles(s *subtitles.Service, needUpdate func(itemID, episodeID int64) string) {
	h.subs, h.subsNeedUpdate = s, needUpdate
}

// subsFail answers an error of the subtitles in the operator's words.
func (h *Handler) subsFail(w http.ResponseWriter, r *http.Request, err error) {
	var quota *opensubtitles.QuotaError
	var rate *opensubtitles.RateError
	var bad *subtitles.BadFileError
	var token *subtitles.TokenError
	var link *subtitles.LinkError
	switch {
	case errors.Is(err, subtitles.ErrTooMany):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.subtitles_too_many", "n", strconv.Itoa(subtitles.MaxPerTitle))
	case errors.As(err, &token):
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.subtitles_token", "when", token.Until.In(h.loc()).Format("2006-01-02 15:04"))
	case errors.As(err, &link):
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.subtitles_link")
	case errors.Is(err, subtitles.ErrNotSetUp):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.subtitles_not_set_up")
	case errors.Is(err, opensubtitles.ErrLogin):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.subtitles_login")
	case errors.Is(err, opensubtitles.ErrKey):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.subtitles_key")
	case errors.As(err, &quota):
		when := "–"
		if !quota.ResetAt.IsZero() {
			when = quota.ResetAt.In(h.loc()).Format("2006-01-02 15:04")
		}
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.subtitles_quota", "when", when)
	case errors.As(err, &rate):
		w.Header().Set("Retry-After", strconv.Itoa(int(rate.Wait.Seconds())+1))
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.subtitles_rate", "seconds", strconv.Itoa(int(rate.Wait.Seconds())+1))
	case errors.As(err, &bad):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.subtitles_file_"+bad.Reason, "mb", strconv.Itoa(ingest.MaxSubtitleBytes>>20))
	case errors.Is(err, subtitles.ErrNoIDs):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.subtitles_no_ids")
	case errors.Is(err, subtitles.ErrLanguage):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.subtitles_language")
	case errors.Is(err, subtitles.ErrStale):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.subtitles_search_again")
	case errors.Is(err, subtitles.ErrNoFile):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.subtitles_no_file")
	case errors.Is(err, subtitles.ErrNoEpisode):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.subtitles_episode")
	case errors.Is(err, subtitles.ErrAdult):
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.subtitles_adult")
	case errors.Is(err, subtitles.ErrNotFound):
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
	case errors.Is(err, opensubtitles.ErrHost) || strings.HasPrefix(err.Error(), "opensubtitles:") || errors.Is(err, context.DeadlineExceeded) || isNetErr(err):
		detail := ""
		if ownerReads(r) { // the service's own words: for the owner
			detail = err.Error()
		}
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.subtitles_unreachable", "detail", detail)
	default:
		h.fail(w, r, err)
	}
}

// isNetErr: the service could not be reached.
func isNetErr(err error) bool {
	var ne interface{ Timeout() bool }
	return errors.As(err, &ne)
}

func (h *Handler) loc() *time.Location {
	if l, err := time.LoadLocation(h.set.Get().Timezone); err == nil {
		return l
	}
	return time.UTC
}

func (h *Handler) subsConnection(w http.ResponseWriter, r *http.Request) {
	v, err := h.subs.View(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}

func (h *Handler) subsSave(w http.ResponseWriter, r *http.Request) {
	var in subtitles.Settings
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if len(in.APIKey) > 200 || len(in.Username) > 200 || len(in.Password) > 200 || len(in.Libraries) > 500 {
		h.badRequest(w, r, "too long")
		return
	}
	if err := h.subs.Save(r.Context(), in); err != nil {
		h.subsFail(w, r, err)
		return
	}
	h.log.Info("log.subtitles_connection_set", "by", h.guard.PrincipalName(r))
	h.subsConnection(w, r)
}

func (h *Handler) subsTest(w http.ResponseWriter, r *http.Request) {
	v, err := h.subs.Test(r.Context())
	if err != nil {
		h.subsFail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}

func (h *Handler) titleSubs(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "id")
		return
	}
	ctx := r.Context()
	items, err := h.subs.List(ctx, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	wants, err := h.subs.Wants(ctx, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v, err := h.subs.View(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := map[string]any{"items": items, "wants": wants, "configured": v.Configured, "languages": v.Languages, "all": v.All,
		"limit": v.Limit, "remaining": v.Remaining, "reset_at": v.ResetAt}
	episode, _ := strconv.ParseInt(r.URL.Query().Get("episode"), 10, 64)
	if in, err := h.subs.Info(ctx, id, episode); err == nil { // a series without an episode: nothing to say
		out["info"] = in
		if in.Delivery == "server" && h.subsNeedUpdate != nil {
			out["update_server"] = h.subsNeedUpdate(id, episode)
		}
	} else if errors.Is(err, subtitles.ErrNotFound) || errors.Is(err, subtitles.ErrAdult) {
		h.subsFail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func pathID64(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (h *Handler) titleSubsSearch(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	var in struct {
		EpisodeID int64  `json:"episode_id"`
		Lang      string `json:"lang"`
		Machine   bool   `json:"machine"`
	}
	if !ok {
		h.badRequest(w, r, "id")
		return
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	hits, err := h.subs.Search(r.Context(), id, in.EpisodeID, in.Lang, in.Machine)
	if err != nil {
		h.subsFail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": hits})
}

func (h *Handler) titleSubsTake(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	var in struct {
		EpisodeID int64 `json:"episode_id"`
		FileID    int64 `json:"file_id"`
	}
	if !ok {
		h.badRequest(w, r, "id")
		return
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	x, err := h.subs.Take(r.Context(), id, in.EpisodeID, in.FileID, h.guard.PrincipalName(r))
	if err != nil {
		h.subsFail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, x)
}

func (h *Handler) titleSubsUpload(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "id")
		return
	}
	q := r.URL.Query()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, ingest.MaxSubtitleBytes+1))
	if err != nil || len(body) > ingest.MaxSubtitleBytes {
		httpx.Error(w, r, h.b, http.StatusRequestEntityTooLarge, "error.subtitles_file_large", "mb", strconv.Itoa(ingest.MaxSubtitleBytes>>20))
		return
	}
	episode, _ := strconv.ParseInt(q.Get("episode"), 10, 64)
	x, err := h.subs.Upload(r.Context(), id, episode, q.Get("language"), q.Get("forced") == "1", q.Get("hearing") == "1", q.Get("name"), body, h.guard.PrincipalName(r))
	if err != nil {
		h.subsFail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, x)
}

func (h *Handler) titleSubsSeason(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	var in struct {
		Season    int      `json:"season"`
		Languages []string `json:"languages"`
	}
	if !ok {
		h.badRequest(w, r, "id")
		return
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	n, err := h.subs.WantSeason(r.Context(), id, in.Season, in.Languages)
	if err != nil {
		h.subsFail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"queued": n})
}

func (h *Handler) titleSubsDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	sub, err := strconv.ParseInt(r.PathValue("sub"), 10, 64)
	if !ok || err != nil {
		h.badRequest(w, r, "id")
		return
	}
	if _, err := h.subs.Delete(r.Context(), id, sub); err != nil {
		h.subsFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
