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
// stopped, those made of files or read by each viewer, and those whose
// sources all belong to providers that are off. id: only this channel (0: all).
func (s *Store) DueChecks(ctx context.Context, t time.Time, id int64) ([]DueCheck, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.name, ARRAY(SELECT DISTINCT p.id FROM providers p
			WHERE p.enabled AND (p.id = s.provider_id OR p.id IN (SELECT provider_id FROM stream_sources WHERE stream_id = s.id)) ORDER BY 1),
			COALESCE(h.status = 'dead', false)
		FROM streams s LEFT JOIN stream_health h ON h.stream_id = s.id
		WHERE ($2 = 0 OR s.id = $2) AND s.stream_type = 'live' AND s.enabled AND s.stopped_at IS NULL AND s.source_url <> '' AND s.source_url NOT LIKE 'playout:%' AND s.source_url NOT LIKE 'ingest:%'
			AND NOT COALESCE((s.engine_options->>'direct_source')::boolean, false) AND NOT COALESCE((s.engine_options->>'direct_stream')::boolean, false)
			AND EXISTS (SELECT 1 FROM (SELECT s.provider_id UNION ALL SELECT provider_id FROM stream_sources WHERE stream_id = s.id) x
				LEFT JOIN providers p ON p.id = x.provider_id WHERE p.enabled IS DISTINCT FROM false)
			AND COALESCE(GREATEST(h.checked_at, h.ok_at), '-infinity') < $1
		ORDER BY GREATEST(h.checked_at, h.ok_at) NULLS FIRST, s.id`, t, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[DueCheck])
}

// CheckFailed notes that a check found channel id broken, to be told.
func (s *Store) CheckFailed(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE stream_health SET check_failed_at = now() WHERE stream_id = $1`, id)
	return err
}

// FailedCheck is a channel a check found broken that the team has not heard of.
type FailedCheck struct {
	ID   int64
	Name string
	At   time.Time
}

// FailedChecks lists them, the first found first. A channel that works again
// is none any more (HealthOK).
func (s *Store) FailedChecks(ctx context.Context) ([]FailedCheck, error) {
	rows, err := s.pool.Query(ctx, `SELECT s.id, s.name, h.check_failed_at FROM stream_health h JOIN streams s ON s.id = h.stream_id
		WHERE h.check_failed_at IS NOT NULL AND s.enabled AND s.stopped_at IS NULL ORDER BY h.check_failed_at, s.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[FailedCheck])
}

// ChecksTold marks the failed checks of ids as told.
func (s *Store) ChecksTold(ctx context.Context, ids []int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE stream_health SET check_failed_at = NULL WHERE stream_id = ANY($1)`, ids)
	return err
}
