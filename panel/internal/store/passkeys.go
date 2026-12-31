package store

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"time"
)

// Passkeys of the panel's accounts (internal/adminauth/passkeys.go): the
// credential is kept as the WebAuthn library's JSON.

// Passkey is one of an account's passkeys.
type Passkey struct {
	ID           int64           `json:"id"`
	Name         string          `json:"name"`
	RPID         string          `json:"rp_id"`
	CredentialID string          `json:"-"`
	Credential   json.RawMessage `json:"-"`
	CreatedAt    time.Time       `json:"created_at"`
	LastUsedAt   *time.Time      `json:"last_used_at,omitempty"`
}

func (s *Store) Passkeys(ctx context.Context, adminID int64) ([]Passkey, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, rp_id, credential_id, credential, created_at, last_used_at FROM admin_passkeys WHERE admin_id = $1 ORDER BY id`, adminID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Passkey{}
	for rows.Next() {
		var p Passkey
		if err := rows.Scan(&p.ID, &p.Name, &p.RPID, &p.CredentialID, &p.Credential, &p.CreatedAt, &p.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) PasskeyCount(ctx context.Context, adminID int64) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM admin_passkeys WHERE admin_id = $1`, adminID).Scan(&n)
	return n, err
}

// AddPasskey: ErrConflict when the credential is known already.
func (s *Store) AddPasskey(ctx context.Context, adminID int64, name, rpID, credentialID string, credential []byte) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO admin_passkeys (admin_id, name, rp_id, credential_id, credential) VALUES ($1, $2, $3, $4, $5)`,
		adminID, name, rpID, credentialID, credential)
	return mapErr(err)
}

func (s *Store) RenamePasskey(ctx context.Context, adminID, id int64, name string) error {
	return s.exec1(ctx, `UPDATE admin_passkeys SET name = $3 WHERE id = $1 AND admin_id = $2`, id, adminID, name)
}

// DeletePasskey returns the name of the removed passkey.
func (s *Store) DeletePasskey(ctx context.Context, adminID, id int64) (string, error) {
	var name string
	err := s.pool.QueryRow(ctx, `DELETE FROM admin_passkeys WHERE id = $1 AND admin_id = $2 RETURNING name`, id, adminID).Scan(&name)
	return name, mapErr(err)
}

func (s *Store) DeletePasskeysOf(ctx context.Context, adminID int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM admin_passkeys WHERE admin_id = $1`, adminID)
	return err
}

// UsedPasskey keeps the credential's new counters.
func (s *Store) UsedPasskey(ctx context.Context, credentialID string, credential []byte) {
	_, _ = s.pool.Exec(ctx, `UPDATE admin_passkeys SET credential = $2, last_used_at = now() WHERE credential_id = $1`, credentialID, credential)
}

// WebAuthnHandle: the account's random user handle (made once).
func (s *Store) WebAuthnHandle(ctx context.Context, adminID int64) ([]byte, error) {
	var h []byte
	if err := s.pool.QueryRow(ctx, `SELECT webauthn_handle FROM admins WHERE id = $1`, adminID).Scan(&h); err != nil {
		return nil, mapErr(err)
	}
	if len(h) > 0 {
		return h, nil
	}
	h = make([]byte, 32)
	if _, err := rand.Read(h); err != nil {
		return nil, err
	}
	_, _ = s.pool.Exec(ctx, `UPDATE admins SET webauthn_handle = $2 WHERE id = $1 AND webauthn_handle IS NULL`, adminID, h)
	err := s.pool.QueryRow(ctx, `SELECT webauthn_handle FROM admins WHERE id = $1`, adminID).Scan(&h)
	return h, err
}

// AdminByWebAuthnHandle: the account a passkey belongs to.
func (s *Store) AdminByWebAuthnHandle(ctx context.Context, h []byte) (*Admin, error) {
	return scanAdmin(s.pool.QueryRow(ctx, `SELECT `+adminCols+` FROM admins WHERE webauthn_handle = $1`, h))
}
