package admin

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/tickets"
)

// Support tickets (rules in package tickets):
//
//	GET    /api/admin/tickets?box=handle|requested|observe&status=&kind=&category=&priority=&assignee=&q=&offset=
//	GET    /api/admin/tickets/counts             badge: open, unread, answered
//	GET    /api/admin/tickets/stats?days=30      statistics of the tickets the caller handles (the team: all)
//	GET    /api/admin/tickets/meta               categories, assignable team, where escalations go
//	GET    /api/admin/tickets/channels?line_id=&q=
//	POST   /api/admin/tickets                    JSON or multipart (data + files)
//	GET    /api/admin/tickets/{id}
//	POST   /api/admin/tickets/{id}/messages      {body, note, status} (+ files)
//	PATCH  /api/admin/tickets/{id}               {status, priority, category_id, assignee_id, tags}
//	POST   /api/admin/tickets/{id}/escalate      {body, share_source, priority}
//	POST   /api/admin/tickets/{id}/actions       {action, detail}  an action on the line, for the history
//	GET    /api/admin/tickets/{id}/files/{file}
//	GET|POST|PUT|DELETE /api/admin/tickets/categories[/{id}]   the team
//	GET|POST|PUT|DELETE /api/admin/tickets/replies[/{id}]      own and the team's saved replies
//	GET|PUT /api/admin/tickets/mailbox, POST /api/admin/tickets/mailbox/test   support mailbox (the team)
func (h *Handler) registerTickets(mux *http.ServeMux) {
	anyone := h.guard.ProtectAny
	mux.HandleFunc("GET /api/admin/tickets", anyone(h.listTickets))
	mux.HandleFunc("GET /api/admin/tickets/counts", anyone(h.ticketCounts))
	mux.HandleFunc("GET /api/admin/tickets/stats", anyone(h.ticketStats))
	mux.HandleFunc("GET /api/admin/tickets/meta", anyone(h.ticketMeta))
	mux.HandleFunc("GET /api/admin/tickets/channels", anyone(h.ticketChannels))
	mux.HandleFunc("POST /api/admin/tickets", anyone(h.createTicket))
	mux.HandleFunc("GET /api/admin/tickets/{id}", anyone(h.getTicket))
	mux.HandleFunc("POST /api/admin/tickets/{id}/messages", anyone(h.replyTicket))
	mux.HandleFunc("PATCH /api/admin/tickets/{id}", anyone(h.updateTicket))
	mux.HandleFunc("POST /api/admin/tickets/{id}/escalate", anyone(h.escalateTicket))
	mux.HandleFunc("POST /api/admin/tickets/{id}/actions", anyone(h.ticketAction))
	mux.HandleFunc("GET /api/admin/tickets/{id}/files/{file}", anyone(h.ticketFile))
	mux.HandleFunc("GET /api/admin/tickets/categories", anyone(h.ticketCategories))
	mux.HandleFunc("POST /api/admin/tickets/categories", h.guard.Protect("admin", func(w http.ResponseWriter, r *http.Request) { h.saveTicketCategory(w, r, 0) }))
	mux.HandleFunc("PUT /api/admin/tickets/categories/{id}", h.guard.Protect("admin", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		h.saveTicketCategory(w, r, id)
	}))
	mux.HandleFunc("DELETE /api/admin/tickets/categories/{id}", h.guard.Protect("admin", h.deleteTicketCategory))
	mux.HandleFunc("GET /api/admin/tickets/replies", anyone(h.ticketReplies))
	mux.HandleFunc("POST /api/admin/tickets/replies", anyone(func(w http.ResponseWriter, r *http.Request) { h.saveTicketReply(w, r, 0) }))
	mux.HandleFunc("PUT /api/admin/tickets/replies/{id}", anyone(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		h.saveTicketReply(w, r, id)
	}))
	mux.HandleFunc("DELETE /api/admin/tickets/replies/{id}", anyone(h.deleteTicketReply))
	mux.HandleFunc("GET /api/admin/tickets/mailbox", h.guard.Protect("admin", h.getTicketMailbox))
	h.registerTickets2(mux)
	mux.HandleFunc("PUT /api/admin/tickets/mailbox", h.guard.Protect("owner", h.putTicketMailbox))
	mux.HandleFunc("POST /api/admin/tickets/mailbox/test", h.guard.Protect("admin", h.testTicketMailbox))
}

// SetTickets plugs in the ticket rules.
func (h *Handler) SetTickets(t *tickets.Service) { h.tickets = t }

// ticketActor is the signed-in panel user as the tickets see it.
func ticketActor(r *http.Request) tickets.Actor {
	p := principal(r)
	a := tickets.Actor{Team: p.IsStaff(), Role: p.Role, Name: "API"}
	if p.Admin != nil {
		a.AdminID, a.Name, a.Email = p.Admin.ID, p.Admin.Username, p.Admin.Email
	}
	return a
}

// ticketError maps the rules' errors to answers.
func (h *Handler) ticketError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, tickets.ErrNotAllowed):
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.ticket_not_allowed")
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
		h.fail(w, r, err)
	}
}

// TicketQuery reads the list filters of a request.
func TicketQuery(r *http.Request) store.TicketFilter {
	q := r.URL.Query()
	f := store.TicketFilter{Kind: q.Get("kind"), Priority: q.Get("priority"), Query: q.Get("q")}
	if st := q.Get("status"); st != "" {
		f.Status = strings.Split(st, ",")
	}
	if c, err := strconv.Atoi(q.Get("category")); err == nil && c > 0 {
		f.CategoryID = &c
	}
	switch a := q.Get("assignee"); a {
	case "":
	case "none":
		f.Unassigned = true
	default:
		if id, err := strconv.ParseInt(a, 10, 64); err == nil {
			f.AssigneeID = &id
		}
	}
	f.Overdue = q.Get("overdue") == "1"
	if id, err := strconv.ParseInt(q.Get("incident"), 10, 64); err == nil && id > 0 {
		f.IncidentID = &id
	}
	f.Offset, _ = strconv.Atoi(q.Get("offset"))
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	return f
}

func (h *Handler) listTickets(w http.ResponseWriter, r *http.Request) {
	box := tickets.Box(r.URL.Query().Get("box"))
	if box == "" {
		box = tickets.BoxHandle
	}
	if box != tickets.BoxHandle && box != tickets.BoxRequested && box != tickets.BoxObserve {
		h.badRequest(w, r, "box must be handle, requested or observe")
		return
	}
	items, total, err := h.tickets.List(r.Context(), ticketActor(r), box, TicketQuery(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (h *Handler) ticketCounts(w http.ResponseWriter, r *http.Request) {
	b, err := h.tickets.Badge(r.Context(), ticketActor(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, b)
}

func (h *Handler) ticketStats(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 366 {
		days = 30
	}
	loc := h.tz()
	tz := loc.String()
	now := time.Now().In(loc)
	to := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1)
	st, err := h.tickets.Stats(r.Context(), ticketActor(r), to.AddDate(0, 0, -days), to, tz)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, st)
}

func (h *Handler) ticketMeta(w http.ResponseWriter, r *http.Request) {
	a := ticketActor(r)
	cats, err := h.st.TicketCategories(r.Context(), false)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := map[string]any{"categories": cats, "team": a.Team, "file_mb": h.set.Get().TicketsFileMB}
	if a.Team {
		admins, err := h.st.ListAdmins(r.Context(), nil)
		if err == nil {
			team := []map[string]any{}
			tops := []map[string]any{} // the team opens tickets to top-level resellers
			for _, x := range admins {
				switch {
				case x.IsStaff() && !x.Disabled && x.Role != "viewer":
					team = append(team, map[string]any{"id": x.ID, "username": x.Username})
				case store.IsResellerRole(x.Role) && x.ParentID == nil && !x.Disabled:
					tops = append(tops, map[string]any{"id": x.ID, "username": x.Username, "company": x.Company})
				}
			}
			out["assignees"], out["top_resellers"] = team, tops
		}
	} else if acc, err := h.st.AdminByID(r.Context(), a.AdminID); err == nil {
		out["role"] = acc.Role
		if acc.ParentID != nil {
			if up, err := h.st.AdminByID(r.Context(), *acc.ParentID); err == nil {
				out["escalate_to"] = up.Username
			}
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// ticketChannels finds channels for the ticket form: with line_id the ones
// that line can watch; without, the team searches every channel and an account
// the channels the lines it manages can watch.
func (h *Handler) ticketChannels(w http.ResponseWriter, r *http.Request) {
	scope, err := h.guard.Scope(r.Context(), principal(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var line *int64
	if v := r.URL.Query().Get("line_id"); v != "" {
		id, _ := strconv.ParseInt(v, 10, 64)
		u, err := h.st.UserByID(r.Context(), id)
		if err != nil || !inScope(scope, u) {
			h.fail(w, r, store.ErrNotFound)
			return
		}
		line = &u.ID
	}
	list, err := h.st.TicketChannels(r.Context(), line, scope, strings.TrimSpace(r.URL.Query().Get("q")), 30)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

type ticketCreateIn struct {
	Subject     string `json:"subject"`
	Body        string `json:"body"`
	CategoryID  *int   `json:"category_id"`
	Priority    string `json:"priority"`
	LineID      *int64 `json:"line_id"`
	StreamID    *int64 `json:"stream_id"`
	Device      string `json:"device"`
	SourceID    *int64 `json:"source_id"`
	ShareSource bool   `json:"share_source"`
	AccountID   *int64 `json:"account_id"`
}

func (h *Handler) createTicket(w http.ResponseWriter, r *http.Request) {
	var in ticketCreateIn
	releaseUpload, allowed := tickets.ReserveUpload(w, r)
	if !allowed {
		return
	}
	defer releaseUpload()
	files, err := tickets.ReadForm(w, r, &in)
	if err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	t, err := h.tickets.Create(r.Context(), ticketActor(r), tickets.CreateInput{Subject: in.Subject, Body: in.Body, CategoryID: in.CategoryID,
		Priority: in.Priority, LineID: in.LineID, StreamID: in.StreamID, Device: in.Device, SourceID: in.SourceID, ShareSource: in.ShareSource,
		AccountID: in.AccountID, Files: files})
	if err != nil {
		h.ticketError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, t)
}

func (h *Handler) getTicket(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	v, err := h.tickets.Get(r.Context(), ticketActor(r), id)
	if err != nil {
		h.ticketError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}

// ticketFor loads a ticket the actor may at least read.
func (h *Handler) ticketFor(w http.ResponseWriter, r *http.Request) (*store.Ticket, bool) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return nil, false
	}
	t, err := h.st.TicketByID(r.Context(), id)
	if err == nil && h.tickets.Access(r.Context(), ticketActor(r), t) == tickets.None {
		err = store.ErrNotFound
	}
	if err != nil {
		h.fail(w, r, err)
		return nil, false
	}
	return t, true
}

func (h *Handler) replyTicket(w http.ResponseWriter, r *http.Request) {
	t, ok := h.ticketFor(w, r)
	if !ok {
		return
	}
	var in struct {
		Body   string `json:"body"`
		Note   bool   `json:"note"`
		Status string `json:"status"`
	}
	releaseUpload, allowed := tickets.ReserveUpload(w, r)
	if !allowed {
		return
	}
	defer releaseUpload()
	files, err := tickets.ReadForm(w, r, &in)
	if err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	nt, err := h.tickets.Reply(r.Context(), ticketActor(r), t, tickets.ReplyInput{Body: in.Body, Note: in.Note, Status: in.Status, Files: files})
	if err != nil {
		h.ticketError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, nt)
}

func (h *Handler) updateTicket(w http.ResponseWriter, r *http.Request) {
	t, ok := h.ticketFor(w, r)
	if !ok {
		return
	}
	var in struct {
		Status     *string   `json:"status"`
		Priority   *string   `json:"priority"`
		CategoryID *int      `json:"category_id"`
		AssigneeID *int64    `json:"assignee_id"`
		Tags       *[]string `json:"tags"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	nt, err := h.tickets.Update(r.Context(), ticketActor(r), t, tickets.Patch{Status: in.Status, Priority: in.Priority, CategoryID: in.CategoryID,
		AssigneeID: in.AssigneeID, Tags: in.Tags})
	if err != nil {
		h.ticketError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, nt)
}

func (h *Handler) escalateTicket(w http.ResponseWriter, r *http.Request) {
	t, ok := h.ticketFor(w, r)
	if !ok {
		return
	}
	var in struct {
		Body        string `json:"body"`
		ShareSource bool   `json:"share_source"`
		Priority    string `json:"priority"`
		Subject     string `json:"subject"`
	}
	releaseUpload, allowed := tickets.ReserveUpload(w, r)
	if !allowed {
		return
	}
	defer releaseUpload()
	files, err := tickets.ReadForm(w, r, &in)
	if err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if strings.TrimSpace(in.Subject) == "" {
		in.Subject = t.Subject
	}
	if in.Priority == "" {
		in.Priority = t.Priority
	}
	esc, err := h.tickets.Create(r.Context(), ticketActor(r), tickets.CreateInput{Subject: in.Subject, Body: in.Body, Priority: in.Priority,
		SourceID: &t.ID, ShareSource: in.ShareSource, Files: files})
	if err != nil {
		h.ticketError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, esc)
}

// ticketAction records an action taken on the ticket's line (from the ticket page).
func (h *Handler) ticketAction(w http.ResponseWriter, r *http.Request) {
	t, ok := h.ticketFor(w, r)
	if !ok {
		return
	}
	a := ticketActor(r)
	if h.tickets.Access(r.Context(), a, t) != tickets.Handler {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.ticket_not_allowed")
		return
	}
	var in struct {
		Action string `json:"action"`
		Detail string `json:"detail"`
	}
	if err := decode(w, r, &in); err != nil || in.Action == "" || len(in.Action) > 40 || utf8.RuneCountInString(in.Detail) > 300 {
		h.badRequest(w, r, "action is required")
		return
	}
	var actor *int64
	if a.AdminID != 0 {
		actor = &a.AdminID
	}
	if err := h.st.AddTicketEvent(r.Context(), t.ID, actor, a.Name, "action", map[string]any{"action": in.Action, "detail": in.Detail}); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) ticketFile(w http.ResponseWriter, r *http.Request) {
	t, ok := h.ticketFor(w, r)
	if !ok {
		return
	}
	fid, _ := strconv.ParseInt(r.PathValue("file"), 10, 64)
	att, ticket, kind, data, err := h.st.TicketAttachmentData(r.Context(), fid)
	lvl := h.tickets.Access(r.Context(), ticketActor(r), t)
	// The conversation shared with an escalation: its public files too.
	shared := t.ShareSource && t.SourceID != nil && ticket == *t.SourceID && lvl == tickets.Handler && kind == "reply"
	if err != nil || (ticket != t.ID && !shared) || (kind != "reply" && lvl != tickets.Handler) {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	tickets.WriteFile(w, att, data)
}

// ---- categories, saved replies, mailbox ---------------------------------------------------

func (h *Handler) ticketCategories(w http.ResponseWriter, r *http.Request) {
	all := principal(r).IsStaff() && r.URL.Query().Get("all") == "1"
	list, err := h.st.TicketCategories(r.Context(), all)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) saveTicketCategory(w http.ResponseWriter, r *http.Request, id int) {
	var in store.TicketCategory
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.ID, in.Name = id, strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || utf8.RuneCountInString(in.Description) > 300 {
		h.badRequest(w, r, "name (max. 80) is required")
		return
	}
	if in.Audience != "customer" && in.Audience != "reseller" {
		in.Audience = "all"
	}
	switch in.DefaultPriority {
	case "low", "high", "urgent":
	default:
		in.DefaultPriority = "normal"
	}
	c, err := h.st.SaveTicketCategory(r.Context(), in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, c)
}

func (h *Handler) deleteTicketCategory(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	if err := h.st.DeleteTicketCategory(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ownReplies: the team's saved replies belong to the team (account nil).
func ownReplies(r *http.Request) *int64 {
	p := principal(r)
	if p.IsStaff() {
		return nil
	}
	id := p.ID()
	return &id
}

func (h *Handler) ticketReplies(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.TicketReplies(r.Context(), ownReplies(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) saveTicketReply(w http.ResponseWriter, r *http.Request, id int) {
	var in struct {
		Title      string `json:"title"`
		Body       string `json:"body"`
		CategoryID *int   `json:"category_id"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.Title, in.Body = strings.TrimSpace(in.Title), strings.TrimSpace(in.Body)
	if in.Title == "" || utf8.RuneCountInString(in.Title) > 100 || in.Body == "" || utf8.RuneCountInString(in.Body) > tickets.MaxBody {
		h.badRequest(w, r, "title (max. 100) and text are required")
		return
	}
	owner := ownReplies(r)
	if id != 0 {
		cur, err := h.st.TicketReplyByID(r.Context(), id)
		if err != nil || !sameOwner(cur.AccountID, owner) {
			h.fail(w, r, store.ErrNotFound)
			return
		}
	}
	if in.CategoryID != nil && *in.CategoryID <= 0 {
		in.CategoryID = nil
	}
	rep, err := h.st.SaveTicketReply(r.Context(), store.TicketReply{ID: id, AccountID: owner, Title: in.Title, Body: in.Body, CategoryID: in.CategoryID})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, rep)
}

func sameOwner(a, b *int64) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

func (h *Handler) deleteTicketReply(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	cur, err := h.st.TicketReplyByID(r.Context(), id)
	if err != nil || !sameOwner(cur.AccountID, ownReplies(r)) {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	if err := h.st.DeleteTicketReply(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// mailboxReason says in plain words why the mailbox cannot be read, for
// everybody but the owner.
func (h *Handler) mailboxReason(r *http.Request, problem string) string {
	key := map[string]string{"connect": "admin.int_mail_connect", "tls": "admin.int_mail_tls", "login": "admin.int_mail_login",
		"folder": "admin.tk_mailbox_no_folder"}[problem]
	return h.b.T(i18n.LangFrom(r.Context()), cmp.Or(key, "admin.tk_mail_other"))
}

func (h *Handler) getTicketMailbox(w http.ResponseWriter, r *http.Request) {
	b, st := h.tickets.Mailbox(r.Context())
	if st.LastError != "" && !ownerReads(r) {
		st.LastError = h.mailboxReason(r, st.Problem)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"mailbox": b, "status": st})
}

func (h *Handler) putTicketMailbox(w http.ResponseWriter, r *http.Request) {
	var in struct {
		tickets.Mailbox
		Password *string `json:"password"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	if err := dec.Decode(&in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if err := h.tickets.SetMailbox(r.Context(), in.Mailbox, in.Password); err != nil {
		h.ticketError(w, r, err)
		return
	}
	h.getTicketMailbox(w, r)
}

func (h *Handler) testTicketMailbox(w http.ResponseWriter, r *http.Request) {
	n, err := h.tickets.TestMailbox(r.Context())
	if err != nil {
		h.log.Warn("log.ticket_inbox_failed", "error", err.Error())
		detail := err.Error()
		if !ownerReads(r) {
			detail = h.mailboxReason(r, tickets.MailboxProblem(err))
		}
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.ticket_mailbox", "detail", detail)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"unread": n})
}
