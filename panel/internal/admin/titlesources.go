package admin

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/provider"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The sources of library titles, by hand:
//
//	PUT    /api/admin/vod/items/{id}/servers    {server_ids}: the stream servers its URLs play through (none: the main server)
//	PATCH  /api/admin/vod/files/{id}            {source_url, user_agent, referer}: one URL; {playlist_link: true}: back to the playlist's
//	DELETE /api/admin/vod/files/{id}            one URL (not the title's last)
//	GET    /api/admin/vod/items/{id}/languages  what the title holds per language (store.TitleLanguages)
//	POST   /api/admin/vod/items/{id}/split      a title per language → {item_ids}
func (h *Handler) registerTitleSources(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/admin/vod/items/{id}/servers", h.protect(h.setTitleServers))
	mux.HandleFunc("PATCH /api/admin/vod/files/{id}", h.protect(h.editTitleSource))
	mux.HandleFunc("DELETE /api/admin/vod/files/{id}", h.protect(h.deleteTitleSource))
	mux.HandleFunc("GET /api/admin/vod/items/{id}/languages", h.protect(h.titleLanguages))
	mux.HandleFunc("POST /api/admin/vod/items/{id}/split", h.protect(h.splitTitle))
}

// titleErrorKey words what the store refuses about titles ("" = another error).
func titleErrorKey(err error) (status int, key string) {
	switch {
	case errors.Is(err, store.ErrLastSource):
		return http.StatusConflict, "error.title_last_source"
	case errors.Is(err, store.ErrOwnFile):
		return http.StatusConflict, "error.title_own_file"
	case errors.Is(err, store.ErrPlaylistLink):
		return http.StatusConflict, "error.title_playlist_link"
	case errors.Is(err, store.ErrLibraryKind):
		return http.StatusBadRequest, "error.title_library_kind"
	case errors.Is(err, store.ErrConflict):
		return http.StatusConflict, "error.title_exists"
	}
	return 0, ""
}

func (h *Handler) titleFail(w http.ResponseWriter, r *http.Request, err error) {
	if status, key := titleErrorKey(err); key != "" {
		httpx.Error(w, r, h.b, status, key)
		return
	}
	h.fail(w, r, err)
}

func (h *Handler) titleError(r *http.Request, err error) string {
	if _, key := titleErrorKey(err); key != "" {
		return h.b.T(i18n.LangFrom(r.Context()), key)
	}
	var m interface{ Message() (string, []string) } // the stream engine's refusals
	if errors.As(err, &m) {
		key, args := m.Message()
		return h.b.T(i18n.LangFrom(r.Context()), key, args...)
	}
	return err.Error()
}

// knownServers refuses a stream server that does not exist (0 is the main server).
func (h *Handler) knownServers(w http.ResponseWriter, r *http.Request, ids []int) bool {
	known, err := h.st.EnrolledStreamServers(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return false
	}
	for _, id := range ids {
		if id != 0 && !known[id] {
			h.badRequest(w, r, "unknown stream server "+strconv.Itoa(id))
			return false
		}
	}
	return true
}

func (h *Handler) setTitleServers(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in struct {
		ServerIDs []int `json:"server_ids"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if !h.knownServers(w, r, in.ServerIDs) {
		return
	}
	n, err := h.st.SetTitleServers(r.Context(), []int64{id}, in.ServerIDs)
	if err == nil && n == 0 {
		err = store.ErrNotFound
	}
	if err != nil {
		h.titleFail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string][]int{"server_ids": store.TitleServers(in.ServerIDs)})
}

func (h *Handler) editTitleSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in struct {
		URL       *string `json:"source_url"`
		UserAgent *string `json:"user_agent"`
		Referer   *string `json:"referer"`
		Playlist  bool    `json:"playlist_link"`
		Same      bool    `json:"same_title"` // the link is still this title's: the provider renamed it
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.Same {
		if err := h.st.SameTitle(r.Context(), id); err != nil {
			h.titleFail(w, r, err)
			return
		}
		h.vod.Invalidate()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if in.Playlist {
		h.loadPlaylist(r.Context(), id)
		if err := h.st.PlaylistSource(r.Context(), id, h.playlistRequest); err != nil {
			h.titleFail(w, r, err)
			return
		}
		h.vod.Invalidate()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	for _, s := range []*string{in.URL, in.UserAgent, in.Referer} {
		if s != nil {
			if *s = strings.TrimSpace(*s); hasControl(*s) || len(*s) > 4096 {
				h.badRequest(w, r, "bad value")
				return
			}
		}
	}
	if in.URL != nil && (!store.ValidSourceURL(*in.URL) || !strings.HasPrefix(strings.ToLower(*in.URL), "http")) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.title_bad_url")
		return
	}
	if err := h.st.EditSource(r.Context(), id, store.SourceEdit{URL: in.URL, UserAgent: in.UserAgent, Referer: in.Referer}); err != nil {
		h.titleFail(w, r, err)
		return
	}
	h.vod.Invalidate()
	w.WriteHeader(http.StatusNoContent)
}

// loadPlaylist downloads the playlist an edited link can go back to when it is
// not in memory (the panel has just started), for playlistRequest.
func (h *Handler) loadPlaylist(ctx context.Context, fileID int64) {
	pid, err := h.st.PlaylistProvider(ctx, fileID)
	if err != nil || pid == 0 || h.prov.Cached(pid) != nil {
		return
	}
	p, err := h.st.ProviderByID(ctx, pid)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_, _ = h.prov.Playlist(ctx, p, false) // a failure shows at the provider; the link goes back without them
}

// playlistRequest is the User-Agent and Referer a provider's playlist gives a
// link (none when it says nothing, or the playlist cannot be had).
func (h *Handler) playlistRequest(providerID int64, url string) store.SourceRequest {
	if pl := h.prov.Cached(providerID); pl != nil {
		for i := range pl.Entries {
			if e := &pl.Entries[i]; e.URL == url {
				return store.SourceRequest{UserAgent: e.UserAgent, Referer: e.Referer}
			}
		}
	}
	return store.SourceRequest{}
}

func (h *Handler) deleteTitleSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	if err := h.st.DeleteSource(r.Context(), id); err != nil {
		h.titleFail(w, r, err)
		return
	}
	h.vod.Invalidate()
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) titleLanguages(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	l, err := h.st.TitleLanguages(r.Context(), id, provider.EntryKey)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, l)
}

func (h *Handler) splitTitle(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	ids, err := h.st.SplitTitle(r.Context(), id, provider.EntryKey)
	if errors.Is(err, store.ErrInvalid) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.title_one_language")
		return
	}
	if err != nil {
		h.titleFail(w, r, err)
		return
	}
	h.vod.Invalidate()
	h.vod.Wake()
	h.log.Info("log.title_split", "item", strconv.FormatInt(id, 10), "n", strconv.Itoa(len(ids)), "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, map[string]any{"item_ids": ids})
}
