package admin

import (
	"net/http"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/sysmon"
)

//	GET /api/admin/system   host and per-service usage (sysmon) plus the panel's own state
//
// The Servers page shows the control panel as a card of its own: when it was
// last (re)started and how big its database is, next to the CPU / RAM of its
// services.

// panelStarted is when this process came up: the panel's last restart.
var panelStarted = time.Now()

// systemView is the sysmon snapshot with the panel's own numbers.
type systemView struct {
	sysmon.Snapshot
	Version   string    `json:"version"`
	StartedAt time.Time `json:"started_at"`
	DBBytes   int64     `json:"db_bytes,omitempty"` // size of the database (0 = unknown)
}

// dbSizeCache keeps pg_database_size for a while: the page polls every few
// seconds and the figure changes slowly.
var dbSizeCache struct {
	sync.Mutex
	at    time.Time
	bytes int64
}

func (h *Handler) dbSize(r *http.Request) int64 {
	dbSizeCache.Lock()
	defer dbSizeCache.Unlock()
	if time.Since(dbSizeCache.at) < time.Minute {
		return dbSizeCache.bytes
	}
	if n, err := h.st.DatabaseSize(r.Context()); err == nil {
		dbSizeCache.bytes = n
	}
	dbSizeCache.at = time.Now()
	return dbSizeCache.bytes
}

func (h *Handler) system(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, systemView{Snapshot: h.sys.Snapshot(), Version: h.cfg.Version, StartedAt: panelStarted, DBBytes: h.dbSize(r)})
}
