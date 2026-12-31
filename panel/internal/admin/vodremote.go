package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

//	POST   /api/admin/vod/libraries/{id}/titles  {titles: [store.RemoteTitle]} → store.RemoteResult
//	DELETE /api/admin/vod/items/{id}              a remote title
//
// Remote titles (migration 0124): movies and series of a library with
// source 'remote' are URLs – added here by hand or by a migration from
// another panel. At most 2000 titles per call; URLs must be http(s).

const maxRemoteTitles = 2000

func (h *Handler) addRemoteTitles(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in struct {
		Titles []store.RemoteTitle `json:"titles"`
	}
	// room for a few thousand episodes with their overviews
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<20)).Decode(&in); err != nil {
		h.badRequest(w, r, "bad JSON: "+err.Error())
		return
	}
	if len(in.Titles) == 0 || len(in.Titles) > maxRemoteTitles {
		h.badRequest(w, r, "1 to 2000 titles per call")
		return
	}
	for i := range in.Titles {
		if msg := checkRemoteTitle(&in.Titles[i]); msg != "" {
			h.badRequest(w, r, msg)
			return
		}
	}
	res, err := h.st.UpsertRemoteTitles(r.Context(), id, in.Titles)
	if errors.Is(err, store.ErrNotRemote) {
		h.badRequest(w, r, "the library holds scanned files; remote titles need a library with source remote")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.vod.Wake() // metadata for the new titles
	httpx.JSON(w, http.StatusOK, res)
}

// checkRemoteTitle trims a title and says what is wrong with it ("" = fine).
func checkRemoteTitle(t *store.RemoteTitle) string {
	t.Title = strings.TrimSpace(t.Title)
	t.Key = strings.TrimSpace(t.Key)
	if t.Title == "" || len(t.Title) > 300 {
		return "every title needs a name (max 300 characters)"
	}
	if len(t.Key) > 200 || hasControl(t.Key) || hasControl(t.Title) {
		return "bad key or title: " + t.Title
	}
	if t.URL != "" && !store.ValidSourceURL(t.URL) {
		return "bad URL for " + t.Title
	}
	if len(t.Episodes) > 5000 {
		return "too many episodes for " + t.Title
	}
	for i := range t.Episodes {
		e := &t.Episodes[i]
		e.Title = strings.TrimSpace(e.Title)
		if e.URL == "" || !store.ValidSourceURL(e.URL) || e.Season < 0 || e.Season > 1000 || e.Episode < 0 || e.Episode > 10000 || len(e.Title) > 300 {
			return "bad episode in " + t.Title
		}
	}
	if !validLogo(t.Poster) || !validLogo(t.Backdrop) {
		return "bad poster or backdrop for " + t.Title
	}
	return ""
}

func (h *Handler) deleteRemoteTitle(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	if err := h.st.DeleteRemoteTitle(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	h.vod.Invalidate()
	w.WriteHeader(http.StatusNoContent)
}
