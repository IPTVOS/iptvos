package admin

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"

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
//	POST  /api/admin/streams/bulk/preview  the same body → {change, unchanged, refused_count, refused}
//	GET   /api/admin/streams/run-states    → {down: {reason: [id]}}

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

// previewRunMode is what setting the mode would do, before it is done.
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
	out := advancedPreview{Refused: []refusedRow{}}
	lang := i18n.LangFrom(r.Context())
	for _, s := range rows {
		switch err := s.Error(mode); {
		case err != nil:
			out.RefusedCount++
			if len(out.Refused) < maxRefusedShown {
				out.Refused = append(out.Refused, refusedRow{ID: s.ID, Name: s.Name, Message: h.b.T(lang, runModeCode(err))})
			}
		case s.Changes(mode, times):
			out.Change++
		default:
			out.Unchanged++
		}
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
		setRunState(s, states[s.ID])
	}
}

// saidWithRunState fills it in the answer for one saved channel. A change of
// many (each) reads no answer: there it is left out, as it costs a look at
// all channels of the servers' reports for every one saved.
func (h *Handler) saidWithRunState(w http.ResponseWriter, s *store.Stream) {
	if _, many := w.(*recorder); !many && h.engine2 != nil && s.StreamType == "live" {
		setRunState(s, h.engine2.RunStateOf(s.ID))
	}
}

func setRunState(s *store.Stream, st streamlink.RunState) {
	switch {
	case s.StreamType != "live":
	case s.StoppedAt != nil:
		s.RunState = store.RunStopped
	case s.Enabled:
		s.RunState, s.RunReason = st.State, st.Reason
	}
}

// runStates are the channels that should run and do not, for the pages that
// follow them every few seconds: by reason, as with many channels a server
// that is away would repeat it for each.
func (h *Handler) runStates(w http.ResponseWriter, _ *http.Request) {
	down := map[string][]int64{}
	if h.engine2 != nil {
		for id, st := range h.engine2.RunStates() {
			if st.State == streamlink.RunDown {
				down[st.Reason] = append(down[st.Reason], id)
			}
		}
	}
	for _, ids := range down {
		slices.Sort(ids)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"down": down})
}
