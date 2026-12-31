package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// MailFailure is an e-mail that was not sent.
type MailFailure struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	Recipient string    `json:"recipient"`
	Category  string    `json:"category"` // mailer.Message.Category
	Error     string    `json:"error"`
}

// keepMailFailures: this many are kept, for 30 days.
const keepMailFailures = 500

// NoteMailFailure adds one and drops the old ones.
func (s *Store) NoteMailFailure(ctx context.Context, recipient, category, errText string) error {
	if _, err := s.pool.Exec(ctx, `INSERT INTO mail_failures (recipient, category, error) VALUES ($1, $2, left($3, 500))`, recipient, category, errText); err != nil {
		return err
	}
	return s.PruneMailFailures(ctx)
}

// PruneMailFailures drops the old ones (also package retention, so the last
// ones go when no new one comes).
func (s *Store) PruneMailFailures(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM mail_failures WHERE at < now() - interval '30 days'
		OR id <= (SELECT id FROM mail_failures ORDER BY id DESC OFFSET $1 LIMIT 1)`, keepMailFailures)
	return err
}

// MailFailures lists them, newest first.
func (s *Store) MailFailures(ctx context.Context) ([]MailFailure, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, at, recipient, category, error FROM mail_failures
		WHERE at > now() - interval '30 days' ORDER BY id DESC LIMIT $1`, keepMailFailures)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[MailFailure])
}

// ClearMailFailures empties the list.
func (s *Store) ClearMailFailures(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM mail_failures`)
	return err
}
