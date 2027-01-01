package xtream

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/statusclip"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A live channel that does not play shows its viewer a clip: maintenance
// while an announced window of the channels runs, else "channel offline".

// outEngine is a stream engine that knows which channels' sources fail.
type outEngine interface {
	ChannelOut(channel int64) bool
}

// channelOut: no source of the channel plays on any stream server.
func (h *Handler) channelOut(id int64) bool {
	e, ok := h.engine2.(outEngine)
	return ok && e.ChannelOut(id)
}

// outClip shows line u's viewer why a channel does not play; false: the
// error as before. A restream line always gets the error: the server behind
// it has to notice, and go to its backup.
func (h *Handler) outClip(w http.ResponseWriter, r *http.Request, u *store.User, more func() bool) bool {
	if u.Kind == "restream" {
		return false
	}
	if h.maintenanceNow(r.Context()) && h.statusClip(w, r, statusclip.Maintenance, more) {
		return true
	}
	return h.statusClip(w, r, statusclip.Offline, more)
}

// maintCache keeps the answer of maintenanceNow for a moment.
type maintCache struct {
	mu sync.Mutex
	at time.Time
	on bool
}

// maintenanceNow: a maintenance window of the live channels or of stream
// servers runs.
func (h *Handler) maintenanceNow(ctx context.Context) bool {
	h.maint.mu.Lock()
	defer h.maint.mu.Unlock()
	if time.Since(h.maint.at) < 10*time.Second {
		return h.maint.on
	}
	list, err := h.st.OpenMaintenances(ctx)
	if err != nil {
		return h.maint.on
	}
	h.maint.at, h.maint.on = time.Now(), false
	for _, m := range list {
		h.maint.on = h.maint.on || m.State == "running" && ofChannels(m)
	}
	return h.maint.on
}

func ofChannels(m store.Maintenance) bool {
	if m.Covers("live") || m.Covers("servers") {
		return true
	}
	for _, c := range m.Components {
		if strings.HasPrefix(c, "server:") {
			return true
		}
	}
	return false
}
