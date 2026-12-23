package store

import "context"

// SuspendedAccounts are the accounts whose lines do not play: every account
// of a tree whose plan is suspended or whose lines are paused (LinesPaused).
func (s *Store) SuspendedAccounts(ctx context.Context) (map[int64]bool, error) {
	rows, err := s.pool.Query(ctx, `
		WITH RECURSIVE t AS (
			SELECT account_id AS id FROM account_plans WHERE status = 'suspended'
			UNION
			SELECT id FROM admins WHERE lines_paused
			UNION
			SELECT a.id FROM admins a JOIN t ON a.parent_id = t.id
		) SELECT id FROM t`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
