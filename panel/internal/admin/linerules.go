package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Access rules beyond the single line (store/linerules.go):
//
//	GET  /api/admin/packages/{id}/line-rules   what applying the package's defaults to its lines would do:
//	                                           {lines, change, by_hand, unchanged}
//	POST /api/admin/packages/{id}/line-rules   applies them: the same counts
//	POST /api/admin/lines/bulk                 {ids, action: "rules", rules: {allowed_countries?, allowed_uas?, allowed_ips?,
//	                                           isp_lock?, reset_isp?, allow_vpn?, prefer_server?, out_formats?,
//	                                           conn_rule?}}: only what is named changes
//	POST /api/admin/lines/bulk/preview         the same body → {change, unchanged, refused_count}
//
// A mass edit saves each line through the line's own PATCH, so the rights
// are those of a single edit; a line that has all of it already is left alone.
func (h *Handler) registerLineRules(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/packages/{id}/line-rules", h.guard.Protect("admin", h.packageRulesPreview))
	mux.HandleFunc("POST /api/admin/packages/{id}/line-rules", h.guard.Protect("admin", h.applyPackageRules))
	mux.HandleFunc("POST /api/admin/lines/bulk/preview", h.guard.ProtectAny(h.bulkLinesPreview))
}

func (h *Handler) packageRulesPreview(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	res, err := h.st.PackageRulesPreview(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

func (h *Handler) applyPackageRules(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	res, err := h.st.ApplyPackageRules(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// The next use reads the lines' new rules. The change is saved: the
	// cached profiles go although the caller may have left meanwhile.
	if err := h.c.DropUsers(context.WithoutCancel(r.Context()), res.Changed); err != nil {
		h.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", "cached lines not dropped: "+err.Error())
	}
	httpx.JSON(w, http.StatusOK, res)
}

// rulesChange reads and checks the rules of a mass edit; status 0: fine.
func rulesChange(in *bulkIn, staff bool) (rs Restrictions, status int, key, detail string) {
	if in.Rules == nil {
		return rs, http.StatusBadRequest, "error.bad_request", "rules is required"
	}
	rs = *in.Rules
	if rs.PlayScheme != nil {
		return rs, http.StatusBadRequest, "error.bad_request", "rules: play_scheme is not an access rule"
	}
	if rs.AllowedIPs == nil && rs.AllowedCountries == nil && rs.AllowedUAs == nil && rs.ISPLock == nil && !rs.ResetISP && rs.AllowVPN == nil && !rs.delivery() {
		return rs, http.StatusBadRequest, "error.bad_request", "rules: nothing to change"
	}
	if (rs.AllowVPN != nil || rs.delivery()) && !staff { // the exemption from the VPN block and how a line is served are the team's
		return rs, http.StatusForbidden, "error.reseller_line_fields", ""
	}
	if msg := rs.normalize(); msg != "" {
		return rs, http.StatusBadRequest, "error.bad_request", msg
	}
	return rs, 0, "", ""
}

// forKind: the rules as a line of kind takes them. A MAG line takes no apps:
// its box signs in with the box's user agent (store/linerules.go).
func (rs Restrictions) forKind(kind string) Restrictions {
	if kind == "mag" {
		rs.AllowedUAs = nil
	}
	return rs
}

// changes reports whether the rules rs give line l anything it does not have.
func (rs Restrictions) changes(l store.LineRuleState) bool {
	rs = rs.forKind(l.Kind)
	lock := l.ISPLock
	if rs.ISPLock != nil {
		lock = *rs.ISPLock
	}
	return rs.AllowedIPs != nil && !store.SameRules(*rs.AllowedIPs, l.AllowedIPs) ||
		rs.AllowedCountries != nil && !store.SameRules(*rs.AllowedCountries, l.AllowedCountries) ||
		rs.AllowedUAs != nil && !store.SameRules(*rs.AllowedUAs, l.AllowedUAs) ||
		lock != l.ISPLock || rs.AllowVPN != nil && *rs.AllowVPN != l.AllowVPN ||
		rs.PreferServer != nil && *rs.PreferServer != l.PreferServer ||
		rs.OutFormats != nil && !store.SameRules(*rs.OutFormats, l.OutFormats) ||
		rs.ConnRule != nil && *rs.ConnRule != l.ConnRule ||
		rs.ResetISP && lock && l.ISPASN != 0
}

// body is the PATCH of a line that sets the rules.
func (rs Restrictions) body() map[string]any {
	out := map[string]any{}
	if rs.AllowedIPs != nil {
		out["allowed_ips"] = *rs.AllowedIPs
	}
	if rs.AllowedCountries != nil {
		out["allowed_countries"] = *rs.AllowedCountries
	}
	if rs.AllowedUAs != nil {
		out["allowed_uas"] = *rs.AllowedUAs
	}
	if rs.ISPLock != nil {
		out["isp_lock"] = *rs.ISPLock
	}
	if rs.ResetISP {
		out["reset_isp"] = true
	}
	if rs.AllowVPN != nil {
		out["allow_vpn"] = *rs.AllowVPN
	}
	if rs.PreferServer != nil {
		out["prefer_server"] = *rs.PreferServer
	}
	if rs.OutFormats != nil {
		out["out_formats"] = *rs.OutFormats
	}
	if rs.ConnRule != nil {
		out["conn_rule"] = *rs.ConnRule
	}
	return out
}

// rulesPlan sorts the selection: the lines the rules change, the ones that
// have all of it already, and the ids that are not lines of the caller.
// boxes are the MAG lines among those that change.
func (h *Handler) rulesPlan(r *http.Request, ids []int64, rs Restrictions) (change []int64, unchanged int, unknown []int64, boxes map[int64]bool, err error) {
	scope, err := h.guard.Scope(r.Context(), principal(r))
	if err != nil {
		return nil, 0, nil, nil, err
	}
	states, err := h.st.LineRuleStates(r.Context(), scope, ids)
	if err != nil {
		return nil, 0, nil, nil, err
	}
	boxes = map[int64]bool{}
	byID := make(map[int64]store.LineRuleState, len(states))
	for _, l := range states {
		byID[l.ID] = l
	}
	for _, id := range ids { // in the order of the selection
		l, ok := byID[id]
		switch {
		case !ok:
			unknown = append(unknown, id)
		case rs.changes(l):
			change = append(change, id)
			if l.Kind == "mag" {
				boxes[id] = true
			}
		default:
			unchanged++
		}
	}
	return change, unchanged, unknown, boxes, nil
}

// bulkRules sets access rules on the selected lines.
func (h *Handler) bulkRules(w http.ResponseWriter, r *http.Request, in *bulkIn) (bulkResult, bool) {
	rs, status, key, detail := rulesChange(in, principal(r).IsStaff())
	if status != 0 {
		httpx.Error(w, r, h.b, status, key, "detail", detail)
		return bulkResult{}, false
	}
	change, _, unknown, boxes, err := h.rulesPlan(r, in.IDs, rs)
	if err != nil {
		h.fail(w, r, err)
		return bulkResult{}, false
	}
	if len(change) > 0 && !h.mayRestrictLines(w, r) {
		return bulkResult{}, false
	}
	body, box := rs.body(), rs.forKind("mag").body()
	// ids that are no lines of the caller go through the line's PATCH too: it refuses them like any other action
	return h.each(r, append(change, unknown...), http.MethodPatch, h.updateLine, func(id int64) (any, error) {
		if boxes[id] {
			return box, nil
		}
		return body, nil
	}), true
}

// bulkLinesPreview counts what a mass edit of lines would change (the action
// "rules"; the whole selection in one request, as a job takes it).
func (h *Handler) bulkLinesPreview(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
	if err != nil {
		h.badRequest(w, r, "request too large")
		return
	}
	var in bulkIn
	if json.Unmarshal(raw, &in) != nil {
		h.badRequest(w, r, "invalid JSON")
		return
	}
	if len(in.IDs) == 0 || len(in.IDs) > maxBulkJob {
		h.badRequest(w, r, "1–"+strconv.Itoa(maxBulkJob)+" ids are required")
		return
	}
	if in.Action != "rules" {
		h.badRequest(w, r, errUnknownAction.Error())
		return
	}
	rs, status, key, detail := rulesChange(&in, principal(r).IsStaff())
	if status != 0 {
		httpx.Error(w, r, h.b, status, key, "detail", detail)
		return
	}
	change, unchanged, unknown, _, err := h.rulesPlan(r, dedupe(in.IDs), rs)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if len(change) > 0 && !h.mayRestrictLines(w, r) {
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"change": len(change), "unchanged": unchanged, "refused_count": len(unknown)})
}

// mayRestrictLines: the caller may change the restrictions of lines at all
// (mayRestrict decides for each line again). It writes the refusal, so a
// mass edit of an account without the permission says so before it starts.
func (h *Handler) mayRestrictLines(w http.ResponseWriter, r *http.Request) bool {
	p := principal(r)
	if p.IsStaff() {
		return true
	}
	rights, err := h.guard.Rights(r.Context(), p)
	if err != nil {
		h.fail(w, r, err)
		return false
	}
	if !rights.EditRestrictions {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.restrictions_off")
		return false
	}
	return true
}
