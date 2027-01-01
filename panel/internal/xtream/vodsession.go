package xtream

import (
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// LineEngine is the stream engine's count of a line's connections from other
// addresses than ip.
type LineEngine interface {
	LineConnectionsElsewhere(line int64, ip string) int
}

// vodSession registers (or finds again) the viewer session of a line playing
// a library movie or episode and counts it as one connection of the line, by
// the same rules as a channel (max_connections; the same device's older
// session is replaced). It returns the session's tag (the relay keeps it
// alive while the file is read). auth.ErrMaxConnections: every screen is in
// use.
func (h *Handler) vodSession(r *http.Request, u *store.User, itemID, episodeID int64) (string, error) {
	ctx := r.Context()
	series := itemID
	if episodeID > 0 {
		id, err := h.st.EpisodeItemID(ctx, episodeID)
		if err != nil {
			return "", nil
		}
		series = id
	}
	ip := httpx.ClientIP(r)
	s, _, err := h.c.VODSessionFor(ctx, cache.VODSession{UserID: u.ID, IP: ip, UserAgent: r.UserAgent(),
		ItemID: series, EpisodeID: episodeID})
	if err != nil {
		return "", nil // no tracking without Redis; the title still plays
	}
	limit := u.MaxConnections
	if le, ok := h.engine2.(LineEngine); ok && limit > 0 && u.Kind != "restream" { // the line's other devices on the stream servers
		if limit -= le.LineConnectionsElsewhere(u.ID, ip); limit <= 0 {
			h.auth.Refused(ctx, u, auth.ErrMaxConnections, ip)
			return "", auth.ErrMaxConnections
		}
	}
	ok, _, err := h.c.AddConnection(ctx, u.ID, cache.VODMemberPrefix+s.Tag, ip, limit, u.Kind != "restream", u.Kind == "mag")
	if err != nil {
		return "", nil
	}
	if !ok {
		h.auth.Refused(ctx, u, auth.ErrMaxConnections, ip)
		return "", auth.ErrMaxConnections
	}
	if err := h.c.StartVODSession(ctx, s); err != nil {
		return "", nil
	}
	return s.Tag, nil
}
