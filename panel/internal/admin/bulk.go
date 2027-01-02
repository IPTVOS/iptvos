package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Mass editing. A bulk action runs the regular single-item handler for every
// selected id, so permissions (resellers: own lines only), credits, validation
// and cache updates are exactly those of a single edit.
//
//	POST /api/admin/lines/bulk    {ids, action, …}   enable | disable | delete | extend | max_connections | expiry |
//	                                                 bouquets_add | bouquets_remove | bouquets_set | owner | rules (linerules.go) |
//	                                                 message (on the lines' set-top boxes; linemessages.go) |
//	                                                 box_command (to the lines' set-top boxes; linecommands.go)
//	POST /api/admin/streams/bulk  {ids, action, …}   enable | disable | delete | name_sync_on | name_sync_off | provider | restart_schedule |
//	                                                 archive_days | user_agent | referer (live channels with a source) |
//	                                                 vod_direct | vod_proxy (VOD titles only) |
//	                                                 categories_add | categories_remove | categories_set |
//	                                                 bouquets_add | bouquets_remove | restart |
//	                                                 advanced (the advanced options, bulkadvanced.go) |
//	                                                 run_mode (live, on_demand or stopped; runmode.go)
//
// Up to maxBulk ids per request; larger selections run as a background job
// (POST …/bulk/jobs, bulkjobs.go), which also reports its progress.

const maxBulk = 5000

// deleteChunk: streams deleted per statement by a bulk delete.
const deleteChunk = 500

type bulkFail struct {
	ID      int64  `json:"id"`
	Status  int    `json:"status"`
	Message string `json:"message"`
	code    string // the error's code
}

type bulkResult struct {
	OK     int        `json:"ok"`
	Failed []bulkFail `json:"failed"`
	// UnclearIDs: changes that broke off without an answer. They may have been
	// made, so they are neither done nor failed.
	UnclearIDs []int64 `json:"unclear_ids,omitempty"`
	// NeverExpires: lines without an end date an extension left as they are
	// (not failures, nothing charged).
	NeverExpires int `json:"never_expires,omitempty"`
	// NoBox: lines without a set-top box, which a message passed over (not
	// failures).
	NoBox int `json:"no_box,omitempty"`
	// Disconnected: viewers closed by a bulk stop.
	Disconnected int `json:"disconnected,omitempty"`
	// Restarting: running channels that move to their new servers in the
	// background (bulk server change).
	Restarting int `json:"restarting,omitempty"`
	// Unchanged: channels that had all of it already (advanced options).
	Unchanged int `json:"unchanged,omitempty"`
	// Starting: channels being started in the background (start, restart of
	// stopped ones, always on); GET /api/admin/start-passes/{id} tells
	// how many came up.
	Starting *passRef `json:"starting,omitempty"`
}

// recorder captures an inner handler's response.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) Write(b []byte) (int, error) { return r.body.Write(b) }
func (r *recorder) WriteHeader(code int)        { r.status = code }

// each runs fn for every id with the JSON body that body(id) returns
// (nil = no body); errors of body() count as failures.
func (h *Handler) each(r *http.Request, ids []int64, method string, fn http.HandlerFunc, body func(id int64) (any, error)) bulkResult {
	res := bulkResult{Failed: []bulkFail{}}
	for _, id := range ids {
		bulkStep(r.Context(), 1)
		// a mass edit that began before a read-only maintenance window changes
		// nothing more once it runs: the rest is refused, id by id
		if h.heldForMaintenance(r) {
			res.Failed = append(res.Failed, bulkFail{ID: id, Status: http.StatusServiceUnavailable,
				Message: h.b.T(i18n.LangFrom(r.Context()), "error.maintenance_read_only"), code: "maintenance_read_only"})
			continue
		}
		var payload []byte
		if body != nil {
			b, err := body(id)
			if err != nil {
				res.Failed = append(res.Failed, bulkFail{ID: id, Status: http.StatusBadRequest, Message: err.Error()})
				continue
			}
			if payload, err = json.Marshal(b); err != nil {
				res.Failed = append(res.Failed, bulkFail{ID: id, Status: http.StatusBadRequest, Message: err.Error()})
				continue
			}
		}
		req := r.Clone(r.Context())
		req.Method = method
		req.SetPathValue("id", strconv.FormatInt(id, 10))
		req.Body = io.NopCloser(bytes.NewReader(payload))
		req.ContentLength = int64(len(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := &recorder{header: http.Header{}, status: http.StatusOK}
		if !h.answered(fn, rec, req) {
			res.UnclearIDs = append(res.UnclearIDs, id)
			continue
		}
		if rec.status >= 400 {
			var e struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			_ = json.Unmarshal(rec.body.Bytes(), &e)
			res.Failed = append(res.Failed, bulkFail{ID: id, Status: rec.status, Message: e.Error.Message, code: e.Error.Code})
			continue
		}
		res.OK++
	}
	return res
}

// heldForMaintenance: the caller is a reseller account and a maintenance
// window leaves the reseller panel open for reading only right now. The
// guard asks this once per request; work that lasts longer asks again.
func (h *Handler) heldForMaintenance(r *http.Request) bool {
	p := principal(r)
	return p != nil && p.Admin != nil && store.IsResellerRole(p.Role) && h.st != nil && h.ResellerReadOnly()
}

// answered runs a handler; false when it broke off (panic) instead of answering.
func (h *Handler) answered(fn http.HandlerFunc, w http.ResponseWriter, r *http.Request) (ok bool) {
	defer func() {
		if p := recover(); p != nil {
			h.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", "a change of a mass edit ended without an answer")
			ok = false
		}
	}()
	fn(w, r)
	return true
}

type bulkIn struct {
	IDs    []int64 `json:"ids"`
	Action string  `json:"action"`
	// Parameters, depending on the action.
	PackageID      *int    `json:"package_id"`
	OwnPackage     bool    `json:"own_package"` // extend: each line with the package it has
	Days           int     `json:"days"`
	AddonIDs       *[]int  `json:"addon_ids"` // extend: the add-ons renewed with the lines (absent: all they have)
	MaxConnections *int    `json:"max_connections"`
	AdultMode      string  `json:"adult_mode"`
	VODLanguage    *string `json:"vod_language"` // lines: the content language ("" = none of its own)
	ExpDate        *string `json:"exp_date"`
	IDsParam       []int   `json:"values"` // bouquet / category ids
	OwnerID        *int64  `json:"owner_id"`
	ProviderID     *int64  `json:"provider_id"`
	EPGOffset      *int    `json:"epg_offset"`   // streams: minutes
	ArchiveDays    *int    `json:"archive_days"` // streams: catch-up days, 0 = off
	// lines: the access rules to set (action rules; linerules.go)
	Rules *Restrictions `json:"rules"`
	// streams: the main source's request headers ("" = the provider's / none)
	SourceUserAgent *string `json:"source_user_agent"`
	SourceReferer   *string `json:"source_referer"`
	Text            string  `json:"text"` // lines: a message for their boxes (days: how long it waits)
	// lines: a command for their boxes (action box_command, linecommands.go)
	Command  string `json:"command"`
	StreamID *int64 `json:"stream_id"`
	// streams: automatic restarts (action restart_schedule)
	RestartSchedule *store.RestartSchedule `json:"restart_schedule"`
	// streams: the advanced options to change (action advanced, bulkadvanced.go)
	Advanced      map[string]json.RawMessage `json:"advanced"`
	MinuteDelay   *int                       `json:"minute_delay"`
	DelayFallback *string                    `json:"delay_fallback"`
	// streams: the mode (action run_mode, runmode.go); the times with live only
	// (missing: each channel keeps its own, both "": all day)
	RunMode  string  `json:"run_mode"`
	KeepFrom *string `json:"keep_from"`
	KeepTo   *string `json:"keep_to"`
}

func (h *Handler) readBulk(w http.ResponseWriter, r *http.Request) (*bulkIn, bool) {
	var in bulkIn
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return nil, false
	}
	if len(in.IDs) == 0 || len(in.IDs) > maxBulk {
		h.badRequest(w, r, "1–5000 ids are required (more: POST …/bulk/jobs)")
		return nil, false
	}
	in.IDs = dedupe(in.IDs) // a line named twice is extended and charged once
	return &in, true
}

// merge applies add / remove / set to a list of ids.
func merge(current, values []int, mode string) []int {
	set := map[int]bool{}
	out := []int{}
	if mode != "set" {
		for _, v := range current {
			set[v] = true
		}
	}
	for _, v := range values {
		if mode == "remove" {
			delete(set, v)
		} else {
			set[v] = true
		}
	}
	keep := func(v int) {
		if set[v] {
			out = append(out, v)
			delete(set, v)
		}
	}
	for _, v := range current { // keep the existing order (first category = primary)
		keep(v)
	}
	for _, v := range values {
		keep(v)
	}
	return out
}

var errUnknownAction = errors.New("unknown action")

func (h *Handler) bulkLines(w http.ResponseWriter, r *http.Request) {
	in, ok := h.readBulk(w, r)
	if !ok {
		return
	}
	var res bulkResult
	patch := func(body map[string]any) bulkResult {
		return h.each(r, in.IDs, http.MethodPatch, h.updateLine, func(int64) (any, error) { return body, nil })
	}
	switch in.Action {
	case "enable":
		res = patch(map[string]any{"status": "active"})
	case "disable":
		res = patch(map[string]any{"status": "disabled"})
	case "delete":
		res = h.each(r, in.IDs, http.MethodDelete, h.deleteLine, nil)
	case "extend":
		with := func(body map[string]any) map[string]any {
			if in.AddonIDs != nil {
				body["addon_ids"] = *in.AddonIDs
			}
			return body
		}
		body := func(int64) (any, error) {
			return with(map[string]any{"package_id": in.PackageID, "days": in.Days}), nil
		}
		if in.OwnPackage { // each line with the package it has
			own, err := h.st.LinePackages(r.Context(), nil, in.IDs) // extendLine checks whose line it is
			if err != nil {
				h.fail(w, r, err)
				return
			}
			body = func(id int64) (any, error) {
				if own[id] == 0 {
					return nil, errors.New(h.b.T(i18n.LangFrom(r.Context()), "error.line_no_package"))
				}
				return with(map[string]any{"package_id": own[id]}), nil
			}
		}
		res = h.each(r, in.IDs, http.MethodPost, h.extendLine, body)
		failed := res.Failed[:0]
		for _, f := range res.Failed {
			if f.code == errNeverExpires {
				res.NeverExpires++
			} else {
				failed = append(failed, f)
			}
		}
		res.Failed = failed
	case "message":
		if res, ok = h.bulkMessage(w, r, in); !ok {
			return
		}
	case "box_command":
		if res, ok = h.bulkCommand(w, r, in); !ok {
			return
		}
	case "max_connections":
		if in.MaxConnections == nil {
			h.badRequest(w, r, "max_connections is required")
			return
		}
		res = patch(map[string]any{"max_connections": *in.MaxConnections})
	case "expiry":
		if in.ExpDate == nil {
			h.badRequest(w, r, "exp_date is required")
			return
		}
		res = patch(map[string]any{"exp_date": *in.ExpDate})
	case "owner":
		if in.OwnerID == nil {
			h.badRequest(w, r, "owner_id is required")
			return
		}
		res = patch(map[string]any{"owner_id": *in.OwnerID})
	case "rules":
		if res, ok = h.bulkRules(w, r, in); !ok {
			return
		}
	case "adult_mode":
		if in.AdultMode == "" {
			h.badRequest(w, r, "adult_mode is required")
			return
		}
		res = patch(map[string]any{"adult_mode": in.AdultMode})
	case "vod_language":
		if in.VODLanguage == nil {
			h.badRequest(w, r, "vod_language is required")
			return
		}
		res = patch(map[string]any{"vod_language": *in.VODLanguage})
	case "bouquets_add", "bouquets_remove", "bouquets_set":
		mode := in.Action[len("bouquets_"):]
		res = h.each(r, in.IDs, http.MethodPatch, h.updateLine, func(id int64) (any, error) {
			current, err := h.st.LineBouquetIDs(r.Context(), id)
			if err != nil {
				return nil, err
			}
			return map[string]any{"bouquet_ids": merge(current, in.IDsParam, mode)}, nil
		})
	default:
		h.badRequest(w, r, errUnknownAction.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

func (h *Handler) bulkStreams(w http.ResponseWriter, r *http.Request) {
	in, ok := h.readBulk(w, r)
	if !ok {
		return
	}
	var res bulkResult
	patch := func(body map[string]any) bulkResult {
		return h.each(r, in.IDs, http.MethodPatch, h.updateStream, func(int64) (any, error) { return body, nil })
	}
	switch in.Action {
	case "enable":
		res = patch(map[string]any{"enabled": true})
	case "disable":
		res = patch(map[string]any{"enabled": false})
	case "delete":
		res = h.deleteStreams(r, in.IDs)
	case "vod_direct", "vod_proxy":
		// Playback of VOD titles: the rest of each one's delivery stays as it is
		direct := in.Action == "vod_direct"
		res = h.each(r, in.IDs, http.MethodPatch, h.updateStream, func(id int64) (any, error) {
			s, err := h.st.StreamByID(r.Context(), id)
			if err != nil {
				return nil, err
			}
			if s.StreamType != "vod" {
				return nil, errors.New(h.b.T(i18n.LangFrom(r.Context()), "error.bulk_vod_only"))
			}
			d := s.Delivery
			d.Direct = direct
			return map[string]any{"delivery": d}, nil
		})
	case "name_sync_on":
		res = patch(map[string]any{"name_sync": true})
	case "name_sync_off":
		res = patch(map[string]any{"name_sync": false})
	case "epg_offset":
		if in.EPGOffset == nil {
			h.badRequest(w, r, "epg_offset is required (minutes)")
			return
		}
		res = patch(map[string]any{"epg_offset": *in.EPGOffset})
	case "restart_schedule":
		if in.RestartSchedule == nil {
			h.badRequest(w, r, "restart_schedule is required ({mode: off} = none)")
			return
		}
		if err := in.RestartSchedule.Validate(); err != nil {
			h.badRequest(w, r, err.Error())
			return
		}
		res = patch(map[string]any{"restart_schedule": *in.RestartSchedule})
	case "archive_days":
		if in.ArchiveDays == nil || *in.ArchiveDays < 0 || *in.ArchiveDays > 30 {
			h.badRequest(w, r, "archive_days is required (0-30)")
			return
		}
		res = h.patchSourced(r, in.IDs, map[string]any{"archive_days": *in.ArchiveDays}, *in.ArchiveDays > 0)
	case "user_agent":
		if in.SourceUserAgent == nil {
			h.badRequest(w, r, "source_user_agent is required (\"\" = the provider's)")
			return
		}
		res = h.patchSourced(r, in.IDs, map[string]any{"source_user_agent": *in.SourceUserAgent}, false)
	case "referer":
		if in.SourceReferer == nil {
			h.badRequest(w, r, "source_referer is required (\"\" = none)")
			return
		}
		res = h.patchSourced(r, in.IDs, map[string]any{"source_referer": *in.SourceReferer}, false)
	case "provider":
		if in.ProviderID == nil {
			h.badRequest(w, r, "provider_id is required (0 = none)")
			return
		}
		res = patch(map[string]any{"provider_id": *in.ProviderID})
	case "advanced":
		c, err := advancedOf(in)
		if err != nil {
			h.badRequest(w, r, err.Error())
			return
		}
		if h.advancedProfileKnown(w, r, c) {
			return
		}
		if res, err = h.bulkAdvanced(r, in, c); err != nil {
			h.fail(w, r, err)
			return
		}
	case "run_mode":
		mode, times, msg := runModeOf(in)
		if msg != "" {
			h.badRequest(w, r, msg)
			return
		}
		var err error
		if res, err = h.bulkRunMode(r, in.IDs, mode, times); err != nil {
			h.fail(w, r, err)
			return
		}
	case "categories_add", "categories_remove", "categories_set":
		mode := in.Action[len("categories_"):]
		res = h.each(r, in.IDs, http.MethodPatch, h.updateStream, func(id int64) (any, error) {
			s, err := h.st.StreamByID(r.Context(), id)
			if err != nil {
				return nil, err
			}
			return map[string]any{"category_ids": merge(s.CategoryIDs, in.IDsParam, mode)}, nil
		})
	case "bouquets_add", "bouquets_remove":
		mode := in.Action[len("bouquets_"):]
		res = h.each(r, in.IDs, http.MethodPut, h.setStreamBouquets, func(id int64) (any, error) {
			list, err := h.st.StreamBouquets(r.Context(), id)
			if err != nil {
				return nil, err
			}
			var direct []int
			for _, b := range list {
				if b.Direct {
					direct = append(direct, b.ID)
				}
			}
			return map[string]any{"bouquet_ids": merge(direct, in.IDsParam, mode)}, nil
		})
	case "start", "stop", "restart":
		// like POST /streams/{id}/control, for many channels (see streamctl.go)
		if in.Action == "start" && len(in.IDs) > maxBulkStart {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bulk_start_limit", "n", strconv.Itoa(maxBulkStart))
			return
		}
		res = bulkResult{Failed: []bulkFail{}}
		var streams []*store.Stream
		for _, id := range in.IDs {
			s, err := h.st.StreamByID(r.Context(), id)
			if err != nil {
				res.Failed = append(res.Failed, bulkFail{ID: id, Status: http.StatusNotFound, Message: store.ErrNotFound.Error()})
				continue
			}
			if !s.Enabled {
				res.Failed = append(res.Failed, bulkFail{ID: id, Status: http.StatusConflict, Message: h.b.T(i18n.LangFrom(r.Context()), "error.stream_disabled")})
				continue
			}
			streams = append(streams, s)
		}
		// stop keeps them stopped until start or restart, which end it (see streamctl.go):
		// like Stop on one channel, the running ones and those that are Live (they
		// run without a viewer); another idle channel of the selection stays ready for its viewers.
		ready := map[string]bool{}
		engine := h.engine2 != nil
		if in.Action == "stop" && engine { // the running ones by the servers' reports (#82)
			live := h.engine2.LiveChannels()
			for _, s := range streams {
				ready["live/"+s.Slug] = live[s.ID].Online
			}
		}
		ids := make([]int64, 0, len(streams))
		for _, s := range streams {
			if in.Action != "stop" || s.RunHeld != "" || s.EngineOptions.KeepRunning || ready["live/"+s.Slug] {
				ids = append(ids, s.ID)
			}
		}
		if len(ids) > 0 {
			_, err := h.st.SetStreamStopped(r.Context(), ids, adminID(r), in.Action == "stop")
			if err != nil {
				h.fail(w, r, err)
				return
			}
		}
		if in.Action == "stop" && engine { // out of the list, stopped on the servers, sessions closed
			res.Disconnected = h.engine2.StopChannels(r.Context(), ids)
			res.OK = len(streams)
			break
		}
		// the channels to start, followed by one pass (restart: those not running)
		var warm []*store.Stream
		for _, s := range streams {
			switch in.Action {
			case "start":
				warm = append(warm, s)
			default:
				restarted, failed, err := h.restartPathOn(r.Context(), "live/"+s.Slug)
				if err != nil {
					res.Failed = append(res.Failed, bulkFail{ID: s.ID, Status: http.StatusBadGateway, Message: err.Error()})
					continue
				}
				if len(failed) > 0 {
					res.Failed = append(res.Failed, bulkFail{ID: s.ID, Status: http.StatusBadGateway, Message: serverErrors(failed)})
					continue
				}
				if in.Action == "restart" && !restarted {
					warm = append(warm, s)
				}
			}
			res.OK++
		}
		if len(warm) > 0 && (h.previews != nil || engine) {
			pass := h.passes.newPass(len(warm), time.Now().Add(warmUpTimeout+5*time.Second))
			for _, s := range warm {
				h.warmUpAs(adminID(r), s, pass)
			}
			res.Starting = pass.ref()
		}
	default:
		h.badRequest(w, r, errUnknownAction.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

// patchSourced changes live channels that read a source: VOD titles and the
// panel's own 24/7 channels are refused; recorded: also those whose settings
// do not allow recording.
func (h *Handler) patchSourced(r *http.Request, ids []int64, body map[string]any, recorded bool) bulkResult {
	return h.each(r, ids, http.MethodPatch, h.updateStream, func(id int64) (any, error) {
		s, err := h.st.StreamByID(r.Context(), id)
		if err != nil {
			return nil, err
		}
		lang := i18n.LangFrom(r.Context())
		if s.StreamType != "live" || strings.HasPrefix(s.SourceURL, playout.SourcePrefix) {
			return nil, errors.New(h.b.T(lang, "error.bulk_sourced_only"))
		}
		if recorded && !s.EngineOptions.Recorded() {
			return nil, errors.New(h.b.T(lang, "admin.adv_catchup_off"))
		}
		return body, nil
	})
}

// deleteStreams deletes channels like DELETE /streams/{id} for each id (the
// same team-only route guards both), deleteChunk per statement instead of one
// request each: missing ids fail with 404. A chunk the database refuses is
// tried id by id, so one bad id does not fail the others. The servers drop
// the deleted channels with one sync.
func (h *Handler) deleteStreams(r *http.Request, ids []int64) bulkResult {
	res := bulkResult{Failed: []bulkFail{}}
	notFound := func(id int64) bulkFail {
		return bulkFail{ID: id, Status: http.StatusNotFound, Message: h.b.T(i18n.LangFrom(r.Context()), "error.not_found")}
	}
	for from := 0; from < len(ids); from += deleteChunk {
		chunk := ids[from:min(from+deleteChunk, len(ids))]
		gone, err := h.st.DeleteStreams(r.Context(), chunk)
		broken := map[int64]bool{} // failed for another reason than missing
		if err != nil {
			gone = gone[:0]
			for _, id := range chunk {
				switch err := h.st.DeleteStream(r.Context(), id); {
				case err == nil:
					gone = append(gone, id)
				case errors.Is(err, store.ErrNotFound):
				default:
					h.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
					res.Failed = append(res.Failed, bulkFail{ID: id, Status: http.StatusInternalServerError, Message: h.b.T(i18n.LangFrom(r.Context()), "error.internal")})
					broken[id] = true
				}
			}
		}
		deleted := make(map[int64]bool, len(gone))
		for _, id := range gone {
			deleted[id] = true
		}
		res.OK += len(gone)
		for _, id := range chunk {
			if !deleted[id] && !broken[id] {
				res.Failed = append(res.Failed, notFound(id))
			}
		}
		bulkStep(r.Context(), len(chunk))
	}
	return res
}

// serverErrors is "lb1: error; lb2: error".
func serverErrors(list []serverError) string {
	parts := make([]string, 0, len(list))
	for _, f := range list {
		name := f.Name
		if name == "" {
			name = "#" + strconv.Itoa(f.Server)
		}
		parts = append(parts, name+": "+secure.MaskURLs(f.Error))
	}
	return strings.Join(parts, "; ")
}
