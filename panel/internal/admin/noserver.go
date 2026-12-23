package admin

import (
	"context"
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// A live channel names its stream servers (#188, the owner's correction of
// 19 Dec 2026): there is no default. Every path that creates live channels
// – the channel editor (POST /api/admin/streams), a provider's channel, a
// 24/7 channel, the M3U import – needs at least one enrolled stream server
// in server_ids while the panel has any; without one the request is
// refused (error.channel_no_server). A panel without stream servers (the
// engine off) has nothing to name: its channels are "No server" once one
// is added (streamlink/noserver.go).

// liveServersOK reports whether ids name an enrolled stream server, or the
// panel has none.
func (h *Handler) liveServersOK(ctx context.Context, ids []int) (bool, error) {
	enrolled, err := h.st.EnrolledStreamServers(ctx)
	if err != nil {
		return false, err
	}
	if len(enrolled) == 0 {
		return true, nil
	}
	for _, id := range ids {
		if enrolled[id] {
			return true, nil
		}
	}
	return false, nil
}

// noServer answers the refusal.
func (h *Handler) noServer(w http.ResponseWriter, r *http.Request) {
	httpx.Error(w, r, h.b, http.StatusBadRequest, "error.channel_no_server")
}
