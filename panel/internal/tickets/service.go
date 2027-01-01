package tickets

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

var (
	ErrNotAllowed  = errors.New("not allowed")
	ErrInvalid     = errors.New("invalid ticket")
	ErrTooOld      = errors.New("the ticket was closed too long ago – open a new one")
	ErrLimit       = store.ErrTicketLimit
	ErrFileTooBig  = errors.New("attachment too large")
	ErrBadFile     = errors.New("this file type is not allowed")
	ErrTooManyFile = errors.New("too many attachments")
)

const (
	MaxSubject = 200
	MaxBody    = 10000
	MaxFiles   = 5
)

// Notifier is notify.Service.
type Notifier interface {
	Notify(notify.Event)
}

type Service struct {
	st        *store.Store
	box       *secure.Box
	mail      *mailer.Mailer
	b         *i18n.Bundle
	log       *i18n.Logger
	set       *settings.Service
	c         *cache.Cache
	notify    Notifier
	hooks     *webhooks.Service // ticket.created, ticket.answered (nil: none)
	publicURL string
	active    func(ctx context.Context, lineID int64) int
	tz        func() *time.Location // support hours

	mu    sync.Mutex
	inbox InboxStatus
	wake  chan struct{}
}

func New(st *store.Store, box *secure.Box, mail *mailer.Mailer, b *i18n.Bundle, log *i18n.Logger, set *settings.Service, c *cache.Cache,
	publicURL string) *Service {
	return &Service{st: st, box: box, mail: mail, b: b, log: log, set: set, c: c, publicURL: strings.TrimRight(publicURL, "/"),
		wake: make(chan struct{}, 1)}
}

// SetWebhooks sends the tickets' events to the API's webhooks.
func (s *Service) SetWebhooks(h *webhooks.Service) { s.hooks = h }

// serverName is the panel's name (Settings › General).
func (s *Service) serverName() string {
	if s.set == nil {
		return "IPTVOS"
	}
	return s.set.Get().ServerName
}

func (s *Service) SetNotifier(n Notifier) { s.notify = n }

// SetActiveConnections plugs in the live connection count of a line.
func (s *Service) SetActiveConnections(f func(ctx context.Context, lineID int64) int) { s.active = f }

func token() string {
	var b [5]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ---- create ----------------------------------------------------------------------------------

type CreateInput struct {
	Subject     string
	Body        string
	CategoryID  *int
	Priority    string
	LineID      *int64
	StreamID    *int64
	Device      string
	SourceID    *int64 // escalate this ticket (the actor handles it)
	ShareSource bool   // the account above may read the source conversation
	AccountID   *int64 // the team: the top-level reseller the ticket is for
	Email, Name string // a customer signed in with a line: where replies go
	Files       []store.TicketFile
	Via         string
	EmailID     string
	Lang        string
}

var priorities = map[string]bool{"low": true, "normal": true, "high": true, "urgent": true}

func (s *Service) validate(in *CreateInput) error {
	in.Subject, in.Body = strings.TrimSpace(in.Subject), strings.TrimSpace(in.Body)
	if in.Subject == "" || len([]rune(in.Subject)) > MaxSubject || in.Body == "" || len([]rune(in.Body)) > MaxBody {
		return ErrInvalid
	}
	if in.Priority != "" && !priorities[in.Priority] {
		return ErrInvalid
	}
	in.Device = strings.TrimSpace(in.Device)
	if r := []rune(in.Device); len(r) > 100 {
		in.Device = string(r[:100])
	}
	return s.checkFiles(in.Files)
}

// allowed attachment types (images, video clips, text logs, PDFs).
var fileTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
	"video/mp4": true, "video/webm": true, "video/quicktime": true, "text/plain": true, "application/pdf": true}

func (s *Service) checkFiles(files []store.TicketFile) error {
	if len(files) > MaxFiles {
		return ErrTooManyFile
	}
	limit := 5 << 20
	if v := s.set.Get().TicketsFileMB; v > 0 {
		limit = v << 20
	}
	for i := range files {
		f := &files[i]
		if len(f.Data) > limit {
			return ErrFileTooBig
		}
		f.Mime = http.DetectContentType(f.Data)
		if i := strings.IndexByte(f.Mime, ';'); i > 0 {
			f.Mime = f.Mime[:i]
		}
		if !fileTypes[f.Mime] {
			return ErrBadFile
		}
		f.Name = cleanName(f.Name)
	}
	return nil
}

func cleanName(n string) string {
	n = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(strings.ToValidUTF8(n, "_")))
	if n == "" {
		n = "file"
	}
	if r := []rune(n); len(r) > 120 { // the end: it has the extension
		n = string(r[len(r)-120:])
	}
	return n
}

// Create opens a ticket: a customer to the line's owner, an account to the
// tier above (optionally escalating a ticket it handles), the team to a super reseller.
func (s *Service) Create(ctx context.Context, a Actor, in CreateInput) (*store.Ticket, error) {
	if err := s.validate(&in); err != nil {
		return nil, err
	}
	if in.Via == "" {
		in.Via = "web"
	}
	t := store.TicketInput{Subject: in.Subject, Priority: in.Priority, Device: in.Device, Via: in.Via, ReplyToken: token(), Lang: in.Lang, StreamID: in.StreamID}
	m := store.TicketMessage{Kind: "reply", Body: in.Body, Via: in.Via, EmailID: in.EmailID, AuthorName: a.Name}
	var cat *store.TicketCategory
	if in.CategoryID != nil && *in.CategoryID > 0 {
		c, err := s.st.TicketCategory(ctx, *in.CategoryID)
		if err != nil || !c.Enabled {
			return nil, ErrInvalid
		}
		if (a.IsCustomer() && c.Audience == "reseller") || (!a.IsCustomer() && c.Audience == "customer") {
			return nil, ErrInvalid
		}
		cat = c
		t.CategoryID = &c.ID
		if t.Priority == "" {
			t.Priority = c.DefaultPriority
		}
	}
	if t.Priority == "" {
		t.Priority = "normal"
	}
	if !a.IsCustomer() {
		// The panel's form asks for the channel too; the server holds the rule.
		if cat != nil && cat.NeedsChannel && in.StreamID == nil {
			return nil, ErrInvalid
		}
		if in.StreamID != nil {
			if st, err := s.st.StreamByID(ctx, *in.StreamID); err != nil || st.StreamType != "live" {
				return nil, ErrInvalid
			}
		}
	}
	var line *store.User
	var source *store.Ticket
	switch {
	case a.IsCustomer():
		if in.LineID == nil || !contains(a.LineIDs, *in.LineID) {
			return nil, ErrInvalid
		}
		u, err := s.st.UserByID(ctx, *in.LineID)
		if err != nil {
			return nil, err
		}
		line = u
		if cat != nil && ((cat.NeedsChannel && in.StreamID == nil) || (cat.NeedsDevice && in.Device == "")) {
			return nil, ErrInvalid
		}
		if cat != nil {
			t.Priority = cat.DefaultPriority // customers do not set the priority
		} else {
			t.Priority = "normal"
		}
		if n, err := s.st.CustomerTicketsSince(ctx, u.ID, time.Now().Add(-24*time.Hour)); err != nil {
			return nil, err
		} else if n >= max(s.set.Get().TicketsPerDay, 1) {
			return nil, ErrLimit
		}
		t.DailyLimit = max(s.set.Get().TicketsPerDay, 1)
		t.Kind = "customer"
		t.LineID = &u.ID
		handler, err := s.ownerHandler(ctx, u)
		if err != nil {
			return nil, err
		}
		t.HandlerID = handler
		if a.CustomerID != 0 {
			id := a.CustomerID
			t.CustomerID, m.CustomerID = &id, &id
		} else if u.CustomerID != nil {
			t.CustomerID = u.CustomerID
		}
		t.RequesterEmail = strings.TrimSpace(a.Email)
		if t.RequesterEmail == "" {
			t.RequesterEmail = strings.TrimSpace(in.Email)
		}
		t.RequesterName = strings.TrimSpace(in.Name)
		if t.RequesterName == "" {
			t.RequesterName = a.Name
		}
		if t.RequesterName == "" {
			t.RequesterName = u.Username
		}
		m.AuthorName = t.RequesterName
		m.Side = "requester"
	case a.Team:
		if in.AccountID == nil {
			return nil, ErrInvalid
		}
		acc, err := s.st.AdminByID(ctx, *in.AccountID)
		if err != nil || !store.IsResellerRole(acc.Role) || acc.ParentID != nil {
			return nil, ErrNotAllowed // the team talks to top-level resellers only
		}
		t.Kind, t.AccountID, t.Status = "escalation", &acc.ID, "pending"
		t.RequesterName, t.RequesterEmail = acc.Username, acc.Email
		m.Side, m.AuthorID = "handler", a.adminPtr()
	default:
		handler, err := s.handlerFor(ctx, a)
		if err != nil {
			return nil, err
		}
		t.Kind, t.HandlerID = "escalation", handler
		id := a.AdminID
		t.AccountID = &id
		t.RequesterName, t.RequesterEmail = a.Name, a.Email
		m.Side, m.AuthorID = "requester", a.adminPtr()
		if in.SourceID != nil {
			src, err := s.st.TicketByID(ctx, *in.SourceID)
			if err != nil || s.Access(ctx, a, src) != Handler {
				return nil, ErrNotAllowed
			}
			source = src
			t.SourceID, t.ShareSource = &src.ID, in.ShareSource
			if in.LineID == nil {
				in.LineID = src.LineID
			}
			if t.StreamID == nil {
				t.StreamID = src.StreamID
			}
			if t.CategoryID == nil {
				t.CategoryID = src.CategoryID
			}
		}
		if in.LineID != nil {
			u, err := s.st.UserByID(ctx, *in.LineID)
			if err != nil || !s.lineVisible(ctx, a, u) {
				return nil, ErrInvalid
			}
			line = u
			t.LineID = &u.ID
		}
	}
	if line != nil {
		t.Context = s.snapshot(ctx, line, t.StreamID)
		m.Body, m.Masked = Mask(m.Body, s.linePassword(line))
	} else {
		m.Body, m.Masked = Mask(m.Body)
	}
	created, err := s.st.CreateTicket(ctx, t, m, in.Files)
	if err != nil {
		return nil, err
	}
	if source != nil {
		_ = s.toWaiting(ctx, a, source, created)
	}
	s.applySLA(ctx, created)
	s.linkIncident(ctx, created)
	s.hooks.Ticket(ctx, "ticket.created", created) // before a rule answers it
	s.runRules(ctx, created, "created", m.Body)
	if nt, err := s.st.TicketByID(ctx, created.ID); err == nil {
		created = nt
	}
	msgs, _ := s.st.TicketMessages(ctx, created.ID, false)
	if len(msgs) > 0 { // the opening message; a rule's answer after it was announced on its own
		s.announce(ctx, created, msgs[0], true)
	}
	return created, nil
}

// ownerHandler: the account that owns the line, the team for the team's lines.
func (s *Service) ownerHandler(ctx context.Context, u *store.User) (*int64, error) {
	if u.OwnerID == nil {
		return nil, nil
	}
	o, err := s.st.AdminByID(ctx, *u.OwnerID)
	if err != nil {
		return nil, err
	}
	if !store.IsResellerRole(o.Role) {
		return nil, nil
	}
	return &o.ID, nil
}

// lineVisible: the account owns the line or it belongs to its tree.
func (s *Service) lineVisible(ctx context.Context, a Actor, u *store.User) bool {
	if u.OwnerID == nil {
		return false
	}
	if *u.OwnerID == a.AdminID {
		return true
	}
	ok, err := s.st.IsAncestor(ctx, a.AdminID, *u.OwnerID)
	return err == nil && ok
}

func (s *Service) linePassword(u *store.User) string {
	if u == nil || u.PasswordEnc == nil || s.box == nil {
		return ""
	}
	p, err := s.box.Open(*u.PasswordEnc)
	if err != nil {
		return ""
	}
	return p
}

// toWaiting: the source of an escalation waits for the tier above.
func (s *Service) toWaiting(ctx context.Context, a Actor, src, esc *store.Ticket) error {
	sys := store.TicketMessage{Kind: "system", Side: "system", AuthorID: a.adminPtr(), AuthorName: a.Name,
		Body: "escalated:" + strconv.FormatInt(esc.ID, 10)}
	status := "waiting"
	if src.Status == "resolved" || src.Status == "closed" {
		status = ""
	}
	_, _, err := s.st.AddTicketMessage(ctx, src.ID, sys, nil, status)
	if err == nil {
		s.transition(ctx, src.ID, src.Status, status)
		_ = s.st.AddTicketEvent(ctx, src.ID, a.adminPtr(), a.Name, "escalated", map[string]any{"escalation": esc.ID})
	}
	return err
}

// ---- reply -----------------------------------------------------------------------------------

type ReplyInput struct {
	Body    string
	Note    bool   // internal note (handler side)
	Status  string // status after a handler reply ("" = pending, or unchanged for notes)
	Files   []store.TicketFile
	Via     string
	EmailID string
}

var handlerStatuses = map[string]bool{"open": true, "pending": true, "waiting": true, "resolved": true, "closed": true}

// Reply adds a message as the requester or the handler.
func (s *Service) Reply(ctx context.Context, a Actor, t *store.Ticket, in ReplyInput) (*store.Ticket, error) {
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" || len([]rune(in.Body)) > MaxBody {
		return nil, ErrInvalid
	}
	if err := s.checkFiles(in.Files); err != nil {
		return nil, err
	}
	lvl := s.Access(ctx, a, t)
	if lvl == Requester && in.Via != "email" && s.c != nil {
		if n, err := s.c.Hit(ctx, "rl:ticket:reply:"+strconv.FormatInt(t.ID, 10), time.Minute); err != nil || n > 10 {
			return nil, ErrLimit
		}
	}
	if lvl != Handler && lvl != Requester {
		return nil, ErrNotAllowed
	}
	if in.Note && lvl != Handler {
		return nil, ErrNotAllowed
	}
	if in.Via == "" {
		in.Via = "web"
	}
	m := store.TicketMessage{Kind: "reply", Body: in.Body, Via: in.Via, EmailID: in.EmailID, AuthorID: a.adminPtr(), AuthorName: a.Name}
	if a.IsCustomer() {
		if a.CustomerID != 0 {
			id := a.CustomerID
			m.CustomerID = &id
		}
		if a.CustomerID == 0 || m.AuthorName == "" {
			m.AuthorName = t.RequesterName // signed in with the line: the name given with the ticket
		}
	}
	status := ""
	switch {
	case in.Note:
		m.Kind, m.Side = "note", "handler"
		if handlerStatuses[in.Status] {
			status = in.Status
		}
	case lvl == Handler:
		m.Side = "handler"
		status = "pending"
		if handlerStatuses[in.Status] {
			status = in.Status
		}
	default:
		m.Side = "requester"
		if t.Status == "closed" {
			days := s.set.Get().TicketsReopenDays
			if days <= 0 || t.ClosedAt == nil || time.Since(*t.ClosedAt) > time.Duration(days)*24*time.Hour {
				return nil, ErrTooOld
			}
		}
		status = "open"
		if t.Status == "waiting" {
			status = "" // still waiting for the tier above
		}
	}
	var line *store.User
	if t.LineID != nil {
		line, _ = s.st.UserByID(ctx, *t.LineID)
	}
	m.Body, m.Masked = Mask(m.Body, s.linePassword(line))
	nt, msgID, err := s.st.AddTicketMessage(ctx, t.ID, m, in.Files, status)
	if err != nil {
		return nil, err
	}
	m.ID, m.TicketID, m.CreatedAt = msgID, t.ID, time.Now()
	s.transition(ctx, t.ID, t.Status, status)
	if status == "resolved" || status == "closed" {
		s.escalationDone(ctx, a, nt)
	}
	if m.Kind == "reply" {
		s.announce(ctx, nt, m, false)
	}
	if m.Side == "requester" {
		s.runRules(ctx, nt, "requester_reply", m.Body)
	}
	return nt, nil
}

// ---- properties ------------------------------------------------------------------------------

type Patch struct {
	Status     *string
	Priority   *string
	CategoryID *int
	AssigneeID *int64 // 0 = nobody
	Tags       *[]string
}

// Update changes properties: the handler everything, the requester may close.
func (s *Service) Update(ctx context.Context, a Actor, t *store.Ticket, p Patch) (*store.Ticket, error) {
	lvl := s.Access(ctx, a, t)
	if lvl != Handler {
		if lvl != Requester || p.Priority != nil || p.CategoryID != nil || p.AssigneeID != nil || p.Tags != nil ||
			p.Status == nil || (*p.Status != "closed" && *p.Status != "resolved") {
			return nil, ErrNotAllowed
		}
	}
	sp := store.TicketPatch{Status: p.Status, Priority: p.Priority, CategoryID: p.CategoryID, Tags: p.Tags}
	if p.Status != nil && !handlerStatuses[*p.Status] {
		return nil, ErrInvalid
	}
	if p.Priority != nil && !priorities[*p.Priority] {
		return nil, ErrInvalid
	}
	if p.CategoryID != nil && *p.CategoryID > 0 {
		if _, err := s.st.TicketCategory(ctx, *p.CategoryID); err != nil {
			return nil, ErrInvalid
		}
	}
	if p.Tags != nil {
		clean := []string{}
		seen := map[string]bool{}
		for _, tg := range *p.Tags {
			tg = strings.ToLower(strings.TrimSpace(tg))
			if tg != "" && utf8.RuneCountInString(tg) <= 30 && !seen[tg] && len(clean) < 10 {
				seen[tg] = true
				clean = append(clean, tg)
			}
		}
		sp.Tags = &clean
	}
	if p.AssigneeID != nil {
		if *p.AssigneeID == 0 {
			sp.ClearAssignee = true
		} else {
			// Today only the team has several people per ticket; accounts answer themselves.
			who, err := s.st.AdminByID(ctx, *p.AssigneeID)
			if err != nil || !a.Team || !who.IsStaff() || who.Disabled {
				return nil, ErrInvalid
			}
			sp.AssigneeID = p.AssigneeID
		}
	}
	nt, err := s.st.UpdateTicket(ctx, t.ID, sp, a.adminPtr(), a.Name)
	if err != nil {
		return nil, err
	}
	if p.Status != nil {
		s.transition(ctx, t.ID, t.Status, *p.Status)
	}
	if (p.Priority != nil && *p.Priority != t.Priority) || p.CategoryID != nil {
		s.applySLA(ctx, nt) // other priority or category: other due times
	}
	if p.Status != nil && (*p.Status == "resolved" || *p.Status == "closed") {
		s.escalationDone(ctx, a, nt)
	}
	if fresh, err := s.st.TicketByID(ctx, t.ID); err == nil {
		nt = fresh
	}
	return nt, nil
}

// escalationDone: when an escalation is resolved, its source goes back to the account below.
func (s *Service) escalationDone(ctx context.Context, a Actor, esc *store.Ticket) {
	if esc.Kind != "escalation" || esc.SourceID == nil {
		return
	}
	src, err := s.st.TicketByID(ctx, *esc.SourceID)
	if err != nil || src.Status != "waiting" {
		return
	}
	sys := store.TicketMessage{Kind: "system", Side: "system", AuthorID: a.adminPtr(), AuthorName: a.Name,
		Body: "escalation_done:" + strconv.FormatInt(esc.ID, 10)}
	if _, _, err := s.st.AddTicketMessage(ctx, src.ID, sys, nil, "open"); err == nil {
		s.transition(ctx, src.ID, src.Status, "open")
	}
}

// ---- reading ---------------------------------------------------------------------------------

// View is a ticket as one actor sees it.
type View struct {
	Ticket         *store.Ticket         `json:"ticket"`
	Level          string                `json:"level"` // handler | requester | observe
	Messages       []store.TicketMessage `json:"messages"`
	Events         []store.TicketEvent   `json:"events,omitempty"`
	Source         *store.Ticket         `json:"source,omitempty"`          // the ticket this escalation is about
	SourceMessages []store.TicketMessage `json:"source_messages,omitempty"` // shared by the account below
	Escalations    []store.Ticket        `json:"escalations,omitempty"`
	Context        *LineContext          `json:"context,omitempty"` // now (handler, observer)
	Snapshot       json.RawMessage       `json:"snapshot,omitempty"`
	CanEscalate    bool                  `json:"can_escalate"`
	EscalateTo     string                `json:"escalate_to,omitempty"` // name of the tier above ("" = the team)
}

func levelName(l Level) string {
	switch l {
	case Handler:
		return "handler"
	case Requester:
		return "requester"
	}
	return "observe"
}

// withoutErrors drops what a mail server or the database answered word for
// word: failed e-mails up to 2.0.3, and e-mails that could not be added.
func withoutErrors(events []store.TicketEvent) {
	for i, e := range events {
		var d map[string]json.RawMessage
		if json.Unmarshal(e.Data, &d) != nil || d["error"] == nil {
			continue
		}
		delete(d, "error")
		events[i].Data, _ = json.Marshal(d)
	}
}

// Get returns the ticket for the actor and marks it read on its side.
func (s *Service) Get(ctx context.Context, a Actor, id int64) (*View, error) {
	t, err := s.st.TicketByID(ctx, id)
	if err != nil {
		return nil, err
	}
	lvl := s.Access(ctx, a, t)
	if lvl == None {
		return nil, store.ErrNotFound
	}
	v := &View{Ticket: t, Level: levelName(lvl)}
	if v.Messages, err = s.st.TicketMessages(ctx, id, lvl == Handler); err != nil {
		return nil, err
	}
	if a.IsCustomer() {
		t.Context, t.Tags, t.AssigneeID, t.AssigneeName = json.RawMessage(`{}`), []string{}, nil, ""
		t.SourceID = nil
		// White label: the customer sees the brand, never the accounts behind it.
		t.HandlerName = s.brandName(ctx, t.HandlerID)
		t.HandlerID, t.AccountID, t.AccountName = nil, nil, ""
		for i := range v.Messages {
			if v.Messages[i].Side == "handler" {
				v.Messages[i].AuthorName, v.Messages[i].AuthorID = t.HandlerName, nil
			}
		}
		_ = s.st.SeenTicket(ctx, id, "requester")
		return v, nil
	}
	if lvl == Handler {
		v.Events, _ = s.st.TicketEvents(ctx, id)
		if a.Role != "owner" {
			withoutErrors(v.Events)
		}
		v.Escalations, _ = s.st.EscalationsOf(ctx, id)
		if !a.Team {
			if up, err := s.handlerFor(ctx, a); err == nil {
				v.CanEscalate = true
				if up != nil {
					if acc, err := s.st.AdminByID(ctx, *up); err == nil {
						v.EscalateTo = acc.Username
					}
				}
			}
		}
		_ = s.st.SeenTicket(ctx, id, "handler")
	}
	if lvl == Requester {
		_ = s.st.SeenTicket(ctx, id, "requester")
	}
	if t.SourceID != nil {
		if src, err := s.st.TicketByID(ctx, *t.SourceID); err == nil {
			switch {
			case lvl == Handler && t.ShareSource:
				v.Source = src // shared by the account below: its public conversation
				v.SourceMessages, _ = s.st.TicketMessages(ctx, src.ID, false)
			case s.Access(ctx, a, src) != None:
				v.Source = src
			}
		}
	}
	if t.LineID != nil && (lvl == Handler || lvl == Observe || (lvl == Requester && !a.IsCustomer())) {
		v.Context = s.Context(ctx, *t.LineID, t.StreamID)
		v.Snapshot = t.Context
	}
	return v, nil
}

// ListItem is a ticket in a list with "unread" for the actor's side.
type ListItem struct {
	store.Ticket
	Unread bool `json:"unread"`
}

// List returns a page of a box.
func (s *Service) List(ctx context.Context, a Actor, box Box, f store.TicketFilter) ([]ListItem, int, error) {
	scope, err := s.Filter(ctx, a, box)
	if err != nil {
		return nil, 0, err
	}
	scope.Status, scope.Kind, scope.CategoryID, scope.Priority, scope.AssigneeID, scope.Unassigned, scope.Query, scope.Limit, scope.Offset =
		f.Status, f.Kind, f.CategoryID, f.Priority, f.AssigneeID, f.Unassigned, f.Query, f.Limit, f.Offset
	scope.Overdue, scope.IncidentID = f.Overdue, f.IncidentID
	list, total, err := s.st.ListTickets(ctx, scope)
	if err != nil {
		return nil, 0, err
	}
	out := make([]ListItem, 0, len(list))
	for _, t := range list {
		it := ListItem{Ticket: t}
		handlerSide := !a.IsCustomer() && box != BoxRequested && (box == BoxHandle || box == "")
		if a.IsCustomer() || box == BoxRequested {
			it.Unread = t.LastSide == "handler" && (t.RequesterSeenAt == nil || t.RequesterSeenAt.Before(t.LastMessageAt))
		} else if handlerSide {
			it.Unread = t.LastSide == "requester" && t.Status != "closed" && (t.HandlerSeenAt == nil || t.HandlerSeenAt.Before(t.LastMessageAt))
		}
		if a.IsCustomer() {
			it.Context, it.Tags, it.AssigneeID, it.AssigneeName, it.SourceID = json.RawMessage(`{}`), []string{}, nil, "", nil
			it.HandlerName, it.HandlerID, it.AccountID, it.AccountName = s.brandName(ctx, t.HandlerID), nil, nil, ""
		}
		out = append(out, it)
	}
	return out, total, nil
}

// Badge: open and unread tickets the actor handles, unread answers to what it asked.
type Badge struct {
	Open      int `json:"open"`
	Unread    int `json:"unread"`
	Answered  int `json:"answered"` // escalations the tier above answered, not read yet
	Observing int `json:"observing,omitempty"`
}

func (s *Service) Badge(ctx context.Context, a Actor) (Badge, error) {
	var b Badge
	f, err := s.Filter(ctx, a, BoxHandle)
	if err != nil {
		return b, err
	}
	if b.Open, b.Unread, err = s.st.TicketBadge(ctx, f); err != nil {
		return b, err
	}
	if !a.Team && !a.IsCustomer() {
		items, _, err := s.List(ctx, a, BoxRequested, store.TicketFilter{Status: []string{"open", "pending", "waiting", "resolved"}, Limit: 200})
		if err == nil {
			for _, it := range items {
				if it.Unread {
					b.Answered++
				}
			}
		}
	}
	return b, nil
}

// Stats counts the tickets the actor's tier handles (its own and its tree's; the team: all).
func (s *Service) Stats(ctx context.Context, a Actor, from, to time.Time, tz string) (*store.TicketStats, error) {
	var f store.TicketFilter
	if a.Team {
		f.Any = true
	} else {
		sub, err := s.st.SubtreeIDs(ctx, a.AdminID)
		if err != nil {
			return nil, err
		}
		f.Handlers = append([]int64{a.AdminID}, sub...)
	}
	return s.st.TicketStatsFor(ctx, f, from, to, tz)
}

// Run closes resolved tickets after the configured days and polls the mailbox.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var lastClose, lastIncidents time.Time
	for {
		if time.Since(lastClose) > 15*time.Minute {
			lastClose = time.Now()
			if days := s.set.Get().TicketsAutoCloseDays; days > 0 {
				if ids, err := s.st.AutoCloseTickets(ctx, time.Now().Add(-time.Duration(days)*24*time.Hour)); err == nil {
					for _, id := range ids {
						_ = s.st.AddTicketEvent(ctx, id, nil, "", "auto_closed", map[string]any{"days": days})
					}
				}
			}
		}
		s.pollInbox(ctx)
		s.slaRound(ctx)
		s.timeRulesRound(ctx)
		if time.Since(lastIncidents) > 5*time.Minute {
			lastIncidents = time.Now()
			s.incidentRound(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

// brandName is what a customer sees as its provider: the brand of the
// account (or the nearest above it), else the operator's name.
func (s *Service) brandName(ctx context.Context, handler *int64) string {
	if handler != nil {
		if b, err := s.st.EffectiveBrandOf(ctx, *handler); err == nil && b.Name != "" {
			return b.Name
		}
	}
	return s.serverName()
}
