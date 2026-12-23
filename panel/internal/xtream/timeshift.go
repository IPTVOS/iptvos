package xtream

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Catch-up (timeshift) in the Xtream Codes formats IPTV apps use:
//
//	GET /timeshift/{user}/{pass}/{minutes}/{YYYY-MM-DD:HH-MM}/{stream_id}.ts
//	GET /streaming/timeshift.php?username=&password=&stream=&start=&duration=
//
// The start time is in the panel's timezone. The viewer is sent to the
// channel's recording on its timeshift server with a token
// (engine2_timeshift.go); watching counts as a connection of the line like
// live TV.

const (
	maxShiftMinutes = 24 * 60
	connRefresh     = 20 * time.Second
)

var startLayouts = []string{"2006-01-02:15-04", "2006-01-02:15-04-05", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02T15:04"}

func (h *Handler) parseShiftStart(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 1e9 {
		return time.Unix(n, 0), true
	}
	for _, l := range startLayouts {
		if t, err := time.ParseInLocation(l, v, h.loc()); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func (h *Handler) timeshiftPath(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	h.timeshift(w, r, r.PathValue("username"), r.PathValue("password"),
		strings.TrimSuffix(file, path.Ext(file)), r.PathValue("start"), r.PathValue("minutes"), timeshiftFormat(path.Ext(file)))
}

func (h *Handler) timeshiftPHP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	format := q.Get("format")
	if format == "" {
		format = q.Get("output")
	}
	h.timeshift(w, r, q.Get("username"), q.Get("password"), q.Get("stream"), q.Get("start"), q.Get("duration"), timeshiftFormat(format))
}

// timeshiftFormat is the container of a catch-up answer from what the client
// asked for (a file extension or a format parameter): "fmp4" only when it
// named fragmented MP4, else "ts".
func timeshiftFormat(ask string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ask), ".")) {
	case "mp4", "fmp4", "m4s", "m4v":
		return "fmp4"
	}
	return "ts"
}

func (h *Handler) timeshift(w http.ResponseWriter, r *http.Request, user, pass, streamID, startStr, minutesStr, format string) {
	if !h.gate(w, r) {
		return
	}
	u, r, err := h.authenticate(r, user, pass)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if isSTB(r) && boxAgent(r) {
		format = "ts" // MAG 250/254/256: their player cannot do fMP4, whatever the link says
	}
	id, err1 := strconv.ParseInt(streamID, 10, 64)
	minutes, err2 := strconv.Atoi(minutesStr)
	start, ok := h.parseShiftStart(startStr)
	if err1 != nil || err2 != nil || !ok || minutes <= 0 {
		httpx.Text(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	h.serveTimeshift(w, r, u, id, start, minutes, format)
}

// archiveRange tells whether a range of a channel's archive can be asked for:
// the channel records, and start lies within the archive window (what was
// actually recorded is checked when it plays). false also for an unknown
// channel; the error is the store's (ErrNotFound) or nil.
func (h *Handler) archiveRange(ctx context.Context, u *store.User, id int64, start, now time.Time) (*store.Stream, bool, error) {
	s, err := h.st.StreamForUser(ctx, u.ID, id)
	if err != nil {
		return nil, false, err
	}
	if s.StreamType != "live" || s.ArchiveDays <= 0 || !s.EngineOptions.Recorded() { // a channel that may not be recorded has no archive (#102)
		return s, false, nil
	}
	if start.After(now) || start.Before(now.Add(-time.Duration(s.ArchiveDays)*24*time.Hour)) {
		return s, false, nil
	}
	return s, true, nil
}

// serveTimeshift plays a range of a channel's archive to an authenticated
// line: the classic timeshift URLs and the app's sealed catch-up links end
// up here.
func (h *Handler) serveTimeshift(w http.ResponseWriter, r *http.Request, u *store.User, id int64, start time.Time, minutes int, format string) {
	if minutes <= 0 {
		httpx.Text(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	minutes = min(minutes, maxShiftMinutes)
	now := time.Now()
	s, ok, err := h.archiveRange(r.Context(), u, id, start, now)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !ok) {
		httpx.Text(w, r, h.b, http.StatusNotFound, "error.no_archive")
		return
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	h.engine2Timeshift(w, r, u, s, start, minutes) // the stream engine's recording server
}

// archiveFlags are the XC fields of a live stream.
func archiveFlags(s store.Stream) (int, int) {
	if s.ArchiveDays > 0 && s.EngineOptions.Recorded() { // a channel that may not be recorded has no catch-up (#102)
		return 1, s.ArchiveDays
	}
	return 0, 0
}
