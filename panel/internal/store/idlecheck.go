package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// DueCheck is a live channel that neither played nor was checked for a while.
type DueCheck struct {
	ID        int64
	Name      string
	Providers []int64 // of its sources, those that are on
	Dead      bool    // it did not work the last time
}

// DueChecks lists the channels last seen working or checked before t, those
// never seen first, then by how long ago. Left out: channels that are off or
// stopped, and those made of files.
func (s *Store) DueChecks(ctx context.Context, t time.Time) ([]DueCheck, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.name, ARRAY(SELECT DISTINCT p.id FROM providers p
			WHERE p.enabled AND (p.id = s.provider_id OR p.id IN (SELECT provider_id FROM stream_sources WHERE stream_id = s.id)) ORDER BY 1),
			COALESCE(h.status = 'dead', false)
		FROM streams s LEFT JOIN stream_health h ON h.stream_id = s.id
		WHERE s.enabled AND s.stopped_at IS NULL AND s.source_url <> '' AND s.source_url NOT LIKE 'playout:%'
			AND COALESCE(GREATEST(h.checked_at, h.ok_at), '-infinity') < $1
		ORDER BY GREATEST(h.checked_at, h.ok_at) NULLS FIRST, s.id`, t)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[DueCheck])
}
