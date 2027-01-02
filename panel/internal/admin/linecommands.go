package admin

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

// Commands to the set-top box of a line (xtream/boxcommands.go hands them to
// the box). The scope is the lines' own: resellers reach their and their
// sub-resellers' lines, with every command.
//
//	GET  /api/admin/lines/{id}/box-commands   {online, commands: [{id, kind, stream_id, label, sent_by, created_at, not_before,
//	                                          expires_at, taken_at, taken_by, done_at, old_at, state}]}
//	POST /api/admin/lines/{id}/box-commands   {kind: reload | restart | channel, stream_id (channel: a channel of the line)}
//	POST /api/admin/lines/bulk                {ids, action: "box_command", command, stream_id}; lines without a box: no_box
//	GET  /api/admin/lines/{id}/box-channels   ?q=: the channels the line's box can be sent to, [{id, name}] (up to lineChannelChoices)
//
// A command waits store.BoxCommandWait for the box to ask (boxes ask about once
// a minute), is handed out once and then is over: a box that is switched on
// later does nothing. The same command is not queued twice while it waits
// and a restart not twice within store.BoxRestartGap, so no sender and no
// script can keep a box restarting. The commands of a mass action are handed
// out in turns, lineCommandsPerSecond of them a second.

const (
	lineCommandsPerHour   = 120 // per sender; a mass action counts as one
	lineCommandsPerSecond = 10  // of a mass action, so that the boxes do not all come back at once
)

const lineChannelChoices = 30

const errNoBoxCommand = "error.line_no_box_command"

type lineCommandIn struct {
	Kind     string `json:"kind"`
	StreamID *int64 `json:"stream_id"`
}

// checkCommand checks what a command needs apart from its line; false = answered.
func (h *Handler) checkCommand(w http.ResponseWriter, r *http.Request, in *lineCommandIn) bool {
	if !slices.Contains(store.BoxCommandKinds, in.Kind) {
		h.badRequest(w, r, "kind: reload, restart or channel")
		return false
	}
	if in.Kind != "channel" {
		in.StreamID = nil
	} else if in.StreamID == nil {
		h.badRequest(w, r, "stream_id is required")
		return false
	}
	return true
}

// commandRate counts a send of the caller; false = too many, answered.
func (h *Handler) commandRate(w http.ResponseWriter, r *http.Request) bool {
	n, left, err := h.c.HitLeft(r.Context(), "rl:linecmd:"+strconv.FormatInt(adminID(r), 10), time.Hour)
	if err != nil {
		h.fail(w, r, err)
		return false
	}
	if n > lineCommandsPerHour {
		w.Header().Set("Retry-After", strconv.Itoa(int(left.Seconds())+1))
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.line_command_rate", "n", strconv.Itoa(lineCommandsPerHour))
		return false
	}
	return true
}

// lineBoxes are the set-top boxes of a line that has one; false = answered.
func (h *Handler) lineBoxes(w http.ResponseWriter, r *http.Request, u *store.User) ([]store.Device, bool) {
	if u.Kind == "mag" {
		list, err := h.st.LineDevices(r.Context(), u.ID)
		if err != nil {
			h.fail(w, r, err)
			return nil, false
		}
		if len(list) > 0 {
			return list, true
		}
	}
	httpx.Error(w, r, h.b, http.StatusConflict, errNoBoxCommand)
	return nil, false
}

func (h *Handler) lineCommands(w http.ResponseWriter, r *http.Request) {
	u, scope, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	list, err := h.st.BoxCommands(r.Context(), u.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if scope != nil { // a reseller reads no names of accounts above
		for i, c := range list {
			if c.SenderID == nil || !slices.Contains(scope, *c.SenderID) {
				list[i].SentBy = ""
			}
		}
	}
	devices, err := h.st.LineDevices(r.Context(), u.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"online": xtream.BoxOnline(r.Context(), h.c, devices), "commands": list})
}

func (h *Handler) sendLineCommand(w http.ResponseWriter, r *http.Request) {
	var in lineCommandIn
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	u, _, ok := h.scopedLine(w, r)
	if !ok || !h.checkCommand(w, r, &in) {
		return
	}
	devices, ok := h.lineBoxes(w, r, u)
	if !ok || !h.commandRate(w, r) {
		return
	}
	h.queueCommand(w, r, u, devices, in, 0)
}

// queueCommand queues a checked command for the line; the box is handed it
// after a time.
func (h *Handler) queueCommand(w http.ResponseWriter, r *http.Request, u *store.User, devices []store.Device, in lineCommandIn, after time.Duration) {
	ctx, label := r.Context(), ""
	if in.Kind == "channel" {
		// a channel the line has; never an adult one: the panel puts none on a screen by itself
		s, err := h.st.StreamForUser(ctx, u.ID, *in.StreamID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			h.fail(w, r, err)
			return
		}
		if err != nil || s.StreamType != "live" {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.box_channel_missing")
			return
		}
		if s.IsAdult {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.box_channel_adult")
			return
		}
		label = s.Name
	}
	c, err := h.st.SendBoxCommand(ctx, u.ID, in.Kind, in.StreamID, label, principalID(r), after)
	switch {
	case errors.Is(err, store.ErrBoxCommandWaiting):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.box_command_waiting")
		return
	case errors.Is(err, store.ErrBoxRestartRecent):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.box_restart_recent", "n", strconv.Itoa(int(store.BoxRestartGap.Minutes())))
		return
	case err != nil:
		h.fail(w, r, err)
		return
	}
	_ = xtream.BoxCommandSent(ctx, h.c, u.ID) // without it the box finds the command within an hour: too late
	httpx.JSON(w, http.StatusCreated, map[string]any{"online": xtream.BoxOnline(ctx, h.c, devices), "command": c})
}

// bulkCommand sends one command to many lines, a few a second; those without
// a box are counted.
func (h *Handler) bulkCommand(w http.ResponseWriter, r *http.Request, b *bulkIn) (bulkResult, bool) {
	in := lineCommandIn{Kind: b.Command, StreamID: b.StreamID}
	if !h.checkCommand(w, r, &in) {
		return bulkResult{}, false
	}
	// a background job comes here once per chunk: it counts as one send, and its turns go on
	start, turn, first := time.Now(), new(atomic.Int64), true
	if j, job := r.Context().Value(bulkJobKey{}).(*bulkJob); job {
		start, turn, first = j.start, &j.commandTurn, j.commandSent.CompareAndSwap(false, true)
	}
	// the nth box's turn comes n/lineCommandsPerSecond seconds after the start
	after := func() time.Duration {
		return max(0, time.Until(start.Add(time.Duration(turn.Add(1)-1)*time.Second/lineCommandsPerSecond)))
	}
	if first && !h.commandRate(w, r) {
		return bulkResult{}, false
	}
	res := h.each(r, b.IDs, http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		u, _, ok := h.scopedLine(w, r)
		if !ok {
			return
		}
		if devices, ok := h.lineBoxes(w, r, u); ok {
			h.queueCommand(w, r, u, devices, in, after())
		}
	}, nil)
	failed := res.Failed[:0]
	for _, f := range res.Failed {
		if f.code == errNoBoxCommand {
			res.NoBox++
		} else {
			failed = append(failed, f)
		}
	}
	res.Failed = failed
	return res, true
}

// lineBoxChannels lists the channels a box of the line can be told to open:
// the line's own, without the adult ones, by a part of the name.
func (h *Handler) lineBoxChannels(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	streams, err := h.st.StreamsForUser(r.Context(), u.ID, "live")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	type choice struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	q, out := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))), []choice{}
	for _, s := range streams {
		if len(out) == lineChannelChoices {
			break
		}
		if !s.IsAdult && strings.Contains(strings.ToLower(s.Name), q) {
			out = append(out, choice{s.ID, s.Name})
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}
