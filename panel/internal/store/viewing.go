package store

import (
	"context"
	"fmt"
	"time"
)

// ---- viewing statistics: rankings of channels and titles -----------------------------

// AddVODPlay counts a play of a movie or series (episode plays count for their series).
func (s *Store) AddVODPlay(ctx context.Context, day time.Time, itemID int64) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO stat_vod (day, item_id, plays) VALUES ($1::date, $2, 1)
		ON CONFLICT (day, item_id) DO UPDATE SET plays = stat_vod.plays + 1`, day, itemID)
	return err
}

// AddVODMinutes adds watch minutes per title (movie, or the series of an
// episode) for a day and keeps the peak of viewers at once.
func (s *Store) AddVODMinutes(ctx context.Context, day time.Time, minutes, peaks map[int64]int) error {
	for id, m := range minutes {
		if _, err := s.pool.Exec(ctx, `INSERT INTO stat_vod (day, item_id, minutes, peak)
			SELECT $1::date, id, $3, $4 FROM vod_items WHERE id = $2
			ON CONFLICT (day, item_id) DO UPDATE SET minutes = stat_vod.minutes + EXCLUDED.minutes,
				peak = GREATEST(stat_vod.peak, EXCLUDED.peak)`, day, id, m, peaks[id]); err != nil {
			return err
		}
	}
	return nil
}

// VODNames names movies and episodes for the connection list: titles by
// item id, and "Series · S01E02" by episode id.
func (s *Store) VODNames(ctx context.Context, items, episodes []int64) (map[int64]string, map[int64]string, error) {
	titles, eps := map[int64]string{}, map[int64]string{}
	if len(items) > 0 {
		rows, err := s.pool.Query(ctx, `SELECT id, title FROM vod_items WHERE id = ANY($1)`, items)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			var id int64
			var t string
			if err := rows.Scan(&id, &t); err != nil {
				rows.Close()
				return nil, nil, err
			}
			titles[id] = t
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, nil, err
		}
	}
	if len(episodes) > 0 {
		rows, err := s.pool.Query(ctx, `SELECT e.id, i.title, e.season, e.episode, e.title FROM vod_episodes e
			JOIN vod_items i ON i.id = e.item_id WHERE e.id = ANY($1)`, episodes)
		if err != nil {
			return nil, nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var series, title string
			var season, ep int
			if err := rows.Scan(&id, &series, &season, &ep, &title); err != nil {
				return nil, nil, err
			}
			eps[id] = EpisodeLabel(series, season, ep, title)
		}
		if err := rows.Err(); err != nil {
			return nil, nil, err
		}
	}
	return titles, eps, nil
}

// EpisodeLabel: "Series · S01E02" (the episode's title after a dash when it has one).
func EpisodeLabel(series string, season, episode int, title string) string {
	out := fmt.Sprintf("%s · S%02dE%02d", series, season, episode)
	if title != "" {
		out += " – " + title
	}
	return out
}

// EpisodeSeason is the series an episode belongs to and its season number.
func (s *Store) EpisodeSeason(ctx context.Context, episodeID int64) (item int64, season int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT item_id, season FROM vod_episodes WHERE id = $1`, episodeID).Scan(&item, &season)
	return item, season, mapErr(err)
}

// EpisodeItemID returns the series of an episode.
func (s *Store) EpisodeItemID(ctx context.Context, episodeID int64) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `SELECT item_id FROM vod_episodes WHERE id = $1`, episodeID).Scan(&id)
	return id, mapErr(err)
}

// RankRow is a channel or title in a ranking.
type RankRow struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Logo         string `json:"logo"`
	Slug         string `json:"slug,omitempty"` // channels
	Minutes      int    `json:"minutes"`        // viewer minutes
	Peak         int    `json:"peak"`           // most viewers at once
	Starts       int    `json:"starts"`         // channel starts / title plays
	Enabled      bool   `json:"enabled"`
	Unique       int64  `json:"unique"`                  // distinct lines (filled by the caller)
	Daily        []int  `json:"daily"`                   // minutes (channels) or plays (titles) per day, oldest first
	MinutesDaily []int  `json:"minutes_daily,omitempty"` // titles: watch minutes per day, oldest first
}

// RankStreams ranks channels of a kind (live | playout | vod_stream) since a
// day by viewer minutes; asc lists the least watched first (unwatched ones too).
func (s *Store) RankStreams(ctx context.Context, kind string, since time.Time, asc bool, limit int) ([]RankRow, error) {
	filter := `st.stream_type = 'live' AND st.source_url NOT LIKE 'playout:%'`
	switch kind {
	case "playout":
		filter = `st.source_url LIKE 'playout:%'`
	case "vod_stream":
		filter = `st.stream_type = 'vod'`
	}
	order, watched := "DESC", " AND (d.m > 0 OR d.s > 0)" // the top list only has watched ones
	if asc {
		order, watched = "ASC", ""
	}
	rows, err := s.pool.Query(ctx, `WITH d AS (
			SELECT stream_id, sum(viewer_minutes)::int AS m, max(peak) AS p, sum(starts)::int AS s
			FROM stat_channels WHERE day >= $1::date GROUP BY stream_id)
		SELECT st.id, st.name, st.logo_url, st.stream_slug, st.enabled, COALESCE(d.m, 0), COALESCE(d.p, 0), COALESCE(d.s, 0)
		FROM streams st LEFT JOIN d ON d.stream_id = st.id
		WHERE `+filter+watched+`
		ORDER BY 6 `+order+`, 8 `+order+`, st.name LIMIT $2`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RankRow{}
	for rows.Next() {
		var r RankRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Logo, &r.Slug, &r.Enabled, &r.Minutes, &r.Peak, &r.Starts); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RankVOD ranks movies or series since a day by plays (byTime: by watch
// minutes); asc lists the least watched first (unwatched ones too).
func (s *Store) RankVOD(ctx context.Context, kind string, since time.Time, asc, byTime bool, limit int) ([]RankRow, error) {
	order, watched := "DESC", " AND (d.n > 0 OR d.m > 0)"
	if asc {
		order, watched = "ASC", ""
	}
	sortBy := "4 " + order + ", 5 " + order
	if byTime {
		sortBy = "5 " + order + ", 4 " + order
	}
	rows, err := s.pool.Query(ctx, `WITH d AS (SELECT item_id, sum(plays)::int AS n, sum(minutes)::int AS m, max(peak) AS p
			FROM stat_vod WHERE day >= $1::date GROUP BY item_id)
		SELECT i.id, i.title, i.poster, COALESCE(d.n, 0), COALESCE(d.m, 0), COALESCE(d.p, 0), l.enabled
		FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id LEFT JOIN d ON d.item_id = i.id
		WHERE i.kind = $3 AND EXISTS (SELECT 1 FROM vod_files f WHERE f.item_id = i.id
		                              OR f.episode_id IN (SELECT e.id FROM vod_episodes e WHERE e.item_id = i.id))`+watched+`
		ORDER BY `+sortBy+`, i.title LIMIT $2`, since, limit, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RankRow{}
	for rows.Next() {
		var r RankRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Logo, &r.Starts, &r.Minutes, &r.Peak, &r.Enabled); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DailyCounts fills each row's daily values (minutes for channels, plays for
// titles) from since to today.
func (s *Store) DailyCounts(ctx context.Context, rows []RankRow, vod bool, since time.Time, days int) error {
	if len(rows) == 0 {
		return nil
	}
	ids := make([]int64, len(rows))
	idx := make(map[int64]int, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
		idx[r.ID] = i
		rows[i].Daily = make([]int, days)
	}
	q := `SELECT stream_id, day, viewer_minutes, 0 FROM stat_channels WHERE stream_id = ANY($1) AND day >= $2::date`
	if vod {
		q = `SELECT item_id, day, plays, minutes FROM stat_vod WHERE item_id = ANY($1) AND day >= $2::date`
		for i := range rows {
			rows[i].MinutesDaily = make([]int, days)
		}
	}
	res, err := s.pool.Query(ctx, q, ids, since)
	if err != nil {
		return err
	}
	defer res.Close()
	start := time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, time.UTC)
	for res.Next() {
		var id int64
		var day time.Time
		var n, m int
		if err := res.Scan(&id, &day, &n, &m); err != nil {
			return err
		}
		if d := int(day.Sub(start).Hours() / 24); d >= 0 && d < days {
			rows[idx[id]].Daily[d] += n
			if vod {
				rows[idx[id]].MinutesDaily[d] += m
			}
		}
	}
	return res.Err()
}
