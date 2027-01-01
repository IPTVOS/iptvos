package store

import "context"

// The numbers of the VOD OS overview (admin/vodos.go).

// VODDay: titles added on a day, per kind.
type VODDay struct {
	Day    string `json:"day"`
	Movies int    `json:"movies"`
	Series int    `json:"series"`
}

// VODAddedPerDay: library titles added per day over the last days (by the
// calendar of tz), every day listed.
func (s *Store) VODAddedPerDay(ctx context.Context, days int, tz string) ([]VODDay, error) {
	rows, err := s.pool.Query(ctx, `SELECT d::date::text,
		count(i.id) FILTER (WHERE i.kind = 'movie'), count(i.id) FILTER (WHERE i.kind = 'series')
		FROM generate_series((now() AT TIME ZONE $2)::date - ($1 - 1), (now() AT TIME ZONE $2)::date, interval '1 day') d
		LEFT JOIN vod_items i ON (i.added_at AT TIME ZONE $2)::date = d::date
		GROUP BY d ORDER BY d`, days, tz)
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

// DuplicateMovies: movies with more than one file on the stream servers, and
// the bytes beyond the biggest file of each. Several URLs of a movie are its
// backups, no duplicates.
func (s *Store) DuplicateMovies(ctx context.Context) (movies int, extra int64) {
	_ = s.pool.QueryRow(ctx, `SELECT count(*), COALESCE(sum(total - biggest), 0)::bigint FROM (
		SELECT sum(f.size) AS total, max(f.size) AS biggest FROM engine_vod_files f JOIN vod_items i ON i.id = f.item_id
		WHERE i.kind = 'movie' AND f.state = 'ready' GROUP BY f.item_id HAVING count(*) > 1) d`).Scan(&movies, &extra)
	return
}

// SilentTitles: library titles of a kind (or with episodes) that have no
// source their provider still lists, and titles that do not play because the
// provider of all their sources is switched off.
func (s *Store) SilentTitles(ctx context.Context, kind string) (missing, off int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT
		(SELECT count(DISTINCT f.item_id) FROM vod_files f JOIN vod_items i ON i.id = f.item_id JOIN vod_libraries l ON l.id = i.library_id
			WHERE f.source_missing_at IS NOT NULL AND l.kind = $1 AND NOT l.adult AND NOT EXISTS (SELECT 1 FROM vod_files o
				WHERE o.item_id = f.item_id AND o.episode_id IS NOT DISTINCT FROM f.episode_id AND o.source_missing_at IS NULL)),
		(SELECT count(DISTINCT f.item_id) FROM providers p JOIN vod_files f ON f.provider_id = p.id JOIN vod_items i ON i.id = f.item_id JOIN vod_libraries l ON l.id = i.library_id
			WHERE NOT p.enabled AND l.kind = $1 AND NOT l.adult AND NOT EXISTS (SELECT 1 FROM vod_files o
				WHERE o.item_id = f.item_id AND (o.provider_id IS NULL OR o.provider_id IN (SELECT id FROM providers WHERE enabled))))`, kind).Scan(&missing, &off)
	return
}

// FaultyTitles counts the titles with a file of their own that is faulty (streamlink/vodfault.go).
func (s *Store) FaultyTitles(ctx context.Context, kind string) (n int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(DISTINCT i.id) FROM engine_vod_files f JOIN vod_items i ON i.id = f.item_id
		JOIN vod_libraries l ON l.id = i.library_id WHERE f.state = 'ready' AND f.fault <> '' AND l.kind = $1 AND NOT l.adult`, kind).Scan(&n)
	return
}
