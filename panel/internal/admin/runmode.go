package admin

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// A live channel's mode (store/runmode.go): live, on_demand or stopped.
//
//	POST  /api/admin/streams        {…, run_mode}
//	PATCH /api/admin/streams/{id}   {…, run_mode}
//	POST  /api/admin/streams/bulk          {ids, action: "run_mode", run_mode, keep_from?, keep_to?}
//	POST  /api/admin/streams/bulk/preview  the same body → {change, unchanged, refused_count, refused, over: [{id, name, live, connections, wait}]}
//	GET   /api/admin/streams/run-states    → {states: {id: {state, reason}}}, without the idle and the stopped ones
//
// over: the providers with fewer connections than Live channels after the change.

// runModeCode is the error key of a mode a channel cannot have ("": another error).
func runModeCode(err error) string {
	switch {
	case errors.Is(err, store.ErrRunModeCatchup):
		return "error.run_mode_catchup"
	case errors.Is(err, store.ErrRunModePush):
		return "error.run_mode_push"
	case errors.Is(err, store.ErrRunModeDirect):
		return "error.run_mode_direct"
	case errors.Is(err, store.ErrRunModeType):
		return "error.run_mode_live_only"
	}
	return ""
}

const badRunMode = "run_mode must be live, on_demand or stopped"

// runModeSet has the stream servers follow a change of the channels' mode at
// once; for stopped it returns how many viewers were disconnected.
func (h *Handler) runModeSet(ctx context.Context, mode string, ids []int64) int {
	if h.engine2 == nil || len(ids) == 0 {
		return 0
	}
	if mode == store.RunStopped {
		return h.engine2.StopChannels(ctx, ids)
	}
	h.engine2.Refresh(ctx)
	return 0
}

var clockTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// runModeOf reads the change of a bulk request (msg: why it is refused).
func runModeOf(in *bulkIn) (mode string, times *store.RunTimes, msg string) {
	if !store.ValidRunMode(in.RunMode) {
		return "", nil, badRunMode
	}
	if in.KeepFrom == nil && in.KeepTo == nil {
		return in.RunMode, nil, ""
	}
	t := store.RunTimes{}
	if in.KeepFrom != nil {
		t.From = *in.KeepFrom
	}
	if in.KeepTo != nil {
		t.To = *in.KeepTo
	}
	switch {
	case in.RunMode != store.RunLive:
		return "", nil, "keep_from, keep_to: only with run_mode live"
	case t.From == "" && t.To == "":
	case !clockTime.MatchString(t.From) || !clockTime.MatchString(t.To) || t.From == t.To:
		return "", nil, "keep_from, keep_to: both HH:MM and not the same, or both empty (all day)"
	}
	return in.RunMode, &t, ""
}

// bulkRunMode sets the mode of the channels of a bulk request.
func (h *Handler) bulkRunMode(r *http.Request, ids []int64, mode string, times *store.RunTimes) (bulkResult, error) {
	res := bulkResult{Failed: []bulkFail{}}
	set, err := h.st.SetRunMode(r.Context(), ids, mode, times, adminID(r))
	if err != nil {
		return res, err
	}
	lang := i18n.LangFrom(r.Context())
	known := make(map[int64]bool, len(ids))
	for _, id := range append(set.Changed, set.Unchanged...) {
		known[id] = true
	}
	for _, id := range ids {
		switch err := set.Refused[id]; {
		case err != nil:
			code := runModeCode(err)
			res.Failed = append(res.Failed, bulkFail{ID: id, Status: http.StatusConflict, Message: h.b.T(lang, code), code: code})
		case !known[id]:
			res.Failed = append(res.Failed, bulkFail{ID: id, Status: http.StatusNotFound, Message: h.b.T(lang, "error.not_found")})
		}
	}
	res.OK, res.Unchanged = len(set.Changed), len(set.Unchanged)
	res.Disconnected = h.runModeSet(r.Context(), mode, set.Changed)
	bulkStep(r.Context(), len(ids))
	return res, nil
}

// runModePreview is what setting the mode would do, before it is done.
type runModePreview struct {
	advancedPreview
	Over []store.RunModeProvider `json:"over"`
}

func (h *Handler) previewRunMode(w http.ResponseWriter, r *http.Request, in *bulkIn) {
	mode, times, msg := runModeOf(in)
	if msg != "" {
		h.badRequest(w, r, msg)
		return
	}
	rows, err := h.st.RunModesOf(r.Context(), dedupe(in.IDs))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := runModePreview{advancedPreview{Refused: []refusedRow{}}, []store.RunModeProvider{}}
	lang := i18n.LangFrom(r.Context())
	var change []int64
	for _, s := range rows {
		switch err := s.Error(mode); {
		case err != nil:
			out.RefusedCount++
			if len(out.Refused) < maxRefusedShown {
				out.Refused = append(out.Refused, refusedRow{ID: s.ID, Name: s.Name, Message: h.b.T(lang, runModeCode(err))})
			}
		case s.Changes(mode, times):
			change = append(change, s.ID)
		default:
			out.Unchanged++
		}
	}
	out.Change = len(change)
	if mode == store.RunLive && len(change) > 0 {
		over, err := h.st.LiveOverLimit(r.Context(), change)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		out.Over = append(out.Over, over...)
	}
	httpx.JSON(w, http.StatusOK, out)
}

// withRunState fills what the channels do now.
func (h *Handler) withRunState(list ...*store.Stream) {
	if h.engine2 == nil {
		return
	}
	states := h.engine2.RunStates()
	for _, s := range list {
		if s.StreamType != "live" {
			continue
		}
		switch st, ok := states[s.ID]; {
		case s.StoppedAt != nil:
			s.RunState = streamlink.RunStopped
		case !s.Enabled:
		case ok:
			s.RunState, s.RunReason = st.State, st.Reason
		}
	}
}

// runStates are the channels' states for the pages that follow them: small
// even with many channels, as those that wait for a viewer are left out.
func (h *Handler) runStates(w http.ResponseWriter, _ *http.Request) {
	type view struct {
		State  string `json:"state"`
		Reason string `json:"reason,omitempty"`
	}
	out := map[string]view{}
	if h.engine2 != nil {
		for id, st := range h.engine2.RunStates() {
			if st.State != streamlink.RunIdle && st.State != streamlink.RunStopped && st.State != "" {
				out[strconv.FormatInt(id, 10)] = view(st)
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"states": out})
}
