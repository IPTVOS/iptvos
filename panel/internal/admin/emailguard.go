package admin

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/emailblock"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// Shop › E-mail protection: the panel's own throwaway-address lists for the
// free trial (internal/emailblock) – on/off, the lists, the own rules, a
// check and the refused attempts.

// SetEmailGuard: the panel's throwaway-address protection.
func (h *Handler) SetEmailGuard(g *emailblock.Guard) { h.emailGuard = g }

func (h *Handler) registerEmailGuard(mux *http.ServeMux) {
	// a tab of the shop's settings: with the Payments right beside Settings
	p := func(next http.HandlerFunc) http.HandlerFunc {
		return h.guard.Protect("admin", func(w http.ResponseWriter, r *http.Request) {
			if !principal(r).Sees("billing") {
				httpx.Error(w, r, h.b, http.StatusForbidden, "error.insufficient_role")
				return
			}
			next(w, r)
		})
	}
	mux.HandleFunc("GET /api/admin/email-guard", p(h.emailGuardState))
	mux.HandleFunc("PUT /api/admin/email-guard/config", p(h.emailGuardConfig))
	mux.HandleFunc("GET /api/admin/email-guard/check", p(h.emailGuardCheck))
	mux.HandleFunc("POST /api/admin/email-guard/sync", p(h.emailGuardSync))
	mux.HandleFunc("PUT /api/admin/email-guard/rules", p(h.emailGuardRule))
	mux.HandleFunc("DELETE /api/admin/email-guard/rules/{domain}", p(h.emailGuardRuleDelete))
	mux.HandleFunc("PUT /api/admin/email-guard/sources", p(h.emailGuardSources))
}

func (h *Handler) emailGuardReady(w http.ResponseWriter, r *http.Request) bool {
	if h.emailGuard == nil {
		httpx.Error(w, r, h.b, http.StatusServiceUnavailable, "error.not_found")
		return false
	}
	return true
}

func (h *Handler) emailGuardState(w http.ResponseWriter, r *http.Request) {
	if !h.emailGuardReady(w, r) {
		return
	}
	httpx.JSON(w, http.StatusOK, struct {
		emailblock.Overview
		Config emailblock.Config `json:"config"`
	}{h.emailGuard.Overview(r.Context()), h.emailGuard.Config(r.Context())})
}

func (h *Handler) emailGuardConfig(w http.ResponseWriter, r *http.Request) {
	if !h.emailGuardReady(w, r) {
		return
	}
	var in emailblock.Config
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if err := h.emailGuard.SetConfig(r.Context(), in); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) emailGuardCheck(w http.ResponseWriter, r *http.Request) {
	if !h.emailGuardReady(w, r) {
		return
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if i := strings.LastIndexByte(q, '@'); i >= 0 {
		q = q[i+1:]
	}
	if !emailblock.ValidDomain(q) {
		h.badRequest(w, r, "an e-mail address or a domain")
		return
	}
	g := h.emailGuard
	out := struct {
		Domain   string             `json:"domain"`
		Verdict  emailblock.Verdict `json:"verdict"`
		MX       []string           `json:"mx"`
		Refused  bool               `json:"refused"`
		Reason   string             `json:"reason,omitempty"`
		Detail   string             `json:"detail,omitempty"`
		Provider bool               `json:"provider"`
	}{Domain: q, Verdict: g.Lookup(q), MX: emailblock.MX(r.Context(), q), Provider: emailblock.IsProtected(q)}
	var rf *emailblock.Refusal
	if err := g.Check(r.Context(), "x@"+q); errors.As(err, &rf) {
		out.Refused, out.Reason, out.Detail = true, rf.Reason, rf.Detail
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) emailGuardSync(w http.ResponseWriter, r *http.Request) {
	if !h.emailGuardReady(w, r) {
		return
	}
	go h.emailGuard.Sync(context.Background(), true)
	w.WriteHeader(http.StatusAccepted)
}

func (h *Handler) emailGuardRule(w http.ResponseWriter, r *http.Request) {
	if !h.emailGuardReady(w, r) {
		return
	}
	var in struct{ Domain, Kind, Note string }
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	by := ""
	if p := principal(r); p != nil && p.Admin != nil {
		by = p.Admin.Username
	}
	if err := h.emailGuard.SetRule(r.Context(), in.Domain, in.Kind, in.Note, by); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) emailGuardRuleDelete(w http.ResponseWriter, r *http.Request) {
	if !h.emailGuardReady(w, r) {
		return
	}
	if err := h.emailGuard.DeleteRule(r.Context(), r.PathValue("domain")); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) emailGuardSources(w http.ResponseWriter, r *http.Request) {
	if !h.emailGuardReady(w, r) {
		return
	}
	var in []emailblock.Source
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if err := h.emailGuard.SetSources(r.Context(), in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
