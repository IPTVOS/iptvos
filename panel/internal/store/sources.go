package store

import (
	"context"
	"strings"
)

// StreamSource is a backup source of a channel. The main source stays in
// streams.source_url; backups are tried in order when it fails.
type StreamSource struct {
	ID         int64  `json:"id"`
	URL        string `json:"source_url"`
	ProviderID *int64 `json:"provider_id"`
	// HLSMaxBandwidth: the highest HLS variant bandwidth for the 2.0 stream
	// servers (bits/s; nil or 0: the highest).
	HLSMaxBandwidth *int64 `json:"hls_max_bandwidth"`
}

// StreamSources returns the backup sources of a stream in order.
func (s *Store) StreamSources(ctx context.Context, streamID int64) ([]StreamSource, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, source_url, provider_id, hls_max_bandwidth FROM stream_sources
		WHERE stream_id = $1 ORDER BY sort_order, id`, streamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StreamSource{}
	for rows.Next() {
		var src StreamSource
		if err := rows.Scan(&src.ID, &src.URL, &src.ProviderID, &src.HLSMaxBandwidth); err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

// BackupCounts maps stream ids to their number of backup sources.
func (s *Store) BackupCounts(ctx context.Context) (map[int64]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT stream_id, count(*) FROM stream_sources GROUP BY stream_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// SetStreamSources replaces the backup sources of a stream (order = list order).
func (s *Store) SetStreamSources(ctx context.Context, streamID int64, list []StreamSource) ([]StreamSource, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM streams WHERE id = $1)`, streamID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	if _, err := tx.Exec(ctx, `DELETE FROM stream_sources WHERE stream_id = $1`, streamID); err != nil {
		return nil, err
	}
	for i, src := range list {
		if _, err := tx.Exec(ctx, `INSERT INTO stream_sources (stream_id, sort_order, source_url, provider_id, hls_max_bandwidth)
			VALUES ($1, $2, $3, $4, NULLIF($5::bigint, 0))`, streamID, i, strings.TrimSpace(src.URL), src.ProviderID, src.HLSMaxBandwidth); err != nil {
			return nil, mapErr(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.StreamSources(ctx, streamID)
}
