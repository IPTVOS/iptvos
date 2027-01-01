package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// The lines by what they are now, counted in the database. They mean what
// auth.CheckAccount decides for one line: switched off or banned first, then
// ended, then paused with its owner; the rest plays. paused is
// auth.SuspendedOwner (nil: no owner's lines are paused).
const (
	lineOff   = `status IN ('disabled', 'banned')`
	lineEnded = `NOT (` + lineOff + `) AND exp_date < now()`
	lineRuns  = `NOT (` + lineOff + `) AND (exp_date IS NULL OR exp_date >= now())`
)

// LineCounts are the lines of a scope by state.
type LineCounts struct {
	Total, Trial, Active, Expired int
	Off                           int // switched off, banned or paused with their owner
}

// CountLines counts the lines of the owners (nil = all).
func (s *Store) CountLines(ctx context.Context, owners []int64, paused func(owner int64) bool) (LineCounts, error) {
	var c LineCounts
	rows, err := s.pool.Query(ctx, `SELECT COALESCE(owner_id, 0), count(*), count(*) FILTER (WHERE is_trial),
			count(*) FILTER (WHERE `+lineOff+`), count(*) FILTER (WHERE `+lineEnded+`), count(*) FILTER (WHERE `+lineRuns+`)
		FROM users WHERE $1::bigint[] IS NULL OR owner_id = ANY($1) GROUP BY 1`, owners)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var owner int64
		var total, trial, off, ended, runs int
		if err := rows.Scan(&owner, &total, &trial, &off, &ended, &runs); err != nil {
			return c, err
		}
		c.Total, c.Trial, c.Off, c.Expired = c.Total+total, c.Trial+trial, c.Off+off, c.Expired+ended
		if owner != 0 && paused != nil && paused(owner) {
			c.Off += runs
		} else {
			c.Active += runs
		}
	}
	return c, rows.Err()
}

// LineRef is a line in a list of a few.
type LineRef struct {
	ID       int64
	Username string
	ExpDate  *time.Time
	OwnerID  *int64
}

func (s *Store) lineRefs(ctx context.Context, where string, args ...any) ([]LineRef, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, username, exp_date, owner_id FROM users WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[LineRef])
}

// running leaves out the lines paused with their owner.
func running(list []LineRef, paused func(owner int64) bool) []LineRef {
	out := list[:0]
	for _, l := range list {
		if l.OwnerID == nil || paused == nil || !paused(*l.OwnerID) {
			out = append(out, l)
		}
	}
	return out
}

// LinesEnding are the running lines of the owners (nil = all) that end before t.
func (s *Store) LinesEnding(ctx context.Context, owners []int64, t time.Time, paused func(owner int64) bool) ([]LineRef, error) {
	list, err := s.lineRefs(ctx, lineRuns+` AND exp_date < $2 AND start_hours IS NULL AND ($1::bigint[] IS NULL OR owner_id = ANY($1))`, owners, t)
	return running(list, paused), err
}

// RunningLines are those of ids that run and belong to the owners (nil = all).
func (s *Store) RunningLines(ctx context.Context, owners, ids []int64, paused func(owner int64) bool) ([]LineRef, error) {
	list, err := s.lineRefs(ctx, lineRuns+` AND id = ANY($2) AND ($1::bigint[] IS NULL OR owner_id = ANY($1))`, owners, ids)
	return running(list, paused), err
}

// LinesOf are those of ids that belong to the owners (nil = all).
func (s *Store) LinesOf(ctx context.Context, owners, ids []int64) ([]LineRef, error) {
	return s.lineRefs(ctx, `id = ANY($2) AND ($1::bigint[] IS NULL OR owner_id = ANY($1))`, owners, ids)
}

// EndedLines are the lines that ended before t, only the test lines on demand.
func (s *Store) EndedLines(ctx context.Context, t time.Time, trials bool) ([]int64, error) {
	return s.streamIDs(ctx, `SELECT id FROM users WHERE `+lineEnded+` AND exp_date < $1 AND (is_trial OR NOT $2) ORDER BY id`, t, trials)
}

// ISPLockedLines are the lines locked to a provider by now.
func (s *Store) ISPLockedLines(ctx context.Context) ([]int64, error) {
	return s.streamIDs(ctx, `SELECT id FROM users WHERE isp_lock AND isp_asn <> 0 ORDER BY id`)
}

// ChannelToRun is a live channel that is switched on and not stopped.
type ChannelToRun struct {
	ID          int64
	ArchiveDays int
	Health      string // its health record ("" = none)
}

// ChannelsToRun in the order of the channel list.
func (s *Store) ChannelsToRun(ctx context.Context) ([]ChannelToRun, error) {
	rows, err := s.pool.Query(ctx, `SELECT s.id, s.archive_days, COALESCE(h.status, '') FROM streams s LEFT JOIN stream_health h ON h.stream_id = s.id
		WHERE s.enabled AND s.stream_type = 'live' AND s.stopped_at IS NULL ORDER BY s.sort_order, s.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ChannelToRun])
}

// NamedChannel is a channel's name and category.
type NamedChannel struct {
	ID       int64
	Name     string
	Category string
}

// StreamsOf are at most limit of the channels ids, in the order of the channel list.
func (s *Store) StreamsOf(ctx context.Context, ids []int64, limit int) ([]NamedChannel, error) {
	rows, err := s.pool.Query(ctx, `SELECT s.id, s.name, COALESCE(c.name, '') FROM streams s LEFT JOIN categories c ON c.id = s.category_id
		WHERE s.id = ANY($1) ORDER BY s.sort_order, s.id LIMIT $2`, ids, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[NamedChannel])
}
