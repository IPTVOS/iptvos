package admin

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// Quick tools: maintenance in one click, each showing first how many things it
// touches (admin and owner):
//
//	GET  /api/admin/tools                    every tool with its count
//	GET  /api/admin/tools/{key}/preview?days= what it would touch, by name → {items, total}
//	POST /api/admin/tools/{key}              {days?, ids?} run it → {affected}
//	     (ids: only these of its targets – what the preview showed)
func (h *Handler) registerTools(mux *http.ServeMux) {
	p := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", next) }
	mux.HandleFunc("GET /api/admin/tools", p(h.listTools))
	mux.HandleFunc("GET /api/admin/tools/{key}/preview", p(h.previewTool))
	mux.HandleFunc("POST /api/admin/tools/{key}", p(h.runTool))
}

type toolView struct {
	Key   string `json:"key"`
	Group string `json:"group"` // channels | lines | library | security
	Count int    `json:"count"` // -1: not countable in advance
	Days  bool   `json:"days,omitempty"`
}

// toolDays is the default age for "expired more than … days ago".
const toolDays = 30

var toolOrder = []toolView{
	{Key: "restart_down", Group: "channels"},
	{Key: "check_problems", Group: "channels"},
	{Key: "disable_duplicates", Group: "channels"},
	{Key: "delete_empty_categories", Group: "channels"},
	{Key: "delete_expired_lines", Group: "lines", Days: true},
	{Key: "delete_expired_trials", Group: "lines"},
	{Key: "kick_inactive_lines", Group: "lines"},
	{Key: "reset_isp_locks", Group: "lines"},
	{Key: "refresh_epg", Group: "library"},
	{Key: "fetch_metadata", Group: "library"},
	{Key: "flush_bans", Group: "security"},
}

func (h *Handler) listTools(w http.ResponseWriter, r *http.Request) {
	days := toolDays
	if d, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && d >= 0 && d <= 3650 {
		days = d
	}
	out := make([]toolView, 0, len(toolOrder))
	for _, t := range toolOrder {
		ids, n := h.toolTargets(r.Context(), t.Key, days)
		if ids != nil {
			n = len(ids)
		}
		t.Count = n
		out = append(out, t)
	}
	httpx.JSON(w, http.StatusOK, out)
}

// toolTargets lists what a tool would touch (ids), or only a count (-1: unknown).
func (h *Handler) toolTargets(ctx context.Context, key string, days int) ([]int64, int) {
	switch key {
	case "restart_down", "check_problems":
		streams, err := h.st.ListStreams(ctx)
		if err != nil {
			return []int64{}, 0
		}
		var live map[int64]streamlink.ChannelLive
		if h.engine2 != nil { // the stream servers' reports (#82)
			live = h.engine2.LiveChannels()
		}
		recs := map[int64]string{}
		if key == "check_problems" {
			if hs, err := h.st.ListStreamHealth(ctx); err == nil {
				for _, x := range hs {
					recs[x.StreamID] = x.Status
				}
			}
		}
		ids := []int64{}
		for _, s := range streams {
			if !s.Enabled || s.StreamType != "live" || s.StoppedAt != nil {
				continue // stopped from the panel: they stay down until Start
			}
			running := live[s.ID].Online
			switch {
			case key == "restart_down" && s.ArchiveDays > 0 && !running: // catch-up runs all the time
				ids = append(ids, s.ID)
			case key == "check_problems" && !running && (recs[s.ID] == "failing" || recs[s.ID] == "dead"):
				ids = append(ids, s.ID)
			}
		}
		return ids, 0
	case "disable_duplicates":
		ids, err := h.st.DuplicateStreams(ctx)
		if err != nil {
			return []int64{}, 0
		}
		return ids, 0
	case "delete_empty_categories":
		cats, err := h.st.ListCategories(ctx)
		if err != nil {
			return []int64{}, 0
		}
		ids := []int64{}
		for _, c := range cats {
			if c.StreamCount == 0 && c.Type == "live" {
				ids = append(ids, int64(c.ID))
			}
		}
		return ids, 0
	case "delete_expired_lines", "delete_expired_trials", "reset_isp_locks", "kick_inactive_lines":
		users, err := h.st.ListUsers(ctx, nil)
		if err != nil {
			return []int64{}, 0
		}
		var conns map[int64]int
		if key == "kick_inactive_lines" {
			conns, _ = h.auth.AllActiveConnections(ctx) // the stream servers' viewers too
		}
		cut := time.Now().AddDate(0, 0, -days)
		ids := []int64{}
		for _, u := range users {
			expired := errors.Is(auth.CheckAccount(&u), auth.ErrExpired)
			switch key {
			case "delete_expired_lines":
				if expired && u.ExpDate != nil && u.ExpDate.Before(cut) {
					ids = append(ids, u.ID)
				}
			case "delete_expired_trials":
				if expired && u.IsTrial {
					ids = append(ids, u.ID)
				}
			case "reset_isp_locks":
				if u.ISPLock && u.ISPASN != 0 {
					ids = append(ids, u.ID)
				}
			case "kick_inactive_lines":
				if conns[u.ID] > 0 && auth.CheckAccount(&u) != nil {
					ids = append(ids, u.ID)
				}
			}
		}
		return ids, 0
	case "refresh_epg":
		srcs, err := h.st.ListEPGSources(ctx)
		if err != nil {
			return []int64{}, 0
		}
		ids := []int64{}
		for _, s := range srcs {
			if s.Enabled {
				ids = append(ids, int64(s.ID))
			}
		}
		return ids, 0
	case "fetch_metadata":
		return nil, -1
	case "flush_bans":
		bans, err := h.c.Bans(ctx)
		if err != nil {
			return []int64{}, 0
		}
		return make([]int64, len(bans)), 0
	}
	return []int64{}, 0
}

func (h *Handler) runTool(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	known := false
	for _, t := range toolOrder {
		known = known || t.Key == key
	}
	if !known {
		http.NotFound(w, r)
		return
	}
	var in struct {
		Days *int    `json:"days"`
		IDs  []int64 `json:"ids"`
	}
	_ = decode(w, r, &in)
	days := toolDays
	if in.Days != nil && *in.Days >= 0 && *in.Days <= 3650 {
		days = *in.Days
	}
	ctx := r.Context()
	ids, _ := h.toolTargets(ctx, key, days)
	if len(in.IDs) > 0 && key != "flush_bans" { // only what the preview showed, if it is still a target
		shown := map[int64]bool{}
		for _, id := range in.IDs {
			shown[id] = true
		}
		ids = slices.DeleteFunc(ids, func(id int64) bool { return !shown[id] })
	}
	done := 0
	switch key {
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
	case "delete_expired_lines", "delete_expired_trials":
		for _, id := range ids {
			if u, err := h.st.DeleteUser(ctx, id); err == nil {
				_ = h.c.InvalidateUser(ctx, u)
				h.hooks.Publish(ctx, "line.deleted", u.OwnerID, webhooks.LineData(u))
				done++
			}
		}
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
	days := toolDays
	if d, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && d >= 0 && d <= 3650 {
		days = d
	}
	ctx := r.Context()
	ids, n := h.toolTargets(ctx, key, days)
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
	case "restart_down", "check_problems", "disable_duplicates":
		if streams, err := h.st.ListStreams(ctx); err == nil {
			for _, s := range streams {
				if want[s.ID] {
					add(toolItem{ID: s.ID, Name: s.Name, Detail: s.CategoryName, Link: "/channels/" + strconv.FormatInt(s.ID, 10)})
				}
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
	case "delete_expired_lines", "delete_expired_trials", "reset_isp_locks", "kick_inactive_lines":
		if users, err := h.st.ListUsers(ctx, nil); err == nil {
			for _, u := range users {
				if !want[u.ID] {
					continue
				}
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
	out := map[string]any{"items": items, "total": total}
	switch key { // one run handles at most this many (the next run the rest)
	case "restart_down":
		out["limit"] = maxBulkStart
	case "check_problems":
		out["limit"] = 30
	}
	httpx.JSON(w, http.StatusOK, out)
}
