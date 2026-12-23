package store

import "context"

// The numbers of the VOD OS overview (admin/vodos.go).

// VODDay: titles added on a day, per kind.
type VODDay struct {
	Day    string `json:"day"`
	Movies int    `json:"movies"`
	Series int    `json:"series"`
}

// VODAddedPerDay: library titles added per day over the last days (UTC), every day listed.
func (s *Store) VODAddedPerDay(ctx context.Context, days int) ([]VODDay, error) {
	rows, err := s.pool.Query(ctx, `SELECT d::date::text,
		count(i.id) FILTER (WHERE i.kind = 'movie'), count(i.id) FILTER (WHERE i.kind = 'series')
		FROM generate_series((now() AT TIME ZONE 'UTC')::date - ($1 - 1), (now() AT TIME ZONE 'UTC')::date, interval '1 day') d
		LEFT JOIN vod_items i ON (i.added_at AT TIME ZONE 'UTC')::date = d::date
		GROUP BY d ORDER BY d`, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VODDay{}
	for rows.Next() {
		var d VODDay
		if err := rows.Scan(&d.Day, &d.Movies, &d.Series); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// VODActivity: what is waiting: requests of lines and resellers.
type VODActivity struct {
	Requests int `json:"requests"` // waiting for a decision
}

func (s *Store) VODActivity(ctx context.Context) (VODActivity, error) {
	var a VODActivity
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM requests WHERE status = 'pending'`).Scan(&a.Requests)
	return a, err
}

// DuplicateMovies: movies with more than one file, and the bytes beyond the biggest file of each.
func (s *Store) DuplicateMovies(ctx context.Context) (movies int, extra int64) {
	_ = s.pool.QueryRow(ctx, `SELECT count(*), COALESCE(sum(total - biggest), 0)::bigint FROM (
		SELECT sum(f.size) AS total, max(f.size) AS biggest FROM vod_files f JOIN vod_items i ON i.id = f.item_id
		WHERE i.kind = 'movie' GROUP BY f.item_id HAVING count(*) > 1) d`).Scan(&movies, &extra)
	return
}
