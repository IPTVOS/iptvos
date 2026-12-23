package admin

import (
	"context"
	"net/http"
	"runtime"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

//	GET /api/admin/settings/status   Settings › System: version and uptime, the
//	    main server's CPU, memory and disk, the database and the cache (Redis),
//	    each with whether it answers

func (h *Handler) registerSettingsStatus(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/settings/status", h.protect(h.settingsStatus)) // as the settings themselves and /api/admin/system
}

func (h *Handler) settingsStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	out := map[string]any{"version": h.cfg.Version, "go": runtime.Version(), "started_at": panelStarted}
	if h.sys != nil {
		out["host"] = h.sys.Snapshot().Host
	}
	db := map[string]any{"ok": true}
	if n, err := h.st.DatabaseSize(ctx); err == nil {
		db["bytes"] = n
	} else {
		db["ok"], db["error"] = false, err.Error()
	}
	if o, err := h.st.DatabaseInfo(ctx); err == nil { // without the table sizes: this page polls
		db["version"], db["connections"], db["max_connections"], db["started_at"] = o.Version, o.Connections, o.MaxConns, o.StartedAt
	}
	out["database"] = db
	cache := map[string]any{"ok": true}
	if info, err := h.c.Info(ctx); err == nil {
		cache["version"], cache["used_memory"], cache["keys"], cache["uptime_sec"] = info.Version, info.UsedMemory, info.Keys, info.UptimeSec
	} else {
		cache["ok"], cache["error"] = false, err.Error()
	}
	out["cache"] = cache
	httpx.JSON(w, http.StatusOK, out)
}
