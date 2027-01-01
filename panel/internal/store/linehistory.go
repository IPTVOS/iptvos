package store

import (
	"context"
	"strings"
	"time"
)

// Watched is what a line plays this minute: a live channel (StreamID) or a
// title of the library (ItemID, for a series with the episode).
type Watched struct {
	Line, StreamID, ItemID, EpisodeID int64
}

// historyGap: watching again after a longer pause is a new entry.
const historyGap = 3 * time.Minute

// notAdult is the SQL condition that a channel (stream > 0) or a title is not
// an adult one.
func notAdult(stream, item string) string {
	return strings.NewReplacer("$stream", stream, "$item", item).Replace(`
		(($stream > 0 AND NOT EXISTS (SELECT 1 FROM stream_categories sc JOIN categories c ON c.id = sc.category_id
		                               WHERE sc.stream_id = $stream AND c.is_adult))
		 OR ($stream = 0 AND $item > 0 AND NOT EXISTS (SELECT 1 FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id
		                                                WHERE i.id = $item AND l.adult)
		     AND NOT EXISTS (SELECT 1 FROM vod_item_categories ic JOIN categories c ON c.id = ic.category_id
		                      WHERE ic.item_id = $item AND c.is_adult)
		     -- an automatic category marked adult by hand: its genre's titles, for other rules the library's
		     AND NOT EXISTS (SELECT 1 FROM vod_items i JOIN categories c ON (c.auto_rule->>'library')::int = i.library_id
		                      WHERE i.id = $item AND c.is_adult
		                        AND (c.auto_rule->>'type' <> 'genre' OR (c.auto_rule->>'genre')::int = ANY (i.genre_ids)))))`)
}

// AddLineHistory notes what lines watch now: an entry that goes on is made
// longer, others begin. Adult channels and titles are left out.
func (s *Store) AddLineHistory(ctx context.Context, now time.Time, list []Watched) error {
	if len(list) == 0 {
		return nil
	}
	n := len(list)
	lines, streams, items, episodes := make([]int64, n), make([]int64, n), make([]int64, n), make([]int64, n)
	for i, w := range list {
		lines[i], streams[i], items[i], episodes[i] = w.Line, w.StreamID, w.ItemID, w.EpisodeID
	}
	_, err := s.pool.Exec(ctx, `
		WITH seen AS (
			SELECT DISTINCT x.line, x.stream, x.item, x.episode
			  FROM unnest($1::bigint[], $2::bigint[], $3::bigint[], $4::bigint[]) x(line, stream, item, episode)
			  JOIN users u ON u.id = x.line
			 WHERE `+notAdult("x.stream", "x.item")+`
		), longer AS (
			UPDATE line_history h SET last_seen = $5::timestamptz FROM seen
			 WHERE h.user_id = seen.line AND h.stream_id = seen.stream AND h.item_id = seen.item AND h.episode_id = seen.episode
			   AND h.last_seen >= $5::timestamptz - make_interval(secs => $6)
			RETURNING h.user_id, h.stream_id, h.item_id, h.episode_id
		)
		INSERT INTO line_history (user_id, stream_id, item_id, episode_id, started_at, last_seen)
		SELECT line, stream, item, episode, $5::timestamptz - interval '1 minute', $5::timestamptz FROM seen
		 WHERE NOT EXISTS (SELECT 1 FROM longer l WHERE l.user_id = seen.line AND l.stream_id = seen.stream
		                      AND l.item_id = seen.item AND l.episode_id = seen.episode)`,
		lines, streams, items, episodes, now, historyGap.Seconds())
	return mapErr(err)
}

// HistoryEntry is something a line watched; Name is "" when it was deleted since.
type HistoryEntry struct {
	Kind      string    `json:"kind"` // live | movie | episode
	ID        int64     `json:"id"`   // the channel, or the movie / series
	Name      string    `json:"name"`
	Season    int       `json:"season,omitempty"`
	Episode   int       `json:"episode,omitempty"`
	StartedAt time.Time `json:"started_at"`
	LastSeen  time.Time `json:"last_seen"`
	Minutes   int       `json:"minutes"`
}

// LineHistory returns what a line watched, newest first, without what was
// marked adult since.
func (s *Store) LineHistory(ctx context.Context, line int64, limit int) ([]HistoryEntry, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT CASE WHEN h.stream_id > 0 THEN 'live' WHEN h.episode_id > 0 THEN 'episode' ELSE 'movie' END,
		       CASE WHEN h.stream_id > 0 THEN h.stream_id ELSE h.item_id END,
		       COALESCE(s.name, i.title, ''), COALESCE(e.season, 0), COALESCE(e.episode, 0), h.started_at, h.last_seen,
		       GREATEST(1, round(extract(epoch FROM h.last_seen - h.started_at) / 60))::int
		  FROM line_history h
		  LEFT JOIN streams s ON s.id = h.stream_id
		  LEFT JOIN vod_items i ON i.id = h.item_id
		  LEFT JOIN vod_episodes e ON e.id = h.episode_id
		 WHERE h.user_id = $1 AND `+notAdult("h.stream_id", "h.item_id")+` ORDER BY h.started_at DESC, h.last_seen DESC LIMIT $2`, line, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HistoryEntry{}
	for rows.Next() {
		var e HistoryEntry
		if err := rows.Scan(&e.Kind, &e.ID, &e.Name, &e.Season, &e.Episode, &e.StartedAt, &e.LastSeen, &e.Minutes); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
