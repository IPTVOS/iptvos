package store

import (
	"context"
	"time"
)

// NotifyChannel is a destination for panel notifications. ConfigEnc holds the
// sealed JSON config of its kind and never leaves the server.
type NotifyChannel struct {
	ID         int        `json:"id"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"` // telegram | email | webhook
	ConfigEnc  string     `json:"-"`
	Events     []string   `json:"events"`
	Enabled    bool       `json:"enabled"`
	LastError  string     `json:"last_error"`
	LastSentAt *time.Time `json:"last_sent_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

const notifyCols = `id, name, kind, config_enc, events, enabled, last_error, last_sent_at, created_at`

func scanNotify(row interface{ Scan(...any) error }) (*NotifyChannel, error) {
	var c NotifyChannel
	if err := row.Scan(&c.ID, &c.Name, &c.Kind, &c.ConfigEnc, &c.Events, &c.Enabled, &c.LastError, &c.LastSentAt, &c.CreatedAt); err != nil {
		return nil, mapErr(err)
	}
	if c.Events == nil {
		c.Events = []string{}
	}
	return &c, nil
}

func (s *Store) ListNotifyChannels(ctx context.Context) ([]NotifyChannel, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+notifyCols+` FROM notify_channels ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NotifyChannel{}
	for rows.Next() {
		c, err := scanNotify(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *Store) NotifyChannel(ctx context.Context, id int) (*NotifyChannel, error) {
	return scanNotify(s.pool.QueryRow(ctx, `SELECT `+notifyCols+` FROM notify_channels WHERE id = $1`, id))
}

func (s *Store) CreateNotifyChannel(ctx context.Context, c NotifyChannel) (*NotifyChannel, error) {
	return scanNotify(s.pool.QueryRow(ctx, `INSERT INTO notify_channels (name, kind, config_enc, events, enabled)
		VALUES ($1, $2, $3, $4, $5) RETURNING `+notifyCols, c.Name, c.Kind, c.ConfigEnc, c.Events, c.Enabled))
}

// UpdateNotifyChannel writes name, config, events and enabled.
func (s *Store) UpdateNotifyChannel(ctx context.Context, c NotifyChannel) (*NotifyChannel, error) {
	return scanNotify(s.pool.QueryRow(ctx, `UPDATE notify_channels SET name = $2, config_enc = $3, events = $4, enabled = $5
		WHERE id = $1 RETURNING `+notifyCols, c.ID, c.Name, c.ConfigEnc, c.Events, c.Enabled))
}

func (s *Store) DeleteNotifyChannel(ctx context.Context, id int) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM notify_channels WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// NotifyResult records the outcome of the last delivery ("" = success).
func (s *Store) NotifyResult(ctx context.Context, id int, errText string) error {
	_, err := s.pool.Exec(ctx, `UPDATE notify_channels SET last_error = $2,
		last_sent_at = CASE WHEN $2 = '' THEN now() ELSE last_sent_at END WHERE id = $1`, id, errText)
	return err
}

// ExpiringLines lists active lines that expire within the given time.
func (s *Store) ExpiringLines(ctx context.Context, within time.Duration) ([]User, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+userCols+` FROM users
		WHERE status = 'active' AND exp_date > now() AND exp_date <= now() + make_interval(secs => $1) AND start_hours IS NULL
		ORDER BY exp_date`, within.Seconds())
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
