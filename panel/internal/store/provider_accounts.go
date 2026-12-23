package store

import (
	"context"
	"time"
)

// ProviderLogin is one more account of a provider besides its own line
// (the login in its playlist URL): the provider account pool of the 2.0
// engine (#119). PasswordEnc is sealed with SECRET_KEY and never leaves
// the server.
type ProviderLogin struct {
	ID             int64     `json:"id"`
	ProviderID     int64     `json:"provider_id"`
	Username       string    `json:"username"`
	PasswordEnc    string    `json:"-"`
	MaxConnections int       `json:"max_connections"`
	Enabled        bool      `json:"enabled"`
	CreatedAt      time.Time `json:"created_at"`
}

// ProviderLogins lists a provider's extra accounts (providerID 0: of every provider).
func (s *Store) ProviderLogins(ctx context.Context, providerID int64) ([]ProviderLogin, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, provider_id, username, password_enc, max_connections, enabled, created_at
		FROM provider_accounts WHERE $1 = 0 OR provider_id = $1 ORDER BY provider_id, id`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProviderLogin{}
	for rows.Next() {
		var l ProviderLogin
		if err := rows.Scan(&l.ID, &l.ProviderID, &l.Username, &l.PasswordEnc, &l.MaxConnections, &l.Enabled, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// AddProviderLogin adds an account to a provider (ErrConflict: the user
// name is there already).
func (s *Store) AddProviderLogin(ctx context.Context, l ProviderLogin) (*ProviderLogin, error) {
	err := s.pool.QueryRow(ctx, `INSERT INTO provider_accounts (provider_id, username, password_enc, max_connections, enabled)
		VALUES ($1, $2, $3, $4, $5) RETURNING id, created_at`, l.ProviderID, l.Username, l.PasswordEnc, l.MaxConnections, l.Enabled).
		Scan(&l.ID, &l.CreatedAt)
	if err != nil {
		return nil, mapErr(err)
	}
	return &l, nil
}

// UpdateProviderLogin changes an account's limit and whether it is used,
// and its password when passwordEnc is not empty.
func (s *Store) UpdateProviderLogin(ctx context.Context, providerID, id int64, maxConns int, enabled bool, passwordEnc string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE provider_accounts SET max_connections = $3, enabled = $4,
		password_enc = CASE WHEN $5 = '' THEN password_enc ELSE $5 END WHERE provider_id = $1 AND id = $2`,
		providerID, id, maxConns, enabled, passwordEnc)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteProviderLogin removes an account of a provider.
func (s *Store) DeleteProviderLogin(ctx context.Context, providerID, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM provider_accounts WHERE provider_id = $1 AND id = $2`, providerID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
