package admin

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Audit log and log retention (owner / admin).
//
//	GET    /api/admin/audit?q=&actor=&type=&target=&since=&until=&before=&limit=
//	GET    /api/admin/audit/facets             actors and target types for the filters
//	GET    /api/admin/audit/summary?(filters)&before=  matching / all entries, size, oldest, page
//	POST   /api/admin/audit/prune {days}       delete the entries older than days (owner)
//	GET    /api/admin/logs                     size of every log table, retention, last cleanup
//	POST   /api/admin/logs/prune               delete expired rows now
//	DELETE /api/admin/logs/{key}               empty one log table

func (h *Handler) registerAudit(mux *http.ServeMux) {
	admin := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", f) }
	mux.HandleFunc("GET /api/admin/audit", admin(h.listAudit))
	mux.HandleFunc("GET /api/admin/audit/facets", admin(h.auditFacets))
	mux.HandleFunc("GET /api/admin/audit/summary", admin(h.auditSummary))
	mux.HandleFunc("POST /api/admin/audit/prune", h.guard.Protect("owner", h.pruneAudit))
	mux.HandleFunc("GET /api/admin/logs", admin(h.logStats))
	mux.HandleFunc("POST /api/admin/logs/prune", admin(h.pruneLogs))
	mux.HandleFunc("DELETE /api/admin/logs/{key}", h.guard.Protect("owner", h.clearLog))
}

// auditFilter reads the list's filters from the query.
func auditFilter(r *http.Request) store.AuditFilter {
	q := r.URL.Query()
	f := store.AuditFilter{Q: q.Get("q"), Actor: q.Get("actor"), TargetType: q.Get("type"), TargetID: q.Get("target")}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.Before, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	if t, err := time.Parse(time.RFC3339, q.Get("since")); err == nil {
		f.Since = &t
	}
	if t, err := time.Parse(time.RFC3339, q.Get("until")); err == nil {
		f.Until = &t
	}
	return f
}

func (h *Handler) listAudit(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListAudit(r.Context(), auditFilter(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	for i := range list {
		list[i].TargetName, list[i].Details = secure.MaskURLs(list[i].TargetName), adminauth.ReadableDetails(list[i].Details)
	}
	h.st.FillAuditNames(r.Context(), list) // "#12" → the channel's or line's name
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) auditSummary(w http.ResponseWriter, r *http.Request) {
	sum, err := h.st.AuditSummary(r.Context(), auditFilter(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"matching": sum.Matching, "total": sum.Total, "bytes": sum.Bytes, "oldest": sum.Oldest,
		"newer": sum.Newer, "retain_days": h.set.Get().RetainDays("audit")})
}

func (h *Handler) pruneAudit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Days int `json:"days"`
	}
	if err := decode(w, r, &in); err != nil || in.Days < 0 || in.Days > 3650 {
		h.badRequest(w, r, "days: 0 to 3650")
		return
	}
	n, err := h.st.PruneAudit(context.WithoutCancel(r.Context()), in.Days)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int64{"deleted": n})
}

func (h *Handler) auditFacets(w http.ResponseWriter, r *http.Request) {
	actors, types, err := h.st.AuditFacets(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"actors": actors, "types": types})
}

func (h *Handler) logStats(w http.ResponseWriter, r *http.Request) {
	stats, err := h.st.LogStats(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	db, _ := h.st.DatabaseSize(r.Context())
	v := h.set.Get()
	type row struct {
		store.LogStat
		RetainDays int   `json:"retain_days"`
		LastPruned int64 `json:"last_pruned"`
	}
	last, deleted := h.retention.LastRun()
	out := make([]row, 0, len(stats))
	for _, s := range stats {
		out = append(out, row{LogStat: s, RetainDays: v.RetainDays(s.Key), LastPruned: deleted[s.Key]})
	}
	resp := map[string]any{"tables": out, "database_bytes": db}
	if o, err := h.st.DatabaseOverview(r.Context()); err == nil {
		resp["database"] = o
	}
	if !last.IsZero() {
		resp["last_run"] = last
	}
	httpx.JSON(w, http.StatusOK, resp)
}

func (h *Handler) pruneLogs(w http.ResponseWriter, r *http.Request) {
	deleted, err := h.retention.Prune(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, deleted)
}

func (h *Handler) clearLog(w http.ResponseWriter, r *http.Request) {
	if err := h.retention.Clear(r.Context(), r.PathValue("key")); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
