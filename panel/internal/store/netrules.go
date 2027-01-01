package store

import (
	"context"
	"time"
)

// NetRule is one security rule: kind block_ip | block_asn | allow_ip |
// allow_asn | block_ua | block_ua_exact, its value (IP / CIDR, ASN number,
// a part of a user agent, a whole user agent).
type NetRule struct {
	ID        int64      `json:"id"`
	Kind      string     `json:"kind"`
	Value     string     `json:"value"`
	Note      string     `json:"note"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at"`
}

const netRuleCols = `id, kind, value, note, created_by, created_at, expires_at`

func scanNetRules(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
}) ([]NetRule, error) {
	out := []NetRule{}
	for rows.Next() {
		var r NetRule
		if err := rows.Scan(&r.ID, &r.Kind, &r.Value, &r.Note, &r.CreatedBy, &r.CreatedAt, &r.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// NetRules lists every rule (expired ones too, newest first).
func (s *Store) NetRules(ctx context.Context) ([]NetRule, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+netRuleCols+` FROM net_rules ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNetRules(rows)
}

// ActiveNetRules lists the rules in force (not expired).
func (s *Store) ActiveNetRules(ctx context.Context) ([]NetRule, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+netRuleCols+` FROM net_rules WHERE expires_at IS NULL OR expires_at > now() ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNetRules(rows)
}

// AddNetRules adds values of one kind; existing ones are kept, but one that has
// expired starts again (returns how many are new or started again).
func (s *Store) AddNetRules(ctx context.Context, kind string, values []string, note, by string, expires *time.Time) (int, error) {
	n := 0
	for _, v := range values {
		tag, err := s.pool.Exec(ctx, `INSERT INTO net_rules (kind, value, note, created_by, expires_at) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (kind, value) DO UPDATE SET note = EXCLUDED.note, created_by = EXCLUDED.created_by, created_at = now(), expires_at = EXCLUDED.expires_at
			WHERE net_rules.expires_at <= now()`, kind, v, note, by, expires)
		if err != nil {
			return n, mapErr(err)
		}
		n += int(tag.RowsAffected())
	}
	return n, nil
}

// UpdateNetRule changes the note of a rule and, unless keepExpiry, its expiry.
func (s *Store) UpdateNetRule(ctx context.Context, id int64, note string, expires *time.Time, keepExpiry bool) error {
	tag, err := s.pool.Exec(ctx, `UPDATE net_rules SET note = $2, expires_at = CASE WHEN $4 THEN expires_at ELSE $3 END WHERE id = $1`, id, note, expires, keepExpiry)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return mapErr(err)
}

// DeleteNetRules removes rules by id (returns how many).
func (s *Store) DeleteNetRules(ctx context.Context, ids []int64) (int, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM net_rules WHERE id = ANY($1)`, ids)
	return int(tag.RowsAffected()), mapErr(err)
}

// FlushNetRules removes every rule of a kind (returns how many).
func (s *Store) FlushNetRules(ctx context.Context, kind string) (int, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM net_rules WHERE kind = $1`, kind)
	return int(tag.RowsAffected()), mapErr(err)
}
