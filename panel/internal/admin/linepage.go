package admin

import (
	"context"
	"net/http"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// lineQuery reads the filter of the line list.
func lineQuery(r *http.Request, scope []int64) (store.LineQuery, bool) {
	q := r.URL.Query()
	lq := store.LineQuery{Owners: scope, State: q.Get("state"), Kind: q.Get("type"), Q: q.Get("q"),
		TeamNotes: principal(r).IsStaff(), Sort: q.Get("sort"), Desc: q.Get("dir") == "desc", Paused: auth.SuspendedOwner}
	switch lq.State {
	case "", "due", "unused", "active", "expired", "disabled":
	default:
		return lq, false
	}
	switch lq.Kind {
	case "", "line", "mag":
	default:
		return lq, false
	}
	switch o := q.Get("owner"); o {
	case "":
	case "none":
		lq.Owner = new(int64)
	default:
		id, err := strconv.ParseInt(o, 10, 64)
		if err != nil || id <= 0 {
			return lq, false
		}
		lq.Owner = &id
	}
	return lq, true
}

// reachLines keeps the list to the lines of a finding of Monitor › Reach
// (?reach=<id>; the team only).
func (h *Handler) reachLines(r *http.Request, lq *store.LineQuery) bool {
	v := r.URL.Query().Get("reach")
	if v == "" {
		return true
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || !principal(r).IsStaff() {
		return false
	}
	lq.IDs = []int64{} // one that is gone has no lines
	e, ok := h.engine2.(interface {
		ReachFindingLines(ctx context.Context, id int64) (lines []int64, more, found bool, err error)
	})
	if !ok {
		return true
	}
	lines, _, _, err := e.ReachFindingLines(r.Context(), id)
	lq.IDs = append(lq.IDs, lines...)
	return err == nil
}

// linePage is a page of the list (GET /api/admin/lines?page=…).
func (h *Handler) linePage(w http.ResponseWriter, r *http.Request, scope []int64) {
	lq, ok := lineQuery(r, scope)
	if !ok || !h.reachLines(r, &lq) {
		h.badRequest(w, r, "invalid filter")
		return
	}
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	page = min(max(page, 1), 1_000_000)
	per, _ := strconv.Atoi(q.Get("per_page"))
	if per <= 0 {
		per = 50
	}
	per = min(per, 200)
	lq.Active = h.activeCounts(r.Context())
	lq.Limit, lq.Offset = per, (page-1)*per
	users, total, counts, err := h.st.LinePage(r.Context(), lq)
	if err == nil && len(users) == 0 && total > 0 { // past the end: the last page
		page = (total + per - 1) / per
		lq.Offset = (page - 1) * per
		users, total, counts, err = h.st.LinePage(r.Context(), lq)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ids := make([]int64, len(users))
	for i := range users {
		ids[i] = users[i].ID
	}
	extras, err := h.st.LineExtras(r.Context(), ids)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	pins, staff, spreads := seesPins(r), principal(r).IsStaff(), h.sharingSpreads(r.Context())
	out := make([]lineView, 0, len(users))
	for i := range users {
		u := &users[i]
		x := extras[u.ID]
		v := h.view(u, x.Bouquets, lq.Active[u.ID])
		v.teamOnly(r)
		v.CustomerEmail = x.Email
		if len(x.Addons) > 0 {
			v.AddonIDs = x.Addons
		}
		if len(x.MACs) > 0 {
			v.MACs = x.MACs
		}
		if pins {
			v.ParentPin = &u.ParentPin
		}
		if staff {
			v.AdminNotes, v.VODMode = &x.Notes, x.VODMode
		}
		if sp, ok := spreads[u.ID]; ok {
			v.Sharing = &sp
		}
		out = append(out, v)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": out, "page": page, "per_page": per, "total": total, "counts": counts})
}

// lineIDs are the lines of a filter, for "Select all".
func (h *Handler) lineIDs(w http.ResponseWriter, r *http.Request) {
	scope, err := h.guard.Scope(r.Context(), principal(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	lq, ok := lineQuery(r, scope)
	if !ok || !h.reachLines(r, &lq) {
		h.badRequest(w, r, "invalid filter")
		return
	}
	ids, err := h.st.LineIDs(r.Context(), lq)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"ids": ids})
}
