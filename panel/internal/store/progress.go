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

// WorkProgress is a watch position with the title it is of and that title's
// work (titleworks.go): Item is the film or the series, Work 0 when the title
// is alone or the key names nothing that exists.
type WorkProgress struct {
	Key string
	Progress
	Kind    string // movie | episode | series
	Item    int64
	Episode int64 // the episode's id (kind episode)
	Work    int64
	Season  int
	Number  int
}

// LineWorkProgress reads a line's positions with their works; the work key is
// worked out here and not stored, so it is right after every change of a work.
func (s *Store) LineWorkProgress(ctx context.Context, userID int64) ([]WorkProgress, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.key, p.pos, p.dur, p.at, k.kind, COALESCE(i.id, 0), COALESCE(e.id, 0), COALESCE(i.work_id, 0), COALESCE(e.season, 0), COALESCE(e.episode, 0)
		FROM line_progress p
		CROSS JOIN LATERAL (SELECT split_part(p.key, ':', 1) AS kind,
			CASE WHEN p.key ~ '^(movie|episode|series):[0-9]{1,15}$' THEN split_part(p.key, ':', 2)::bigint END AS n) k
		LEFT JOIN vod_episodes e ON k.kind = 'episode' AND e.id = k.n - $3
		LEFT JOIN vod_items i ON i.id = CASE k.kind WHEN 'movie' THEN k.n - $2 WHEN 'series' THEN k.n ELSE e.item_id END
		WHERE p.user_id = $1 ORDER BY p.at DESC`, userID, MovieIDBase, EpisodeIDBase)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkProgress
	for rows.Next() {
		var p WorkProgress
		var pos, dur float32
		var at time.Time
		if err := rows.Scan(&p.Key, &pos, &dur, &at, &p.Kind, &p.Item, &p.Episode, &p.Work, &p.Season, &p.Number); err != nil {
			return nil, err
		}
		p.Pos, p.Dur, p.At = float64(pos), float64(dur), at.UnixMilli()
		out = append(out, p)
	}
	return out, rows.Err()
}

// WorkSlot is what a film (itemID) or an episode (of series itemID) is in its
// work: the work (0: the title is alone) and the episode's season and number.
func (s *Store) WorkSlot(ctx context.Context, itemID, episodeID int64) (work int64, season, number int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT COALESCE(i.work_id, 0), COALESCE(e.season, 0), COALESCE(e.episode, 0)
		FROM vod_items i LEFT JOIN vod_episodes e ON e.id = $2 AND e.item_id = i.id WHERE i.id = $1`, itemID, episodeID).Scan(&work, &season, &number)
	return work, season, number, mapErr(err)
}
