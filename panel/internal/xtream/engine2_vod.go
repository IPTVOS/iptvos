package xtream

import (
	"context"
	"errors"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/statusclip"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// VODEngine is the 2.0 engine's VOD part (streamlink.Engine.VODPlayURL): a
// movie or an episode with a ready file on the stream servers plays from
// there with a VOD token; found is false when it has none. hls asks for
// the file's HLS VOD (with its subtitle renditions) when it has one.
type VODEngine interface {
	VODPlayURL(ctx context.Context, line int64, maxConn int, ip string, itemID, episodeID int64, hls bool) (url string, limited, found bool, err error)
}

// engine2VOD sends an authorized line's viewer of a library title to a
// stream server when the title has a ready file there; false when it has
// none (a remote title: the source or the panel's relay plays it).
func (h *Handler) engine2VOD(w http.ResponseWriter, r *http.Request, u *store.User, itemID, episodeID int64) bool {
	ve, ok := h.engine2.(VODEngine)
	if h.engine2 == nil || !ok {
		return h.engineOnly(w, r, itemID, episodeID)
	}
	maxConn := u.MaxConnections
	if u.Kind == "restream" {
		maxConn = 0
	}
	dest, limited, found, err := ve.VODPlayURL(playCtx(r, u), u.ID, maxConn, httpx.ClientIP(r), itemID, episodeID, streamExt(r) == "m3u8")
	if !found {
		return h.engineOnly(w, r, itemID, episodeID)
	}
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case limited:
		if !h.statusClip(w, r, statusclip.Limit) {
			httpx.Text(w, r, h.b, http.StatusForbidden, "error.max_connections")
		}
	case errors.As(err, new(interface{ ProviderBusy() })): // a playlist title's provider is full
		w.Header().Set("Retry-After", "10")
		httpx.Text(w, r, h.b, http.StatusServiceUnavailable, "error.provider_connections_full")
	case err != nil:
		h.log.Warn("log.request_failed", "method", r.Method, "path", httpx.LogPath(r), "error", err.Error())
		w.Header().Set("Retry-After", "10")
		httpx.Text(w, r, h.b, http.StatusServiceUnavailable, "error.stream_server_unavailable")
	default:
		if r.Method != http.MethodHead {
			go h.countPlay(u.ID, itemID, episodeID)
		}
		http.Redirect(w, r, dest, http.StatusFound)
	}
	return true
}

// engineOnly answers 503 for a title whose only files are on the stream
// servers (engine://) when they cannot play it now (the engine is off, its
// file not listed yet after a panel start, its home server deleted).
func (h *Handler) engineOnly(w http.ResponseWriter, r *http.Request, itemID, episodeID int64) bool {
	var only bool
	err := h.st.Pool().QueryRow(r.Context(), `SELECT COALESCE(bool_and(source_url LIKE 'engine://%'), false) FROM vod_files
		WHERE ($1 > 0 AND item_id = $1 AND episode_id IS NULL) OR ($2 > 0 AND episode_id = $2)`, itemID, episodeID).Scan(&only)
	if err != nil || !only {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Retry-After", "10")
	httpx.Text(w, r, h.b, http.StatusServiceUnavailable, "error.stream_server_unavailable")
	return true
}

// engine2VODLink is the stream server's address of a movie (itemID) or an
// episode (episodeID) with a VOD token, for a portal's create_link (the box
// plays it right away: the token lives 30 s), as engine2Link is for live;
// "" when the title has no ready file on the stream servers, the line may
// not play it, has no connection left or no server can take it: the panel
// address answers then (and says why). The play is counted here, as the
// panel does not see the request.
func (h *Handler) engine2VODLink(r *http.Request, u *store.User, itemID, episodeID int64) string {
	ve, ok := h.engine2.(VODEngine)
	if h.engine2 == nil || !ok || isSTBApp(r) {
		return "" // a portal app asks from its vendor's servers: the token would name their address, not the TV's
	}
	if !h.libraryAccess(r.Context(), u, itemID, episodeID) {
		return ""
	}
	maxConn := u.MaxConnections
	if u.Kind == "restream" {
		maxConn = 0
	}
	dest, limited, found, err := ve.VODPlayURL(playscheme.NoWait(playCtx(r, u)), u.ID, maxConn, httpx.ClientIP(r), itemID, episodeID, false)
	if !found || limited || err != nil {
		return ""
	}
	go h.countPlay(u.ID, itemID, episodeID)
	return dest
}
