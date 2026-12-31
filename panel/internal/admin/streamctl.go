package admin

import (
	"context"
	"net/http"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Start, stop and restart a channel from the panel (team only):
//
//		POST /api/admin/streams/{id}/control   {action: start | stop | restart}
//
//	  - start: the channel starts now instead of with its first viewer – the
//	    panel reads it once (like a preview). An on-demand channel stops again
//	    about a minute later when nobody watches.
//	  - stop: ends it now and keeps it stopped until start or restart – the
//	    viewers are disconnected, the ingest is closed, the servers drop an
//	    always-on channel's path and the source lookup refuses the channel, so
//	    neither a viewer nor a schedule starts it (Store.SetStreamStopped).
//	  - restart: the ingest starts over while the viewers stay (a new
//	    connection to the source); a channel that is not running is started.
//	    start and restart end a stop.
//	    The answer names the publisher sessions it ended and on which
//	    server (kicked), the servers that refused it (failed).
//
//	GET /api/admin/streams/{id}/starts     its last start attempts, newest first
func (h *Handler) registerStreamControl(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/streams/{id}/control", h.guard.Protect("admin", h.controlStream))
	mux.HandleFunc("GET /api/admin/streams/{id}/starts", h.protect(h.streamStarts))
	h.registerStartPasses(mux)
}

// streamStarts lists a channel's last start attempts (store.StartsOf): when,
// where, how it went and why not.
func (h *Handler) streamStarts(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	list := []store.StartAttempt{}
	var err error
	if h.engine2 != nil { // the stream servers' starts (#82)
		list, err = h.engine2.StartsOf(r.Context(), id)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) controlStream(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in struct {
		Action string `json:"action"`
		// Wait: answer when the start is over (at most warmUpTimeout) with how
		// it went ("start"), instead of at once.
		Wait bool `json:"wait"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	s, err := h.st.StreamByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if !s.Enabled {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.stream_disabled")
		return
	}
	path := "live/" + s.Slug
	out := map[string]any{"action": in.Action}
	if in.Action == "start" || in.Action == "restart" {
		if err := h.setStopped(r, s, false); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	switch in.Action {
	case "restart":
		kicked, failed, err := h.restartPathWhere(r.Context(), path)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		restarted := len(kicked) > 0
		if restarted {
			out["kicked"] = kicked // where the ingest was ended (IPT-296)
		}
		for i := range failed {
			failed[i].Error = secure.MaskURLs(failed[i].Error)
		}
		if len(failed) > 0 {
			out["failed"] = failed
		}
		if !restarted {
			if a := h.start(r, s, in.Wait); a != nil {
				out["start"] = a
			}
		}
		out["restarted"] = restarted
	case "start":
		if a := h.start(r, s, in.Wait); a != nil {
			out["start"] = a
		}
	case "stop":
		if err := h.setStopped(r, s, true); err != nil {
			h.fail(w, r, err)
			return
		}
		n := 0
		if h.engine2 != nil { // out of the servers' channel list, stopped there, its sessions closed (#82)
			n = h.engine2.StopChannels(r.Context(), []int64{s.ID})
		}
		out["disconnected"] = n
	default:
		h.badRequest(w, r, "action must be start, stop or restart")
		return
	}
	httpx.JSON(w, http.StatusAccepted, out)
}

// setStopped marks s as stopped (or ends that) and lets the servers' path sync
// drop (or bring back) an always-on channel's path. s.StoppedAt follows.
func (h *Handler) setStopped(r *http.Request, s *store.Stream, stop bool) error {
	changed, err := h.st.SetStreamStopped(r.Context(), []int64{s.ID}, adminID(r), stop)
	if err != nil {
		return err
	}
	if len(changed) > 0 {
		if stop {
			now := time.Now()
			s.StoppedAt = &now
		} else {
			s.StoppedAt = nil
		}
	}
	return nil
}

// start starts s like a viewer would; wait: until it answers (or the
// warm-up gives up), with the result. Otherwise in the background (nil).
func (h *Handler) start(r *http.Request, s *store.Stream, wait bool) *store.StartAttempt {
	if !wait {
		h.warmUp(r, s)
		return nil
	}
	// the start goes on when the admin leaves the page
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), warmUpTimeout+5*time.Second)
	defer cancel()
	a := h.warmStart(ctx, adminID(r), s)
	return &a
}

// maxBulkStart is how many channels one bulk start may open at once: every
// start opens a connection to the channel's provider.
const maxBulkStart = 50

// warmUp starts the channel on the stream servers, in the background.
func (h *Handler) warmUp(r *http.Request, s *store.Stream) { h.warmUpAs(adminID(r), s, nil) }

// adminID: the signed-in team member (0: an API token).
func adminID(r *http.Request) int64 {
	if p := adminauth.PrincipalFrom(r.Context()); p != nil && p.Admin != nil {
		return p.Admin.ID
	}
	return 0
}

// warmUpTimeout: how long one warm-up waits for the channel to answer.
const warmUpTimeout = 30 * time.Second

// warmUpAs starts the channel (in the background) and records how it went
// in pass, if any.
func (h *Handler) warmUpAs(adminID int64, s *store.Stream, pass *startPass) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), warmUpTimeout+5*time.Second)
		defer cancel()
		a := h.warmStart(ctx, adminID, s)
		pass.add(&a)
	}()
}

// warmStart starts the channel on the stream servers and waits for how it
// went (store.StartAttempt).
func (h *Handler) warmStart(ctx context.Context, adminID int64, s *store.Stream) store.StartAttempt {
	if h.engine2 == nil {
		return store.StartAttempt{StreamID: s.ID, Reason: store.StartNoServer, At: time.Now()}
	}
	return h.engine2.StartChannel(ctx, s.ID, true) // started on its source node, the outcome from the reports (#82)
}
