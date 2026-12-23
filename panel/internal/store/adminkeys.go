package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// AdminKey is an admin's own SSH key (public part), put on the managed servers.
type AdminKey struct {
	ID          int       `json:"id"`
	Name        string    `json:"name"`
	Public      string    `json:"public"`
	Fingerprint string    `json:"fingerprint"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
}

func (s *Store) AdminKeys(ctx context.Context) ([]AdminKey, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, public, fingerprint, created_by, created_at FROM admin_ssh_keys ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminKey{}
	for rows.Next() {
		var k AdminKey
		if err := rows.Scan(&k.ID, &k.Name, &k.Public, &k.Fingerprint, &k.CreatedBy, &k.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// AddAdminKey stores a key; ErrConflict when it is there already.
func (s *Store) AddAdminKey(ctx context.Context, k AdminKey) (AdminKey, error) {
	err := s.pool.QueryRow(ctx, `INSERT INTO admin_ssh_keys (name, public, fingerprint, created_by) VALUES ($1, $2, $3, $4) RETURNING id, created_at`,
		k.Name, k.Public, k.Fingerprint, k.CreatedBy).Scan(&k.ID, &k.CreatedAt)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return k, ErrConflict
	}
	return k, err
}

func (s *Store) DeleteAdminKey(ctx context.Context, id int) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM admin_ssh_keys WHERE id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}
