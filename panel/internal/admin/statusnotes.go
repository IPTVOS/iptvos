package admin

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Notes on the public status page for the customers of one network, written
// and published by hand from a finding of Monitor › Reach; nothing publishes
// one by itself (area servers):
//
//	GET    /api/admin/status-page/notes                 the notes on the page and those that ended in the last 30 days
//	GET    /api/admin/status-page/notes/draft?network=  a text to begin with, in every language
//	POST   /api/admin/status-page/notes                 {texts, asn, country, network, audience, ends_at, finding_id}
//	PUT    /api/admin/status-page/notes/{id}            {texts, audience, ends_at}
//	DELETE /api/admin/status-page/notes/{id}
func (h *Handler) registerStatusNotes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/status-page/notes", h.guard.Protect("viewer", h.statusNotes))
	mux.HandleFunc("GET /api/admin/status-page/notes/draft", h.guard.Protect("viewer", h.statusNoteDraft))
	mux.HandleFunc("POST /api/admin/status-page/notes", h.guard.Protect("admin", h.statusNoteSave))
	mux.HandleFunc("PUT /api/admin/status-page/notes/{id}", h.guard.Protect("admin", h.statusNoteSave))
	mux.HandleFunc("DELETE /api/admin/status-page/notes/{id}", h.guard.Protect("admin", h.statusNoteDelete))
}

const (
	noteMaxText  = 500 // characters per language
	noteMaxAhead = 30 * 24 * time.Hour
)

func (h *Handler) statusNotes(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.StatusNotes(r.Context(), time.Now().Add(-30*24*time.Hour))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// without the network database nobody's network is known: a note for one network is shown to nobody
	httpx.JSON(w, http.StatusOK, map[string]any{"notes": list, "enabled": h.set.Get().StatusPage, "networks_known": h.geo != nil && h.geo.ASNReady()})
}

func (h *Handler) statusNoteDraft(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("network"))
	texts := map[string]string{}
	for _, l := range h.b.Supported() {
		texts[l] = h.b.T(l, "status.note_draft", "network", name)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"texts": texts, "language": h.b.Default()})
}

// noteCheck cleans a note; the error names the field.
func (h *Handler) noteCheck(n *store.StatusNote, now time.Time) string {
	texts := map[string]string{}
	for lang, s := range n.Texts {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		if !slices.Contains(h.b.Supported(), lang) || utf8.RuneCountInString(s) > noteMaxText {
			return "texts: up to 500 characters per language of the panel"
		}
		texts[lang] = s
	}
	if len(texts) == 0 {
		return "texts: at least one language"
	}
	n.Texts, n.Network = texts, strings.TrimSpace(n.Network)
	switch {
	case n.Audience != "all" && n.Audience != "network":
		return "audience: all or network"
	case n.ASN < 0 || n.ASN > 1<<32-1 || n.Audience == "network" && n.ASN == 0 && n.ID == 0:
		return "asn: the number of the network"
	case n.Country != "" && (len(n.Country) != 2 || strings.ToUpper(n.Country) != n.Country):
		return "country: two capital letters"
	case utf8.RuneCountInString(n.Network) > 200:
		return "network: up to 200 characters"
	case !n.EndsAt.After(now) || n.EndsAt.After(now.Add(noteMaxAhead)):
		return "ends_at: in the future, at most 30 days ahead"
	}
	return ""
}

func (h *Handler) statusNoteSave(w http.ResponseWriter, r *http.Request) {
	var n store.StatusNote
	if err := decode(w, r, &n); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	n.ID, n.CreatedBy = 0, principalName(r)
	if v := r.PathValue("id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			h.fail(w, r, store.ErrNotFound)
			return
		}
		n.ID = id
	}
	if bad := h.noteCheck(&n, time.Now()); bad != "" {
		h.badRequest(w, r, bad)
		return
	}
	id, err := h.st.SaveStatusNote(r.Context(), n)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"id": id})
}

func (h *Handler) statusNoteDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := h.st.DeleteStatusNote(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
