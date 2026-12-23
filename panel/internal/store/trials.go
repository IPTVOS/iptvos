package store

import (
	"context"
	"time"
)

// TrialUsage counts an account's test lines created since a time and those still running.
func (s *Store) TrialUsage(ctx context.Context, adminID int64, since time.Time) (created, active int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT
			count(*) FILTER (WHERE created_at >= $2),
			count(*) FILTER (WHERE status = 'active' AND (exp_date IS NULL OR exp_date > now()))
		FROM users WHERE owner_id = $1 AND is_trial`, adminID, since).Scan(&created, &active)
	return created, active, err
}

// TrialStats are the test lines created since a time and how many of them
// became paying lines (owner nil = every account).
func (s *Store) TrialStats(ctx context.Context, owner *int64, since time.Time) (created, converted int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE trial_converted_at IS NOT NULL)
		FROM users WHERE created_at >= $2 AND (is_trial OR trial_converted_at IS NOT NULL)
		AND ($1::bigint IS NULL OR owner_id = $1)`, owner, since).Scan(&created, &converted)
	return created, converted, err
}
