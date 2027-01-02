package xtream

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Commands to a set-top box: reload the portal, restart, open a channel
// (admin/linecommands.go queues them). A box takes them where it takes its
// messages – the panel's own portal with its ping, protocol clients with
// their events – and each is handed out once:
//
//	GET  /stb/api/ping?…&commands=1     → {"command": {id, kind, stream_id}}
//	POST /stb/api/command               id, result (done | unsupported): what the portal did with it
//	type=watchdog&action=get_events     → the event "reload_portal", "reboot" or "play_channel" (msg: the channel's number)
//	type=watchdog&action=<other>&event_active_id=<id>   a client that confirms its events
//
// Whether something waits for a line is kept in Redis (boxCmdKey), so a box
// with nothing to do costs one read there. A portal page loaded before the
// panel knew commands does not ask for them: the waiting ones are marked, so
// that the sender sees the box is there but too old.

const (
	boxCmdTTL     = time.Hour
	boxCmdEventID = 1 << 30 // a command's id among a client's events (messages count from 1, notices have bit 31)
)

// boxCmdKey holds whether commands wait for a line: "0" none, "1" some.
func boxCmdKey(userID int64) string { return "stb:cmd:" + strconv.FormatInt(userID, 10) }

// BoxCommandSent makes the line's box look for commands at its next request.
func BoxCommandSent(ctx context.Context, c *cache.Cache, userID int64) error {
	return c.KVSet(ctx, boxCmdKey(userID), "1", boxCmdTTL)
}

// BoxOnline tells whether a box of the line has a session right now.
func BoxOnline(ctx context.Context, c *cache.Cache, devices []store.Device) bool {
	for _, d := range devices {
		if _, ok, _ := c.KVGet(ctx, STBDeviceKey(d.ID)); ok {
			return true
		}
	}
	return false
}

// nextBoxCommand hands out the next command due for the line's box, nil when
// there is none. by: how the box asks (portal | events); knows false: its
// page is older than the commands.
func (h *Handler) nextBoxCommand(r *http.Request, u *store.User, by string, knows bool) *store.BoxCommand {
	ctx, key := r.Context(), boxCmdKey(u.ID)
	failed := func(err error) *store.BoxCommand {
		h.log.Warn("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
		return nil
	}
	val, ok, err := h.c.KVGet(ctx, key)
	if err != nil {
		return failed(err)
	}
	if !ok {
		waiting, err := h.st.BoxCommandsWaiting(ctx, u.ID)
		if err != nil {
			return failed(err)
		}
		if val = "0"; waiting {
			val = "1"
		}
		if set, _ := h.c.KVSetNX(ctx, key, val, boxCmdTTL); !set {
			val = "1" // one was sent meanwhile
		}
	}
	if val == "0" {
		return nil
	}
	if !knows { // at most one statement a minute, and only while something waits
		if err := h.sink.MarkBoxCommandsOld(ctx, u.ID); err != nil {
			return failed(err)
		}
		return nil
	}
	c, err := h.sink.TakeBoxCommand(ctx, u.ID, by)
	if err == nil {
		return c
	}
	if !errors.Is(err, store.ErrNotFound) {
		return failed(err)
	}
	// none is due: when none waits for its turn either, the next request reads anew
	if waiting, err := h.st.BoxCommandsWaiting(ctx, u.ID); err == nil && !waiting {
		_ = h.c.KVDel(ctx, key)
	}
	return nil
}

// stbBox authenticates a request of the panel's own portal by its session
// (username, password = the session token): the line and the box's id.
// false = answered.
func (h *Handler) stbBox(w http.ResponseWriter, r *http.Request) (*store.User, int64, *http.Request, bool) {
	if !h.gate(w, r) {
		return nil, 0, r, false
	}
	_ = r.ParseForm()
	w.Header().Set("Cache-Control", "no-store")
	tok := r.Form.Get("password")
	if !strings.HasPrefix(tok, stbTokenPrefix) {
		httpx.Error(w, r, h.b, http.StatusUnauthorized, "error.stb_session")
		return nil, 0, r, false
	}
	u, r, err := h.authenticate(r, r.Form.Get("username"), tok)
	if err != nil {
		h.authError(w, r, err)
		return nil, 0, r, false
	}
	_, devID, _, err := h.stbSessionByToken(r, tok)
	if err != nil {
		h.authError(w, r, err)
		return nil, 0, r, false
	}
	return u, devID, r, true
}

// stbCommandDone takes the portal's word on a command it was handed.
func (h *Handler) stbCommandDone(w http.ResponseWriter, r *http.Request) {
	u, _, r, ok := h.stbBox(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.Form.Get("id"), 10, 64)
	result := r.Form.Get("result")
	if err != nil || result != "done" && result != "unsupported" {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	if _, err := h.sink.ConfirmBoxCommand(r.Context(), u.ID, id, result == "unsupported"); err != nil {
		h.authError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// boxCommandEvent is a command as the event of a protocol client; nil when
// the line cannot do it any more (the channel left its list), which is noted.
func (h *Handler) boxCommandEvent(r *http.Request, s *stalkerSession, c *store.BoxCommand) map[string]any {
	name, msg := "", ""
	switch c.Kind {
	case "reload":
		name = "reload_portal"
	case "restart":
		name = "reboot"
	case "channel":
		placed, _, _, err := h.stalkerLive(r, s.u)
		for _, p := range placed {
			if err == nil && c.StreamID != nil && p.s.ID == *c.StreamID {
				name, msg = "play_channel", strconv.Itoa(p.num)
				break
			}
		}
	}
	if name == "" {
		_, _ = h.sink.ConfirmBoxCommand(r.Context(), s.u.ID, c.ID, true)
		return nil
	}
	event := func() map[string]any {
		return map[string]any{"msgs": 1, "id": boxCmdEventID | c.ID, "event": name, "need_confirm": 0, "msg": msg,
			"reboot_after_ok": 0, "auto_hide_timeout": 0, "additional_services_on": "1"}
	}
	out := event()
	out["data"] = event()
	return out
}

// confirmBoxEvent notes that a protocol client confirmed the command it names
// as its active event.
func (h *Handler) confirmBoxEvent(r *http.Request, s *stalkerSession) {
	id, err := strconv.ParseInt(r.Form.Get("event_active_id"), 10, 64)
	if err != nil || id&boxCmdEventID == 0 || id >= 1<<31 {
		return
	}
	if _, err := h.sink.ConfirmBoxCommand(r.Context(), s.u.ID, id&^boxCmdEventID, false); err != nil {
		h.log.Warn("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
	}
}
