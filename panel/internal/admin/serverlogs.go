package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/internal/engine/logring"
	"github.com/IPTVOS/iptvos/internal/engine/logsafe"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// The last log lines of the panel and of each stream server's agent
// (Settings › Maintenance › Logs), for who may see the servers:
//
//	GET /api/admin/server-logs/sources                 the panel and the stream servers
//	GET /api/admin/server-logs?source=&level=&q=       source: "panel" or a server's id
//
// The lines are kept without access data (logring, logsafe.Scrub). The
// addresses in them are shown to the owner, admins and staff that may see
// the connections; everybody else gets them hidden.
func (h *Handler) registerServerLogs(mux *http.ServeMux) {
	view := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("viewer", f) }
	mux.HandleFunc("GET /api/admin/server-logs/sources", view(h.logSources))
	mux.HandleFunc("GET /api/admin/server-logs", view(h.serverLogs))
}

// LogEngine is what the Logs page needs of the stream engine.
type LogEngine interface {
	LogServers() []streamlink.LogServer
	AgentLogs(ctx context.Context, id uint32, f streamlink.LogFilter) ([]uplink.LogLine, error)
}

// SetLogRing gives the panel's own last log lines.
func (h *Handler) SetLogRing(r *logring.Ring) { h.logRing = r }

// seesAddresses: the role may read network addresses in a log.
func seesAddresses(p *adminauth.Principal) bool {
	if p == nil {
		return false
	}
	switch p.Role {
	case "owner", "admin":
		return true
	case "staff":
		return p.Sees("connections")
	}
	return false
}

// seesNames: the role may read the names of lines and accounts in a log.
func seesNames(p *adminauth.Principal) bool {
	if p == nil {
		return false
	}
	return p.Role == "owner" || p.Role == "admin" || p.Role == "viewer" || (p.Role == "staff" && p.Sees("lines"))
}

func (h *Handler) logSources(w http.ResponseWriter, r *http.Request) {
	servers := []streamlink.LogServer{}
	if e, ok := h.engine2.(LogEngine); ok {
		servers = e.LogServers()
		sort.Slice(servers, func(i, j int) bool { return servers[i].ID < servers[j].ID })
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"panel": h.logRing != nil, "servers": servers, "addresses": seesAddresses(principal(r)), "names": seesNames(principal(r)),
		"kept": logring.Size, "shown": logring.MaxRead})
}

type logLineView struct {
	At    time.Time `json:"at"`
	Level string    `json:"level"`
	Text  string    `json:"text"`
}

func (h *Handler) serverLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	level := q.Get("level")
	switch level {
	case "", "debug", "info", "warn", "error":
	default:
		h.badRequest(w, r, "level: debug, info, warn or error")
		return
	}
	text := strings.TrimSpace(q.Get("q"))
	if utf8.RuneCountInString(text) > 100 {
		h.badRequest(w, r, "q: at most 100 characters")
		return
	}
	// who may not see everything searches what is shown, not what was kept:
	// a search must not tell whether a hidden name or address stands there
	p := principal(r)
	addresses, names := seesAddresses(p), seesNames(p)
	ask := text
	if !addresses || !names {
		ask = ""
	}
	lines, err := h.logLines(r.Context(), q.Get("source"), level, ask)
	switch {
	case errors.Is(err, errNoLogSource):
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	case errors.Is(err, streamlink.ErrLogsUnsupported):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.logs_unsupported")
		return
	case err != nil: // not connected, or no answer in time
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.stream_server_unavailable")
		return
	}
	out := lines[:0]
	for _, l := range lines {
		if names {
			l.Text = logsafe.Names(l.Text, nil)
		} else {
			l.Text = logsafe.NoNames(l.Text)
		}
		if !addresses {
			l.Text = logsafe.Hidden(l.Text)
		}
		if ask == "" && text != "" && !strings.Contains(strings.ToLower(l.Text), strings.ToLower(text)) {
			continue
		}
		out = append(out, l)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"lines": out, "addresses": addresses, "names": names})
}

var errNoLogSource = errors.New("no such log")

// logLines reads the newest lines of the panel's or a server's log, oldest first.
func (h *Handler) logLines(ctx context.Context, source, level, text string) ([]logLineView, error) {
	out := []logLineView{}
	if source == "panel" || source == "" {
		if h.logRing == nil {
			return nil, errNoLogSource
		}
		for _, l := range h.logRing.Read(logring.Filter{Level: level, Contains: text}) {
			out = append(out, logLineView{At: l.At, Level: l.Level, Text: l.Text})
		}
		return out, nil
	}
	id, err := strconv.ParseUint(source, 10, 32)
	e, ok := h.engine2.(LogEngine)
	if err != nil || !ok {
		return nil, errNoLogSource
	}
	lines, err := e.AgentLogs(ctx, uint32(id), streamlink.LogFilter{Level: level, Contains: text, Limit: logring.MaxRead})
	if err != nil {
		return nil, err
	}
	for _, l := range lines {
		out = append(out, logLineView{At: l.At, Level: l.Level, Text: l.Text})
	}
	return out, nil
}

func jsonText(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}
