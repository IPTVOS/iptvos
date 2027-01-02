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
//	GET    /api/admin/lines/{id}/box-commands        {online, mode (portal | events: how the box asked last), commands: [{id, kind,
//	                                                 stream_id, label, sent_by, created_at, not_before, expires_at, taken_at,
//	                                                 taken_by, done_at, old_at, cancelled_at, state}]}
//	POST   /api/admin/lines/{id}/box-commands        {kind: reload | restart | channel, stream_id (channel: a channel of the line)}
//	DELETE /api/admin/lines/{id}/box-commands/{cid}  withdraws a command no box has taken yet (409 otherwise)
//	POST   /api/admin/lines/bulk                     {ids, action: "box_command", command, stream_id}; lines without a box: no_box
//	POST   /api/admin/lines/bulk/jobs/{id}/withdraw  a mass action of commands: stops it and withdraws what no box has taken → the job
//	POST   /api/admin/lines/box-count                {ids} → {boxes}: how many of the lines have a box
//	GET    /api/admin/lines/{id}/box-channels        ?q=: the channels the line's box can be sent to, [{id, name}] (up to lineChannelChoices)
//
// A command waits store.BoxCommandWait for the box to ask (boxes ask about once
// a minute), is handed out once and then is over: a box that is switched on
// later does nothing. One command waits per line, and the same kind is not
// sent again within store.BoxCommandGap, so no sender and no script can keep
// a box restarting, reloading or zapping. The commands of a mass action are
// handed out in turns, lineCommandsPerSecond of them a second.

// lineCommandsPerHour: per sender, counted by lines. The turns of a mass
// action let 36,000 boxes through in an hour, and a sender can reach every box
// of a large panel once in that time; a script that loops is stopped all the
// same, and the gaps per line hold whatever the allowance is.
var lineCommandsPerHour int64 = 20000

// lineCommandsPerSecond: of a mass action, so that the boxes do not all come back at once.
const lineCommandsPerSecond = 10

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
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.line_command_rate", "n", strconv.FormatInt(lineCommandsPerHour, 10))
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
	online, mode := xtream.BoxOnline(r.Context(), h.c, u.ID)
	httpx.JSON(w, http.StatusOK, map[string]any{"online": online, "mode": mode, "commands": list})
}

func (h *Handler) cancelLineCommand(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	cid, err := strconv.ParseInt(r.PathValue("cid"), 10, 64)
	if err != nil {
		h.badRequest(w, r, "invalid id")
		return
	}
	done, err := h.st.CancelBoxCommand(r.Context(), u.ID, cid)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if !done {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.box_command_taken")
		return
	}
	_ = xtream.BoxCommandsChanged(r.Context(), h.c, u.ID)
	w.WriteHeader(http.StatusNoContent)
}

// lineBoxCount tells how many of the lines have a set-top box, for the
// question before a mass restart.
func (h *Handler) lineBoxCount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if err := decode(w, r, &in); err != nil || len(in.IDs) > maxBulkJob {
		h.badRequest(w, r, "ids: up to "+strconv.Itoa(maxBulkJob))
		return
	}
	scope, err := h.guard.Scope(r.Context(), principal(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	n, err := h.st.CountBoxLines(r.Context(), in.IDs, scope)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"boxes": n})
}

// withdrawBulkCommands stops a mass action of commands and withdraws those
// no box has taken yet.
func (h *Handler) withdrawBulkCommands(w http.ResponseWriter, r *http.Request) {
	j := bulkJobList.get(r.PathValue("id"))
	if j == nil || j.Kind != "lines" || j.admin != adminID(r) {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	if j.Action != "box_command" {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.bad_request", "detail", "only a mass action of commands can be withdrawn")
		return
	}
	j.withdrawn.Store(true) // first: a line queued from now on is withdrawn by its sender (bulkCommand)
	n, err := h.st.CancelBoxCommandsOfJob(r.Context(), j.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	j.withdrawnN.Add(n)
	httpx.JSON(w, http.StatusOK, j.view())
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
	if _, ok := h.lineBoxes(w, r, u); !ok || !h.commandRate(w, r) {
		return
	}
	h.queueCommand(w, r, u, in, 0, "")
}

// queueCommand queues a checked command for the line; the box is handed it
// after a time. job: the mass action it belongs to.
func (h *Handler) queueCommand(w http.ResponseWriter, r *http.Request, u *store.User, in lineCommandIn, after time.Duration, job string) {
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
	c, err := h.st.SendBoxCommand(ctx, u.ID, in.Kind, in.StreamID, label, principalID(r), after, job)
	switch {
	case errors.Is(err, store.ErrBoxCommandWaiting):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.box_command_waiting")
		return
	case errors.Is(err, store.ErrBoxCommandRecent) && in.Kind == "restart":
		httpx.Error(w, r, h.b, http.StatusConflict, "error.box_restart_recent", "n", strconv.Itoa(int(store.BoxCommandGap(in.Kind).Minutes())))
		return
	case errors.Is(err, store.ErrBoxCommandRecent):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.box_command_recent", "n", strconv.Itoa(int(store.BoxCommandGap(in.Kind).Seconds())))
		return
	case err != nil:
		h.fail(w, r, err)
		return
	}
	_ = xtream.BoxCommandSent(ctx, h.c, u.ID, c.NotBefore) // without it the box finds the command within an hour: too late
	online, mode := xtream.BoxOnline(ctx, h.c, u.ID)
	httpx.JSON(w, http.StatusCreated, map[string]any{"online": online, "mode": mode, "command": c})
}

// bulkCommand sends one command to many lines, a few a second; those without
// a box are counted.
func (h *Handler) bulkCommand(w http.ResponseWriter, r *http.Request, b *bulkIn) (bulkResult, bool) {
	in := lineCommandIn{Kind: b.Command, StreamID: b.StreamID}
	if !h.checkCommand(w, r, &in) {
		return bulkResult{}, false
	}
	// a background job comes here once per chunk: its turns go on
	start, turn := time.Now(), new(atomic.Int64)
	j, _ := r.Context().Value(bulkJobKey{}).(*bulkJob)
	job := ""
	if j != nil {
		start, turn, job = j.start, &j.commandTurn, j.ID
	}
	// the nth box's turn comes n/lineCommandsPerSecond seconds after the start
	after := func() time.Duration {
		return max(0, time.Until(start.Add(time.Duration(turn.Add(1)-1)*time.Second/lineCommandsPerSecond)))
	}
	res := h.each(r, b.IDs, http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		if j != nil && j.withdrawn.Load() {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.box_command_withdrawn")
			return
		}
		u, _, ok := h.scopedLine(w, r)
		if !ok {
			return
		}
		// every line counts in the sender's allowance
		if _, ok := h.lineBoxes(w, r, u); ok && h.commandRate(w, r) {
			h.queueCommand(w, r, u, in, after(), job)
			if j != nil && j.withdrawn.Load() { // withdrawn while this one was queued
				if n, err := h.st.CancelBoxCommandsOfJob(r.Context(), job); err == nil {
					j.withdrawnN.Add(n)
				}
			}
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
