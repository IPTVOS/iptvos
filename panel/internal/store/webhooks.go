package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Webhook is an endpoint that receives API events.
type Webhook struct {
	ID          int64      `json:"id"`
	AccountID   *int64     `json:"account_id"`
	URL         string     `json:"url"`
	SecretEnc   string     `json:"-"`
	Events      []string   `json:"events"`
	Enabled     bool       `json:"enabled"`
	Description string     `json:"description"`
	LastStatus  int        `json:"last_status"`
	LastError   string     `json:"last_error"`
	LastAt      *time.Time `json:"last_at"`
	CreatedAt   time.Time  `json:"created_at"`
}

const webhookCols = `id, account_id, url, secret_enc, events, enabled, description, last_status, last_error, last_at, created_at`

func scanWebhook(row interface{ Scan(...any) error }) (*Webhook, error) {
	var w Webhook
	if err := row.Scan(&w.ID, &w.AccountID, &w.URL, &w.SecretEnc, &w.Events, &w.Enabled, &w.Description, &w.LastStatus, &w.LastError, &w.LastAt, &w.CreatedAt); err != nil {
		return nil, mapErr(err)
	}
	if w.Events == nil {
		w.Events = []string{}
	}
	return &w, nil
}

// ListWebhooks returns the webhooks of the accounts in scope (nil = all).
func (s *Store) ListWebhooks(ctx context.Context, scope []int64) ([]Webhook, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+webhookCols+` FROM webhooks
		WHERE $1::bigint[] IS NULL OR account_id = ANY($1) ORDER BY id`, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Webhook{}
	for rows.Next() {
		w, err := scanWebhook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, rows.Err()
}

func (s *Store) WebhookByID(ctx context.Context, id int64) (*Webhook, error) {
	return scanWebhook(s.pool.QueryRow(ctx, `SELECT `+webhookCols+` FROM webhooks WHERE id = $1`, id))
}

// WebhookForDelivery is the hook as it is now; ErrNotFound when it gets
// nothing: deleted, switched off, or its account is disabled.
func (s *Store) WebhookForDelivery(ctx context.Context, id int64) (*Webhook, error) {
	return scanWebhook(s.pool.QueryRow(ctx, `SELECT `+webhookCols+` FROM webhooks w WHERE id = $1 AND enabled
		AND NOT EXISTS (SELECT 1 FROM admins off WHERE off.id = w.account_id AND off.disabled)`, id))
}

// SaveWebhook creates (id 0) or updates a webhook; an empty secret keeps the old one.
func (s *Store) SaveWebhook(ctx context.Context, id int64, w Webhook) (*Webhook, error) {
	if w.Events == nil {
		w.Events = []string{}
	}
	if id == 0 {
		return scanWebhook(s.pool.QueryRow(ctx, `INSERT INTO webhooks (account_id, url, secret_enc, events, enabled, description)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+webhookCols, w.AccountID, w.URL, w.SecretEnc, w.Events, w.Enabled, w.Description))
	}
	return scanWebhook(s.pool.QueryRow(ctx, `UPDATE webhooks SET url = $2, secret_enc = COALESCE(NULLIF($3, ''), secret_enc),
		events = $4, enabled = $5, description = $6 WHERE id = $1 RETURNING `+webhookCols, id, w.URL, w.SecretEnc, w.Events, w.Enabled, w.Description))
}

func (s *Store) DeleteWebhook(ctx context.Context, id int64) error {
	return s.exec1(ctx, `DELETE FROM webhooks WHERE id = $1`, id)
}

// WebhooksFor returns the enabled webhooks (of accounts that are not disabled) that receive an event of a line
// owned by owner (nil = operator line): the team's hooks, and the hooks of
// the owner and of every account above it.
func (s *Store) WebhooksFor(ctx context.Context, event string, owner *int64) ([]Webhook, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+webhookCols+` FROM webhooks w
		WHERE w.enabled AND NOT EXISTS (SELECT 1 FROM admins off WHERE off.id = w.account_id AND off.disabled) AND (cardinality(w.events) = 0 OR $1 = ANY(w.events))
		  AND (w.account_id IS NULL
		       OR w.account_id IN (SELECT id FROM admins WHERE role IN ('owner', 'admin', 'staff', 'viewer'))
		       OR ($2::bigint IS NOT NULL AND (w.account_id = $2 OR w.account_id IN (
		         WITH RECURSIVE up AS (SELECT parent_id FROM admins WHERE id = $2
		                               UNION ALL SELECT a.parent_id FROM admins a JOIN up ON a.id = up.parent_id)
		         SELECT parent_id FROM up WHERE parent_id IS NOT NULL))))`,
		event, owner)
	return collectWebhooks(rows, err)
}

// teamHook: the hooks of the team members who see the area $2 (a staff
// account needs a right to it), and the panel's own.
const teamHook = `SELECT ` + webhookCols + ` FROM webhooks w
	WHERE w.enabled AND NOT EXISTS (SELECT 1 FROM admins off WHERE off.id = w.account_id AND off.disabled) AND (cardinality(w.events) = 0 OR $1 = ANY(w.events))
	  AND (w.account_id IS NULL OR w.account_id IN (SELECT id FROM admins WHERE role IN ('owner', 'admin', 'viewer')
	         OR (role = 'staff' AND permissions->>$2 IN ('read', 'write')))`

// TeamWebhooks returns the enabled webhooks that receive an event about the
// panel itself (a channel, a server): the team's, never a reseller's.
func (s *Store) TeamWebhooks(ctx context.Context, event, area string) ([]Webhook, error) {
	rows, err := s.pool.Query(ctx, teamHook+`)`, event, area)
	return collectWebhooks(rows, err)
}

// TicketWebhooks returns the enabled webhooks that receive an event of a
// ticket: those of everybody who may read it (tickets.Service.Access), the
// team, the account that handles it, the accounts above that one, and the
// account that asked.
func (s *Store) TicketWebhooks(ctx context.Context, event string, handler, requester *int64) ([]Webhook, error) {
	rows, err := s.pool.Query(ctx, teamHook+`
	       OR w.account_id = $4 OR w.account_id IN (
	         WITH RECURSIVE up AS (SELECT id, parent_id FROM admins WHERE id = $3
	                               UNION SELECT a.id, a.parent_id FROM admins a JOIN up ON a.id = up.parent_id)
	         SELECT id FROM up))`, event, "support", handler, requester)
	return collectWebhooks(rows, err)
}

func collectWebhooks(rows pgx.Rows, err error) ([]Webhook, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Webhook
	for rows.Next() {
		w, err := scanWebhook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, rows.Err()
}

// WebhookDelivery is one delivery attempt.
type WebhookDelivery struct {
	ID         int64     `json:"id"`
	Event      string    `json:"event"`
	EventID    string    `json:"event_id"`
	Status     int       `json:"status"`
	Error      string    `json:"error"`
	Attempt    int       `json:"attempt"`
	DurationMS int       `json:"duration_ms"`
	CreatedAt  time.Time `json:"created_at"`
}

// LogDelivery stores an attempt, updates the hook and keeps the last 100.
func (s *Store) LogDelivery(ctx context.Context, hookID int64, d WebhookDelivery) error {
	if _, err := s.pool.Exec(ctx, `INSERT INTO webhook_deliveries (webhook_id, event, event_id, status, error, attempt, duration_ms)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, hookID, d.Event, d.EventID, d.Status, d.Error, d.Attempt, d.DurationMS); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `UPDATE webhooks SET last_status = $2, last_error = $3, last_at = now() WHERE id = $1`, hookID, d.Status, d.Error)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM webhook_deliveries WHERE webhook_id = $1 AND id NOT IN
		(SELECT id FROM webhook_deliveries WHERE webhook_id = $1 ORDER BY id DESC LIMIT 100)`, hookID)
	return err
}

func (s *Store) WebhookDeliveries(ctx context.Context, hookID int64) ([]WebhookDelivery, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, event, event_id, status, error, attempt, duration_ms, created_at
		FROM webhook_deliveries WHERE webhook_id = $1 ORDER BY id DESC LIMIT 50`, hookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WebhookDelivery{}
	for rows.Next() {
		var d WebhookDelivery
		if err := rows.Scan(&d.ID, &d.Event, &d.EventID, &d.Status, &d.Error, &d.Attempt, &d.DurationMS, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ExpiredBatch is how many lines ExpiredLinesSince returns at a time.
const ExpiredBatch = 1000

// ExpiredLinesSince returns the next lines (at most ExpiredBatch) that
// expired after line afterID of the moment since, up to until: by expiry, then id.
func (s *Store) ExpiredLinesSince(ctx context.Context, since time.Time, afterID int64, until time.Time) ([]User, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+userCols+` FROM users WHERE exp_date >= $1 AND (exp_date > $1 OR id > $2) AND exp_date <= $3
		ORDER BY exp_date, id LIMIT $4`, since, afterID, until, ExpiredBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}
