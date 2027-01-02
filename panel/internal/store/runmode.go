package store

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
)

// A live channel's mode, run_mode in the API. It has no column of its own:
//
//   - live: runs all the time, also without viewers
//     (ChannelOptions.KeepRunning, with its two times where it has some);
//   - on_demand: starts with its first viewer and stops when nobody watches;
//   - stopped: streams.stopped_at; does not start until the mode is another
//     one or Start ends it. The stop leaves KeepRunning as it is, so Start
//     brings the channel back in the mode it had.
//
// A channel with catch-up (and with it the Minute Delay) or one sent to other
// platforms runs all the time whatever KeepRunning says: it reads as live and
// cannot be set to on demand (Stream.RunHeld says why).
const (
	RunLive     = "live"
	RunOnDemand = "on_demand"
	RunStopped  = "stopped"
)

// Why a channel cannot be on demand (Stream.RunHeld).
const (
	RunHeldCatchup = "catchup"
	RunHeldPush    = "push"
)

// RunModes are the modes, the default of a new channel first.
var RunModes = []string{RunOnDemand, RunLive, RunStopped}

// ValidRunMode tells whether m is a mode.
func ValidRunMode(m string) bool { return slices.Contains(RunModes, m) }

// Why a channel cannot take a mode.
var (
	ErrRunModeCatchup = errors.New("a channel with catch-up runs all the time")
	ErrRunModePush    = errors.New("a channel sent to other platforms runs all the time")
	ErrRunModeDirect  = errors.New("a direct stream has no channel to keep running")
	ErrRunModeType    = errors.New("only a live channel has a mode")
)

// runHeld is why a channel runs all the time whatever its options say ("": it does not).
func runHeld(o ChannelOptions, archiveDays int, pushed bool) string {
	switch {
	case archiveDays > 0 && o.Recorded():
		return RunHeldCatchup
	case pushed && !o.DirectStream:
		return RunHeldPush
	}
	return ""
}

// runModeOf is a live channel's mode.
func runModeOf(o ChannelOptions, held string, stopped bool) string {
	switch {
	case stopped:
		return RunStopped
	case held != "" || o.KeepRunning && !o.DirectStream:
		return RunLive
	}
	return RunOnDemand
}

// runModeError is why a channel cannot be set to mode (nil: it can).
func runModeError(mode, streamType, held string, o ChannelOptions) error {
	switch {
	case streamType != "live":
		return ErrRunModeType
	case mode == RunLive && o.DirectStream:
		return ErrRunModeDirect
	case mode == RunOnDemand && held == RunHeldCatchup:
		return ErrRunModeCatchup
	case mode == RunOnDemand && held == RunHeldPush:
		return ErrRunModePush
	}
	return nil
}

// RunTimes are the two times of the day a live channel is kept running
// between (nil in a change: they stay; both empty: all day).
type RunTimes struct{ From, To string }

// RunModeRow is what a change of the mode reads of a channel.
type RunModeRow struct {
	ID         int64
	Name       string
	StreamType string
	Options    ChannelOptions
	Mode, Held string
	ProviderID int64 // 0: none
}

// Error is why the channel cannot be set to mode.
func (r RunModeRow) Error(mode string) error {
	return runModeError(mode, r.StreamType, r.Held, r.Options)
}

// Changes tells whether setting mode (and times) changes the channel. One
// that is live by its catch-up alone changes too: it stays live without it.
func (r RunModeRow) Changes(mode string, times *RunTimes) bool {
	if r.Mode != mode {
		return true
	}
	return mode == RunLive && (!r.Options.KeepRunning || times != nil && (times.From != r.Options.KeepFrom || times.To != r.Options.KeepTo))
}

const channelPushed = `EXISTS (SELECT 1 FROM engine_channel_pushes cp WHERE cp.stream_id = s.id AND cp.enabled)`

type rowsQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func runModeRows(ctx context.Context, q rowsQuerier, ids []int64, lock string) ([]RunModeRow, error) {
	rows, err := q.Query(ctx, `SELECT s.id, s.name, s.stream_type, s.engine_options, s.archive_days, s.stopped_at IS NOT NULL, COALESCE(s.provider_id, 0), `+channelPushed+`
		FROM streams s WHERE s.id = ANY($1) ORDER BY s.id`+lock, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (RunModeRow, error) {
		var r RunModeRow
		var days int
		var stopped, pushed bool
		err := row.Scan(&r.ID, &r.Name, &r.StreamType, &r.Options, &days, &stopped, &r.ProviderID, &pushed)
		if r.StreamType == "live" {
			r.Held = runHeld(r.Options, days, pushed)
			r.Mode = runModeOf(r.Options, r.Held, stopped)
		}
		return r, err
	})
}

// RunModesOf reads the modes of the channels ids.
func (s *Store) RunModesOf(ctx context.Context, ids []int64) ([]RunModeRow, error) {
	return runModeRows(ctx, s.pool, ids, "")
}

// RunModeResult is what SetRunMode did.
type RunModeResult struct {
	Changed   []int64
	Unchanged []int64
	Refused   map[int64]error
}

// SetRunMode sets the mode of live channels, by admin by (0: an API token).
// A channel that cannot have it is left as it is and named in Refused; an id
// in none of the three does not exist.
func (s *Store) SetRunMode(ctx context.Context, ids []int64, mode string, times *RunTimes, by int64) (RunModeResult, error) {
	var res RunModeResult
	err := s.inTx(ctx, func(tx pgx.Tx) (err error) {
		res, err = setRunMode(ctx, tx, ids, mode, times, by)
		return err
	})
	return res, err
}

func setRunMode(ctx context.Context, tx pgx.Tx, ids []int64, mode string, times *RunTimes, by int64) (RunModeResult, error) {
	res := RunModeResult{Refused: map[int64]error{}}
	if !ValidRunMode(mode) {
		return res, ErrInvalid
	}
	rows, err := runModeRows(ctx, tx, ids, ` FOR UPDATE OF s`)
	if err != nil {
		return res, err
	}
	for _, r := range rows {
		switch err := r.Error(mode); {
		case err != nil:
			res.Refused[r.ID] = err
		case r.Changes(mode, times):
			res.Changed = append(res.Changed, r.ID)
		default:
			res.Unchanged = append(res.Unchanged, r.ID)
		}
	}
	if len(res.Changed) == 0 {
		return res, nil
	}
	switch mode {
	case RunStopped:
		_, err = tx.Exec(ctx, `UPDATE streams SET stopped_at = now(), stopped_by = NULLIF($2::bigint, 0), updated_at = now()
			WHERE id = ANY($1) AND stopped_at IS NULL`, res.Changed, by)
	case RunLive:
		set := map[string]any{"keep_running": true}
		if times != nil {
			set["keep_from"], set["keep_to"] = times.From, times.To
		}
		_, err = tx.Exec(ctx, `UPDATE streams SET engine_options = engine_options || $2::jsonb, stopped_at = NULL, stopped_by = NULL, updated_at = now()
			WHERE id = ANY($1)`, res.Changed, set)
	default:
		_, err = tx.Exec(ctx, `UPDATE streams SET engine_options = engine_options || '{"keep_running": false, "keep_from": "", "keep_to": ""}', stopped_at = NULL, stopped_by = NULL, updated_at = now()
			WHERE id = ANY($1)`, res.Changed)
	}
	return res, mapErr(err)
}

// RunModeProvider is a provider with more Live channels than connections.
type RunModeProvider struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Live        int    `json:"live"`        // its Live channels after the change
	Connections int    `json:"connections"` // of all its logins
	Wait        int    `json:"wait"`        // the channels that find none free
}

// LiveOverLimit counts, for the providers of the channels ids, the channels
// that run all the time once those are Live too, and names the providers with
// fewer connections than that. Channels that are stopped or disabled hold none.
func (s *Store) LiveOverLimit(ctx context.Context, ids []int64) ([]RunModeProvider, error) {
	rows, err := s.pool.Query(ctx, `
		WITH p AS (
			SELECT pr.id, pr.name, pr.max_connections + COALESCE((SELECT sum(a.max_connections) FROM provider_accounts a WHERE a.provider_id = pr.id AND a.enabled), 0) AS conns
			  FROM providers pr
			 WHERE pr.max_connections > 0 AND EXISTS (SELECT 1 FROM streams x WHERE x.provider_id = pr.id AND x.id = ANY($1)))
		SELECT p.id, p.name, p.conns::int, n.live::int
		  FROM p CROSS JOIN LATERAL (
			SELECT count(*) AS live FROM streams s
			 WHERE s.provider_id = p.id AND s.stream_type = 'live' AND s.enabled
			   AND COALESCE((s.engine_options->>'direct_stream')::boolean, false) = false
			   AND (s.id = ANY($1) OR s.stopped_at IS NULL AND (
					COALESCE((s.engine_options->>'keep_running')::boolean, false)
					OR s.archive_days > 0
					OR `+channelPushed+`))) n
		 WHERE n.live > p.conns ORDER BY n.live - p.conns DESC, p.id`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (RunModeProvider, error) {
		var p RunModeProvider
		err := row.Scan(&p.ID, &p.Name, &p.Connections, &p.Live)
		p.Wait = p.Live - p.Connections
		return p, err
	})
}
