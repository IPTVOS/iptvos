package store

import (
	"context"
	"time"
)

// APIKey lets a panel account use the admin API from scripts and shops with
// the account's own role and scope. Only a hash of the key is stored.
type APIKey struct {
	ID         int64      `json:"id"`
	AdminID    int64      `json:"-"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"` // first characters, to recognise a key
	Hash       string     `json:"-"`
	ReadOnly   bool       `json:"read_only"`   // no write scope (kept for older panels)
	Scopes     []string   `json:"scopes"`      // see adminauth: lines:read, lines:write, packages:read, credits:read, account:read, account:admin
	AllowedIPs []string   `json:"allowed_ips"` // IPs / CIDRs the key works from (empty = any)
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	LastIP     string     `json:"last_ip"`
	// ExpiresAt: the key stops working then (nil = never).
	ExpiresAt       *time.Time `json:"expires_at"`
	ExpiryNoticedAt *time.Time `json:"-"` // the 7-day e-mail went out for this expiry
}

// Expired: the key's time is up at now.
func (k *APIKey) Expired(now time.Time) bool { return k.ExpiresAt != nil && !now.Before(*k.ExpiresAt) }

const apiKeyCols = `id, admin_id, name, prefix, hash, read_only, scopes, allowed_ips, created_at, last_used_at, last_ip, expires_at, expiry_noticed_at`

func scanAPIKey(row interface{ Scan(...any) error }) (*APIKey, error) {
	var k APIKey
	if err := row.Scan(&k.ID, &k.AdminID, &k.Name, &k.Prefix, &k.Hash, &k.ReadOnly, &k.Scopes, &k.AllowedIPs, &k.CreatedAt, &k.LastUsedAt, &k.LastIP, &k.ExpiresAt, &k.ExpiryNoticedAt); err != nil {
		return nil, mapErr(err)
	}
	return &k, nil
}

func (s *Store) CreateAPIKey(ctx context.Context, k APIKey) (*APIKey, error) {
	return scanAPIKey(s.pool.QueryRow(ctx, `INSERT INTO api_keys (admin_id, name, prefix, hash, read_only, scopes, allowed_ips, expires_at)
		VALUES ($1, $2, $3, $4, $5, COALESCE($6::text[], '{}'), COALESCE($7::text[], '{}'), $8) RETURNING `+apiKeyCols,
		k.AdminID, k.Name, k.Prefix, k.Hash, k.ReadOnly, k.Scopes, k.AllowedIPs, k.ExpiresAt))
}

// KeyExpiry changes when a key expires; Set false keeps it as it is.
type KeyExpiry struct {
	Set bool
	At  *time.Time // nil = never
}

// UpdateAPIKey changes the scopes, the IP allow-list and (exp.Set) the
// expiry of a key of the given account. A new expiry may be noticed again.
func (s *Store) UpdateAPIKey(ctx context.Context, adminID, id int64, readOnly bool, scopes, allowedIPs []string, exp KeyExpiry) (*APIKey, error) {
	return scanAPIKey(s.pool.QueryRow(ctx, `UPDATE api_keys SET read_only = $3, scopes = COALESCE($4::text[], '{}'), allowed_ips = COALESCE($5::text[], '{}'),
		expires_at = CASE WHEN $6 THEN $7 ELSE expires_at END,
		expiry_noticed_at = CASE WHEN $6 THEN NULL ELSE expiry_noticed_at END
		WHERE id = $1 AND admin_id = $2 RETURNING `+apiKeyCols, id, adminID, readOnly, scopes, allowedIPs, exp.Set, exp.At))
}

// NoticeAPIKeyExpiry marks that the account was told the key ends soon;
// false when it was already told (another request was first).
func (s *Store) NoticeAPIKeyExpiry(ctx context.Context, id int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE api_keys SET expiry_noticed_at = now() WHERE id = $1 AND expiry_noticed_at IS NULL`, id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (s *Store) ListAPIKeys(ctx context.Context, adminID int64) ([]APIKey, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+apiKeyCols+` FROM api_keys WHERE admin_id = $1 ORDER BY id`, adminID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIKey{}
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *k)
	}
	return out, rows.Err()
}

func (s *Store) APIKeyByHash(ctx context.Context, hash string) (*APIKey, error) {
	return scanAPIKey(s.pool.QueryRow(ctx, `SELECT `+apiKeyCols+` FROM api_keys WHERE hash = $1`, hash))
}

// APIKeyByID is a key by its id (the key behind a billing system's sign-in, adminauth/ssologin.go).
func (s *Store) APIKeyByID(ctx context.Context, id int64) (*APIKey, error) {
	return scanAPIKey(s.pool.QueryRow(ctx, `SELECT `+apiKeyCols+` FROM api_keys WHERE id = $1`, id))
}

func (s *Store) TouchAPIKey(ctx context.Context, id int64, ip string) error {
	_, err := s.pool.Exec(ctx, `UPDATE api_keys SET last_used_at = now(), last_ip = $2 WHERE id = $1`, id, ip)
	return err
}

// DeleteAPIKeysOf revokes every key of an account (password reset).
func (s *Store) DeleteAPIKeysOf(ctx context.Context, adminID int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM api_keys WHERE admin_id = $1`, adminID)
	return err
}

// DeleteAPIKey revokes a key of the given account.
func (s *Store) DeleteAPIKey(ctx context.Context, adminID, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM api_keys WHERE id = $1 AND admin_id = $2`, id, adminID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
