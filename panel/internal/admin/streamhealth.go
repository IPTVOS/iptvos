package admin

import (
	"net/http"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamhealth"
)

// Stream health (see package streamhealth):
//
//	GET  /api/admin/streams/health       health records of all channels, plus the
//	                                     quality problems of running channels and the
//	                                     failed starts of the last startsShown on the stream servers
func (h *Handler) registerStreamHealth(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/streams/health", h.protect(h.listStreamHealth))
}

// SetStreamHealth enables the health endpoints.
func (h *Handler) SetStreamHealth(s *streamhealth.Service) { h.streamHealth = s }

// startsShown: how far back the channel list shows why a start failed.
const startsShown = 24 * time.Hour

func (h *Handler) listStreamHealth(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListStreamHealth(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// Failures per channel within the window (?hours= overrides the setting).
	window, limit := 6*time.Hour, 10
	if h.streamHealth != nil {
		window, limit = h.streamHealth.Window()
	}
	if n, err := strconv.Atoi(r.URL.Query().Get("hours")); err == nil && n > 0 && n <= 168 {
		window = time.Duration(n) * time.Hour
	}
	recent, err := h.st.FailureCounts(r.Context(), time.Now().Add(-window))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	quality := []store.StreamQuality{}
	if h.streamHealth != nil { // the running channels' quality problems (#131)
		quality = h.streamHealth.Quality()
	}
	starts := []store.StartAttempt{}
	if h.engine2 != nil { // the stream servers' failed starts (#82)
		starts, err = h.engine2.FailedStarts(r.Context(), time.Now().Add(-startsShown))
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"records": list, "recent": recent, "hours": int(window.Hours()), "threshold": limit, "quality": quality, "starts": starts})
}
