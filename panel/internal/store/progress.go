package store

import (
	"context"
	"time"
)

// Progress is the watch position of one movie / episode.
type Progress struct {
	Pos float64 `json:"pos"`
	Dur float64 `json:"dur"`
	At  int64   `json:"at"` // unix milliseconds
}

const maxProgress = 200

func (s *Store) LineProgress(ctx context.Context, userID int64) (map[string]Progress, error) {
	rows, err := s.pool.Query(ctx, `SELECT key, pos, dur, at FROM line_progress WHERE user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Progress{}
	for rows.Next() {
		var k string
		var p Progress
		var pos, dur float32
		var at time.Time
		if err := rows.Scan(&k, &pos, &dur, &at); err != nil {
			return nil, err
		}
		p.Pos, p.Dur, p.At = float64(pos), float64(dur), at.UnixMilli()
		out[k] = p
	}
	return out, rows.Err()
}

// SaveProgress stores a position (keeps the newest 200 per line).
func (s *Store) SaveProgress(ctx context.Context, userID int64, key string, pos, dur float64) error {
	if _, err := s.pool.Exec(ctx, `INSERT INTO line_progress (user_id, key, pos, dur) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, key) DO UPDATE SET pos = EXCLUDED.pos, dur = EXCLUDED.dur, at = now()`, userID, key, pos, dur); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM line_progress WHERE user_id = $1 AND key NOT IN
		(SELECT key FROM line_progress WHERE user_id = $1 ORDER BY at DESC LIMIT $2)`, userID, maxProgress)
	return err
}

func (s *Store) DeleteProgress(ctx context.Context, userID int64, key string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM line_progress WHERE user_id = $1 AND key = $2`, userID, key)
	return err
}
