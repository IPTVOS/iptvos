package admin

import (
	"context"
)

// The live side the panel acts on: the stream servers (package streamlink)
// and this panel's Redis (bans, relayed VOD sessions).

// refreshChannels has the stream servers get the channels as they are stored
// now (else within seconds): before a restart that is to read a new source.
func (h *Handler) refreshChannels(ctx context.Context) {
	if h.engine2 != nil {
		h.engine2.Refresh(ctx)
	}
}

// restartPath restarts a channel ("live/<slug>") on the stream servers that
// run it; true when it ran anywhere.
func (h *Handler) restartPath(ctx context.Context, path string) (bool, error) {
	ok, _, err := h.restartPathOn(ctx, path)
	return ok, err
}

// restartPathOn is restartPath with the servers that failed.
func (h *Handler) restartPathOn(ctx context.Context, path string) (bool, []serverError, error) {
	kicked, failed, err := h.restartPathWhere(ctx, path)
	return len(kicked) > 0, failed, err
}

// restartPathWhere is restartPathOn with where it restarted: the servers
// that run it read its sources again, the viewers stay (#82).
func (h *Handler) restartPathWhere(ctx context.Context, path string) ([]serverKick, []serverError, error) {
	if h.engine2 == nil {
		return nil, nil, nil
	}
	id, ok := h.engineStreamID(ctx, path)
	if !ok {
		return nil, nil, nil
	}
	restarted, fails := h.engine2.RestartChannel(ctx, id)
	var kicked []serverKick
	if restarted {
		kicked = []serverKick{{}}
	}
	var failed []serverError
	for _, f := range fails {
		failed = append(failed, serverError{Server: int(f.Server), Name: f.Name, Error: f.Error})
	}
	return kicked, failed, nil
}

// kickConn ends one viewer's session where it runs.
func (h *Handler) kickConn(ctx context.Context, c connectionView) error {
	if _, _, ok := parseEngineConnID(c.ID); ok && h.engine2 != nil { // a stream server's session (#82)
		return h.kickEngine(c)
	}
	return h.kickVOD(ctx, c) // a title the panel relays
}

// unbanIP lifts a ban.
func (h *Handler) unbanIP(ctx context.Context, ip string) error {
	return h.c.UnbanIP(ctx, ip)
}
