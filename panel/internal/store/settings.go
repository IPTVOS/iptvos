package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Setting returns a value from the settings table (def when missing).
func (s *Store) Setting(ctx context.Context, key, def string) (string, error) {
	var v string
	err := s.pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, key).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return def, nil
	}
	return v, err
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, key, value)
	return err
}

// LineCountsByOwner returns how many lines each account owns.
func (s *Store) LineCountsByOwner(ctx context.Context) (map[int64]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT owner_id, count(*) FROM users WHERE owner_id IS NOT NULL GROUP BY owner_id`)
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
