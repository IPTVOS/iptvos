package xtream

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// StreamEngine is the stream engine (package streamlink): a live channel's
// viewer is sent to one of its stream servers with a viewer token.
type StreamEngine interface {
	// PlayURL checks the line's limit (maxConn 0: none) and returns the
	// stream server's URL with a token; limited: no connection left.
	PlayURL(ctx context.Context, line int64, maxConn int, ip string, channel int64, hls bool) (url string, limited bool, err error)
}

// SetStreamEngine plugs in the stream engine.
func (h *Handler) SetStreamEngine(e StreamEngine) { h.engine2 = e }

// engine2Live sends an authorized line's viewer of channel s to a stream
// server; without the engine (or for a stream that is no channel) it says
// that no stream server can take it.
func (h *Handler) engine2Live(w http.ResponseWriter, r *http.Request, u *store.User, s *store.Stream) {
	if h.engine2 == nil || s.StreamType != "live" {
		w.Header().Set("Retry-After", "10")
		httpx.Text(w, r, h.b, http.StatusServiceUnavailable, "error.stream_server_unavailable")
		return
	}
	format := h.set.Get().DeliveryFor(s.Delivery).Format(streamExt(r))
	if isSTB(r) && boxAgent(r) && !scriptPlayer(r) {
		format = "ts" // old boxes play MPEG-TS
	}
	if hls, err := lineFormat(r, u, format != "ts", streamExt(r) != ""); err != nil {
		h.formatRefused(w, r, u)
		return
	} else if hls != (format != "ts") { // the format the line may have
		if format = "ts"; hls {
			format = h.set.Get().DeliveryFor(s.Delivery).Format("m3u8")
		}
	}
	if headAnswer(w, r, format != "ts") {
		return
	}
	maxConn := u.MaxConnections
	if u.Kind == "restream" {
		maxConn = 0
	}
	w.Header().Set("Cache-Control", "no-store")
	if h.channelOut(s.ID) && h.outClip(w, r, u, func() bool { return h.channelOut(s.ID) }) {
		return
	}
	if s.StoppedAt != nil { // no server has it; the web player says so, a box shows the picture of a channel that is off
		if end := time.Now().Add(time.Minute); webPlayer(r) || !h.outClip(w, r, u, func() bool { return time.Now().Before(end) }) {
			httpx.Text(w, r, h.b, http.StatusForbidden, "error.channel_stopped")
		}
		return
	}
	dest, limited, err := h.engine2.PlayURL(playCtx(r, u), u.ID, maxConn, httpx.ClientIP(r), s.ID, format != "ts")
	switch {
	case limited:
		h.limitReached(w, r, u)
	case errors.As(err, new(interface{ ProviderBusy() })): // a Direct Stream channel's provider is full (#114)
		w.Header().Set("Retry-After", "10")
		httpx.Text(w, r, h.b, http.StatusServiceUnavailable, "error.provider_connections_full")
	case err != nil:
		h.log.Warn("log.request_failed", "method", r.Method, "path", httpx.LogPath(r), "error", err.Error())
		if end := time.Now().Add(time.Minute); h.outClip(w, r, u, func() bool { return time.Now().Before(end) }) {
			return
		}
		w.Header().Set("Retry-After", "10")
		httpx.Text(w, r, h.b, http.StatusServiceUnavailable, "error.stream_server_unavailable")
	default:
		h.played(r, u)
		http.Redirect(w, r, liveEdge(dest, u, format), http.StatusFound)
	}
}

// played starts the time of a line made with an activation code: it is on its
// way to its first picture. A stream server lets a line in by itself while
// the panel is away: what still plays when the panel is back is started by
// the statistics (stats/engine.go), what ended before is not.
func (h *Handler) played(r *http.Request, u *store.User) {
	if u.StartHours == nil || r.Method == http.MethodHead {
		return
	}
	ctx := context.WithoutCancel(r.Context()) // a player that hangs up at once has its address all the same
	if _, err := h.st.StartLines(ctx, []int64{u.ID}); err != nil {
		h.log.Warn("log.request_failed", "method", r.Method, "path", httpx.LogPath(r), "error", err.Error())
		return
	}
	_ = h.c.DropUser(ctx, u)
}

// headAnswer answers a HEAD request for a stream the line may play with its
// type. It is not sent on: the viewer token of a stream server's address
// would count as a connection of the line until it runs out.
func headAnswer(w http.ResponseWriter, r *http.Request, hls bool) bool {
	if r.Method != http.MethodHead {
		return false
	}
	typ := "video/mp2t"
	if hls {
		typ = "application/vnd.apple.mpegurl"
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	return true
}

// engine2Link is the stream server's MPEG-TS address with a viewer token
// for a client that cannot follow a redirect (a portal's create_link, used
// right before playing: the token lives 30 s); "" when the line has no
// connection left or no server can take it (the panel address then answers).
func (h *Handler) engine2Link(r *http.Request, u *store.User, s *store.Stream) string {
	if isSTBApp(r) {
		return "" // a portal app asks from its vendor's servers: the token would name their address, not the TV's
	}
	if s.StoppedAt != nil || u.Kind != "restream" && h.channelOut(s.ID) {
		return "" // the panel address shows the clip
	}
	maxConn := u.MaxConnections
	if u.Kind == "restream" {
		maxConn = 0
	}
	dest, limited, err := h.engine2.PlayURL(playscheme.NoWait(playCtx(r, u)), u.ID, maxConn, httpx.ClientIP(r), s.ID, false)
	if limited || err != nil {
		return ""
	}
	h.played(r, u)
	return liveEdge(dest, u, "ts")
}

// liveEdge marks the MPEG-TS address of a restreamer's line: it passes the
// channel on, so it begins at the newest keyframe and gets no start buffer
// (the seconds would come twice at every reconnect). The stream server reads
// the mark; an older one ignores it.
func liveEdge(dest string, u *store.User, format string) string {
	if u.Kind != "restream" || format != "ts" {
		return dest
	}
	return dest + "&edge=1"
}

// playCtx is the request's context with the line's playback address
// setting and what is known of the player (#192): the stream server's
// HTTPS address for players that handle TLS, its HTTP one for old boxes
// and unknown players.
func playCtx(r *http.Request, u *store.User) context.Context {
	ctx := r.Context()
	if r.Method == http.MethodHead {
		ctx = playscheme.Probe(ctx)
	}
	ctx = playscheme.WithAgent(ctx, r.UserAgent())
	return playscheme.With(ctx, u.PlayScheme, playscheme.Classify(r, httpx.Scheme(r) == "https", isSTB(r)))
}
