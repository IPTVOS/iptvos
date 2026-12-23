package admin

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Operations incidents (internal/notify/incidents.go) – the team's view of
// what went wrong and is going wrong: servers, domains, channels, providers.
// Readable by every team role (the sidebar count polls it), acknowledged and
// resolved by admins.
//
//	GET  /api/admin/ops-incidents?state=open|resolved
//	GET  /api/admin/ops-incidents/{id}
//	POST /api/admin/ops-incidents/{id}/ack
//	POST /api/admin/ops-incidents/{id}/resolve   {note}
//	POST /api/admin/ops-incidents/{id}/notes     {text}
//
// An incident the status page's checks opened or noted (#187) names its
// component and, while it is public, the public incident with its updates
// (the explanation customers read, apart from the notes here).
func (h *Handler) registerOpsIncidents(mux *http.ServeMux) {
	read := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("viewer", next) }
	write := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", next) }
	mux.HandleFunc("GET /api/admin/ops-incidents", read(func(w http.ResponseWriter, r *http.Request) {
		list, err := h.st.OpsIncidents(r.Context(), r.URL.Query().Get("state") == "resolved", 200)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for i := range list {
			h.incidentTitle(r, &list[i])
		}
		open, critical, month, mttr, _ := h.st.OpsIncidentStats(r.Context())
		httpx.JSON(w, http.StatusOK, map[string]any{"incidents": list,
			"stats": map[string]any{"open": open, "critical": critical, "month": month, "mttr_seconds": int(mttr.Seconds())}})
	}))
	mux.HandleFunc("GET /api/admin/ops-incidents/{id}", read(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		i, err := h.st.OpsIncidentByID(r.Context(), id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		h.incidentTitle(r, i)
		httpx.JSON(w, http.StatusOK, struct {
			*store.OpsIncident
			Status *opsStatusLink `json:"status,omitempty"`
		}{i, h.opsStatusLink(r, i)})
	}))
	who := func(r *http.Request) string {
		if p := principal(r); p != nil && p.Admin != nil {
			return p.Admin.Username
		}
		return "api"
	}
	mux.HandleFunc("POST /api/admin/ops-incidents/{id}/ack", write(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err := h.st.AckOpsIncident(r.Context(), id, who(r)); err != nil {
			h.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	text := func(w http.ResponseWriter, r *http.Request, required bool) (string, bool) {
		var in struct {
			Note string `json:"note"`
			Text string `json:"text"`
		}
		if r.ContentLength > 0 {
			if err := decode(w, r, &in); err != nil {
				h.badRequest(w, r, err.Error())
				return "", false
			}
		}
		t := strings.TrimSpace(in.Note + in.Text)
		if (required && t == "") || len([]rune(t)) > 4000 {
			h.badRequest(w, r, "a text of up to 4000 characters")
			return "", false
		}
		return t, true
	}
	mux.HandleFunc("POST /api/admin/ops-incidents/{id}/resolve", write(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		note, ok := text(w, r, false)
		if !ok {
			return
		}
		i, err := h.st.OpsIncidentByID(r.Context(), id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if err := h.st.CloseOpsIncident(r.Context(), id, who(r), note); err != nil {
			h.fail(w, r, err)
			return
		}
		h.notify.Forget(i.Key)
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /api/admin/ops-incidents/{id}/notes", write(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		t, ok := text(w, r, true)
		if !ok {
			return
		}
		if err := h.st.AddOpsIncidentNote(r.Context(), id, "note", who(r), t); err != nil {
			h.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}

// incidentTitle renders an incident's title in the reader's language: the
// page gets the notify.* texts (and their fallbacks) it does not load itself.
func (h *Handler) incidentTitle(r *http.Request, i *store.OpsIncident) {
	args := make([]string, 0, 2*len(i.Args))
	for k, v := range i.Args {
		args = append(args, k, v)
	}
	i.Title = h.b.Event(i18n.LangFrom(r.Context()), i.TitleKey, args...)
}

// opsStatusLink is the status page's side of an operations incident.
type opsStatusLink struct {
	Component string                 `json:"component"`
	Name      string                 `json:"name"`  // its public name
	State     string                 `json:"state"` // on the public page
	Incident  *store.Incident        `json:"incident,omitempty"`
	Updates   []store.IncidentUpdate `json:"updates"`
}

func (h *Handler) opsStatusLink(r *http.Request, i *store.OpsIncident) *opsStatusLink {
	c, err := h.st.StatusComponentByOps(r.Context(), i.Key)
	if err != nil {
		return nil
	}
	out := &opsStatusLink{Component: c.Key, Name: h.statusName(c, h.reqLang(r)), State: c.State, Updates: []store.IncidentUpdate{}}
	if c.IncidentID != nil {
		if inc, err := h.st.IncidentByID(r.Context(), *c.IncidentID); err == nil {
			out.Incident = inc
			if m, err := h.st.IncidentUpdates(r.Context(), []int64{inc.ID}); err == nil && m[inc.ID] != nil {
				out.Updates = m[inc.ID]
			}
		}
	}
	return out
}
