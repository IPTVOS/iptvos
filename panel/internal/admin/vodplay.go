package admin

import (
	"io"
	"net/http"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Watching library titles in the panel:
//
//	GET /api/admin/vod/items/{id}/play?episode_id=   the best file of a movie or an episode
//
// The panel fetches a remote title's file and hands it on with Range, so
// the admin's player can seek – same origin as the panel page (an HTTPS
// page may not load a plain-HTTP source).

var vodPlayClient = &http.Client{} // no timeout: a film streams for hours

func (h *Handler) playItem(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 || h.vod == nil {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	ep, _ := strconv.ParseInt(r.URL.Query().Get("episode_id"), 10, 64)
	if ep > 0 { // the episode's file, not the series' best one
		id = 0
	}
	link, _, err := h.vod.PlayTarget(r.Context(), id, ep) // a remote title's source
	if err != nil {
		h.fail(w, r, err)
		return
	}
	up, err := http.NewRequestWithContext(r.Context(), r.Method, link, nil)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	for _, k := range []string{"Range", "If-Range"} {
		if v := r.Header.Get(k); v != "" {
			up.Header.Set(k, v)
		}
	}
	up.Header.Set("User-Agent", "IPTVOS-panel-preview")
	resp, err := vodPlayClient.Do(up)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for _, k := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified"} {
		if v := resp.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
