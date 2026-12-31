package account

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/tickets"
)

// Support in the customer area: the customer writes to the account that owns
// the line (in its brand) and gets the answers here and by e-mail.
//
//	GET   /api/account/tickets                  the customer's tickets
//	GET   /api/account/tickets/meta             categories and lines to choose from
//	GET   /api/account/tickets/channels?line_id=&q=
//	POST  /api/account/tickets                  JSON or multipart (data + files)
//	GET   /api/account/tickets/{id}
//	POST  /api/account/tickets/{id}/messages    {body} (+ files)
//	PATCH /api/account/tickets/{id}             {status: resolved | closed}
//	GET   /api/account/tickets/{id}/files/{file}

// SetTickets enables support tickets in the customer area.
func (h *Handler) SetTickets(t *tickets.Service) { h.tickets = t }

func (h *Handler) registerTickets(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/account/tickets", h.account(h.accTickets))
	mux.HandleFunc("GET /api/account/tickets/meta", h.account(h.accTicketMeta))
	mux.HandleFunc("GET /api/account/tickets/channels", h.account(h.accTicketChannels))
	mux.HandleFunc("POST /api/account/tickets", h.account(h.accCreateTicket))
	mux.HandleFunc("GET /api/account/tickets/{id}", h.account(h.accTicket))
	mux.HandleFunc("POST /api/account/tickets/{id}/messages", h.account(h.accReplyTicket))
	mux.HandleFunc("PATCH /api/account/tickets/{id}", h.account(h.accUpdateTicket))
	mux.HandleFunc("GET /api/account/tickets/{id}/files/{file}", h.account(h.accTicketFile))
	h.registerHelp(mux)
}

// customerActor is the signed-in customer (account with its lines, or one line).
func (h *Handler) customerActor(r *http.Request, s *session) (tickets.Actor, []store.User) {
	if s.Customer != nil {
		lines, _ := h.st.CustomerLines(r.Context(), s.Customer.ID)
		a := tickets.Actor{CustomerID: s.Customer.ID, Name: s.Customer.Name, Email: s.Customer.Email}
		if a.Name == "" {
			a.Name = s.Customer.Email
		}
		for _, l := range lines {
			a.LineIDs = append(a.LineIDs, l.ID)
		}
		return a, lines
	}
	return tickets.Actor{LineIDs: []int64{s.Line.ID}, Name: s.Line.Username}, []store.User{*s.Line}
}

func (h *Handler) ticketsReady(w http.ResponseWriter, r *http.Request) bool {
	if h.tickets == nil {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return false
	}
	return true
}

func (h *Handler) ticketErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, tickets.ErrNotAllowed):
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
	case errors.Is(err, tickets.ErrTooOld):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.ticket_too_old")
	case errors.Is(err, tickets.ErrLimit):
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.ticket_limit")
	case errors.Is(err, tickets.ErrFileTooBig):
		httpx.Error(w, r, h.b, http.StatusRequestEntityTooLarge, "error.ticket_file_big")
	case errors.Is(err, tickets.ErrBadFile):
		httpx.Error(w, r, h.b, http.StatusUnsupportedMediaType, "error.ticket_file_type")
	case errors.Is(err, tickets.ErrTooManyFile):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.ticket_files_many")
	case errors.Is(err, tickets.ErrInvalid):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.ticket_invalid")
	default:
		h.authError(w, r, err)
	}
}

func (h *Handler) accTickets(w http.ResponseWriter, r *http.Request, s *session) {
	if !h.ticketsReady(w, r) {
		return
	}
	a, _ := h.customerActor(r, s)
	f := store.TicketFilter{}
	if st := r.URL.Query().Get("status"); st != "" {
		f.Status = strings.Split(st, ",")
	}
	f.Offset, _ = strconv.Atoi(r.URL.Query().Get("offset"))
	items, total, err := h.tickets.List(r.Context(), a, "", f)
	if err != nil {
		h.ticketErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (h *Handler) accTicketMeta(w http.ResponseWriter, r *http.Request, s *session) {
	if !h.ticketsReady(w, r) {
		return
	}
	cats, err := h.st.TicketCategories(r.Context(), false)
	if err != nil {
		h.ticketErr(w, r, err)
		return
	}
	out := []store.TicketCategory{}
	for _, c := range cats {
		if c.Audience != "reseller" {
			out = append(out, c)
		}
	}
	_, lines := h.customerActor(r, s)
	type lineChoice struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
		Status   string `json:"status"`
	}
	ls := []lineChoice{}
	for _, l := range lines {
		ls = append(ls, lineChoice{ID: l.ID, Username: l.Username, Status: l.Status})
	}
	email := ""
	if s.Customer != nil {
		email = s.Customer.Email
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"categories": out, "lines": ls, "email": email, "file_mb": h.set.Get().TicketsFileMB})
}

func (h *Handler) accTicketChannels(w http.ResponseWriter, r *http.Request, s *session) {
	if !h.ticketsReady(w, r) {
		return
	}
	a, _ := h.customerActor(r, s)
	id, _ := strconv.ParseInt(r.URL.Query().Get("line_id"), 10, 64)
	ok := false
	for _, l := range a.LineIDs {
		ok = ok || l == id
	}
	if !ok {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	list, err := h.st.LineChannels(r.Context(), id, strings.TrimSpace(r.URL.Query().Get("q")), 30)
	if err != nil {
		h.ticketErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) accCreateTicket(w http.ResponseWriter, r *http.Request, s *session) {
	if !h.ticketsReady(w, r) {
		return
	}
	var in struct {
		Subject    string `json:"subject"`
		Body       string `json:"body"`
		CategoryID *int   `json:"category_id"`
		LineID     *int64 `json:"line_id"`
		StreamID   *int64 `json:"stream_id"`
		Device     string `json:"device"`
		Email      string `json:"email"`
		Name       string `json:"name"`
	}
	releaseUpload, allowed := tickets.ReserveUpload(w, r)
	if !allowed {
		return
	}
	defer releaseUpload()
	files, err := tickets.ReadForm(w, r, &in)
	if err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", err.Error())
		return
	}
	in.Email = strings.TrimSpace(in.Email)
	if in.Email != "" && (len(in.Email) > 200 || !strings.Contains(in.Email, "@")) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.ticket_invalid")
		return
	}
	if in.StreamID != nil && in.LineID != nil {
		ok := false
		if list, err := h.st.LineChannels(r.Context(), *in.LineID, "", 5000); err == nil {
			for _, c := range list {
				ok = ok || c.ID == *in.StreamID
			}
		}
		if !ok {
			in.StreamID = nil
		}
	}
	a, _ := h.customerActor(r, s)
	lang := ""
	if s.Customer != nil {
		lang = s.Customer.Lang
	} else {
		lang = s.Line.LangPreference
	}
	t, err := h.tickets.Create(r.Context(), a, tickets.CreateInput{Subject: in.Subject, Body: in.Body, CategoryID: in.CategoryID, LineID: in.LineID,
		StreamID: in.StreamID, Device: in.Device, Email: in.Email, Name: in.Name, Files: files, Lang: lang})
	if err != nil {
		h.ticketErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]int64{"id": t.ID})
}

func (h *Handler) accTicket(w http.ResponseWriter, r *http.Request, s *session) {
	if !h.ticketsReady(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	a, _ := h.customerActor(r, s)
	v, err := h.tickets.Get(r.Context(), a, id)
	if err != nil {
		h.ticketErr(w, r, err)
		return
	}
	out := map[string]any{"ticket": v.Ticket, "messages": v.Messages}
	if v.Ticket.IncidentID != nil {
		if inc, err := h.st.IncidentByID(r.Context(), *v.Ticket.IncidentID); err == nil {
			iv := incidentFor(inc, h.helpLang(r, s))
			out["incident"] = map[string]any{"title": iv.Title, "message": iv.Message, "status": inc.Status}
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) accTicketLoad(w http.ResponseWriter, r *http.Request, s *session) (*store.Ticket, tickets.Actor, bool) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	a, _ := h.customerActor(r, s)
	t, err := h.st.TicketByID(r.Context(), id)
	if err == nil && h.tickets.Access(r.Context(), a, t) == tickets.None {
		err = store.ErrNotFound
	}
	if err != nil {
		h.ticketErr(w, r, err)
		return nil, a, false
	}
	return t, a, true
}

func (h *Handler) accReplyTicket(w http.ResponseWriter, r *http.Request, s *session) {
	if !h.ticketsReady(w, r) {
		return
	}
	t, a, ok := h.accTicketLoad(w, r, s)
	if !ok {
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	releaseUpload, allowed := tickets.ReserveUpload(w, r)
	if !allowed {
		return
	}
	defer releaseUpload()
	files, err := tickets.ReadForm(w, r, &in)
	if err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", err.Error())
		return
	}
	if _, err := h.tickets.Reply(r.Context(), a, t, tickets.ReplyInput{Body: in.Body, Files: files}); err != nil {
		h.ticketErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) accUpdateTicket(w http.ResponseWriter, r *http.Request, s *session) {
	if !h.ticketsReady(w, r) {
		return
	}
	t, a, ok := h.accTicketLoad(w, r, s)
	if !ok {
		return
	}
	var in struct {
		Status string `json:"status"`
	}
	if !h.decodeJSON(w, r, &in) {
		return
	}
	if _, err := h.tickets.Update(r.Context(), a, t, tickets.Patch{Status: &in.Status}); err != nil {
		h.ticketErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) accTicketFile(w http.ResponseWriter, r *http.Request, s *session) {
	if !h.ticketsReady(w, r) {
		return
	}
	t, _, ok := h.accTicketLoad(w, r, s)
	if !ok {
		return
	}
	fid, _ := strconv.ParseInt(r.PathValue("file"), 10, 64)
	att, ticket, kind, data, err := h.st.TicketAttachmentData(r.Context(), fid)
	if err != nil || ticket != t.ID || kind != "reply" {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	tickets.WriteFile(w, att, data)
}
