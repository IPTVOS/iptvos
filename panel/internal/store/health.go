package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// StreamHealth is the health record of a channel (see package streamhealth).
type StreamHealth struct {
	StreamID     int64      `json:"stream_id"`
	Status       string     `json:"status"` // ok | backup | failing | dead
	Fails        int        `json:"fails"`
	CheckedAt    *time.Time `json:"checked_at"`
	OKAt         *time.Time `json:"ok_at"`
	FailAt       *time.Time `json:"fail_at"`
	LastError    string     `json:"last_error"`
	AutoDisabled bool       `json:"auto_disabled"`
}

// ListStreamHealth returns every health record.
func (s *Store) ListStreamHealth(ctx context.Context) ([]StreamHealth, error) {
	rows, err := s.pool.Query(ctx, `SELECT stream_id, status, fails, checked_at, ok_at, fail_at, last_error, auto_disabled FROM stream_health`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StreamHealth{}
	for rows.Next() {
		var h StreamHealth
		if err := rows.Scan(&h.StreamID, &h.Status, &h.Fails, &h.CheckedAt, &h.OKAt, &h.FailAt, &h.LastError, &h.AutoDisabled); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// StreamHealthOf returns one record (nil when the channel has none yet).
func (s *Store) StreamHealthOf(ctx context.Context, id int64) (*StreamHealth, error) {
	var h StreamHealth
	err := s.pool.QueryRow(ctx, `SELECT stream_id, status, fails, checked_at, ok_at, fail_at, last_error, auto_disabled
		FROM stream_health WHERE stream_id = $1`, id).Scan(&h.StreamID, &h.Status, &h.Fails, &h.CheckedAt, &h.OKAt, &h.FailAt, &h.LastError, &h.AutoDisabled)
	if err != nil {
		if errors.Is(mapErr(err), ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &h, nil
}

// HealthOK records that channels are working (running channels, passed
// checks). checked marks a check; status is ok or backup. It returns the
// ones whose outage (OpenOutage) ends with it.
func (s *Store) HealthOK(ctx context.Context, ids []int64, status string, checked bool) (back []int64, err error) {
	if len(ids) == 0 {
		return nil, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if back, err = endOutages(ctx, tx, `stream_id = ANY($1)`, ids); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO stream_health (stream_id, status, fails, ok_at, checked_at)
		SELECT id, $2, 0, now(), CASE WHEN $3 THEN now() END FROM streams WHERE id = ANY($1) -- one may be deleted meanwhile
		ON CONFLICT (stream_id) DO UPDATE SET status = $2, fails = 0, ok_at = now(),
			checked_at = CASE WHEN $3 THEN now() ELSE stream_health.checked_at END,
			last_error = CASE WHEN $2 = 'ok' THEN '' ELSE stream_health.last_error END, check_failed_at = NULL`, ids, status, checked)
	if err != nil {
		return nil, err
	}
	return back, tx.Commit(ctx)
}

// streamIdle: channel h.stream_id is not to run: it was stopped or disabled, or
// every source it has is a disabled provider's.
const streamIdle = `EXISTS (SELECT 1 FROM streams s WHERE s.id = h.stream_id AND (NOT s.enabled OR s.stopped_at IS NOT NULL
	OR NOT EXISTS (SELECT 1 FROM (SELECT s.source_url, s.provider_id
			UNION ALL SELECT ss.source_url, ss.provider_id FROM stream_sources ss WHERE ss.stream_id = s.id) x
		LEFT JOIN providers p ON p.id = x.provider_id WHERE x.source_url <> '' AND p.enabled IS DISTINCT FROM false)))`

// OpenOutage opens channel id's outage (opened), unless one is open already
// (its alarm went out). down: it has one; a channel that is not to run gets
// none. The channel has a health record.
func (s *Store) OpenOutage(ctx context.Context, id int64) (down, opened bool, err error) {
	err = s.pool.QueryRow(ctx, `WITH was AS (SELECT stream_id, down_since FROM stream_health WHERE stream_id = $1 FOR UPDATE)
		UPDATE stream_health h SET down_since = COALESCE(was.down_since, now()) FROM was
		WHERE h.stream_id = was.stream_id AND NOT `+streamIdle+` RETURNING was.down_since IS NULL`, id).Scan(&opened)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	return err == nil, opened, err
}

// EndIdleOutages ends the outages of channels that are not to run: nothing
// plays them again by itself. It returns them.
func (s *Store) EndIdleOutages(ctx context.Context) ([]int64, error) {
	return endOutages(ctx, s.pool, streamIdle)
}

// DeletedOutages returns the open incidents of channels that were deleted
// during their outage: the channels' ids and names.
func (s *Store) DeletedOutages(ctx context.Context) (map[int64]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT substr(key, 8)::bigint, COALESCE(args->>'streams', '') FROM ops_incidents i
		WHERE state <> 'resolved' AND key ~ '^stream:[0-9]{1,18}$' 
			AND NOT EXISTS (SELECT 1 FROM streams s WHERE s.id = CASE WHEN i.key ~ '^stream:[0-9]{1,18}$' THEN substr(i.key, 8)::bigint END)`)
	if err != nil {
		return nil, err
	}
	out := map[int64]string{}
	var id int64
	var name string
	_, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error { out[id] = name; return nil })
	return out, err
}

// OpenOutages returns the channels with an open outage and their names.
func (s *Store) OpenOutages(ctx context.Context) (map[int64]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT s.id, s.name FROM stream_health h JOIN streams s ON s.id = h.stream_id WHERE h.down_since IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	out := map[int64]string{}
	var id int64
	var name string
	_, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error { out[id] = name; return nil })
	return out, err
}

// StreamsGone returns which of ids are no channels any more.
func (s *Store) StreamsGone(ctx context.Context, ids []int64) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT i FROM unnest($1::bigint[]) i WHERE NOT EXISTS (SELECT 1 FROM streams s WHERE s.id = i)`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// EndQuietOutages ends the outages without a failure for after.
func (s *Store) EndQuietOutages(ctx context.Context, after time.Duration) ([]int64, error) {
	return endOutages(ctx, s.pool, `fail_at < now() - $1::interval`, after)
}

func endOutages(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, where string, args ...any) ([]int64, error) {
	rows, err := q.Query(ctx, `UPDATE stream_health h SET down_since = NULL WHERE down_since IS NOT NULL AND `+where+` RETURNING stream_id`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// HealthFailed records n failures and returns the new record. A channel is
// dead after deadAfter failures in a row (0: now), failing before. A check
// that fails during an outage is no new failure of it: the outage ends, and
// the next one alarms, by what the channel's viewers meet.
func (s *Store) HealthFailed(ctx context.Context, id int64, msg string, checked bool, n, deadAfter int) (*StreamHealth, error) {
	var h StreamHealth
	err := s.pool.QueryRow(ctx, `
		INSERT INTO stream_health (stream_id, status, fails, fail_at, checked_at, last_error)
		VALUES ($1, CASE WHEN $5::int >= $4 THEN 'dead' ELSE 'failing' END, $5, now(), CASE WHEN $3 THEN now() END, $2)
		ON CONFLICT (stream_id) DO UPDATE SET fails = stream_health.fails + $5,
			fail_at = CASE WHEN $3 AND stream_health.down_since IS NOT NULL THEN stream_health.fail_at ELSE now() END, last_error = $2,
			checked_at = CASE WHEN $3 THEN now() ELSE stream_health.checked_at END,
			status = CASE WHEN stream_health.fails + $5 >= $4 THEN 'dead' ELSE 'failing' END
		RETURNING stream_id, status, fails, checked_at, ok_at, fail_at, last_error, auto_disabled`, id, msg, checked, deadAfter, n).
		Scan(&h.StreamID, &h.Status, &h.Fails, &h.CheckedAt, &h.OKAt, &h.FailAt, &h.LastError, &h.AutoDisabled)
	return &h, err
}

// StreamNamesBySlug maps slugs to the channels' names.
func (s *Store) StreamNamesBySlug(ctx context.Context, slugs []string) (map[string]string, error) {
	out := map[string]string{}
	if len(slugs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT stream_slug, name FROM streams WHERE stream_slug = ANY($1)`, slugs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var slug, name string
		if err := rows.Scan(&slug, &name); err != nil {
			return nil, err
		}
		out[slug] = name
	}
	return out, rows.Err()
}

// StreamIDsBySlug maps slugs to stream ids.
func (s *Store) StreamIDsBySlug(ctx context.Context, slugs []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(slugs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT stream_slug, id FROM streams WHERE stream_slug = ANY($1)`, slugs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var slug string
		var id int64
		if err := rows.Scan(&slug, &id); err != nil {
			return nil, err
		}
		out[slug] = id
	}
	return out, rows.Err()
}

// RecordFailure logs one failed ingest of a channel.
func (s *Store) RecordFailure(ctx context.Context, id int64, source int) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO stream_failures (stream_id, source) VALUES ($1, $2)`, id, source)
	return err
}

// FailureCounts returns failed ingests per channel since t.
func (s *Store) FailureCounts(ctx context.Context, since time.Time) (map[int64]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT stream_id, count(*) FROM stream_failures WHERE at > $1 GROUP BY stream_id`, since)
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

// PruneFailures deletes failures older than t.
func (s *Store) PruneFailures(ctx context.Context, before time.Time) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM stream_failures WHERE at < $1`, before)
	return err
}

// StreamQuality is a running channel's quality problem (package streamhealth
// derives it from the delivery hubs); a channel without problems has no row.
type StreamQuality struct {
	StreamID     int64     `json:"stream_id"`
	Frozen       bool      `json:"frozen"`
	NoAudio      bool      `json:"no_audio"`
	Loops        int       `json:"loops"`
	LowBitrate   bool      `json:"low_bitrate"`
	ProblemSince time.Time `json:"problem_since"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Same reports whether the flags are equal (the timestamps do not count).
func (q StreamQuality) Same(o StreamQuality) bool {
	return q.Frozen == o.Frozen && q.NoAudio == o.NoAudio && q.Loops == o.Loops && q.LowBitrate == o.LowBitrate
}

// HealthNote writes a note into a channel's health record (last_error)
// without touching its status, e.g. "restarted: frozen".
func (s *Store) HealthNote(ctx context.Context, id int64, note string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO stream_health (stream_id, status, fails, last_error) VALUES ($1, 'ok', 0, $2)
		ON CONFLICT (stream_id) DO UPDATE SET last_error = $2`, id, note)
	return err
}
