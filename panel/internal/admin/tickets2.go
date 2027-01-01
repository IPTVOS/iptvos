package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/tickets"
)

// Support tickets, phase 2:
//
//	GET|POST|PUT|DELETE /api/admin/tickets/sla[/{id}]         SLA policies (the team)
//	GET|PUT  /api/admin/tickets/hours                          support hours (the team)
//	GET|POST|PUT|DELETE /api/admin/tickets/rules[/{id}]        automation rules (own: the team's or the account's)
//	GET|POST /api/admin/tickets/incidents, GET|PUT /…/{id}, POST /…/{id}/resolve   incidents (the team writes)
//	GET|POST|PUT|DELETE /api/admin/tickets/kb[/{id}]           knowledge base (the team writes)
//	POST /api/admin/tickets/{id}/rating                        the requester rates an answer
//	GET  /api/admin/tickets/quality?days=30                    SLA and satisfaction of the tickets the caller handles
func (h *Handler) registerTickets2(mux *http.ServeMux) {
	anyone, team := h.guard.ProtectAny, func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", f) }
	lead := h.guard.ProtectLead // the tab Settings
	mux.HandleFunc("GET /api/admin/tickets/sla", anyone(h.listSLA))
	mux.HandleFunc("POST /api/admin/tickets/sla", lead(func(w http.ResponseWriter, r *http.Request) { h.saveSLA(w, r, 0) }))
	mux.HandleFunc("PUT /api/admin/tickets/sla/{id}", lead(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		h.saveSLA(w, r, id)
	}))
	mux.HandleFunc("DELETE /api/admin/tickets/sla/{id}", lead(h.deleteSLA))
	mux.HandleFunc("GET /api/admin/tickets/hours", anyone(h.getHours))
	mux.HandleFunc("PUT /api/admin/tickets/hours", lead(h.putHours))
	mux.HandleFunc("GET /api/admin/tickets/rules", anyone(h.listRules))
	mux.HandleFunc("POST /api/admin/tickets/rules", anyone(func(w http.ResponseWriter, r *http.Request) { h.saveRule(w, r, 0) }))
	mux.HandleFunc("PUT /api/admin/tickets/rules/{id}", anyone(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		h.saveRule(w, r, id)
	}))
	mux.HandleFunc("DELETE /api/admin/tickets/rules/{id}", anyone(h.deleteRule))
	mux.HandleFunc("GET /api/admin/tickets/incidents", anyone(h.listIncidents))
	mux.HandleFunc("POST /api/admin/tickets/incidents", team(func(w http.ResponseWriter, r *http.Request) { h.saveIncident(w, r, 0) }))
	mux.HandleFunc("GET /api/admin/tickets/incidents/{id}", anyone(h.getIncident))
	mux.HandleFunc("PUT /api/admin/tickets/incidents/{id}", team(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		h.saveIncident(w, r, id)
	}))
	mux.HandleFunc("POST /api/admin/tickets/incidents/{id}/resolve", team(h.resolveIncident))
	mux.HandleFunc("GET /api/admin/tickets/streams", team(h.incidentStreams))
	mux.HandleFunc("GET /api/admin/tickets/kb", anyone(h.listKB))
	mux.HandleFunc("GET /api/admin/tickets/kb/{id}", anyone(h.getKB))
	mux.HandleFunc("POST /api/admin/tickets/kb", team(func(w http.ResponseWriter, r *http.Request) { h.saveKB(w, r, 0) }))
	mux.HandleFunc("PUT /api/admin/tickets/kb/{id}", team(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		h.saveKB(w, r, id)
	}))
	mux.HandleFunc("DELETE /api/admin/tickets/kb/{id}", team(h.deleteKB))
	mux.HandleFunc("POST /api/admin/tickets/{id}/rating", anyone(h.rateTicket))
	mux.HandleFunc("GET /api/admin/tickets/quality", anyone(h.ticketQuality))
}

// ---- SLA and hours ----------------------------------------------------------------------

func (h *Handler) listSLA(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.SLAPolicies(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) saveSLA(w http.ResponseWriter, r *http.Request, id int) {
	var in store.SLAPolicy
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.ID, in.Name = id, strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || in.FirstResponseMinutes < 1 || in.FirstResponseMinutes > 100000 ||
		in.ResolutionMinutes < 1 || in.ResolutionMinutes > 500000 ||
		(in.Kind != "" && in.Kind != "customer" && in.Kind != "escalation") ||
		(in.Priority != "" && in.Priority != "low" && in.Priority != "normal" && in.Priority != "high" && in.Priority != "urgent") {
		h.badRequest(w, r, "name, times (minutes), kind and priority must be valid")
		return
	}
	if in.CategoryID != nil && *in.CategoryID <= 0 {
		in.CategoryID = nil
	}
	if _, err := h.st.SaveSLAPolicy(r.Context(), in); err != nil {
		h.fail(w, r, err)
		return
	}
	h.listSLA(w, r)
}

func (h *Handler) deleteSLA(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	if err := h.st.DeleteSLAPolicy(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) getHours(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]any{"hours": h.tickets.Hours(r.Context()), "timezone": h.tz().String()})
}

func (h *Handler) putHours(w http.ResponseWriter, r *http.Request) {
	var in tickets.Hours
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if err := h.tickets.SetHours(r.Context(), in); err != nil {
		h.ticketError(w, r, err)
		return
	}
	h.getHours(w, r)
}

// ---- rules -------------------------------------------------------------------------------

func (h *Handler) listRules(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.TicketRules(r.Context(), ownReplies(r), "", false)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) saveRule(w http.ResponseWriter, r *http.Request, id int) {
	var in store.TicketRule
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	owner := ownReplies(r)
	if id != 0 {
		cur, err := h.st.TicketRuleByID(r.Context(), id)
		if err != nil || !sameOwner(cur.AccountID, owner) {
			h.fail(w, r, store.ErrNotFound)
			return
		}
	}
	in.ID, in.AccountID = id, owner
	if err := h.tickets.ValidRule(r.Context(), ticketActor(r), &in); err != nil {
		h.ticketError(w, r, err)
		return
	}
	rule, err := h.st.SaveTicketRule(r.Context(), in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, rule)
}

func (h *Handler) deleteRule(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	cur, err := h.st.TicketRuleByID(r.Context(), id)
	if err != nil || !sameOwner(cur.AccountID, ownReplies(r)) {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	if err := h.st.DeleteTicketRule(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- incidents ---------------------------------------------------------------------------

func (h *Handler) listIncidents(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.Incidents(r.Context(), r.URL.Query().Get("open") == "1")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) getIncident(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	inc, err := h.st.IncidentByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// The linked tickets the caller may see.
	items, _, err := h.tickets.List(r.Context(), ticketActor(r), tickets.BoxObserve, store.TicketFilter{IncidentID: &id, Limit: 200})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if !principal(r).IsStaff() { // an account: its own tickets too (observe = its tree only)
		own, _, _ := h.tickets.List(r.Context(), ticketActor(r), tickets.BoxHandle, store.TicketFilter{IncidentID: &id, Limit: 200})
		items = append(own, items...)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"incident": inc, "tickets": items})
}

func (h *Handler) saveIncident(w http.ResponseWriter, r *http.Request, id int64) {
	var in store.Incident
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.ID, in.Title = id, strings.TrimSpace(in.Title)
	in.Source = "" // only the panel opens incidents for a source (status watch)
	if in.Title == "" || utf8.RuneCountInString(in.Title) > 200 || utf8.RuneCountInString(in.Message) > 5000 || utf8.RuneCountInString(in.Resolution) > 5000 || len(in.StreamIDs) > 500 {
		h.badRequest(w, r, "title (max. 200) is required")
		return
	}
	in.CreatedBy = ticketActor(r).Name
	if id != 0 {
		old, err := h.st.IncidentByID(r.Context(), id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		h.teamTexts(r.Context(), old, &in)
	}
	nid, err := h.st.SaveIncident(r.Context(), in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	inc, err := h.st.IncidentByID(r.Context(), nid)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, inc)
}

func (h *Handler) resolveIncident(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	n, err := h.tickets.ResolveIncident(r.Context(), id, ticketActor(r).Name)
	if errors.Is(err, tickets.ErrIncidentClosed) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.incident_closed")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"answered": n})
}

// incidentStreams searches live channels for an incident.
func (h *Handler) incidentStreams(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	list, err := h.st.SearchLiveStreams(r.Context(), q, 30)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

// ---- knowledge base ----------------------------------------------------------------------

func (h *Handler) listKB(w http.ResponseWriter, r *http.Request) {
	f := store.KBFilter{Query: r.URL.Query().Get("q"), Kind: r.URL.Query().Get("kind")}
	if c, err := strconv.Atoi(r.URL.Query().Get("category")); err == nil && c > 0 {
		f.CategoryID = &c
	}
	if !principal(r).IsStaff() {
		f.PublishedOnly, f.Audiences = true, []string{"all", "reseller", "customer"}
	}
	list, err := h.st.KBArticles(r.Context(), f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) getKB(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	a, err := h.st.KBArticle(r.Context(), id)
	if err == nil && !a.Published && !principal(r).IsStaff() {
		err = store.ErrNotFound
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, a)
}

func (h *Handler) saveKB(w http.ResponseWriter, r *http.Request, id int) {
	var in store.KBArticle
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.ID, in.Title = id, strings.TrimSpace(in.Title)
	if in.Title == "" || utf8.RuneCountInString(in.Title) > 200 || strings.TrimSpace(in.Body) == "" || utf8.RuneCountInString(in.Body) > 50000 {
		h.badRequest(w, r, "title (max. 200) and text are required")
		return
	}
	if in.Kind != "guide" {
		in.Kind = "article"
	}
	if in.Audience != "customer" && in.Audience != "reseller" {
		in.Audience = "all"
	}
	if in.CategoryID != nil && *in.CategoryID <= 0 {
		in.CategoryID = nil
	}
	if len(in.Translations) > 0 && !json.Valid(in.Translations) {
		h.badRequest(w, r, "translations must be JSON")
		return
	}
	a, err := h.st.SaveKBArticle(r.Context(), in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, a)
}

func (h *Handler) deleteKB(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	if err := h.st.DeleteKBArticle(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- ratings and quality -------------------------------------------------------------------

func (h *Handler) rateTicket(w http.ResponseWriter, r *http.Request) {
	t, ok := h.ticketFor(w, r)
	if !ok {
		return
	}
	var in struct {
		Rating  int    `json:"rating"`
		Comment string `json:"comment"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if err := h.tickets.Rate(r.Context(), ticketActor(r), t, in.Rating, in.Comment); err != nil {
		h.ticketError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) ticketQuality(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 366 {
		days = 30
	}
	to := time.Now()
	q, err := h.tickets.Quality(r.Context(), ticketActor(r), to.AddDate(0, 0, -days), to)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, q)
}
