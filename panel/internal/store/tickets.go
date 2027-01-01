package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Support tickets (migration 0068). kind customer: a customer asks the
// account that owns the line; kind escalation: an account asks the account
// above it (handler NULL = the operator's team, for a top-level account). The rules live in package tickets.

type Ticket struct {
	ID              int64           `json:"id"`
	Kind            string          `json:"kind"` // customer | escalation
	Subject         string          `json:"subject"`
	Status          string          `json:"status"`     // open | pending (waits for the requester) | waiting (escalated) | resolved | closed
	Priority        string          `json:"priority"`   // low | normal | high | urgent
	AccountID       *int64          `json:"account_id"` // requester account (escalation)
	AccountName     string          `json:"account_name"`
	HandlerID       *int64          `json:"handler_id"` // nil = the operator's team
	HandlerName     string          `json:"handler_name"`
	CustomerID      *int64          `json:"customer_id"`
	RequesterName   string          `json:"requester_name"`
	RequesterEmail  string          `json:"requester_email"`
	LineID          *int64          `json:"line_id"`
	LineName        string          `json:"line_name"`
	SourceID        *int64          `json:"source_id"`
	ShareSource     bool            `json:"share_source"`
	CategoryID      *int            `json:"category_id"`
	CategoryName    string          `json:"category_name"`
	AssigneeID      *int64          `json:"assignee_id"`
	AssigneeName    string          `json:"assignee_name"`
	StreamID        *int64          `json:"stream_id"`
	StreamName      string          `json:"stream_name"`
	Device          string          `json:"device"`
	Tags            []string        `json:"tags"`
	Lang            string          `json:"lang"`
	Via             string          `json:"via"`
	Context         json.RawMessage `json:"context"`
	ReplyToken      string          `json:"-"`
	Messages        int             `json:"messages"`
	LastSide        string          `json:"last_side"`
	LastMessageAt   time.Time       `json:"last_message_at"`
	FirstResponseAt *time.Time      `json:"first_response_at"`
	ResolvedAt      *time.Time      `json:"resolved_at"`
	ClosedAt        *time.Time      `json:"closed_at"`
	RequesterSeenAt *time.Time      `json:"requester_seen_at"`
	HandlerSeenAt   *time.Time      `json:"handler_seen_at"`
	OpenEscalations int             `json:"open_escalations"`
	// Phase 2: SLA, incident, satisfaction.
	SLAID            *int       `json:"sla_id"`
	SLAName          string     `json:"sla_name"`
	FirstResponseDue *time.Time `json:"first_response_due"`
	ResolutionDue    *time.Time `json:"resolution_due"`
	SLAPausedAt      *time.Time `json:"sla_paused_at"`
	SLAFirstBreached bool       `json:"sla_first_breached"`
	SLAResBreached   bool       `json:"sla_res_breached"`
	IncidentID       *int64     `json:"incident_id"`
	IncidentTitle    string     `json:"incident_title"`
	Rating           *int       `json:"rating"`
	RatingComment    string     `json:"rating_comment"`
	RatedAt          *time.Time `json:"rated_at"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type TicketMessage struct {
	ID          int64              `json:"id"`
	TicketID    int64              `json:"ticket_id"`
	Kind        string             `json:"kind"` // reply | note (handler only) | system
	Side        string             `json:"side"` // requester | handler | system
	AuthorID    *int64             `json:"author_id"`
	AuthorName  string             `json:"author_name"`
	CustomerID  *int64             `json:"customer_id"`
	Body        string             `json:"body"`
	Via         string             `json:"via"`
	EmailID     string             `json:"-"`
	Masked      bool               `json:"masked"`
	CreatedAt   time.Time          `json:"created_at"`
	Attachments []TicketAttachment `json:"attachments"`
}

type TicketAttachment struct {
	ID        int64     `json:"id"`
	MessageID int64     `json:"message_id"`
	Name      string    `json:"name"`
	Mime      string    `json:"mime"`
	Size      int       `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

// TicketFile is an attachment to store.
type TicketFile struct {
	Name string
	Mime string
	Data []byte
}

type TicketEvent struct {
	ID        int64           `json:"id"`
	At        time.Time       `json:"at"`
	ActorID   *int64          `json:"actor_id"`
	ActorName string          `json:"actor_name"`
	Type      string          `json:"type"`
	Data      json.RawMessage `json:"data"`
}

type TicketCategory struct {
	ID              int             `json:"id"`
	Name            string          `json:"name"`
	Translations    json.RawMessage `json:"translations"`
	Description     string          `json:"description"`
	Audience        string          `json:"audience"` // all | customer | reseller
	DefaultPriority string          `json:"default_priority"`
	NeedsLine       bool            `json:"needs_line"`
	NeedsChannel    bool            `json:"needs_channel"`
	NeedsDevice     bool            `json:"needs_device"`
	Enabled         bool            `json:"enabled"`
	Sort            int             `json:"sort"`
}

type TicketReply struct {
	ID         int       `json:"id"`
	AccountID  *int64    `json:"account_id"` // nil = the team's
	Title      string    `json:"title"`
	Body       string    `json:"body"`
	CategoryID *int      `json:"category_id"`
	UpdatedAt  time.Time `json:"updated_at"`
}

const ticketCols = `t.id, t.kind, t.subject, t.status, t.priority, t.account_id, COALESCE(ra.username, ''),
	t.handler_id, COALESCE(ha.username, ''), t.customer_id, t.requester_name, t.requester_email,
	t.line_id, COALESCE(u.username, ''), t.source_id, t.share_source, t.category_id, COALESCE(c.name, ''),
	t.assignee_id, COALESCE(asg.username, ''), t.stream_id, COALESCE(st.name, ''), t.device, t.tags, t.lang, t.via,
	t.context, t.reply_token, (SELECT count(*) FROM ticket_messages m WHERE m.ticket_id = t.id AND m.kind = 'reply')::int,
	t.last_side, COALESCE(t.last_message_at, t.updated_at), t.first_response_at, t.resolved_at, t.closed_at,
	t.requester_seen_at, t.handler_seen_at,
	(SELECT count(*) FROM tickets e WHERE e.source_id = t.id AND e.status NOT IN ('resolved', 'closed'))::int,
	t.created_at, t.updated_at,
	t.sla_id, COALESCE(sp.name, ''), t.first_response_due, t.resolution_due, t.sla_paused_at, t.sla_first_breached, t.sla_res_breached,
	t.incident_id, COALESCE(inc.title, ''), t.rating, t.rating_comment, t.rated_at`

const ticketFrom = ` FROM tickets t
	LEFT JOIN admins ra ON ra.id = t.account_id
	LEFT JOIN admins ha ON ha.id = t.handler_id
	LEFT JOIN admins asg ON asg.id = t.assignee_id
	LEFT JOIN users u ON u.id = t.line_id
	LEFT JOIN ticket_categories c ON c.id = t.category_id
	LEFT JOIN streams st ON st.id = t.stream_id
	LEFT JOIN ticket_sla sp ON sp.id = t.sla_id
	LEFT JOIN ticket_incidents inc ON inc.id = t.incident_id`

func scanTicket(row interface{ Scan(...any) error }) (*Ticket, error) {
	var t Ticket
	if err := row.Scan(&t.ID, &t.Kind, &t.Subject, &t.Status, &t.Priority, &t.AccountID, &t.AccountName,
		&t.HandlerID, &t.HandlerName, &t.CustomerID, &t.RequesterName, &t.RequesterEmail,
		&t.LineID, &t.LineName, &t.SourceID, &t.ShareSource, &t.CategoryID, &t.CategoryName,
		&t.AssigneeID, &t.AssigneeName, &t.StreamID, &t.StreamName, &t.Device, &t.Tags, &t.Lang, &t.Via,
		&t.Context, &t.ReplyToken, &t.Messages, &t.LastSide, &t.LastMessageAt, &t.FirstResponseAt, &t.ResolvedAt, &t.ClosedAt,
		&t.RequesterSeenAt, &t.HandlerSeenAt, &t.OpenEscalations, &t.CreatedAt, &t.UpdatedAt,
		&t.SLAID, &t.SLAName, &t.FirstResponseDue, &t.ResolutionDue, &t.SLAPausedAt, &t.SLAFirstBreached, &t.SLAResBreached,
		&t.IncidentID, &t.IncidentTitle, &t.Rating, &t.RatingComment, &t.RatedAt); err != nil {
		return nil, mapErr(err)
	}
	if t.Tags == nil {
		t.Tags = []string{}
	}
	if len(t.Context) == 0 {
		t.Context = json.RawMessage(`{}`)
	}
	return &t, nil
}

// TicketFilter selects tickets. Exactly the scope given applies (the rules
// of who sees what are applied by the caller).
type TicketFilter struct {
	HandlerTeam bool    // handled by the team
	Handlers    []int64 // handled by these accounts
	Requester   *int64  // escalations this account opened
	CustomerID  *int64  // a customer's tickets
	LineIDs     []int64 // tickets about these lines (customer signed in with a line)
	Any         bool    // no scope: everything (the team's overview)
	Status      []string
	Kind        string
	CategoryID  *int
	Priority    string
	AssigneeID  *int64
	Unassigned  bool
	Overdue     bool   // SLA due time passed
	IncidentID  *int64 // linked to an incident
	Query       string
	Limit       int
	Offset      int
}

func (f TicketFilter) where() (string, []any) {
	var w []string
	var args []any
	arg := func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	var scope []string
	if f.HandlerTeam {
		scope = append(scope, "t.handler_id IS NULL")
	}
	if len(f.Handlers) > 0 {
		scope = append(scope, "t.handler_id = ANY("+arg(f.Handlers)+")")
	}
	if f.Requester != nil {
		scope = append(scope, "(t.kind = 'escalation' AND t.account_id = "+arg(*f.Requester)+")")
	}
	if f.CustomerID != nil {
		scope = append(scope, "(t.kind = 'customer' AND t.customer_id = "+arg(*f.CustomerID)+")")
	}
	if len(f.LineIDs) > 0 {
		scope = append(scope, "(t.kind = 'customer' AND t.line_id = ANY("+arg(f.LineIDs)+"))")
	}
	switch {
	case f.Any:
	case len(scope) == 0:
		w = append(w, "false")
	default:
		w = append(w, "("+strings.Join(scope, " OR ")+")")
	}
	if len(f.Status) > 0 {
		w = append(w, "t.status = ANY("+arg(f.Status)+")")
	}
	if f.Kind != "" {
		w = append(w, "t.kind = "+arg(f.Kind))
	}
	if f.CategoryID != nil {
		w = append(w, "t.category_id = "+arg(*f.CategoryID))
	}
	if f.Priority != "" {
		w = append(w, "t.priority = "+arg(f.Priority))
	}
	if f.AssigneeID != nil {
		w = append(w, "t.assignee_id = "+arg(*f.AssigneeID))
	}
	if f.Unassigned {
		w = append(w, "t.assignee_id IS NULL")
	}
	if f.Overdue {
		w = append(w, "(t.status NOT IN ('resolved', 'closed') AND ((t.first_response_at IS NULL AND t.first_response_due < now()) OR (t.sla_paused_at IS NULL AND t.resolution_due < now())))")
	}
	if f.IncidentID != nil {
		w = append(w, "t.incident_id = "+arg(*f.IncidentID))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		p := arg("%" + strings.ReplaceAll(strings.ReplaceAll(q, "%", `\%`), "_", `\_`) + "%")
		cond := "(t.subject ILIKE " + p + " OR u.username ILIKE " + p + " OR t.requester_email ILIKE " + p + " OR ra.username ILIKE " + p +
			" OR EXISTS (SELECT 1 FROM ticket_messages m WHERE m.ticket_id = t.id AND m.kind = 'reply' AND m.body ILIKE " + p + "))"
		if strings.HasPrefix(q, "#") {
			var id int64
			if _, err := fmt.Sscanf(q[1:], "%d", &id); err == nil {
				cond = "(t.id = " + arg(id) + " OR " + cond + ")"
			}
		}
		w = append(w, cond)
	}
	return " WHERE " + strings.Join(append([]string{"true"}, w...), " AND "), args
}

// ListTickets returns a page of tickets (newest activity first) and the total.
func (s *Store) ListTickets(ctx context.Context, f TicketFilter) ([]Ticket, int, error) {
	where, args := f.where()
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*)`+ticketFrom+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `SELECT `+ticketCols+ticketFrom+where+
		fmt.Sprintf(` ORDER BY COALESCE(t.last_message_at, t.updated_at) DESC, t.id DESC LIMIT %d OFFSET %d`, limit, max(f.Offset, 0)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Ticket{}
	for rows.Next() {
		t, err := scanTicket(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *t)
	}
	return out, total, rows.Err()
}

func (s *Store) TicketByID(ctx context.Context, id int64) (*Ticket, error) {
	return scanTicket(s.pool.QueryRow(ctx, `SELECT `+ticketCols+ticketFrom+` WHERE t.id = $1`, id))
}

// EscalationsOf lists the escalations opened from a ticket.
func (s *Store) EscalationsOf(ctx context.Context, id int64) ([]Ticket, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+ticketCols+ticketFrom+` WHERE t.source_id = $1 ORDER BY t.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Ticket{}
	for rows.Next() {
		t, err := scanTicket(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// TicketMessages returns the messages (notes only with notes) and their attachments.
func (s *Store) TicketMessages(ctx context.Context, id int64, notes bool) ([]TicketMessage, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, ticket_id, kind, side, author_id, author_name, customer_id, body, via, email_id, masked, created_at
		FROM ticket_messages WHERE ticket_id = $1 AND ($2 OR kind = 'reply') ORDER BY id`, id, notes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TicketMessage{}
	idx := map[int64]int{}
	for rows.Next() {
		var m TicketMessage
		if err := rows.Scan(&m.ID, &m.TicketID, &m.Kind, &m.Side, &m.AuthorID, &m.AuthorName, &m.CustomerID, &m.Body, &m.Via, &m.EmailID, &m.Masked, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.Attachments = []TicketAttachment{}
		idx[m.ID] = len(out)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	arows, err := s.pool.Query(ctx, `SELECT id, message_id, name, mime, size, created_at FROM ticket_attachments WHERE ticket_id = $1 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer arows.Close()
	for arows.Next() {
		var a TicketAttachment
		if err := arows.Scan(&a.ID, &a.MessageID, &a.Name, &a.Mime, &a.Size, &a.CreatedAt); err != nil {
			return nil, err
		}
		if i, ok := idx[a.MessageID]; ok {
			out[i].Attachments = append(out[i].Attachments, a)
		}
	}
	return out, arows.Err()
}

// TicketAttachmentData returns an attachment with its content.
func (s *Store) TicketAttachmentData(ctx context.Context, id int64) (*TicketAttachment, int64, string, []byte, error) {
	var a TicketAttachment
	var ticket int64
	var kind string
	var data []byte
	err := s.pool.QueryRow(ctx, `SELECT a.id, a.message_id, a.name, a.mime, a.size, a.created_at, a.ticket_id, m.kind, a.data
		FROM ticket_attachments a JOIN ticket_messages m ON m.id = a.message_id WHERE a.id = $1`, id).
		Scan(&a.ID, &a.MessageID, &a.Name, &a.Mime, &a.Size, &a.CreatedAt, &ticket, &kind, &data)
	if err != nil {
		return nil, 0, "", nil, mapErr(err)
	}
	return &a, ticket, kind, data, nil
}

// TicketInput is a new ticket.
var ErrTicketLimit = errors.New("too many tickets today")

type TicketInput struct {
	DailyLimit     int
	Kind           string
	Subject        string
	Priority       string
	AccountID      *int64
	HandlerID      *int64
	CustomerID     *int64
	RequesterName  string
	RequesterEmail string
	LineID         *int64
	SourceID       *int64
	ShareSource    bool
	CategoryID     *int
	StreamID       *int64
	Device         string
	Lang           string
	Via            string
	Context        json.RawMessage
	ReplyToken     string
	Status         string
}

// CreateTicket stores a ticket with its first message, files and a created event.
func (s *Store) CreateTicket(ctx context.Context, in TicketInput, m TicketMessage, files []TicketFile) (*Ticket, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if len(in.Context) == 0 {
		in.Context = json.RawMessage(`{}`)
	}
	if in.Status == "" {
		in.Status = "open"
	}
	var id int64
	if in.Kind == "customer" && in.LineID != nil && in.DailyLimit > 0 {
		var n int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id=$1 FOR UPDATE`, *in.LineID).Scan(&n); err != nil {
			return nil, mapErr(err)
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tickets WHERE kind='customer' AND line_id=$1 AND created_at>=now()-interval '24 hours'`, *in.LineID).Scan(&n); err != nil {
			return nil, err
		}
		if n >= in.DailyLimit {
			return nil, ErrTicketLimit
		}
	}
	err = tx.QueryRow(ctx, `INSERT INTO tickets (kind, subject, status, priority, account_id, handler_id, customer_id, requester_name, requester_email,
			line_id, source_id, share_source, category_id, stream_id, device, lang, via, context, reply_token, last_message_at, last_side,
			first_response_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, now(), $20,
			CASE WHEN $20 = 'handler' THEN now() END) RETURNING id`,
		in.Kind, in.Subject, in.Status, in.Priority, in.AccountID, in.HandlerID, in.CustomerID, in.RequesterName, in.RequesterEmail,
		in.LineID, in.SourceID, in.ShareSource, in.CategoryID, in.StreamID, in.Device, in.Lang, in.Via, in.Context, in.ReplyToken, m.Side).Scan(&id)
	if err != nil {
		return nil, mapErr(err)
	}
	if _, err := insertMessage(ctx, tx, id, m, files); err != nil {
		return nil, err
	}
	if err := insertEvent(ctx, tx, id, m.AuthorID, m.AuthorName, "created", map[string]any{"kind": in.Kind, "via": in.Via}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.TicketByID(ctx, id)
}

func insertMessage(ctx context.Context, tx pgx.Tx, ticket int64, m TicketMessage, files []TicketFile) (int64, error) {
	if m.Kind == "" {
		m.Kind = "reply"
	}
	if m.Via == "" {
		m.Via = "web"
	}
	var id int64
	err := tx.QueryRow(ctx, `INSERT INTO ticket_messages (ticket_id, author_id, author_name, staff, body, kind, side, customer_id, via, email_id, masked)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
		ticket, m.AuthorID, m.AuthorName, m.Side == "handler", m.Body, m.Kind, m.Side, m.CustomerID, m.Via, m.EmailID, m.Masked).Scan(&id)
	if err != nil {
		return 0, mapErr(err)
	}
	for _, f := range files {
		if _, err := tx.Exec(ctx, `INSERT INTO ticket_attachments (ticket_id, message_id, name, mime, size, data) VALUES ($1, $2, $3, $4, $5, $6)`,
			ticket, id, f.Name, f.Mime, len(f.Data), f.Data); err != nil {
			return 0, mapErr(err)
		}
	}
	return id, nil
}

func insertEvent(ctx context.Context, tx pgx.Tx, ticket int64, actor *int64, actorName, typ string, data map[string]any) error {
	b, _ := json.Marshal(data)
	if data == nil {
		b = []byte(`{}`)
	}
	_, err := tx.Exec(ctx, `INSERT INTO ticket_events (ticket_id, actor_id, actor_name, type, data) VALUES ($1, $2, $3, $4, $5)`, ticket, actor, actorName, typ, b)
	return mapErr(err)
}

// AddTicketMessage stores a message and moves the ticket to status ("" =
// unchanged). A reply updates the last activity; the first reply of the
// handler side is the first response.
func (s *Store) AddTicketMessage(ctx context.Context, ticket int64, m TicketMessage, files []TicketFile, status string) (*Ticket, int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback(ctx)
	id, err := insertMessage(ctx, tx, ticket, m, files)
	if err != nil {
		return nil, 0, err
	}
	reply := m.Kind == "reply"
	if _, err := tx.Exec(ctx, `UPDATE tickets SET updated_at = now(),
			last_message_at = CASE WHEN $2 THEN now() ELSE last_message_at END,
			last_side = CASE WHEN $2 THEN $3 ELSE last_side END,
			first_response_at = CASE WHEN $2 AND $3 = 'handler' AND first_response_at IS NULL THEN now() ELSE first_response_at END,
			status = CASE WHEN $4 = '' THEN status ELSE $4 END,
			resolved_at = CASE WHEN $4 = 'resolved' THEN now() WHEN $4 IN ('open', 'pending', 'waiting') THEN NULL ELSE resolved_at END,
			closed_at = CASE WHEN $4 = 'closed' THEN now() WHEN $4 IN ('open', 'pending', 'waiting', 'resolved') THEN NULL ELSE closed_at END,
			requester_seen_at = CASE WHEN $3 = 'requester' THEN now() ELSE requester_seen_at END,
			handler_seen_at = CASE WHEN $3 = 'handler' THEN now() ELSE handler_seen_at END
		WHERE id = $1`, ticket, reply, m.Side, status); err != nil {
		return nil, 0, mapErr(err)
	}
	typ := "message"
	if m.Kind == "note" {
		typ = "note"
	}
	if m.Kind != "system" {
		if err := insertEvent(ctx, tx, ticket, m.AuthorID, m.AuthorName, typ, map[string]any{"message_id": id, "side": m.Side, "via": m.Via, "status": status}); err != nil {
			return nil, 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, 0, err
	}
	t, err := s.TicketByID(ctx, ticket)
	return t, id, err
}

// TicketPatch changes properties (nil = unchanged).
type TicketPatch struct {
	Status        *string
	Priority      *string
	CategoryID    *int // 0 = none
	AssigneeID    *int64
	ClearAssignee bool
	Tags          *[]string
}

// UpdateTicket applies a patch and records an event per change.
func (s *Store) UpdateTicket(ctx context.Context, id int64, p TicketPatch, actor *int64, actorName string) (*Ticket, error) {
	cur, err := s.TicketByID(ctx, id)
	if err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	ev := func(typ string, data map[string]any) error {
		return insertEvent(ctx, tx, id, actor, actorName, typ, data)
	}
	if p.Status != nil && *p.Status != cur.Status {
		if _, err := tx.Exec(ctx, `UPDATE tickets SET status = $2, updated_at = now(),
				resolved_at = CASE WHEN $2 = 'resolved' THEN now() WHEN $2 IN ('open', 'pending', 'waiting') THEN NULL ELSE resolved_at END,
				closed_at = CASE WHEN $2 = 'closed' THEN now() WHEN $2 <> 'closed' THEN NULL END WHERE id = $1`, id, *p.Status); err != nil {
			return nil, mapErr(err)
		}
		if err := ev("status", map[string]any{"from": cur.Status, "to": *p.Status}); err != nil {
			return nil, err
		}
	}
	if p.Priority != nil && *p.Priority != cur.Priority {
		if _, err := tx.Exec(ctx, `UPDATE tickets SET priority = $2, updated_at = now() WHERE id = $1`, id, *p.Priority); err != nil {
			return nil, mapErr(err)
		}
		if err := ev("priority", map[string]any{"from": cur.Priority, "to": *p.Priority}); err != nil {
			return nil, err
		}
	}
	if p.CategoryID != nil {
		var cat *int
		if *p.CategoryID > 0 {
			cat = p.CategoryID
		}
		if _, err := tx.Exec(ctx, `UPDATE tickets SET category_id = $2, updated_at = now() WHERE id = $1`, id, cat); err != nil {
			return nil, mapErr(err)
		}
		if err := ev("category", map[string]any{"to": cat}); err != nil {
			return nil, err
		}
	}
	if p.AssigneeID != nil || p.ClearAssignee {
		if _, err := tx.Exec(ctx, `UPDATE tickets SET assignee_id = $2, updated_at = now() WHERE id = $1`, id, p.AssigneeID); err != nil {
			return nil, mapErr(err)
		}
		if err := ev("assignee", map[string]any{"to": p.AssigneeID}); err != nil {
			return nil, err
		}
	}
	if p.Tags != nil {
		if _, err := tx.Exec(ctx, `UPDATE tickets SET tags = $2, updated_at = now() WHERE id = $1`, id, *p.Tags); err != nil {
			return nil, mapErr(err)
		}
		if err := ev("tags", map[string]any{"to": *p.Tags}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.TicketByID(ctx, id)
}

// AddTicketEvent records something that happened (e-mail sent, an action on the line …).
func (s *Store) AddTicketEvent(ctx context.Context, ticket int64, actor *int64, actorName, typ string, data map[string]any) error {
	b, _ := json.Marshal(data)
	if data == nil {
		b = []byte(`{}`)
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO ticket_events (ticket_id, actor_id, actor_name, type, data) VALUES ($1, $2, $3, $4, $5)`, ticket, actor, actorName, typ, b)
	return mapErr(err)
}

func (s *Store) TicketEvents(ctx context.Context, ticket int64) ([]TicketEvent, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, at, actor_id, actor_name, type, data FROM ticket_events WHERE ticket_id = $1 ORDER BY id`, ticket)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TicketEvent{}
	for rows.Next() {
		var e TicketEvent
		if err := rows.Scan(&e.ID, &e.At, &e.ActorID, &e.ActorName, &e.Type, &e.Data); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SeenTicket marks the ticket read by one side.
func (s *Store) SeenTicket(ctx context.Context, id int64, side string) error {
	col := "requester_seen_at"
	if side == "handler" {
		col = "handler_seen_at"
	}
	_, err := s.pool.Exec(ctx, `UPDATE tickets SET `+col+` = now() WHERE id = $1`, id)
	return mapErr(err)
}

// TicketEmailSeen reports whether an e-mail was imported already.
func (s *Store) TicketEmailSeen(ctx context.Context, emailID string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ticket_messages WHERE email_id = $1)`, emailID).Scan(&ok)
	return ok, err
}

// SetTicketMessageEmail stores the Message-ID of the e-mail sent for a message (threading).
func (s *Store) SetTicketMessageEmail(ctx context.Context, messageID int64, emailID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE ticket_messages SET email_id = $2 WHERE id = $1 AND email_id = ''`, messageID, emailID)
	return mapErr(err)
}

// LastTicketEmail is the Message-ID of the newest mail of a ticket ("" = none).
func (s *Store) LastTicketEmail(ctx context.Context, ticket int64) string {
	var id string
	_ = s.pool.QueryRow(ctx, `SELECT email_id FROM ticket_messages WHERE ticket_id = $1 AND email_id <> '' ORDER BY id DESC LIMIT 1`, ticket).Scan(&id)
	return id
}

// AutoCloseTickets closes tickets resolved before the time; returns their ids.
func (s *Store) AutoCloseTickets(ctx context.Context, before time.Time) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `UPDATE tickets SET status = 'closed', closed_at = now(), updated_at = now()
		WHERE status = 'resolved' AND resolved_at < $1 RETURNING id`, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// TicketBadge counts what needs the attention of a handler scope: open
// tickets (waiting for an answer) and unread ones.
func (s *Store) TicketBadge(ctx context.Context, f TicketFilter) (open, unread int, err error) {
	f.Status = nil
	where, args := f.where()
	err = s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE t.status = 'open'),
			count(*) FILTER (WHERE t.status NOT IN ('closed') AND t.last_side = 'requester' AND (t.handler_seen_at IS NULL OR t.handler_seen_at < t.last_message_at))`+
		ticketFrom+where, args...).Scan(&open, &unread)
	return open, unread, err
}

// ---- statistics -------------------------------------------------------------------------

type TicketStats struct {
	Created       int              `json:"created"`
	Resolved      int              `json:"resolved"`
	Backlog       int              `json:"backlog"` // not resolved or closed now
	OpenNow       int              `json:"open_now"`
	PendingNow    int              `json:"pending_now"`
	WaitingNow    int              `json:"waiting_now"`
	FirstResponse *float64         `json:"first_response_median_minutes"`
	Resolution    *float64         `json:"resolution_median_hours"`
	Escalated     int              `json:"escalated"` // of the created ones, escalated further
	ViaEmail      int              `json:"via_email"`
	PerDay        []TicketDayCount `json:"per_day"`
	ByCategory    []TicketCount    `json:"by_category"`
	ByPriority    []TicketCount    `json:"by_priority"`
	TopChannels   []TicketCount    `json:"top_channels"`
	ByHandler     []TicketHandler  `json:"by_handler"`
}

type TicketDayCount struct {
	Day      string `json:"day"`
	Created  int    `json:"created"`
	Resolved int    `json:"resolved"`
}

type TicketCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type TicketHandler struct {
	ID            *int64   `json:"id"` // nil = the team
	Name          string   `json:"name"`
	Created       int      `json:"created"`
	Open          int      `json:"open"`
	FirstResponse *float64 `json:"first_response_median_minutes"`
	Escalated     int      `json:"escalated"`
}

// TicketStatsFor counts the tickets of a scope in a period.
func (s *Store) TicketStatsFor(ctx context.Context, f TicketFilter, from, to time.Time, tz string) (*TicketStats, error) {
	f.Status, f.Query = nil, ""
	where, args := f.where()
	n := len(args)
	args = append(args, from, to, tz)
	ft := args[:n+2] // the queries without the time zone
	pf, pt, ptz := fmt.Sprintf("$%d::timestamptz", n+1), fmt.Sprintf("$%d::timestamptz", n+2), fmt.Sprintf("$%d::text", n+3)
	inPeriod := " AND t.created_at >= " + pf + " AND t.created_at < " + pt
	st := &TicketStats{PerDay: []TicketDayCount{}, ByCategory: []TicketCount{}, ByPriority: []TicketCount{}, TopChannels: []TicketCount{}, ByHandler: []TicketHandler{}}
	err := s.pool.QueryRow(ctx, `SELECT
			count(*) FILTER (WHERE t.created_at >= `+pf+` AND t.created_at < `+pt+`),
			count(*) FILTER (WHERE t.resolved_at >= `+pf+` AND t.resolved_at < `+pt+` OR t.closed_at >= `+pf+` AND t.closed_at < `+pt+` AND t.resolved_at IS NULL),
			count(*) FILTER (WHERE t.status NOT IN ('resolved', 'closed')),
			count(*) FILTER (WHERE t.status = 'open'),
			count(*) FILTER (WHERE t.status = 'pending'),
			count(*) FILTER (WHERE t.status = 'waiting'),
			percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM t.first_response_at - t.created_at) / 60)
				FILTER (WHERE t.first_response_at IS NOT NULL AND t.created_at >= `+pf+` AND t.created_at < `+pt+`),
			percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM COALESCE(t.resolved_at, t.closed_at) - t.created_at) / 3600)
				FILTER (WHERE COALESCE(t.resolved_at, t.closed_at) IS NOT NULL AND t.created_at >= `+pf+` AND t.created_at < `+pt+`),
			count(*) FILTER (WHERE t.created_at >= `+pf+` AND t.created_at < `+pt+` AND EXISTS (SELECT 1 FROM tickets e WHERE e.source_id = t.id)),
			count(*) FILTER (WHERE t.created_at >= `+pf+` AND t.created_at < `+pt+` AND t.via = 'email')`+
		ticketFrom+where, ft...).Scan(&st.Created, &st.Resolved, &st.Backlog, &st.OpenNow, &st.PendingNow, &st.WaitingNow,
		&st.FirstResponse, &st.Resolution, &st.Escalated, &st.ViaEmail)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `WITH d AS (
			SELECT generate_series(date_trunc('day', `+pf+` AT TIME ZONE `+ptz+`), date_trunc('day', (`+pt+` - interval '1 second') AT TIME ZONE `+ptz+`), interval '1 day') AS day
		), c AS (SELECT date_trunc('day', t.created_at AT TIME ZONE `+ptz+`) AS day, count(*) AS n`+ticketFrom+where+inPeriod+` GROUP BY 1),
		r AS (SELECT date_trunc('day', COALESCE(t.resolved_at, t.closed_at) AT TIME ZONE `+ptz+`) AS day, count(*) AS n`+ticketFrom+where+
		` AND COALESCE(t.resolved_at, t.closed_at) >= `+pf+` AND COALESCE(t.resolved_at, t.closed_at) < `+pt+` GROUP BY 1)
		SELECT to_char(d.day, 'YYYY-MM-DD'), COALESCE(c.n, 0)::int, COALESCE(r.n, 0)::int FROM d LEFT JOIN c ON c.day = d.day LEFT JOIN r ON r.day = d.day ORDER BY d.day`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var d TicketDayCount
		if err := rows.Scan(&d.Day, &d.Created, &d.Resolved); err != nil {
			rows.Close()
			return nil, err
		}
		st.PerDay = append(st.PerDay, d)
	}
	rows.Close()
	group := func(expr, extra string, out *[]TicketCount) error {
		rows, err := s.pool.Query(ctx, `SELECT `+expr+`, count(*)::int`+ticketFrom+where+inPeriod+extra+` GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 10`, ft...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c TicketCount
			if err := rows.Scan(&c.Name, &c.Count); err != nil {
				return err
			}
			*out = append(*out, c)
		}
		return rows.Err()
	}
	if err := group(`COALESCE(c.name, '')`, ``, &st.ByCategory); err != nil {
		return nil, err
	}
	if err := group(`t.priority`, ``, &st.ByPriority); err != nil {
		return nil, err
	}
	if err := group(`st.name`, ` AND t.stream_id IS NOT NULL`, &st.TopChannels); err != nil {
		return nil, err
	}
	hrows, err := s.pool.Query(ctx, `SELECT t.handler_id, COALESCE(ha.username, ''), count(*) FILTER (WHERE true`+inPeriod+`)::int,
			count(*) FILTER (WHERE t.status NOT IN ('resolved', 'closed'))::int,
			percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM t.first_response_at - t.created_at) / 60) FILTER (WHERE t.first_response_at IS NOT NULL`+inPeriod+`),
			count(*) FILTER (WHERE EXISTS (SELECT 1 FROM tickets e WHERE e.source_id = t.id)`+inPeriod+`)::int`+
		ticketFrom+where+` GROUP BY 1, 2 ORDER BY 3 DESC LIMIT 50`, ft...)
	if err != nil {
		return nil, err
	}
	defer hrows.Close()
	for hrows.Next() {
		var h TicketHandler
		if err := hrows.Scan(&h.ID, &h.Name, &h.Created, &h.Open, &h.FirstResponse, &h.Escalated); err != nil {
			return nil, err
		}
		st.ByHandler = append(st.ByHandler, h)
	}
	return st, hrows.Err()
}

// ---- categories and saved replies ----------------------------------------------------------

func (s *Store) TicketCategories(ctx context.Context, all bool) ([]TicketCategory, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, translations, description, audience, default_priority, needs_line, needs_channel, needs_device, enabled, sort
		FROM ticket_categories WHERE $1 OR enabled ORDER BY sort, id`, all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TicketCategory{}
	for rows.Next() {
		var c TicketCategory
		if err := rows.Scan(&c.ID, &c.Name, &c.Translations, &c.Description, &c.Audience, &c.DefaultPriority, &c.NeedsLine, &c.NeedsChannel, &c.NeedsDevice, &c.Enabled, &c.Sort); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) TicketCategory(ctx context.Context, id int) (*TicketCategory, error) {
	var c TicketCategory
	err := s.pool.QueryRow(ctx, `SELECT id, name, translations, description, audience, default_priority, needs_line, needs_channel, needs_device, enabled, sort
		FROM ticket_categories WHERE id = $1`, id).
		Scan(&c.ID, &c.Name, &c.Translations, &c.Description, &c.Audience, &c.DefaultPriority, &c.NeedsLine, &c.NeedsChannel, &c.NeedsDevice, &c.Enabled, &c.Sort)
	if err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

// SaveTicketCategory creates (id 0) or changes a category.
func (s *Store) SaveTicketCategory(ctx context.Context, c TicketCategory) (*TicketCategory, error) {
	if len(c.Translations) == 0 {
		c.Translations = json.RawMessage(`{}`)
	}
	var id int
	var err error
	if c.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO ticket_categories (name, translations, description, audience, default_priority, needs_line, needs_channel, needs_device, enabled, sort)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
			c.Name, c.Translations, c.Description, c.Audience, c.DefaultPriority, c.NeedsLine, c.NeedsChannel, c.NeedsDevice, c.Enabled, c.Sort).Scan(&id)
	} else {
		err = s.pool.QueryRow(ctx, `UPDATE ticket_categories SET name = $2, translations = $3, description = $4, audience = $5, default_priority = $6,
			needs_line = $7, needs_channel = $8, needs_device = $9, enabled = $10, sort = $11 WHERE id = $1 RETURNING id`,
			c.ID, c.Name, c.Translations, c.Description, c.Audience, c.DefaultPriority, c.NeedsLine, c.NeedsChannel, c.NeedsDevice, c.Enabled, c.Sort).Scan(&id)
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return s.TicketCategory(ctx, id)
}

func (s *Store) DeleteTicketCategory(ctx context.Context, id int) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM ticket_categories WHERE id = $1`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// TicketReplies returns the team's saved replies and the account's own (account nil = team only).
func (s *Store) TicketReplies(ctx context.Context, account *int64) ([]TicketReply, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, account_id, title, body, category_id, updated_at FROM ticket_replies
		WHERE account_id IS NULL OR account_id = $1 ORDER BY account_id NULLS FIRST, title`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TicketReply{}
	for rows.Next() {
		var r TicketReply
		if err := rows.Scan(&r.ID, &r.AccountID, &r.Title, &r.Body, &r.CategoryID, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) TicketReplyByID(ctx context.Context, id int) (*TicketReply, error) {
	var r TicketReply
	err := s.pool.QueryRow(ctx, `SELECT id, account_id, title, body, category_id, updated_at FROM ticket_replies WHERE id = $1`, id).
		Scan(&r.ID, &r.AccountID, &r.Title, &r.Body, &r.CategoryID, &r.UpdatedAt)
	if err != nil {
		return nil, mapErr(err)
	}
	return &r, nil
}

func (s *Store) SaveTicketReply(ctx context.Context, r TicketReply) (*TicketReply, error) {
	var id int
	var err error
	if r.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO ticket_replies (account_id, title, body, category_id) VALUES ($1, $2, $3, $4) RETURNING id`,
			r.AccountID, r.Title, r.Body, r.CategoryID).Scan(&id)
	} else {
		err = s.pool.QueryRow(ctx, `UPDATE ticket_replies SET title = $2, body = $3, category_id = $4, updated_at = now() WHERE id = $1 RETURNING id`,
			r.ID, r.Title, r.Body, r.CategoryID).Scan(&id)
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return s.TicketReplyByID(ctx, id)
}

func (s *Store) DeleteTicketReply(ctx context.Context, id int) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM ticket_replies WHERE id = $1`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ErrTicketTooOld: a closed ticket is too old to reopen by replying.
var ErrTicketTooOld = errors.New("ticket closed too long ago")

// ChannelState is how a channel is doing (for tickets).
type ChannelState struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Enabled   bool       `json:"enabled"`
	Status    string     `json:"status"` // ok | backup | failing | dead ("" = never checked)
	LastError string     `json:"last_error"`
	OkAt      *time.Time `json:"ok_at"`
	FailAt    *time.Time `json:"fail_at"`
}

func (s *Store) TicketChannelState(ctx context.Context, id int64) (*ChannelState, error) {
	var h ChannelState
	err := s.pool.QueryRow(ctx, `SELECT s.id, s.name, s.enabled, COALESCE(h.status, ''), COALESCE(h.last_error, ''), h.ok_at, h.fail_at
		FROM streams s LEFT JOIN stream_health h ON h.stream_id = s.id WHERE s.id = $1`, id).
		Scan(&h.ID, &h.Name, &h.Enabled, &h.Status, &h.LastError, &h.OkAt, &h.FailAt)
	if err != nil {
		return nil, mapErr(err)
	}
	return &h, nil
}

// CustomerTicketsSince counts the customer tickets about a line since a time (limit per day).
func (s *Store) CustomerTicketsSince(ctx context.Context, lineID int64, since time.Time) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM tickets WHERE kind = 'customer' AND line_id = $1 AND created_at >= $2`, lineID, since).Scan(&n)
	return n, err
}

// ChannelChoice is a live channel a customer can name in a ticket.
type ChannelChoice struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// TicketChannel is a live channel a panel user can name in a ticket (with logo and category for the picker).
type TicketChannel struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Logo     string `json:"logo"`
	Category string `json:"category"`
}

// TicketChannels finds enabled live channels by name for the panel's ticket
// form, names starting with q first. With a line: the channels that line can
// watch. Without: owners nil (the team) = every channel; otherwise the
// channels at least one line of these accounts can watch (bouquet rules; adult
// channels only when one of the lines does not hide them).
func (s *Store) TicketChannels(ctx context.Context, lineID *int64, owners []int64, q string, limit int) ([]TicketChannel, error) {
	const head = `SELECT s.id, s.name, s.logo_url, COALESCE(c.name, '') FROM streams s LEFT JOIN categories c ON c.id = s.category_id
		WHERE s.stream_type = 'live' AND s.enabled AND ($2 = '' OR s.name ILIKE '%' || $2 || '%') AND `
	const tail = ` ORDER BY s.name ILIKE $2 || '%' DESC, s.name LIMIT $3`
	var sql string
	var scope any
	switch {
	case lineID != nil:
		sql, scope = head+visibleTo+tail, *lineID
	case owners == nil:
		sql, scope = head+`$1::bigint IS NULL`+tail, nil
	default:
		sql, scope = head+`(
			EXISTS (SELECT 1 FROM users u WHERE u.owner_id = ANY($1::bigint[])
			        AND NOT EXISTS (SELECT 1 FROM user_bouquets ub WHERE ub.user_id = u.id))
			OR EXISTS (SELECT 1 FROM users u JOIN user_bouquets ub ON ub.user_id = u.id
			           JOIN bouquet_streams bs ON bs.bouquet_id = ub.bouquet_id
			           WHERE u.owner_id = ANY($1::bigint[]) AND bs.stream_id = s.id)
			OR EXISTS (SELECT 1 FROM users u JOIN user_bouquets ub ON ub.user_id = u.id
			           JOIN bouquet_categories bc ON bc.bouquet_id = ub.bouquet_id
			           JOIN stream_categories sc ON sc.category_id = bc.category_id
			           WHERE u.owner_id = ANY($1::bigint[]) AND sc.stream_id = s.id))
		AND (EXISTS (SELECT 1 FROM users u WHERE u.owner_id = ANY($1::bigint[]) AND u.adult_mode <> 'hide')
		     OR NOT EXISTS (SELECT 1 FROM stream_categories sx JOIN categories cx ON cx.id = sx.category_id
		                    WHERE sx.stream_id = s.id AND cx.is_adult))`+tail, owners
	}
	rows, err := s.pool.Query(ctx, sql, scope, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TicketChannel{}
	for rows.Next() {
		var c TicketChannel
		if err := rows.Scan(&c.ID, &c.Name, &c.Logo, &c.Category); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// LineMayWatch: channel is a live channel the line can watch.
func (s *Store) LineMayWatch(ctx context.Context, lineID, channel int64) (ok bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM streams s WHERE s.id = $2 AND s.stream_type = 'live' AND`+visibleTo+`)`, lineID, channel).Scan(&ok)
	return ok, err
}

// LineChannels lists the live channels a line can watch (by name).
func (s *Store) LineChannels(ctx context.Context, lineID int64, q string, limit int) ([]ChannelChoice, error) {
	rows, err := s.pool.Query(ctx, `SELECT s.id, s.name FROM streams s
		WHERE s.stream_type = 'live' AND ($2 = '' OR s.name ILIKE '%' || $2 || '%') AND`+visibleTo+`
		ORDER BY s.name LIMIT $3`, lineID, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChannelChoice{}
	for rows.Next() {
		var c ChannelChoice
		if err := rows.Scan(&c.ID, &c.Name); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
