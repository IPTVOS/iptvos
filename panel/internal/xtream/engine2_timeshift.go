package xtream

import (
	"context"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TimeshiftEngine is a StreamEngine that also serves catch-up (#31): the
// recording lives on the channel's timeshift server.
type TimeshiftEngine interface {
	// TimeshiftURL checks the line's limit as PlayURL does and returns the
	// timeshift server's catch-up URL (start, minutes) with a token.
	TimeshiftURL(ctx context.Context, line int64, maxConn int, ip string, channel int64, start time.Time, minutes int, hls bool) (url string, limited bool, err error)
}

// engine2Timeshift sends an authorized line's catch-up viewer of live
// channel s to its recording on the stream servers.
func (h *Handler) engine2Timeshift(w http.ResponseWriter, r *http.Request, u *store.User, s *store.Stream, start time.Time, minutes int) {
	te, ok := h.engine2.(TimeshiftEngine)
	if h.engine2 == nil || !ok || s.StreamType != "live" {
		w.Header().Set("Retry-After", "60")
		httpx.Text(w, r, h.b, http.StatusServiceUnavailable, "error.archive_unavailable")
		return
	}
	hls, err := lineFormat(r, u, timeshiftHLS(r), timeshiftNamed(r))
	if err != nil {
		h.formatRefused(w, r, u)
		return
	}
	if headAnswer(w, r, hls) {
		return
	}
	maxConn := u.MaxConnections
	if u.Kind == "restream" {
		maxConn = 0
	}
	w.Header().Set("Cache-Control", "no-store")
	dest, limited, err := te.TimeshiftURL(playCtx(r, u), u.ID, maxConn, httpx.ClientIP(r), s.ID, start, minutes, hls)
	switch {
	case limited:
		h.limitReached(w, r, u)
	case err != nil:
		h.log.Warn("log.timeshift_failed", "stream", s.Slug, "error", err.Error())
		w.Header().Set("Retry-After", "60")
		httpx.Text(w, r, h.b, http.StatusServiceUnavailable, "error.archive_unavailable")
	default:
		h.log.Info("log.timeshift", "user", u.Username, "stream", s.Slug, "start", start.In(h.loc()).Format("2006-01-02 15:04"), "minutes", strconv.Itoa(minutes))
		h.played(r, u)
		http.Redirect(w, r, dest, http.StatusFound)
	}
}

// timeshiftHLS: the client asked for an HLS playlist (a .m3u8 name, or
// format/output m3u8 or hls on timeshift.php).
func timeshiftHLS(r *http.Request) bool {
	if name := path.Base(r.URL.Path); strings.EqualFold(path.Ext(name), ".m3u8") || strings.EqualFold(name, "m3u8") { // …/m3u8: a /play/ link
		return true
	}
	q := r.URL.Query()
	for _, k := range []string{"format", "output"} {
		if v := strings.ToLower(q.Get(k)); v == "m3u8" || v == "hls" {
			return true
		}
	}
	return false
}

// timeshiftNamed: the request names the format of its answer (a file name
// with an extension, or format/output on timeshift.php).
func timeshiftNamed(r *http.Request) bool {
	q := r.URL.Query()
	return path.Ext(path.Base(r.URL.Path)) != "" && path.Base(r.URL.Path) != "timeshift.php" || q.Get("format") != "" || q.Get("output") != "" || timeshiftHLS(r)
}
