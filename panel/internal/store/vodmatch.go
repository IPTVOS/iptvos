package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// MatchOverride: a file put under a title by hand.
type MatchOverride struct {
	TMDB    int
	Season  int // -1 = not an episode
	Episode int
	// Adult Content: named by hand, no TMDB title behind it.
	Folder  string
	Year    int
	EpTitle string
	EpDate  *time.Time
}

// MatchOverrides of a folder, by relative path.
func (s *Store) MatchOverrides(ctx context.Context, rootID int) (map[string]MatchOverride, error) {
	rows, err := s.pool.Query(ctx, `SELECT rel_path, tmdb_id, season, episode, folder, year, ep_title, ep_date FROM vod_match_overrides WHERE root_id = $1`, rootID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]MatchOverride{}
	for rows.Next() {
		var p string
		var m MatchOverride
		if err := rows.Scan(&p, &m.TMDB, &m.Season, &m.Episode, &m.Folder, &m.Year, &m.EpTitle, &m.EpDate); err != nil {
			return nil, err
		}
		out[p] = m
	}
	return out, rows.Err()
}

func (s *Store) SaveMatchOverride(ctx context.Context, rootID int, relPath string, m MatchOverride, by string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO vod_match_overrides (root_id, rel_path, tmdb_id, season, episode, created_by, folder, year, ep_title, ep_date) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (root_id, rel_path) DO UPDATE SET tmdb_id = EXCLUDED.tmdb_id, season = EXCLUDED.season, episode = EXCLUDED.episode,
		created_by = EXCLUDED.created_by, created_at = now(), folder = EXCLUDED.folder, year = EXCLUDED.year, ep_title = EXCLUDED.ep_title, ep_date = EXCLUDED.ep_date`,
		rootID, relPath, m.TMDB, m.Season, m.Episode, by, m.Folder, m.Year, m.EpTitle, m.EpDate)
	return err
}

// FileRef: where a file is and what it was when last listed.
type FileRef struct {
	RootID  int
	RelPath string
	Size    int64
	MTime   int64
}

func (s *Store) FileRefByID(ctx context.Context, id int64) (*FileRef, error) {
	var f FileRef
	err := s.pool.QueryRow(ctx, `SELECT root_id, rel_path, size, mtime FROM vod_files WHERE id = $1`, id).Scan(&f.RootID, &f.RelPath, &f.Size, &f.MTime)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &f, err
}

// ItemFolderByTMDB: the folder key of the library's item for a TMDB id ("" = none yet).
func (s *Store) ItemFolderByTMDB(ctx context.Context, libraryID, tmdbID int) (string, string) {
	var folder, title string
	_ = s.pool.QueryRow(ctx, `SELECT folder, title FROM vod_items WHERE library_id = $1 AND tmdb_id = $2 ORDER BY id LIMIT 1`, libraryID, tmdbID).Scan(&folder, &title)
	return folder, title
}
