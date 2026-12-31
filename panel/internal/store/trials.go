package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// countTrial notes a test line an account creates, for its limit per day
// (TrialUsage): deleting or converting the line gives nothing back.
func countTrial(ctx context.Context, tx pgx.Tx, accountID int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM trial_creations WHERE account_id = $1 AND created_at < now() - interval '3 days'`, accountID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO trial_creations (account_id) VALUES ($1)`, accountID)
	return err
}

// TrialUsage counts the test lines an account created since a time (at most
// three days ago; also those deleted or converted since) and those still running.
func (s *Store) TrialUsage(ctx context.Context, adminID int64, since time.Time) (created, active int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM trial_creations WHERE account_id = $1 AND created_at >= $2),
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
