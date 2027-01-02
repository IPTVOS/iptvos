package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// StreamMove is a VOD stream moved into the library (#516, "Move to
// Movies"): the title it became, and the provider line it came from.
type StreamMove struct {
	StreamID   int64
	ItemID     int64
	EpisodeID  int64 // an episode stream: its episode of the series ItemID (0 = a film)
	ProviderID *int64
	ServerIDs  []int // the stream's load balancers: the title plays through them
}

// RecordStreamMoves keeps what moved streams became before they are deleted:
// the old id → title map (old links keep playing) and the provider on the
// title's file (the source badge, the provider's checks).
func (s *Store) RecordStreamMoves(ctx context.Context, moves []StreamMove) error {
	if len(moves) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	for _, m := range moves {
		var ep *int64
		if m.EpisodeID > 0 {
			ep = &m.EpisodeID
		}
		b.Queue(`INSERT INTO stream_moved (stream_id, item_id, episode_id) VALUES ($1, $2, $3)
			ON CONFLICT (stream_id) DO UPDATE SET item_id = EXCLUDED.item_id, episode_id = EXCLUDED.episode_id, moved_at = now()`, m.StreamID, m.ItemID, ep)
		// the provider and the servers go on the title's files (an episode: its own file)
		if m.ProviderID != nil {
			b.Queue(`UPDATE vod_files SET provider_id = $2 WHERE item_id = $1 AND ($3::bigint IS NULL OR episode_id = $3) AND provider_id IS NULL`, m.ItemID, *m.ProviderID, ep)
		}
		if len(m.ServerIDs) > 0 {
			b.Queue(`UPDATE vod_files SET server_ids = $2 WHERE item_id = $1 AND ($3::bigint IS NULL OR episode_id = $3) AND cardinality(server_ids) = 0`, m.ItemID, m.ServerIDs, ep)
		}
	}
	return s.pool.SendBatch(ctx, b).Close()
}

// MovedStream is the title a moved VOD stream became and, for an episode
// stream, its episode (0 = a film); ErrNotFound: the id never was a moved stream.
func (s *Store) MovedStream(ctx context.Context, streamID int64) (item, episode int64, err error) {
	var ep *int64
	err = s.pool.QueryRow(ctx, `SELECT item_id, episode_id FROM stream_moved WHERE stream_id = $1`, streamID).Scan(&item, &ep)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, ErrNotFound
	}
	if ep != nil {
		episode = *ep
	}
	return item, episode, err
}

// RemoteEpisodeFiles maps episode URLs of the series libraries to their series
// and episode: the episode streams that became them keep their old ids
// (RecordStreamMoves). Another library's only when the series
// was moved there: libraryID, where imports put them, goes first.
func (s *Store) RemoteEpisodeFiles(ctx context.Context, libraryID int, urls []string) (map[string][2]int64, error) {
	out := map[string][2]int64{}
	if len(urls) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ON (u) u, f.item_id, f.episode_id FROM vod_files f JOIN vod_items i ON i.id = f.item_id, unnest(ARRAY[f.source_url, f.playlist_url]) u
		WHERE u = ANY($1) AND u <> '' AND f.episode_id IS NOT NULL AND i.kind = 'series' ORDER BY u, i.library_id <> $2, f.id`, urls, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var u string
		var item, ep int64
		if err := rows.Scan(&u, &item, &ep); err != nil {
			return nil, err
		}
		out[u] = [2]int64{item, ep}
	}
	return out, rows.Err()
}

// MoveFilmsToEpisodes removes the films that are episodes by now: titles of
// one URL whose name an earlier version did not read as an episode ("Show S01
// EP02"), once an import has put that URL (urls) into a series. Their player
// ids, watch positions, statistics and programmes go to the episode. A film
// of another name, with a second source, of an adult library or an XUI import
// stays. How many went.
func (s *Store) MoveFilmsToEpisodes(ctx context.Context, libraryID int, urls []string) (int, error) {
	eps, err := s.RemoteEpisodeFiles(ctx, libraryID, urls)
	if err != nil || len(eps) == 0 {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	ids := make([]int64, 0, len(eps))
	for _, e := range eps {
		ids = append(ids, e[1])
	}
	number := map[int64][2]int{} // season and episode
	rows, err := tx.Query(ctx, `SELECT id, season, episode FROM vod_episodes WHERE id = ANY($1)`, ids)
	if err != nil {
		return 0, err
	}
	var id int64
	var season, episode int
	if _, err := pgx.ForEachRow(rows, []any{&id, &season, &episode}, func() error {
		number[id] = [2]int{season, episode}
		return nil
	}); err != nil {
		return 0, err
	}
	rows, err = tx.Query(ctx, `SELECT i.id, f.id, f.source_url, i.title, f.source_name FROM vod_files f JOIN vod_items i ON i.id = f.item_id JOIN vod_libraries l ON l.id = i.library_id
		WHERE f.source_url = ANY($1) AND f.root_id IS NULL AND f.playlist_url = '' AND NOT f.source_reused AND i.kind = 'movie' AND l.source = 'remote' AND NOT l.adult
			AND NOT EXISTS (SELECT 1 FROM vod_files o WHERE o.item_id = i.id AND o.id <> f.id)
			AND NOT EXISTS (SELECT 1 FROM xui_import_map m WHERE m.kind = 'movie' AND m.local_id = i.id) ORDER BY i.id`, urls)
	if err != nil {
		return 0, err
	}
	var films, files, series, episodes []int64
	var item, file int64
	var url, title, name string
	if _, err := pgx.ForEachRow(rows, []any{&item, &file, &url, &title, &name}, func() error {
		to := eps[url]
		for _, n := range []string{title, name} {
			if ep, ok := vodparse.EpisodeName(n); ok && number[to[1]][0] == ep.Season && slices.Contains(ep.Numbers(), number[to[1]][1]) {
				films, files, series, episodes = append(films, item), append(files, file), append(series, to[0]), append(episodes, to[1])
				break
			}
		}
		return nil
	}); err != nil || len(films) == 0 {
		return 0, err
	}
	const moved = ` FROM unnest($1::bigint[], $2::bigint[], $3::bigint[], $4::bigint[]) AS x(film, file, item, episode)`
	for _, q := range []string{
		`UPDATE stream_moved m SET item_id = x.item, episode_id = x.episode` + moved + ` WHERE m.item_id = x.film`,
		fmt.Sprintf(`INSERT INTO stream_moved (stream_id, item_id, episode_id) SELECT %d + x.film, x.item, x.episode`, MovieIDBase) + moved + `
			ON CONFLICT (stream_id) DO UPDATE SET item_id = EXCLUDED.item_id, episode_id = EXCLUDED.episode_id, moved_at = now()`,
		`INSERT INTO stat_vod (day, item_id, plays, minutes, peak) SELECT m.day, x.item, sum(m.plays), sum(m.minutes), max(m.peak)` + moved + `
			JOIN stat_vod m ON m.item_id = x.film GROUP BY m.day, x.item
			ON CONFLICT (day, item_id) DO UPDATE SET plays = stat_vod.plays + EXCLUDED.plays, minutes = stat_vod.minutes + EXCLUDED.minutes, peak = GREATEST(stat_vod.peak, EXCLUDED.peak)`,
		`UPDATE playout_items p SET item_id = x.item, episode_id = x.episode` + moved + ` WHERE p.item_id = x.film`,
		`UPDATE playout_items p SET file_id = n.id` + moved + ` JOIN vod_files o ON o.id = x.file JOIN vod_files n ON n.episode_id = x.episode AND n.source_url = o.source_url WHERE p.file_id = x.file`,
		fmt.Sprintf(`INSERT INTO line_progress (user_id, key, pos, dur, at) SELECT p.user_id, 'episode:' || (%d + x.episode), p.pos, p.dur, p.at`, EpisodeIDBase) + moved + fmt.Sprintf(`
			JOIN line_progress p ON p.key = 'movie:' || (%d + x.film) ON CONFLICT (user_id, key) DO NOTHING`, MovieIDBase),
		fmt.Sprintf(`DELETE FROM line_progress p USING (SELECT 'movie:' || (%d + x.film) AS key`, MovieIDBase) + moved + `) m WHERE p.key = m.key`,
		`DELETE FROM vod_items i USING (SELECT x.film` + moved + `) m WHERE i.id = m.film`,
	} {
		if _, err := tx.Exec(ctx, q, films, files, series, episodes); err != nil {
			return 0, mapErr(err)
		}
	}
	return len(films), mapErr(tx.Commit(ctx))
}

// StreamMoveBlocks are the VOD streams moveToMovies leaves as streams
// because a library title would lose something: a bouquet holding the stream
// itself (a title is only granted through its category), backup sources
// (a title has one URL). By stream id.
func (s *Store) StreamMoveBlocks(ctx context.Context) (inBouquet, backups map[int64]bool, err error) {
	inBouquet, backups = map[int64]bool{}, map[int64]bool{}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT bs.stream_id, 'b' FROM bouquet_streams bs JOIN streams s ON s.id = bs.stream_id AND s.stream_type = 'vod'
		UNION ALL SELECT DISTINCT ss.stream_id, 's' FROM stream_sources ss JOIN streams s ON s.id = ss.stream_id AND s.stream_type = 'vod'`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return nil, nil, err
		}
		if kind == "b" {
			inBouquet[id] = true
		} else {
			backups[id] = true
		}
	}
	return inBouquet, backups, rows.Err()
}

// LibraryLinks are the URLs of the library's films and episodes.
type LibraryLinks map[string][]libraryLink

type libraryLink struct {
	item    int64
	episode bool
	// set for a link the title may no longer have: the playlist gave its URL to
	// another film (SyncProviderFiles), or it was edited by hand
	was *providerFile
}

// has: the title still has the entry's URL as this film or episode, it is not
// another one's by now.
func (f libraryLink) has(e *ImportEntry) bool {
	return f.was == nil || f.was.name == e.Name || f.was.likeness(e, f.was.name) == sameTitle
}

// Film is the title that has a playlist entry's URL as this film (the oldest one).
func (l LibraryLinks) Film(e *ImportEntry) (int64, bool) {
	var item int64
	for _, f := range l[e.URL] {
		if f.episode || !f.has(e) {
			continue
		}
		if item == 0 || f.item < item {
			item = f.item
		}
	}
	return item, item > 0
}

// Has says whether the library has a playlist entry as a film or an episode.
func (l LibraryLinks) Has(e *ImportEntry) bool {
	return slices.ContainsFunc(l[e.URL], func(f libraryLink) bool { return f.has(e) })
}

// LibraryLinks are the URLs of remote files with their titles: a VOD stream
// whose film is in the library already joins that title instead of becoming
// a second one, and an import adds neither films nor episodes again.
func (s *Store) LibraryLinks(ctx context.Context) (LibraryLinks, error) {
	return libraryLinks(ctx, s.pool)
}

func libraryLinks(ctx context.Context, db interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}) (LibraryLinks, error) {
	rows, err := db.Query(ctx, `SELECT u, item_id, episode_id IS NOT NULL, CASE WHEN was THEN source_name ELSE '' END, CASE WHEN was THEN title ELSE '' END,
			CASE WHEN was THEN original_title ELSE '' END, CASE WHEN was THEN COALESCE(year, 0) ELSE 0 END,
			CASE WHEN was THEN COALESCE(episode_id, 0) ELSE 0 END, CASE WHEN was THEN COALESCE((SELECT season FROM vod_episodes e WHERE e.id = episode_id), 0) ELSE 0 END,
			CASE WHEN was THEN COALESCE((SELECT episode FROM vod_episodes e WHERE e.id = episode_id), 0) ELSE 0 END
		FROM (SELECT u, f.item_id, f.episode_id, f.source_name, i.title, i.original_title, i.year, f.source_name <> '' AND (f.source_missing_at IS NOT NULL OR u <> f.source_url) AS was
			FROM vod_files f JOIN vod_items i ON i.id = f.item_id, unnest(ARRAY[f.source_url, f.playlist_url]) u
			WHERE f.root_id IS NULL AND u <> '') x`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := LibraryLinks{}
	var was providerFile
	for rows.Next() {
		var u string
		var l libraryLink
		if err := rows.Scan(&u, &l.item, &l.episode, &was.name, &was.title, &was.original, &was.year, &was.episode, &was.season, &was.num); err != nil {
			return nil, err
		}
		if was.name != "" {
			w := was
			l.was = &w
		}
		out[u] = append(out[u], l)
	}
	return out, rows.Err()
}

// RemoteFileURLs are the addresses the library's films and episodes of
// providers play, or have from their playlist.
func (s *Store) RemoteFileURLs(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT u FROM vod_files f, unnest(ARRAY[f.source_url, f.playlist_url]) u WHERE f.root_id IS NULL AND u <> ''`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// VODStreamURLs are the addresses of the VOD streams: films that stayed one
// (and episodes not moved yet). of: only these (nil: all).
func (s *Store) VODStreamURLs(ctx context.Context, of []string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT source_url FROM streams WHERE stream_type = 'vod' AND ($1::text[] IS NULL OR source_url = ANY($1))`, of)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// TitleOfURLs maps the URLs that a film or episode of the library plays (or has
// from its playlist) to its title. A link the playlist gave to another film, or
// no longer has, is no title's.
func (s *Store) TitleOfURLs(ctx context.Context, urls []string) (map[string]ItemRef, error) {
	return s.titlesByURL(ctx, `u = ANY($1)`, urls)
}

// TitleURLsSince are those of the files that came, or got another URL, since at.
func (s *Store) TitleURLsSince(ctx context.Context, at time.Time) (map[string]ItemRef, error) {
	return s.titlesByURL(ctx, `GREATEST(f.added_at, f.source_at) >= $1`, at)
}

func (s *Store) titlesByURL(ctx context.Context, where string, arg any) (map[string]ItemRef, error) {
	rows, err := s.pool.Query(ctx, `SELECT u, i.id, i.title FROM vod_files f JOIN vod_items i ON i.id = f.item_id, unnest(ARRAY[f.source_url, f.playlist_url]) u
		WHERE f.root_id IS NULL AND u <> '' AND f.source_missing_at IS NULL AND `+where, arg)
	if err != nil {
		return nil, err
	}
	out := map[string]ItemRef{}
	var u string
	var t ItemRef
	_, err = pgx.ForEachRow(rows, []any{&u, &t.ID, &t.Title}, func() error { out[u] = t; return nil })
	return out, err
}

// VODStreamMark changes whenever a VOD stream comes, goes or is edited: how
// many there are, the newest id, the last change. RunVODLibrary moves them
// into the library when it changed.
func (s *Store) VODStreamMark(ctx context.Context) (string, error) {
	var n, last int64
	var changed string
	err := s.pool.QueryRow(ctx, `SELECT count(*), COALESCE(max(id), 0), COALESCE(max(updated_at)::text, '') FROM streams WHERE stream_type = 'vod'`).
		Scan(&n, &last, &changed)
	return fmt.Sprintf("%d/%d/%s", n, last, changed), err
}
