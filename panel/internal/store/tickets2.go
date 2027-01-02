package store

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// Support tickets, phase 2 (migration 0069): SLA, rules, incidents, knowledge base, ratings.

// ---- SLA ------------------------------------------------------------------------------

type SLAPolicy struct {
	ID                   int    `json:"id"`
	Name                 string `json:"name"`
	Kind                 string `json:"kind"`     // "" = both
	Priority             string `json:"priority"` // "" = any
	CategoryID           *int   `json:"category_id"`
	FirstResponseMinutes int    `json:"first_response_minutes"`
	ResolutionMinutes    int    `json:"resolution_minutes"`
	BusinessHours        bool   `json:"business_hours"`
	Enabled              bool   `json:"enabled"`
	Sort                 int    `json:"sort"`
}

func (s *Store) SLAPolicies(ctx context.Context) ([]SLAPolicy, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, COALESCE(kind, ''), COALESCE(priority, ''), category_id, first_response_minutes, resolution_minutes,
		business_hours, enabled, sort FROM ticket_sla ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SLAPolicy{}
	for rows.Next() {
		var p SLAPolicy
		if err := rows.Scan(&p.ID, &p.Name, &p.Kind, &p.Priority, &p.CategoryID, &p.FirstResponseMinutes, &p.ResolutionMinutes, &p.BusinessHours, &p.Enabled, &p.Sort); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func nullStr(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func (s *Store) SaveSLAPolicy(ctx context.Context, p SLAPolicy) (int, error) {
	var id int
	var err error
	if p.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO ticket_sla (name, kind, priority, category_id, first_response_minutes, resolution_minutes, business_hours, enabled, sort)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
			p.Name, nullStr(p.Kind), nullStr(p.Priority), p.CategoryID, p.FirstResponseMinutes, p.ResolutionMinutes, p.BusinessHours, p.Enabled, p.Sort).Scan(&id)
	} else {
		err = s.pool.QueryRow(ctx, `UPDATE ticket_sla SET name = $2, kind = $3, priority = $4, category_id = $5, first_response_minutes = $6,
			resolution_minutes = $7, business_hours = $8, enabled = $9, sort = $10 WHERE id = $1 RETURNING id`,
			p.ID, p.Name, nullStr(p.Kind), nullStr(p.Priority), p.CategoryID, p.FirstResponseMinutes, p.ResolutionMinutes, p.BusinessHours, p.Enabled, p.Sort).Scan(&id)
	}
	return id, mapErr(err)
}

func (s *Store) DeleteSLAPolicy(ctx context.Context, id int) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM ticket_sla WHERE id = $1`, id)
	return mapErr(err)
}

// SetTicketSLA stores the policy and due times of a ticket. What has happened
// stays: the first response with its due time, a wait for the requester that
// is still going on, and a time that was missed and is missed by the new due
// time too.
func (s *Store) SetTicketSLA(ctx context.Context, id int64, sla *int, firstDue, resDue *time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE tickets SET sla_id = $2, resolution_due = $4,
		first_response_due = CASE WHEN first_response_at IS NULL THEN $3::timestamptz ELSE first_response_due END,
		sla_paused_at = CASE WHEN $4::timestamptz IS NULL THEN NULL ELSE sla_paused_at END,
		sla_first_breached = sla_first_breached AND (first_response_at IS NOT NULL OR COALESCE($3::timestamptz < now(), false)),
		sla_res_breached = CASE WHEN COALESCE(resolved_at, closed_at) IS NOT NULL THEN COALESCE(COALESCE(resolved_at, closed_at) > $4::timestamptz, false)
			ELSE sla_res_breached AND COALESCE($4::timestamptz < now(), false) END
		WHERE id = $1`, id, sla, firstDue, resDue)
	return mapErr(err)
}

// PauseSLA stops the resolution clock (waiting for the requester).
func (s *Store) PauseSLA(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE tickets SET sla_paused_at = now() WHERE id = $1 AND sla_paused_at IS NULL AND resolution_due IS NOT NULL`, id)
	return mapErr(err)
}

// ResumeSLA starts it again: the due time moves by the pause.
func (s *Store) ResumeSLA(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE tickets SET resolution_due = resolution_due + (now() - sla_paused_at), sla_paused_at = NULL
		WHERE id = $1 AND sla_paused_at IS NOT NULL`, id)
	return mapErr(err)
}

// SLABreaches marks and returns the tickets whose first response or resolution is overdue now.
func (s *Store) SLABreaches(ctx context.Context) (first, resolution []int64, err error) {
	q := func(sql string) ([]int64, error) {
		rows, err := s.pool.Query(ctx, sql)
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
	if first, err = q(`UPDATE tickets SET sla_first_breached = true WHERE first_response_at IS NULL AND NOT sla_first_breached
		AND first_response_due < now() AND status NOT IN ('resolved', 'closed') RETURNING id`); err != nil {
		return nil, nil, err
	}
	resolution, err = q(`UPDATE tickets SET sla_res_breached = true WHERE NOT sla_res_breached AND sla_paused_at IS NULL
		AND resolution_due < now() AND status NOT IN ('resolved', 'closed') RETURNING id`)
	return first, resolution, err
}

// ---- rules ----------------------------------------------------------------------------

type RuleConditions struct {
	Kind       string `json:"kind,omitempty"`
	CategoryID *int   `json:"category_id,omitempty"`
	Priority   string `json:"priority,omitempty"`
	Via        string `json:"via,omitempty"`
	Contains   string `json:"contains,omitempty"`
}

type RuleAction struct {
	Type  string `json:"type"` // set_priority | set_category | add_tag | assign | set_status | reply | note | notify
	Value string `json:"value"`
}

type TicketRule struct {
	ID           int            `json:"id"`
	AccountID    *int64         `json:"account_id"`
	Name         string         `json:"name"`
	Enabled      bool           `json:"enabled"`
	Trigger      string         `json:"trigger"`
	AfterMinutes int            `json:"after_minutes"`
	Conditions   RuleConditions `json:"conditions"`
	Actions      []RuleAction   `json:"actions"`
	Sort         int            `json:"sort"`
	Runs         int            `json:"runs"`
}

const ruleCols = `id, account_id, name, enabled, trigger, after_minutes, conditions, actions, sort, runs`

func scanRule(row interface{ Scan(...any) error }) (*TicketRule, error) {
	var r TicketRule
	var cond, acts []byte
	if err := row.Scan(&r.ID, &r.AccountID, &r.Name, &r.Enabled, &r.Trigger, &r.AfterMinutes, &cond, &acts, &r.Sort, &r.Runs); err != nil {
		return nil, mapErr(err)
	}
	_ = json.Unmarshal(cond, &r.Conditions)
	_ = json.Unmarshal(acts, &r.Actions)
	if r.Actions == nil {
		r.Actions = []RuleAction{}
	}
	return &r, nil
}

// TicketRules lists the rules of an owner (nil = the team's).
func (s *Store) TicketRules(ctx context.Context, owner *int64, trigger string, enabledOnly bool) ([]TicketRule, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+ruleCols+` FROM ticket_rules
		WHERE account_id IS NOT DISTINCT FROM $1 AND ($2 = '' OR trigger = $2) AND (NOT $3 OR enabled) ORDER BY sort, id`, owner, trigger, enabledOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TicketRule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// TimeRules lists every enabled rule with a time trigger.
func (s *Store) TimeRules(ctx context.Context) ([]TicketRule, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+ruleCols+` FROM ticket_rules WHERE enabled AND trigger IN ('unanswered', 'pending') ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TicketRule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *Store) TicketRuleByID(ctx context.Context, id int) (*TicketRule, error) {
	return scanRule(s.pool.QueryRow(ctx, `SELECT `+ruleCols+` FROM ticket_rules WHERE id = $1`, id))
}

func (s *Store) SaveTicketRule(ctx context.Context, r TicketRule) (*TicketRule, error) {
	cond, _ := json.Marshal(r.Conditions)
	acts, _ := json.Marshal(r.Actions)
	var id int
	var err error
	if r.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO ticket_rules (account_id, name, enabled, trigger, after_minutes, conditions, actions, sort)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`, r.AccountID, r.Name, r.Enabled, r.Trigger, r.AfterMinutes, cond, acts, r.Sort).Scan(&id)
	} else {
		err = s.pool.QueryRow(ctx, `UPDATE ticket_rules SET name = $2, enabled = $3, trigger = $4, after_minutes = $5, conditions = $6, actions = $7, sort = $8
			WHERE id = $1 RETURNING id`, r.ID, r.Name, r.Enabled, r.Trigger, r.AfterMinutes, cond, acts, r.Sort).Scan(&id)
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return s.TicketRuleByID(ctx, id)
}

func (s *Store) DeleteTicketRule(ctx context.Context, id int) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM ticket_rules WHERE id = $1`, id)
	return mapErr(err)
}

// RuleRunOnce records that a rule ran on a ticket for a marker; false when it already did.
func (s *Store) RuleRunOnce(ctx context.Context, rule int, ticket int64, marker time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `INSERT INTO ticket_rule_runs (rule_id, ticket_id, marker) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, rule, ticket, marker)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 1 {
		_, _ = s.pool.Exec(ctx, `UPDATE ticket_rules SET runs = runs + 1 WHERE id = $1`, rule)
		return true, nil
	}
	return false, nil
}

// TimeRuleTickets lists the tickets a time rule applies to now: open and
// unanswered (the requester wrote last) or waiting for the requester, longer than the rule says.
func (s *Store) TimeRuleTickets(ctx context.Context, r TicketRule) ([]Ticket, error) {
	cond := "t.status = 'open' AND t.last_side = 'requester'"
	if r.Trigger == "pending" {
		cond = "t.status = 'pending'"
	}
	rows, err := s.pool.Query(ctx, `SELECT `+ticketCols+ticketFrom+` WHERE `+cond+`
		AND t.handler_id IS NOT DISTINCT FROM $1 AND COALESCE(t.last_message_at, t.updated_at) < now() - make_interval(mins => $2::int)
		AND NOT EXISTS (SELECT 1 FROM ticket_rule_runs rr WHERE rr.rule_id = $3 AND rr.ticket_id = t.id AND rr.marker = COALESCE(t.last_message_at, t.updated_at))
		ORDER BY t.id LIMIT 200`, r.AccountID, r.AfterMinutes, r.ID)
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

// ---- incidents ------------------------------------------------------------------------

type Incident struct {
	ID           int64           `json:"id"`
	Title        string          `json:"title"`
	Message      string          `json:"message"`
	Resolution   string          `json:"resolution"`
	Translations json.RawMessage `json:"translations"`
	StreamIDs    []int64         `json:"stream_ids"`
	Streams      []ChannelChoice `json:"streams"`
	Status       string          `json:"status"`
	AutoResolve  bool            `json:"auto_resolve"`
	Notify       bool            `json:"notify"`
	CreatedBy    string          `json:"created_by"`
	CreatedAt    time.Time       `json:"created_at"`
	ResolvedAt   *time.Time      `json:"resolved_at"`
	Tickets      int             `json:"tickets"`
	OpenTickets  int             `json:"open_tickets"`
	Severity     string          `json:"severity"` // minor (light green) | warning (yellow) | critical (red)
	Source       string          `json:"source"`   // '' = created by the team, auto:… = opened by the panel
}

const incidentCols = `i.id, i.title, i.message, i.resolution, i.translations, i.stream_ids, i.status, i.auto_resolve, i.notify, i.created_by, i.created_at, i.resolved_at,
	(SELECT count(*) FROM tickets t WHERE t.incident_id = i.id)::int,
	(SELECT count(*) FROM tickets t WHERE t.incident_id = i.id AND t.status NOT IN ('resolved', 'closed'))::int, i.severity, i.source`

func (s *Store) scanIncidents(ctx context.Context, rows pgx.Rows) ([]Incident, error) {
	defer rows.Close()
	out := []Incident{}
	for rows.Next() {
		var i Incident
		if err := rows.Scan(&i.ID, &i.Title, &i.Message, &i.Resolution, &i.Translations, &i.StreamIDs, &i.Status, &i.AutoResolve, &i.Notify,
			&i.CreatedBy, &i.CreatedAt, &i.ResolvedAt, &i.Tickets, &i.OpenTickets, &i.Severity, &i.Source); err != nil {
			return nil, err
		}
		if i.StreamIDs == nil {
			i.StreamIDs = []int64{}
		}
		out = append(out, i)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for k := range out {
		out[k].Streams = []ChannelChoice{}
		if len(out[k].StreamIDs) == 0 {
			continue
		}
		srows, err := s.pool.Query(ctx, `SELECT id, name FROM streams WHERE id = ANY($1) ORDER BY name`, out[k].StreamIDs)
		if err != nil {
			return nil, err
		}
		for srows.Next() {
			var c ChannelChoice
			if err := srows.Scan(&c.ID, &c.Name); err == nil {
				out[k].Streams = append(out[k].Streams, c)
			}
		}
		srows.Close()
	}
	return out, nil
}

// Incidents lists the incidents (open first, then the latest resolved).
func (s *Store) Incidents(ctx context.Context, openOnly bool) ([]Incident, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+incidentCols+` FROM ticket_incidents i WHERE (NOT $1 OR i.status = 'open')
		ORDER BY i.status = 'open' DESC, i.created_at DESC LIMIT 100`, openOnly)
	if err != nil {
		return nil, err
	}
	return s.scanIncidents(ctx, rows)
}

func (s *Store) IncidentByID(ctx context.Context, id int64) (*Incident, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+incidentCols+` FROM ticket_incidents i WHERE i.id = $1`, id)
	if err != nil {
		return nil, err
	}
	list, err := s.scanIncidents(ctx, rows)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

func (s *Store) SaveIncident(ctx context.Context, i Incident) (int64, error) {
	if len(i.Translations) == 0 {
		i.Translations = json.RawMessage(`{}`)
	}
	if i.StreamIDs == nil {
		i.StreamIDs = []int64{}
	}
	if i.Severity != "critical" && i.Severity != "minor" {
		i.Severity = "warning"
	}
	var id int64
	var err error
	if i.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO ticket_incidents (title, message, resolution, translations, stream_ids, auto_resolve, notify, created_by, severity, source)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`, i.Title, i.Message, i.Resolution, i.Translations, i.StreamIDs, i.AutoResolve, i.Notify, i.CreatedBy,
			i.Severity, i.Source).Scan(&id)
	} else {
		err = s.pool.QueryRow(ctx, `UPDATE ticket_incidents SET title = $2, message = $3, resolution = $4, translations = $5, stream_ids = $6, auto_resolve = $7,
			notify = $8, severity = $9 WHERE id = $1 RETURNING id`, i.ID, i.Title, i.Message, i.Resolution, i.Translations, i.StreamIDs, i.AutoResolve, i.Notify,
			i.Severity).Scan(&id)
	}
	return id, mapErr(err)
}

// OpenIncidentBySource is the open incident the panel opened for a source (nil: none).
func (s *Store) OpenIncidentBySource(ctx context.Context, source string) (*Incident, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+incidentCols+` FROM ticket_incidents i WHERE i.status = 'open' AND i.source = $1`, source)
	if err != nil {
		return nil, err
	}
	list, err := s.scanIncidents(ctx, rows)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// IncidentHistory lists the incidents that were open at some time since t
// (status page: downtimes of the last days), oldest first.
func (s *Store) IncidentHistory(ctx context.Context, since time.Time) ([]Incident, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+incidentCols+` FROM ticket_incidents i
		WHERE i.resolved_at IS NULL OR i.resolved_at >= $1 ORDER BY i.created_at`, since)
	if err != nil {
		return nil, err
	}
	return s.scanIncidents(ctx, rows)
}

// ResolveIncident closes an incident; false when it was not open.
func (s *Store) ResolveIncident(ctx context.Context, id int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE ticket_incidents SET status = 'resolved', resolved_at = now() WHERE id = $1 AND status = 'open'`, id)
	if err != nil {
		return false, mapErr(err)
	}
	return tag.RowsAffected() == 1, nil
}

// IncidentForStream is the open incident covering a channel (or everyone).
func (s *Store) IncidentForStream(ctx context.Context, streamID *int64) (*Incident, error) {
	var sid int64
	if streamID != nil {
		sid = *streamID
	}
	rows, err := s.pool.Query(ctx, `SELECT `+incidentCols+` FROM ticket_incidents i WHERE i.status = 'open'
		AND (cardinality(i.stream_ids) = 0 OR $1 = ANY(i.stream_ids)) ORDER BY cardinality(i.stream_ids) = 0, i.id DESC LIMIT 1`, sid)
	if err != nil {
		return nil, err
	}
	list, err := s.scanIncidents(ctx, rows)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// IncidentsForLines lists the open incidents that touch channels these lines can watch (or everyone).
func (s *Store) IncidentsForLines(ctx context.Context, lineIDs []int64) ([]Incident, error) {
	all, err := s.Incidents(ctx, true)
	if err != nil || len(all) == 0 {
		return all, err
	}
	out := []Incident{}
	for _, i := range all {
		if len(i.StreamIDs) == 0 {
			out = append(out, i)
			continue
		}
		for _, l := range lineIDs {
			var ok bool
			if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM streams s WHERE s.id = ANY($2) AND`+visibleTo+`)`, l, i.StreamIDs).Scan(&ok); err == nil && ok {
				out = append(out, i)
				break
			}
		}
	}
	return out, nil
}

func (s *Store) LinkTicketIncident(ctx context.Context, ticket, incident int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE tickets SET incident_id = $2 WHERE id = $1`, ticket, incident)
	return mapErr(err)
}

// IncidentOpenTickets lists the linked tickets that are not resolved yet.
func (s *Store) IncidentOpenTickets(ctx context.Context, incident int64) ([]Ticket, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+ticketCols+ticketFrom+` WHERE t.incident_id = $1 AND t.status NOT IN ('resolved', 'closed') ORDER BY t.id`, incident)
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

// StreamReports counts recent customer tickets per channel that no open incident covers.
func (s *Store) StreamReports(ctx context.Context, since time.Time) (map[int64]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.stream_id, count(*)::int FROM tickets t
		WHERE t.kind = 'customer' AND t.stream_id IS NOT NULL AND t.created_at >= $1 AND t.incident_id IS NULL
		  AND NOT EXISTS (SELECT 1 FROM ticket_incidents i WHERE i.status = 'open' AND (cardinality(i.stream_ids) = 0 OR t.stream_id = ANY(i.stream_ids)))
		GROUP BY 1`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// ---- knowledge base -------------------------------------------------------------------

type KBArticle struct {
	ID           int             `json:"id"`
	Kind         string          `json:"kind"` // article | guide
	Title        string          `json:"title"`
	Body         string          `json:"body"`
	Translations json.RawMessage `json:"translations"`
	CategoryID   *int            `json:"category_id"`
	Audience     string          `json:"audience"`
	Device       string          `json:"device"`
	Published    bool            `json:"published"`
	Sort         int             `json:"sort"`
	Views        int             `json:"views"`
	HelpfulYes   int             `json:"helpful_yes"`
	HelpfulNo    int             `json:"helpful_no"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

const kbCols = `id, kind, title, body, translations, category_id, audience, device, published, sort, views, helpful_yes, helpful_no, updated_at`

func scanKB(row interface{ Scan(...any) error }) (*KBArticle, error) {
	var a KBArticle
	if err := row.Scan(&a.ID, &a.Kind, &a.Title, &a.Body, &a.Translations, &a.CategoryID, &a.Audience, &a.Device, &a.Published, &a.Sort,
		&a.Views, &a.HelpfulYes, &a.HelpfulNo, &a.UpdatedAt); err != nil {
		return nil, mapErr(err)
	}
	return &a, nil
}

// KBFilter selects articles.
type KBFilter struct {
	PublishedOnly bool
	Audiences     []string // allowed audiences (nil = all)
	CategoryID    *int
	Kind          string
	Query         string
	Limit         int
}

func (s *Store) KBArticles(ctx context.Context, f KBFilter) ([]KBArticle, error) {
	var w []string
	var args []any
	arg := func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	if f.PublishedOnly {
		w = append(w, "published")
	}
	if f.Audiences != nil {
		w = append(w, "audience = ANY("+arg(f.Audiences)+")")
	}
	if f.CategoryID != nil {
		w = append(w, "category_id = "+arg(*f.CategoryID))
	}
	if f.Kind != "" {
		w = append(w, "kind = "+arg(f.Kind))
	}
	order := "sort, id"
	if q := strings.TrimSpace(f.Query); q != "" {
		// any word in the title (or translated title) counts, the body less;
		// one or two letters ("tv", "4k") only where a word begins
		var long, short, score []string
		for _, wd := range strings.Fields(strings.ToLower(q)) {
			wd = strings.TrimFunc(wd, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
			if wd == "" {
				continue
			}
			list, op, p := &long, " LIKE ", ""
			if utf8.RuneCountInString(wd) < 3 {
				list, op, p = &short, " ~ ", arg(`\m`+regexp.QuoteMeta(wd))
			} else {
				p = arg("%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(wd) + "%")
			}
			*list = append(*list, "(lower(title)"+op+p+" OR lower(body)"+op+p+" OR EXISTS (SELECT 1 FROM jsonb_path_query(translations, '$.*.*') v WHERE lower(v #>> '{}')"+op+p+"))")
			score = append(score, "(CASE WHEN lower(title)"+op+p+" THEN 3 ELSE 0 END + CASE WHEN lower(body)"+op+p+" THEN 1 ELSE 0 END)")
		}
		if len(long) == 0 { // beside longer words the short ones ("is", "my") only sort
			long = short
		}
		if len(long) > 0 {
			w = append(w, "("+strings.Join(long, " OR ")+")")
			order = "(" + strings.Join(score, " + ") + ") DESC, sort, id"
		}
	}
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	where := ""
	if len(w) > 0 {
		where = " WHERE " + strings.Join(w, " AND ")
	}
	rows, err := s.pool.Query(ctx, `SELECT `+kbCols+` FROM kb_articles`+where+` ORDER BY `+order+fmt.Sprintf(" LIMIT %d", limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KBArticle{}
	for rows.Next() {
		a, err := scanKB(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (s *Store) KBArticle(ctx context.Context, id int) (*KBArticle, error) {
	return scanKB(s.pool.QueryRow(ctx, `SELECT `+kbCols+` FROM kb_articles WHERE id = $1`, id))
}

func (s *Store) SaveKBArticle(ctx context.Context, a KBArticle) (*KBArticle, error) {
	if len(a.Translations) == 0 {
		a.Translations = json.RawMessage(`{}`)
	}
	var id int
	var err error
	if a.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO kb_articles (kind, title, body, translations, category_id, audience, device, published, sort)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`, a.Kind, a.Title, a.Body, a.Translations, a.CategoryID, a.Audience, a.Device, a.Published, a.Sort).Scan(&id)
	} else {
		err = s.pool.QueryRow(ctx, `UPDATE kb_articles SET kind = $2, title = $3, body = $4, translations = $5, category_id = $6, audience = $7, device = $8,
			published = $9, sort = $10, updated_at = now() WHERE id = $1 RETURNING id`,
			a.ID, a.Kind, a.Title, a.Body, a.Translations, a.CategoryID, a.Audience, a.Device, a.Published, a.Sort).Scan(&id)
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return s.KBArticle(ctx, id)
}

func (s *Store) DeleteKBArticle(ctx context.Context, id int) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM kb_articles WHERE id = $1`, id)
	return mapErr(err)
}

func (s *Store) KBViewed(ctx context.Context, id int) {
	_, _ = s.pool.Exec(ctx, `UPDATE kb_articles SET views = views + 1 WHERE id = $1`, id)
}

func (s *Store) KBVote(ctx context.Context, id int, helpful bool) error {
	col := "helpful_no"
	if helpful {
		col = "helpful_yes"
	}
	_, err := s.pool.Exec(ctx, `UPDATE kb_articles SET `+col+` = `+col+` + 1 WHERE id = $1`, id)
	return mapErr(err)
}

// ---- ratings and quality ----------------------------------------------------------------

func (s *Store) RateTicket(ctx context.Context, id int64, rating int, comment string) error {
	_, err := s.pool.Exec(ctx, `UPDATE tickets SET rating = $2, rating_comment = $3, rated_at = now() WHERE id = $1`, id, rating, comment)
	return mapErr(err)
}

// TicketQuality are SLA and satisfaction figures of a scope in a period.
type TicketQuality struct {
	FirstMet      int             `json:"first_met"` // first response within the SLA
	FirstTotal    int             `json:"first_total"`
	ResMet        int             `json:"res_met"`
	ResTotal      int             `json:"res_total"`
	Overdue       int             `json:"overdue_now"`
	RatingAvg     *float64        `json:"rating_avg"`
	Ratings       int             `json:"ratings"`
	RatingDist    [5]int          `json:"rating_dist"` // 1 … 5 stars
	Incidents     int             `json:"incidents"`
	PerHandler    []HandlerRating `json:"per_handler"`
	LatestRatings []RatingRow     `json:"latest_ratings"`
}

type HandlerRating struct {
	ID        *int64   `json:"id"`
	Name      string   `json:"name"`
	RatingAvg *float64 `json:"rating_avg"`
	Ratings   int      `json:"ratings"`
	FirstMet  int      `json:"first_met"`
	FirstAll  int      `json:"first_total"`
}

type RatingRow struct {
	TicketID int64     `json:"ticket_id"`
	Subject  string    `json:"subject"`
	Handler  string    `json:"handler"`
	Rating   int       `json:"rating"`
	Comment  string    `json:"comment"`
	At       time.Time `json:"at"`
}

func (s *Store) TicketQualityFor(ctx context.Context, f TicketFilter, from, to time.Time) (*TicketQuality, error) {
	f.Status, f.Query = nil, ""
	where, args := f.where()
	n := len(args)
	args = append(args, from, to)
	pf, pt := fmt.Sprintf("$%d::timestamptz", n+1), fmt.Sprintf("$%d::timestamptz", n+2)
	inP := " AND t.created_at >= " + pf + " AND t.created_at < " + pt
	q := &TicketQuality{PerHandler: []HandlerRating{}, LatestRatings: []RatingRow{}}
	err := s.pool.QueryRow(ctx, `SELECT
			count(*) FILTER (WHERE t.first_response_due IS NOT NULL AND t.first_response_at IS NOT NULL AND t.first_response_at <= t.first_response_due`+inP+`),
			count(*) FILTER (WHERE t.first_response_due IS NOT NULL AND (t.first_response_at IS NOT NULL OR t.sla_first_breached)`+inP+`),
			count(*) FILTER (WHERE t.resolution_due IS NOT NULL AND COALESCE(t.resolved_at, t.closed_at) IS NOT NULL AND NOT t.sla_res_breached`+inP+`),
			count(*) FILTER (WHERE t.resolution_due IS NOT NULL AND (COALESCE(t.resolved_at, t.closed_at) IS NOT NULL OR t.sla_res_breached)`+inP+`),
			count(*) FILTER (WHERE t.status NOT IN ('resolved', 'closed') AND ((t.first_response_at IS NULL AND t.first_response_due < now())
				OR (t.sla_paused_at IS NULL AND t.resolution_due < now()))),
			avg(t.rating) FILTER (WHERE t.rated_at >= `+pf+` AND t.rated_at < `+pt+`)::float8,
			count(t.rating) FILTER (WHERE t.rated_at >= `+pf+` AND t.rated_at < `+pt+`)::int`+
		ticketFrom+where, args...).Scan(&q.FirstMet, &q.FirstTotal, &q.ResMet, &q.ResTotal, &q.Overdue, &q.RatingAvg, &q.Ratings)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT t.rating, count(*)::int`+ticketFrom+where+` AND t.rated_at >= `+pf+` AND t.rated_at < `+pt+` GROUP BY 1`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r, c int
		if err := rows.Scan(&r, &c); err == nil && r >= 1 && r <= 5 {
			q.RatingDist[r-1] = c
		}
	}
	rows.Close()
	hrows, err := s.pool.Query(ctx, `SELECT t.handler_id, COALESCE(ha.username, ''), avg(t.rating) FILTER (WHERE t.rated_at >= `+pf+` AND t.rated_at < `+pt+`)::float8,
			count(t.rating) FILTER (WHERE t.rated_at >= `+pf+` AND t.rated_at < `+pt+`)::int,
			count(*) FILTER (WHERE t.first_response_due IS NOT NULL AND t.first_response_at IS NOT NULL AND t.first_response_at <= t.first_response_due`+inP+`)::int,
			count(*) FILTER (WHERE t.first_response_due IS NOT NULL AND (t.first_response_at IS NOT NULL OR t.sla_first_breached)`+inP+`)::int`+
		ticketFrom+where+` GROUP BY 1, 2 ORDER BY 2`, args...)
	if err != nil {
		return nil, err
	}
	for hrows.Next() {
		var h HandlerRating
		if err := hrows.Scan(&h.ID, &h.Name, &h.RatingAvg, &h.Ratings, &h.FirstMet, &h.FirstAll); err != nil {
			hrows.Close()
			return nil, err
		}
		if h.Ratings > 0 || h.FirstAll > 0 {
			q.PerHandler = append(q.PerHandler, h)
		}
	}
	hrows.Close()
	lrows, err := s.pool.Query(ctx, `SELECT t.id, t.subject, COALESCE(ha.username, ''), t.rating, t.rating_comment, t.rated_at`+ticketFrom+where+
		` AND t.rated_at >= `+pf+` AND t.rated_at < `+pt+` ORDER BY t.rated_at DESC LIMIT 10`, args...)
	if err != nil {
		return nil, err
	}
	defer lrows.Close()
	for lrows.Next() {
		var r RatingRow
		if err := lrows.Scan(&r.TicketID, &r.Subject, &r.Handler, &r.Rating, &r.Comment, &r.At); err != nil {
			return nil, err
		}
		q.LatestRatings = append(q.LatestRatings, r)
	}
	_ = s.pool.QueryRow(ctx, `SELECT count(*)::int FROM ticket_incidents WHERE created_at >= $1 AND created_at < $2`, from, to).Scan(&q.Incidents)
	return q, lrows.Err()
}

// SearchLiveStreams finds live channels by name (incidents).
func (s *Store) SearchLiveStreams(ctx context.Context, q string, limit int) ([]ChannelChoice, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name FROM streams WHERE stream_type = 'live' AND ($1 = '' OR name ILIKE '%' || $1 || '%')
		ORDER BY enabled DESC, name LIMIT $2`, q, limit)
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

func (s *Store) streamIDs(ctx context.Context, sql string, args ...any) ([]int64, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DuplicateStreams lists enabled channels whose source URL another, older
// channel already has (the oldest one of each URL is kept).
func (s *Store) DuplicateStreams(ctx context.Context) ([]int64, error) {
	return s.streamIDs(ctx, `SELECT id FROM (
		SELECT s.id, row_number() OVER (PARTITION BY s.source_url ORDER BY s.id) AS n
		  FROM streams s WHERE s.enabled AND s.source_url <> '' AND s.source_url NOT LIKE 'playout:%' AND s.source_url NOT LIKE 'ingest:%') x
		WHERE x.n > 1 ORDER BY id`)
}
