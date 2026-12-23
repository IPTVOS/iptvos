package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// MailTemplate: the owner's version of a customer e-mail (internal/mailtpl).
type MailTemplate struct {
	Key       string    `json:"key"`
	Lang      string    `json:"lang"`
	Subject   string    `json:"subject"`
	Body      string    `json:"body"`
	Button    string    `json:"button"`
	UpdatedBy string    `json:"updated_by"`
	UpdatedAt time.Time `json:"updated_at"`
}

// MailTemplate: nil when the owner has none for key and lang.
func (s *Store) MailTemplate(ctx context.Context, key, lang string) (*MailTemplate, error) {
	var m MailTemplate
	err := s.pool.QueryRow(ctx, `SELECT key, lang, subject, body, button, updated_by, updated_at FROM mail_templates WHERE key = $1 AND lang = $2`, key, lang).
		Scan(&m.Key, &m.Lang, &m.Subject, &m.Body, &m.Button, &m.UpdatedBy, &m.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Store) SaveMailTemplate(ctx context.Context, key, lang, subject, body, button, by string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO mail_templates (key, lang, subject, body, button, updated_by) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (key, lang) DO UPDATE SET subject = EXCLUDED.subject, body = EXCLUDED.body, button = EXCLUDED.button, updated_by = EXCLUDED.updated_by, updated_at = now()`,
		key, lang, subject, body, button, by)
	return err
}

func (s *Store) DeleteMailTemplate(ctx context.Context, key, lang string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM mail_templates WHERE key = $1 AND lang = $2`, key, lang)
	return err
}

// MailTemplatesChanged: key/lang of every template the owner changed.
func (s *Store) MailTemplatesChanged(ctx context.Context) (map[string]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT key, lang FROM mail_templates`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k, l string
		if err := rows.Scan(&k, &l); err != nil {
			return nil, err
		}
		out[k+"/"+l] = true
	}
	return out, rows.Err()
}
