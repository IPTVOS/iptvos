package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Map kinds (xui_import_map.kind).
const (
	XUIKindCategory = "category"
	XUIKindProvider = "provider"
	XUIKindEPG      = "epg"
	XUIKindStream   = "stream"
	XUIKindBouquet  = "bouquet"
	XUIKindLibrary  = "library" // XUI id XUILibraryMovies or XUILibrarySeries
	XUIKindMovie    = "movie"   // XUI stream id → vod_items.id
	XUIKindSeries   = "series"  // XUI series id → vod_items.id
	XUIKindEpisode  = "episode" // XUI stream id of the episode → vod_episodes.id
)

// XUIMapped is the record an XUI id of the given kind (movie, episode,
// stream) became here, for playing by an XUI id (migration 0148); the latest
// import first when several sources have the id. ErrNotFound: never imported.
func (s *Store) XUIMapped(ctx context.Context, kind string, xuiID int64) (int64, error) {
	ids, err := s.XUIMappedAll(ctx, kind, xuiID)
	if err != nil {
		return 0, err
	}
	return ids[0], nil
}

// XUIMappedAll is every record an XUI id of the kind became here (one per
// source, the latest import first). ErrNotFound: none.
func (s *Store) XUIMappedAll(ctx context.Context, kind string, xuiID int64) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT local_id FROM xui_import_map WHERE kind = $1 AND xui_id = $2
		ORDER BY import_id DESC NULLS LAST, source LIMIT 10`, kind, xuiID)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, ErrNotFound
	}
	return ids, nil
}
