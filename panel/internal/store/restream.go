package store

import (
	"context"
	"encoding/json"
	"time"
)

// ---- restream suspects -----------------------------------------------------------------

// LineIPRow is an address a line was used from.
type LineIPRow struct {
	IP        string `json:"ip"`
	Country   string `json:"country"`
	UserAgent string `json:"user_agent"`
}

// LineIPsSince returns the addresses of every line used since a time
// (restream lines are sold for restreaming: not suspects).
func (s *Store) LineIPsSince(ctx context.Context, since time.Time) (map[int64][]LineIPRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT user_id, ip, country, user_agent FROM line_ips
		WHERE last_seen >= $1 AND user_id NOT IN (SELECT id FROM users WHERE kind = 'restream')`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]LineIPRow{}
	for rows.Next() {
		var uid int64
		var r LineIPRow
		if err := rows.Scan(&uid, &r.IP, &r.Country, &r.UserAgent); err != nil {
			return nil, err
		}
		out[uid] = append(out[uid], r)
	}
	return out, rows.Err()
}

// RestreamScore is a line's current score.
type RestreamScore struct {
	Score   int
	Reasons json.RawMessage
}

// SaveRestreamScores stores the scores of this run; lines no longer
// suspicious leave the list (unless the team marked them as fine).
func (s *Store) SaveRestreamScores(ctx context.Context, scores map[int64]RestreamScore) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	ids := make([]int64, 0, len(scores))
	for id, sc := range scores {
		ids = append(ids, id)
		if _, err := tx.Exec(ctx, `INSERT INTO restream_suspects (user_id, score, reasons, updated_at)
			SELECT id, $2, $3, now() FROM users WHERE id = $1 -- a line deleted during the run is left out
			ON CONFLICT (user_id) DO UPDATE SET score = EXCLUDED.score, reasons = EXCLUDED.reasons, updated_at = now()`,
			id, sc.Score, sc.Reasons); err != nil {
			return mapErr(err)
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM restream_suspects WHERE NOT ignored AND NOT (user_id = ANY($1))`, ids); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RestreamSuspect is a line on the suspects list.
type RestreamSuspect struct {
	UserID         int64           `json:"user_id"`
	Username       string          `json:"username"`
	Status         string          `json:"status"`
	MaxConnections int             `json:"max_connections"`
	Owner          string          `json:"owner"`
	Score          int             `json:"score"`
	Reasons        json.RawMessage `json:"reasons"`
	UpdatedAt      time.Time       `json:"updated_at"`
	Ignored        bool            `json:"ignored"`
	NotifiedScore  int             `json:"-"`
}

// RestreamSuspects lists the suspects, highest score first (ignored ones only with all).
func (s *Store) RestreamSuspects(ctx context.Context, all bool) ([]RestreamSuspect, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.user_id, u.username, u.status, u.max_connections, COALESCE(a.username, ''),
			r.score, r.reasons, r.updated_at, r.ignored, r.notified_score
		FROM restream_suspects r JOIN users u ON u.id = r.user_id LEFT JOIN admins a ON a.id = u.owner_id
		WHERE $1 OR NOT r.ignored ORDER BY r.ignored, r.score DESC, u.username`, all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RestreamSuspect{}
	for rows.Next() {
		var x RestreamSuspect
		if err := rows.Scan(&x.UserID, &x.Username, &x.Status, &x.MaxConnections, &x.Owner, &x.Score, &x.Reasons, &x.UpdatedAt, &x.Ignored, &x.NotifiedScore); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SetRestreamIgnored marks a suspect as fine (or not).
func (s *Store) SetRestreamIgnored(ctx context.Context, userID int64, ignored bool) error {
	tag, err := s.pool.Exec(ctx, `UPDATE restream_suspects SET ignored = $2 WHERE user_id = $1`, userID, ignored)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkRestreamNotified remembers the score the team was told about.
func (s *Store) MarkRestreamNotified(ctx context.Context, userID int64, score int) error {
	_, err := s.pool.Exec(ctx, `UPDATE restream_suspects SET notified_score = $2 WHERE user_id = $1`, userID, score)
	return err
}

// LineScreens returns the connections each of the lines may use at once
// (0: no limit).
func (s *Store) LineScreens(ctx context.Context, lines []int64) (map[int64]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, max_connections FROM users WHERE id = ANY($1)`, lines)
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

// TitleDurations returns the length in milliseconds of the movies (by item)
// and of the episodes whose files have one.
func (s *Store) TitleDurations(ctx context.Context, movies, episodes []int64) (map[int64]int64, map[int64]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT COALESCE(episode_id, 0), item_id, max(duration_ms) FROM vod_files
		WHERE duration_ms > 0 AND ((episode_id IS NULL AND item_id = ANY($1)) OR episode_id = ANY($2))
		GROUP BY 1, 2`, movies, episodes)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	m, e := map[int64]int64{}, map[int64]int64{}
	for rows.Next() {
		var ep, item, ms int64
		if err := rows.Scan(&ep, &item, &ms); err != nil {
			return nil, nil, err
		}
		if ep > 0 {
			e[ep] = ms
		} else {
			m[item] = ms
		}
	}
	return m, e, rows.Err()
}
