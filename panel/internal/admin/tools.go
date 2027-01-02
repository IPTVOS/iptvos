package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// Quick tools: maintenance in one click, each showing first how many things it
// touches (admin and owner):
//
//	GET  /api/admin/tools?days=&unused_days=  every tool with its count
//	GET  /api/admin/tools/{key}/preview?days= what it would touch, by name → {items, total, at}
//	POST /api/admin/tools/{key}              {days?, ids?, at?} run it → {affected}
//	     (ids: only these of its targets – what the preview showed)
//
// The tools that delete lines (store/linetools.go) ask for more: the right to
// write lines besides this page's, days of at least toolView.MinDays, and a
// run names what its preview showed: ids, or at, the preview's time, when the
// list was too long to show – nothing that became a target afterwards is
// taken. Each line is deleted by a statement that checks the tool's condition
// again. Their counts are cached for a minute and counted by one request at a
// time; a count that failed is an error in the list, never a 0.
func (h *Handler) registerTools(mux *http.ServeMux) {
	p := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", next) }
	mux.HandleFunc("GET /api/admin/tools", p(h.listTools))
	mux.HandleFunc("GET /api/admin/tools/{key}/preview", p(h.previewTool))
	mux.HandleFunc("POST /api/admin/tools/{key}", p(h.runTool))
}

type toolView struct {
	Key   string `json:"key"`
	Group string `json:"group"` // channels | lines | library | security
	Count int    `json:"count"` // -1: not countable in advance, being counted, or failed (Error)
	Days  bool   `json:"days,omitempty"`
	// MinDays: the fewest days it takes (Days).
	MinDays int `json:"min_days,omitempty"`
	// Pending: another request counts it right now. Error: the count failed.
	Pending bool `json:"pending,omitempty"`
	Error   bool `json:"error,omitempty"`
	// NoRight: the caller may see it but not run it (it deletes lines).
	NoRight bool `json:"no_right,omitempty"`
}

// toolMinDays: what "more than … days ago" is at least. A line nobody used
// for a day or two is no line nobody uses.
func toolMinDays(key string) int {
	if key == "delete_unused_lines" {
		return 7
	}
	return 1
}

// toolDaysOf reads the days of a tool; false: not a number of days it takes.
func toolDaysOf(key, raw string) (int, bool) {
	if raw == "" {
		return toolDays, true
	}
	d, err := strconv.Atoi(raw)
	return d, err == nil && d >= toolMinDays(key) && d <= 3650
}

// lineTool is the tool of key that deletes lines ("": none).
func lineTool(key string) store.LineTool {
	switch t := store.LineTool(key); t {
	case store.ToolExpiredLines, store.ToolExpiredTrials, store.ToolTestLines, store.ToolUnusedLines:
		return t
	}
	return ""
}

// mayDeleteLines: the caller may write lines (a staff account's right, an API
// key's scope), which a tool that deletes lines needs besides this page's right.
func mayDeleteLines(r *http.Request) bool {
	p := principal(r)
	return p.Writes("lines") && p.KeyMay(adminauth.ScopeLinesWrite)
}

// toolCounts holds the counts of the tools that delete lines: each asks the
// whole lines table, and the page asks again every 30 seconds.
type toolCounts struct {
	mu sync.Mutex
	m  map[string]*toolCount
}

type toolCount struct {
	n       int
	err     error
	at      time.Time
	running bool
}

const toolCountTTL = time.Minute

// count is the cached count of key, counted by run when it is older than a
// minute; pending: another request counts it now and none is known yet.
func (c *toolCounts) count(key string, run func() (int, error)) (n int, pending bool, err error) {
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]*toolCount{}
	}
	e := c.m[key]
	if e == nil {
		e = &toolCount{}
		c.m[key] = e
	}
	if e.running || (!e.at.IsZero() && time.Since(e.at) < toolCountTTL) {
		n, err, pending = e.n, e.err, e.at.IsZero()
		c.mu.Unlock()
		return n, pending, err
	}
	e.running = true
	c.mu.Unlock()
	n, err = run()
	c.mu.Lock()
	e.n, e.err, e.at, e.running = n, err, time.Now(), false
	c.mu.Unlock()
	return n, false, err
}

// forget drops the counts: a tool ran.
func (c *toolCounts) forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.m {
		if !e.running {
			delete(c.m, k)
		}
	}
}

// toolDays is the default age for "expired more than … days ago".
const toolDays = 30

var toolOrder = []toolView{
	{Key: "restart_down", Group: "channels"},
	{Key: "check_problems", Group: "channels"},
	{Key: "restart_no_av", Group: "channels"},
	{Key: "disable_duplicates", Group: "channels"},
	{Key: "delete_empty_categories", Group: "channels"},
	{Key: "delete_expired_lines", Group: "lines", Days: true},
	{Key: "delete_expired_trials", Group: "lines"},
	{Key: "delete_test_lines", Group: "lines"},
	{Key: "delete_unused_lines", Group: "lines", Days: true},
	{Key: "kick_inactive_lines", Group: "lines"},
	{Key: "reset_isp_locks", Group: "lines"},
	{Key: "refresh_epg", Group: "library"},
	{Key: "fetch_metadata", Group: "library"},
	{Key: "flush_bans", Group: "security"},
}

func (h *Handler) listTools(w http.ResponseWriter, r *http.Request) {
	out := make([]toolView, 0, len(toolOrder))
	for _, t := range toolOrder {
		raw := r.URL.Query().Get("days")
		if t.Key == "delete_unused_lines" {
			raw = r.URL.Query().Get("unused_days")
		}
		days, ok := toolDaysOf(t.Key, raw)
		if t.Days {
			t.MinDays = toolMinDays(t.Key)
			if !ok {
				httpx.Error(w, r, h.b, http.StatusBadRequest, "error.tool_days", "n", strconv.Itoa(t.MinDays))
				return
			}
		}
		var err error
		if lineTool(t.Key) != "" {
			t.NoRight = !mayDeleteLines(r)
			t.Count, t.Pending, err = h.toolCounts.count(t.Key+"/"+strconv.Itoa(days), func() (int, error) {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
				defer cancel()
				ids, _, err := h.toolTargets(ctx, t.Key, days, time.Now())
				return len(ids), err
			})
		} else {
			var ids []int64
			ids, t.Count, err = h.toolTargets(r.Context(), t.Key, days, time.Now())
			if ids != nil {
				t.Count = len(ids)
			}
		}
		if err != nil {
			h.log.Warn("log.tool_failed", "tool", t.Key, "error", err.Error())
			t.Count, t.Error = -1, true
		} else if t.Pending {
			t.Count = -1
		}
		out = append(out, t)
	}
	httpx.JSON(w, http.StatusOK, out)
}

// toolTargets lists what a tool would touch (ids), or only a count (-1:
// unknown). at: the time the list is of (now, or the time of the preview a
// run follows). An error is an error: a tool that cannot tell touches nothing.
func (h *Handler) toolTargets(ctx context.Context, key string, days int, at time.Time) ([]int64, int, error) {
	switch key {
	case "restart_down", "check_problems", "restart_no_av":
		channels, err := h.st.ChannelsToRun(ctx) // stopped from the panel: they stay down until Start
		if err != nil {
			return nil, 0, err
		}
		var live map[int64]streamlink.ChannelLive
		var kept map[int64]bool
		if h.engine2 != nil { // the stream servers' reports (#82)
			live, kept = h.engine2.LiveChannels(), h.engine2.KeptRunning()
		}
		ids := []int64{}
		for _, c := range channels {
			running := live[c.ID].Online
			switch {
			case key == "restart_down" && (c.ArchiveDays > 0 || kept[c.ID]) && !running: // Live channels, by their mode or their catch-up
				ids = append(ids, c.ID)
			case key == "restart_no_av" && running && noSoundOrPicture(live[c.ID]):
				ids = append(ids, c.ID)
			case key == "check_problems" && !running && (c.Health == "failing" || c.Health == "dead"):
				ids = append(ids, c.ID)
			}
		}
		return ids, 0, nil
	case "disable_duplicates":
		ids, err := h.st.DuplicateStreams(ctx)
		if err != nil {
			return nil, 0, err
		}
		return ids, 0, nil
	case "delete_empty_categories":
		cats, err := h.st.ListCategories(ctx)
		if err != nil {
			return nil, 0, err
		}
		ids := []int64{}
		for _, c := range cats {
			if c.StreamCount == 0 && c.Type == "live" {
				ids = append(ids, int64(c.ID))
			}
		}
		return ids, 0, nil
	case "delete_expired_lines", "delete_expired_trials", "delete_test_lines", "delete_unused_lines":
		ids, err := h.st.ToolLines(ctx, lineTool(key), at, days)
		if err != nil {
			return nil, 0, err
		}
		if key == "delete_test_lines" || key == "delete_unused_lines" { // and nobody watches on it now
			if ids, err = h.notWatching(ctx, ids); err != nil {
				return nil, 0, err
			}
		}
		return ids, 0, nil
	case "reset_isp_locks":
		ids, err := h.st.ISPLockedLines(ctx)
		if err != nil {
			return nil, 0, err
		}
		return ids, 0, nil
	case "kick_inactive_lines":
		conns, err := h.auth.AllActiveConnections(ctx) // the stream servers' viewers too
		if err != nil {
			return nil, 0, err
		}
		watching := make([]int64, 0, len(conns))
		for id, n := range conns {
			if n > 0 {
				watching = append(watching, id)
			}
		}
		lines, err := h.st.LinesOf(ctx, nil, watching)
		if err != nil {
			return nil, 0, err
		}
		runs, err := h.st.RunningLines(ctx, nil, watching, auth.SuspendedOwner)
		if err != nil {
			return nil, 0, err
		}
		mayWatch := map[int64]bool{}
		for _, l := range runs {
			mayWatch[l.ID] = true
		}
		ids := []int64{}
		for _, l := range lines {
			if !mayWatch[l.ID] {
				ids = append(ids, l.ID)
			}
		}
		return ids, 0, nil
	case "refresh_epg":
		srcs, err := h.st.ListEPGSources(ctx)
		if err != nil {
			return nil, 0, err
		}
		ids := []int64{}
		for _, s := range srcs {
			if s.Enabled {
				ids = append(ids, int64(s.ID))
			}
		}
		return ids, 0, nil
	case "fetch_metadata":
		return nil, -1, nil
	case "flush_bans":
		bans, err := h.c.Bans(ctx)
		if err != nil {
			return nil, 0, err
		}
		return make([]int64, len(bans)), 0, nil
	}
	return []int64{}, 0, nil
}

func (h *Handler) runTool(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	known := false
	hasDays := false
	for _, t := range toolOrder {
		known = known || t.Key == key
		hasDays = hasDays || t.Key == key && t.Days
	}
	if !known {
		http.NotFound(w, r)
		return
	}
	var in struct {
		Days *int       `json:"days"`
		IDs  []int64    `json:"ids"`
		At   *time.Time `json:"at"`
	}
	_ = decode(w, r, &in)
	days := toolDays
	if in.Days != nil && hasDays {
		if days = *in.Days; days < toolMinDays(key) || days > 3650 {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.tool_days", "n", strconv.Itoa(toolMinDays(key)))
			return
		}
	}
	ctx := r.Context()
	at, err := h.st.Clock(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if lineTool(key) != "" {
		if !mayDeleteLines(r) {
			httpx.Error(w, r, h.b, http.StatusForbidden, "error.insufficient_role")
			return
		}
		// a run names what its preview showed: the lines, or the preview's time
		switch {
		case in.At != nil && !in.At.After(at) && at.Sub(*in.At) <= toolPreviewAge:
			at = *in.At
		case in.At != nil || len(in.IDs) == 0:
			httpx.Error(w, r, h.b, http.StatusConflict, "error.tool_preview_old")
			return
		}
	}
	ids, _, err := h.toolTargets(ctx, key, days, at)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if len(in.IDs) > 0 && key != "flush_bans" { // only what the preview showed, if it is still a target
		shown := map[int64]bool{}
		for _, id := range in.IDs {
			shown[id] = true
		}
		ids = slices.DeleteFunc(ids, func(id int64) bool { return !shown[id] })
	}
	done := 0
	switch key {
	case "restart_no_av":
		if len(ids) > maxBulkStart { // every restart opens the source anew
			ids = ids[:maxBulkStart]
		}
		for _, id := range ids {
			if s, err := h.st.StreamByID(ctx, id); err == nil {
				if ran, err := h.restartPath(ctx, "live/"+s.Slug); err == nil && ran {
					done++
				}
			}
		}
	case "restart_down":
		if len(ids) > maxBulkStart {
			ids = ids[:maxBulkStart]
		}
		for _, id := range ids {
			if s, err := h.st.StreamByID(ctx, id); err == nil {
				if ran, err := h.restartPath(ctx, "live/"+s.Slug); err == nil {
					if !ran {
						h.warmUp(r, s)
					}
					done++
				}
			}
		}
	case "check_problems":
		if len(ids) > 30 {
			ids = ids[:30] // each check opens a provider connection
		}
		res := h.each(r, ids, http.MethodPost, h.checkStream, nil)
		done = res.OK
	case "disable_duplicates":
		off := false
		for _, id := range ids {
			if _, err := h.st.UpdateStream(ctx, id, store.StreamPatch{Enabled: &off}); err == nil {
				done++
			}
		}
	case "delete_empty_categories":
		for _, id := range ids {
			if h.st.DeleteCategory(ctx, int(id)) == nil {
				done++
			}
		}
	case "delete_expired_lines", "delete_expired_trials", "delete_test_lines", "delete_unused_lines":
		type gone struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		}
		var names []gone
		for _, id := range ids {
			// the statement checks the tool's condition again: a line used, paid or extended meanwhile stays
			u, err := h.st.DeleteToolLine(ctx, lineTool(key), at, days, id)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				h.log.Warn("log.tool_failed", "tool", key, "error", err.Error())
				break
			}
			_ = h.c.InvalidateUser(ctx, u)
			h.hooks.Publish(ctx, "line.deleted", u.OwnerID, webhooks.LineData(u))
			if done++; len(names) < toolAuditNames {
				names = append(names, gone{u.ID, u.Username})
			}
		}
		// the log names the lines: the request only says which tool ran
		details, _ := json.Marshal(map[string]any{"tool": key, "days": days, "deleted": done, "lines": names, "more": done - len(names)})
		if h.guard != nil {
			h.guard.Audit(r, store.AuditEntry{Action: "tools.lines_deleted", TargetType: "tools", TargetID: key, TargetName: key, Status: http.StatusOK, Details: details})
		}
		h.toolCounts.forget()
	case "reset_isp_locks":
		for _, id := range ids {
			if _, err := h.st.UpdateUser(ctx, id, store.UserPatch{ResetISP: true}); err == nil {
				done++
			}
		}
	case "kick_inactive_lines":
		users := map[int64]bool{}
		for _, id := range ids {
			users[id] = true
		}
		if conns, err := h.allConnections(ctx); err == nil {
			for _, c := range conns {
				if users[c.UserID] {
					_ = h.kickConn(ctx, c)
				}
			}
		}
		for _, id := range ids {
			if u, err := h.st.UserByID(ctx, id); err == nil {
				_ = h.c.InvalidateUser(ctx, u)
				done++
			}
		}
	case "refresh_epg":
		want := map[int64]bool{}
		for _, id := range ids {
			want[id] = true
		}
		srcs, _ := h.st.ListEPGSources(ctx)
		for i := range srcs {
			if !srcs[i].Enabled || !want[int64(srcs[i].ID)] {
				continue
			}
			src := srcs[i]
			go func() { _, _, _ = h.epg.Import(context.WithoutCancel(ctx), &src) }()
			done++
		}
	case "fetch_metadata":
		h.vod.Wake()
		done = -1
	case "flush_bans":
		if bans, err := h.c.Bans(ctx); err == nil {
			for _, b := range bans {
				if h.unbanIP(ctx, b.IP) == nil {
					done++
				}
			}
		}
	}
	h.log.Info("log.tool_run", "tool", key, "n", strconv.Itoa(done), "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, map[string]any{"affected": done})
}

// toolItem is one thing a tool would touch, for the preview.
type toolItem struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
	Link   string `json:"link,omitempty"` // the panel page of it ("" = none)
}

// toolPreviewMax: the preview lists this many; total says how many there are.
const toolPreviewMax = 500

// toolPreviewAge: how old the preview may be that a deleting run follows;
// toolAuditNames: how many deleted lines the log names.
const (
	toolPreviewAge = time.Hour
	toolAuditNames = 200
)

// previewTool lists by name what a tool would touch now, before it runs.
func (h *Handler) previewTool(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	known := false
	for _, t := range toolOrder {
		known = known || t.Key == key
	}
	if !known {
		http.NotFound(w, r)
		return
	}
	days, ok := toolDaysOf(key, r.URL.Query().Get("days"))
	if !ok {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.tool_days", "n", strconv.Itoa(toolMinDays(key)))
		return
	}
	ctx := r.Context()
	at, err := h.st.Clock(ctx) // the lines' dates are the database's too
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ids, n, err := h.toolTargets(ctx, key, days, at)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	items := []toolItem{}
	want := map[int64]bool{}
	for _, id := range ids {
		want[id] = true
	}
	add := func(it toolItem) {
		if len(items) < toolPreviewMax {
			items = append(items, it)
		}
	}
	switch key {
	case "restart_down", "check_problems", "disable_duplicates", "restart_no_av":
		if streams, err := h.st.StreamsOf(ctx, ids, toolPreviewMax); err == nil {
			for _, s := range streams {
				add(toolItem{ID: s.ID, Name: s.Name, Detail: s.Category, Link: "/channels/" + strconv.FormatInt(s.ID, 10)})
			}
		}
	case "delete_empty_categories":
		if cats, err := h.st.ListCategories(ctx); err == nil {
			for _, c := range cats {
				if want[int64(c.ID)] {
					add(toolItem{ID: int64(c.ID), Name: c.Name})
				}
			}
		}
	case "delete_expired_lines", "delete_expired_trials", "reset_isp_locks", "kick_inactive_lines", "delete_test_lines", "delete_unused_lines":
		if users, err := h.st.LinesOf(ctx, nil, ids[:min(len(ids), toolPreviewMax)]); err == nil {
			for _, u := range users {
				it := toolItem{ID: u.ID, Name: u.Username, Link: "/lines/" + strconv.FormatInt(u.ID, 10) + "/edit"}
				if u.ExpDate != nil {
					it.Detail = u.ExpDate.Format("2006-01-02")
				}
				add(it)
			}
		}
	case "refresh_epg":
		if srcs, err := h.st.ListEPGSources(ctx); err == nil {
			for _, s := range srcs {
				if want[int64(s.ID)] {
					add(toolItem{ID: int64(s.ID), Name: s.Name})
				}
			}
		}
	case "flush_bans":
		if bans, err := h.c.Bans(ctx); err == nil {
			for _, b := range bans {
				add(toolItem{Name: b.IP, Detail: b.Reason})
			}
		}
	}
	total := len(ids)
	if ids == nil {
		total = n
	}
	out := map[string]any{"items": items, "total": total, "at": at}
	switch key { // one run handles at most this many (the next run the rest)
	case "restart_down", "restart_no_av":
		out["limit"] = maxBulkStart
	case "check_problems":
		out["limit"] = 30
	}
	httpx.JSON(w, http.StatusOK, out)
}

// noSoundOrPicture: the servers' meters see a picture that stands still, no
// sound, or sound that is silence in a running channel.
func noSoundOrPicture(c streamlink.ChannelLive) bool {
	return c.Quality.Frozen || c.Quality.NoAudio || c.Quality.Silent
}

// notWatching are those of the lines ids nobody watches on now; not known:
// an error, and nothing is deleted.
func (h *Handler) notWatching(ctx context.Context, ids []int64) ([]int64, error) {
	conns, err := h.auth.AllActiveConnections(ctx) // the stream servers' viewers too
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(ids, func(id int64) bool { return conns[id] > 0 }), nil
}
