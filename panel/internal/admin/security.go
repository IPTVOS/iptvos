package admin

import (
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Security page: blocked IPs and networks, never-block lists, blocked user
// agents (block_ua: a part of the user agent, block_ua_exact: the whole of
// it) and the temporary bans – each a list of its own.
//
//	GET    /api/admin/security                   rules by kind + active bans + your IP
//	POST   /api/admin/security/rules             {kind, values[], note, expires_hours} -> {added, skipped, invalid[]}
//	PATCH  /api/admin/security/rules/{id}        {note, expires_hours} (0 = never, absent = unchanged)
//	POST   /api/admin/security/rules/delete      {ids[]}
//	POST   /api/admin/security/flush             {kind} – block_ip | block_asn | allow_ip | allow_asn | block_ua | block_ua_exact | bans
//	DELETE /api/admin/security/bans/{ip}         lift a temporary ban
func (h *Handler) registerSecurity(mux *http.ServeMux) {
	view := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("viewer", f) }
	admin := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", f) }
	mux.HandleFunc("GET /api/admin/security", view(h.getSecurity))
	mux.HandleFunc("POST /api/admin/security/rules", admin(h.addRules))
	mux.HandleFunc("PATCH /api/admin/security/rules/{id}", admin(h.updateRule))
	mux.HandleFunc("POST /api/admin/security/rules/delete", admin(h.deleteRules))
	mux.HandleFunc("POST /api/admin/security/flush", admin(h.flushRules))
	mux.HandleFunc("DELETE /api/admin/security/bans/{ip}", admin(h.unban))
}

var ruleKinds = map[string]bool{"block_ip": true, "block_asn": true, "allow_ip": true, "allow_asn": true, "block_ua": true, "block_ua_exact": true}

const maxRuleValues = 5000 // one import

// ruleView is a rule with what is known about its network.
type ruleView struct {
	store.NetRule
	Expired bool   `json:"expired"`
	ASN     int64  `json:"asn,omitempty"` // single IPs: their network
	Org     string `json:"org,omitempty"`
	Country string `json:"country,omitempty"`
}

func (h *Handler) getSecurity(w http.ResponseWriter, r *http.Request) {
	rules, err := h.st.NetRules(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := map[string][]ruleView{}
	for k := range ruleKinds {
		out[k] = []ruleView{}
	}
	now := time.Now()
	for _, x := range rules {
		v := ruleView{NetRule: x, Expired: x.ExpiresAt != nil && !x.ExpiresAt.After(now)}
		if (x.Kind == "block_ip" || x.Kind == "allow_ip") && h.geo != nil && !strings.Contains(x.Value, "/") {
			asn, org := h.geo.ASN(x.Value)
			v.ASN, v.Org, v.Country = int64(asn), org, h.geo.Country(x.Value)
		}
		out[x.Kind] = append(out[x.Kind], v)
	}
	bans, _ := h.c.Bans(r.Context())
	httpx.JSON(w, http.StatusOK, map[string]any{"rules": out, "bans": bans, "your_ip": httpx.ClientIP(r)})
}

// normRule checks one value of a kind and returns its stored form.
func normRule(kind, v string) (string, bool) {
	v = strings.TrimSpace(v)
	switch kind {
	case "block_ip", "allow_ip":
		p, err := settings.ParsePrefix(v)
		if err != nil {
			return "", false
		}
		if p.IsSingleIP() {
			return p.Addr().String(), true
		}
		return p.String(), true
	case "block_asn", "allow_asn":
		v = strings.TrimPrefix(strings.ToUpper(v), "AS")
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 || n > 4294967295 {
			return "", false
		}
		return strconv.FormatInt(n, 10), true
	case "block_ua", "block_ua_exact":
		if v == "" || len(v) > 200 || strings.ContainsAny(v, "\n\r") {
			return "", false
		}
		return v, true
	}
	return "", false
}

func expiry(hours int) *time.Time {
	if hours <= 0 {
		return nil
	}
	t := time.Now().Add(time.Duration(hours) * time.Hour)
	return &t
}

func (h *Handler) addRules(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind         string   `json:"kind"`
		Values       []string `json:"values"`
		Note         string   `json:"note"`
		ExpiresHours int      `json:"expires_hours"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	switch {
	case !ruleKinds[in.Kind]:
		h.badRequest(w, r, "kind must be block_ip, block_asn, allow_ip, allow_asn, block_ua or block_ua_exact")
		return
	case len(in.Values) == 0 || len(in.Values) > maxRuleValues:
		h.badRequest(w, r, "values: 1-"+strconv.Itoa(maxRuleValues))
		return
	case utf8.RuneCountInString(in.Note) > 300 || in.ExpiresHours < 0 || in.ExpiresHours > 24*365*5:
		h.badRequest(w, r, "note (max 300) or expires_hours (0-43800) invalid")
		return
	}
	me, _ := netip.ParseAddr(httpx.ClientIP(r))
	me = me.Unmap()
	values, invalid := []string{}, []string{}
	seen := map[string]bool{}
	for _, raw := range in.Values {
		if strings.TrimSpace(raw) == "" || strings.HasPrefix(strings.TrimSpace(raw), "#") {
			continue
		}
		v, ok := normRule(in.Kind, raw)
		if !ok {
			invalid = append(invalid, strings.TrimSpace(raw))
			continue
		}
		// Never lock yourself out of the player by accident.
		if in.Kind == "block_ip" && me.IsValid() {
			if p, err := settings.ParsePrefix(v); err == nil && p.Contains(me) {
				httpx.Error(w, r, h.b, http.StatusBadRequest, "error.blocks_yourself")
				return
			}
		}
		if !seen[v] {
			seen[v] = true
			values = append(values, v)
		}
	}
	added := 0
	if len(values) > 0 {
		n, err := h.st.AddNetRules(r.Context(), in.Kind, values, in.Note, h.guard.PrincipalName(r), expiry(in.ExpiresHours))
		if err != nil {
			h.fail(w, r, err)
			return
		}
		added = n
		h.reloadRules(r)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"added": added, "skipped": len(values) - added, "invalid": invalid})
}

func (h *Handler) updateRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	var in struct {
		Note         string `json:"note"`
		ExpiresHours *int   `json:"expires_hours"` // absent: the expiry stays
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	keep, hours := in.ExpiresHours == nil, 0
	if !keep {
		hours = *in.ExpiresHours
	}
	if utf8.RuneCountInString(in.Note) > 300 || hours < 0 || hours > 24*365*5 {
		h.badRequest(w, r, "note (max 300) or expires_hours (0-43800) invalid")
		return
	}
	if err := h.st.UpdateNetRule(r.Context(), id, strings.TrimSpace(in.Note), expiry(hours), keep); err != nil {
		h.fail(w, r, err)
		return
	}
	h.reloadRules(r)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) deleteRules(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if err := decode(w, r, &in); err != nil || len(in.IDs) == 0 || len(in.IDs) > maxRuleValues {
		h.badRequest(w, r, "ids required")
		return
	}
	n, err := h.st.DeleteNetRules(r.Context(), in.IDs)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.reloadRules(r)
	httpx.JSON(w, http.StatusOK, map[string]int{"deleted": n})
}

func (h *Handler) flushRules(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind string `json:"kind"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.Kind == "bans" {
		bans, err := h.c.Bans(r.Context())
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for _, b := range bans {
			_ = h.unbanIP(r.Context(), b.IP)
		}
		h.log.Info("log.bans_flushed", "count", strconv.Itoa(len(bans)), "by", h.guard.PrincipalName(r))
		httpx.JSON(w, http.StatusOK, map[string]int{"deleted": len(bans)})
		return
	}
	if !ruleKinds[in.Kind] {
		h.badRequest(w, r, "unknown kind")
		return
	}
	n, err := h.st.FlushNetRules(r.Context(), in.Kind)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.reloadRules(r)
	httpx.JSON(w, http.StatusOK, map[string]int{"deleted": n})
}

// reloadRules puts changed rules into force right away.
func (h *Handler) reloadRules(r *http.Request) {
	if err := h.set.Load(r.Context()); err != nil {
		h.log.Warn("log.settings_reload_failed", "error", err.Error())
	}
}
