package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// The advanced options of many channels at once (Mass edit and the channel
// list › Advanced options):
//
//	POST /api/admin/streams/bulk          {ids, action: "advanced", advanced: {…}, minute_delay?, delay_fallback?}
//	POST /api/admin/streams/bulk/preview  the same body → {change, unchanged, refused_count, refused: [{id, name, message}]}
//
// advanced holds only the options to change, by their names in a channel's
// engine_options (store.ChannelOptions); every other one stays as each
// channel has it. A channel's new options are its own with those laid over
// them, and they are saved through the channel's own PATCH: what holds for one
// channel holds here (a direct source has no transcoding and no catch-up, a
// Direct Stream is not kept running, …). The Minute Delay goes the way of the
// channel editor too (streamlink.SetDelay). Only live channels with a source
// of their own; a channel that has all of it already is left alone, and one
// that cannot have an option that was asked for is refused with the reason.
// Each channel's options are saved only if they are still what this read
// (engine_options_was): another change in between is not written over.

// bulkAdvancedKeys are the options a mass edit may set: all but the custom
// SID, which names one channel.
var bulkAdvancedKeys = func() map[string]bool {
	out := map[string]bool{}
	t := reflect.TypeOf(store.ChannelOptions{})
	for i := range t.NumField() {
		if k := t.Field(i).Tag.Get("json"); k != "" && k != "custom_sid" {
			out[k] = true
		}
	}
	return out
}()

// advancedChange is what a mass edit of the advanced options asks for.
type advancedChange struct {
	Options  map[string]json.RawMessage
	Delay    *int    // minutes
	Fallback *string // "live" or "stop"
}

// advancedOf reads and checks the change of a bulk request.
func advancedOf(in *bulkIn) (advancedChange, error) {
	c := advancedChange{Options: in.Advanced, Delay: in.MinuteDelay, Fallback: in.DelayFallback}
	if len(c.Options) == 0 && c.Delay == nil && c.Fallback == nil {
		return c, errors.New("advanced, minute_delay or delay_fallback is required")
	}
	for k, v := range c.Options {
		if !bulkAdvancedKeys[k] {
			return c, errors.New("advanced: unknown option " + k)
		}
		if strings.TrimSpace(string(v)) == "null" { // not "leave it": an option has a value or is not named
			return c, errors.New("advanced: " + k + " is null; name an option only with the value to set")
		}
	}
	if c.Delay != nil && *c.Delay < 0 || c.Fallback != nil && *c.Fallback != "live" && *c.Fallback != "stop" {
		return c, streamlink.ErrBadDelay
	}
	// the options must be of their types: laid over the defaults they have to read
	if _, err := c.options(store.DefaultChannelOptions()); err != nil {
		return c, errors.New("advanced: " + err.Error())
	}
	return c, nil
}

// options is cur with the change laid over it, unchecked.
func (c advancedChange) options(cur store.ChannelOptions) (store.ChannelOptions, error) {
	if len(c.Options) == 0 {
		return cur, nil
	}
	raw, err := json.Marshal(cur)
	if err != nil {
		return cur, err
	}
	all := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &all); err != nil {
		return cur, err
	}
	for k, v := range c.Options {
		all[k] = v
	}
	if raw, err = json.Marshal(all); err != nil {
		return cur, err
	}
	var next store.ChannelOptions
	err = json.Unmarshal(raw, &next)
	return next, err
}

// notTaken is the first of the asked options that next, the channel's options
// after the check, does not hold as asked: the channel cannot have it
// (Clean drops what does not go together: no transcoding of a direct source,
// no keeping a Direct Stream running, no hours without keeping it running).
func (c advancedChange) notTaken(next store.ChannelOptions) string {
	raw, err := json.Marshal(next)
	if err != nil {
		return ""
	}
	have := map[string]any{}
	if json.Unmarshal(raw, &have) != nil {
		return ""
	}
	keys := make([]string, 0, len(c.Options))
	for k := range c.Options {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		var want any
		if json.Unmarshal(c.Options[k], &want) != nil {
			continue
		}
		got := have[k]
		if got == nil { // left out of the JSON: its zero value
			got = reflect.Zero(reflect.TypeOf(want)).Interface()
		}
		if !reflect.DeepEqual(got, want) {
			return k
		}
	}
	return ""
}

// advancedPlan is what the change does to one channel.
type advancedPlan struct {
	Options  *store.ChannelOptions // nil: they stay
	Was      store.ChannelOptions  // as they were read: saved only if they still are
	Delay    bool                  // its Minute Delay changes
	Minutes  int
	Fallback string
}

func (p advancedPlan) changes() bool { return p.Options != nil || p.Delay }

// Why a channel is refused.
const (
	advNotSourced = "error.bulk_sourced_only"
	advNoCatchup  = "error.bulk_delay_needs_catchup"
	// an option the channel cannot have, by the option
	advNoTranscode = "error.bulk_direct_no_transcode"
	advNoKeep      = "error.bulk_direct_no_keep"
	advNoKeepTimes = "error.bulk_keep_times_need_keep"
	advNoQualities = "error.bulk_ready_needs_qualities"
	advNotTaken    = "error.bulk_option_not_taken" // {option}
)

// advNotTakenCode is why the channel cannot have option k.
func advNotTakenCode(k string) string {
	switch k {
	case "transcode", "qualities":
		return advNoTranscode
	case "keep_running":
		return advNoKeep
	case "qualities_ready":
		return advNoQualities
	case "keep_from", "keep_to":
		return advNoKeepTimes
	}
	return advNotTaken
}

// plan is what c does to channel s; code: why it cannot (an i18n key; option:
// the option it is about, for advNotTaken), or "" with err for options no
// channel can have.
func (c advancedChange) plan(s store.ChannelSettings) (p advancedPlan, code string, err error) {
	p, code, _, err = c.planOf(s)
	return p, code, err
}

func (c advancedChange) planOf(s store.ChannelSettings) (p advancedPlan, code, option string, err error) {
	if s.StreamType != "live" || strings.HasPrefix(s.SourceURL, playout.SourcePrefix) {
		return p, advNotSourced, "", nil
	}
	next, err := c.options(s.Options)
	if err == nil {
		err = next.Clean()
	}
	if err != nil {
		return p, "", "", err
	}
	// asked for and not possible on this channel is a refusal with its reason, never "has it already"
	if k := c.notTaken(next); k != "" {
		return p, advNotTakenCode(k), k, nil
	}
	if !next.Equal(s.Options) {
		p.Options, p.Was = &next, s.Options
	}
	p.Minutes, p.Fallback = s.MinuteDelay, s.Fallback
	if c.Delay != nil {
		p.Minutes = *c.Delay
	}
	if c.Fallback != nil {
		p.Fallback = *c.Fallback
	}
	days := s.ArchiveDays
	if !next.Recorded() { // saving the options ends the catch-up (Store.UpdateStream)
		days = 0
	}
	if p.Minutes != s.MinuteDelay || p.Fallback != s.Fallback {
		if p.Minutes > 0 && p.Minutes >= min(days, 365)*24*60 {
			if c.Delay == nil { // only the fallback was asked for: the delay it has stays the engine's business
				p.Minutes = s.MinuteDelay
			} else {
				return p, advNoCatchup, "", nil
			}
		}
		p.Delay = p.Minutes != s.MinuteDelay || p.Fallback != s.Fallback
	}
	return p, "", "", nil
}

// bulkAdvanced applies the change to the channels ids.
func (h *Handler) bulkAdvanced(r *http.Request, in *bulkIn, c advancedChange) (bulkResult, error) {
	res := bulkResult{Failed: []bulkFail{}}
	rows, err := h.st.ChannelSettingsOf(r.Context(), in.IDs)
	if err != nil {
		return res, err
	}
	lang := i18n.LangFrom(r.Context())
	plans := map[int64]advancedPlan{}
	var patch []int64
	for _, s := range rows {
		p, code, option, err := c.planOf(s)
		switch {
		case code != "":
			res.Failed = append(res.Failed, bulkFail{ID: s.ID, Status: http.StatusConflict, Message: h.b.T(lang, code, "option", option), code: code})
		case err != nil:
			res.Failed = append(res.Failed, bulkFail{ID: s.ID, Status: http.StatusBadRequest, Message: err.Error()})
		case !p.changes():
			res.Unchanged++
		default:
			plans[s.ID] = p
			if p.Options != nil {
				patch = append(patch, s.ID)
			}
			continue
		}
		bulkStep(r.Context(), 1)
	}
	found := make(map[int64]bool, len(rows))
	for _, s := range rows {
		found[s.ID] = true
	}
	for _, id := range in.IDs { // deleted meanwhile
		if !found[id] {
			res.Failed = append(res.Failed, bulkFail{ID: id, Status: http.StatusNotFound, Message: h.b.T(lang, "error.not_found")})
			bulkStep(r.Context(), 1)
		}
	}
	failed := map[int64]bool{}
	if len(patch) > 0 {
		saved := h.each(r, patch, http.MethodPatch, h.updateStream, func(id int64) (any, error) {
			return map[string]any{"engine_options": plans[id].Options, "engine_options_was": plans[id].Was}, nil
		})
		res.Failed = append(res.Failed, saved.Failed...)
		res.UnclearIDs = append(res.UnclearIDs, saved.UnclearIDs...)
		for _, f := range saved.Failed {
			failed[f.ID] = true
		}
		for _, id := range saved.UnclearIDs {
			failed[id] = true
		}
	}
	delayed := false
	for _, s := range rows {
		p, ok := plans[s.ID]
		if !ok || failed[s.ID] {
			continue
		}
		if p.Options == nil {
			bulkStep(r.Context(), 1) // each counted the others
		}
		if p.Delay {
			err := errors.New(h.b.T(lang, "error.not_found"))
			if h.engine2 != nil {
				err = h.engine2.SetDelay(r.Context(), s.ID, p.Minutes, p.Fallback)
			}
			if err != nil {
				msg := err.Error()
				if errors.Is(err, streamlink.ErrBadDelay) {
					msg = h.b.T(lang, advNoCatchup)
				}
				res.Failed = append(res.Failed, bulkFail{ID: s.ID, Status: http.StatusConflict, Message: msg})
				continue
			}
			delayed = true
		}
		res.OK++
	}
	if delayed {
		h.engine2.Replan(r.Context())
	}
	return res, nil
}

// advancedPreview is what the change would do, before it is made.
type advancedPreview struct {
	Change       int          `json:"change"`
	Unchanged    int          `json:"unchanged"`
	RefusedCount int          `json:"refused_count"`
	Refused      []refusedRow `json:"refused"` // the first maxRefusedShown
}

type refusedRow struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Message string `json:"message"`
}

const maxRefusedShown = 50

// previewBulkStreams counts what a mass edit of the advanced options would
// change. It takes a selection of any size a job takes.
func (h *Handler) previewBulkStreams(w http.ResponseWriter, r *http.Request) {
	var in bulkIn
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.Action != "advanced" && in.Action != "run_mode" || len(in.IDs) == 0 || len(in.IDs) > maxBulkJob {
		h.badRequest(w, r, "action advanced or run_mode and 1–200000 ids are required")
		return
	}
	if in.Action == "run_mode" {
		h.previewRunMode(w, r, &in)
		return
	}
	c, err := advancedOf(&in)
	if err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if h.advancedProfileKnown(w, r, c) {
		return
	}
	ids := dedupe(in.IDs)
	lang := i18n.LangFrom(r.Context())
	out := advancedPreview{Refused: []refusedRow{}}
	refuse := func(s store.ChannelSettings, msg string) {
		out.RefusedCount++
		if len(out.Refused) < maxRefusedShown {
			out.Refused = append(out.Refused, refusedRow{ID: s.ID, Name: s.Name, Message: msg})
		}
	}
	for from := 0; from < len(ids); from += maxBulk {
		rows, err := h.st.ChannelSettingsOf(r.Context(), ids[from:min(from+maxBulk, len(ids))])
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for _, s := range rows {
			p, code, option, err := c.planOf(s)
			switch {
			case code != "":
				refuse(s, h.b.T(lang, code, "option", option))
			case err != nil:
				refuse(s, err.Error())
			case p.changes():
				out.Change++
			default:
				out.Unchanged++
			}
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// advancedProfileKnown refuses a change to a transcoding profile that does
// not exist: true when the request was answered.
func (h *Handler) advancedProfileKnown(w http.ResponseWriter, r *http.Request, c advancedChange) bool {
	var key string
	var qualities, own []string
	// of another type than these: the options' own check says so
	_ = json.Unmarshal(c.Options["transcode"], &key)
	_ = json.Unmarshal(c.Options["qualities"], &qualities)
	for _, k := range append(qualities, key) {
		if _, ok := store.OwnTranscode(k); ok { // a built-in one, or no profile's key: each channel's check says so
			own = append(own, k)
		}
	}
	return h.transcodeKnown(w, r, own...)
}
