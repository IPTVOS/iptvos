package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Commands to set-top boxes and the settings a box keeps on the panel (tables
// box_commands, box_settings).

const (
	BoxCommandWait = 15 * time.Minute // how long a command waits for the box to ask
	BoxRestartGap  = 10 * time.Minute // a line's box is told to restart once in this time at most
	boxCommandKeep = 30               // days a command stays listed
)

// BoxCommandKinds are the commands a box can be sent.
var BoxCommandKinds = []string{"reload", "restart", "channel"}

var (
	// ErrBoxCommandWaiting: the same command already waits for the line's box.
	ErrBoxCommandWaiting = errors.New("this command already waits for the box")
	// ErrBoxRestartRecent: the line's box was told to restart a moment ago.
	ErrBoxRestartRecent = errors.New("the box was told to restart a moment ago")
)

// BoxCommand is a command sent to the box of a line.
type BoxCommand struct {
	ID        int64      `json:"id"`
	Kind      string     `json:"kind"`      // reload | restart | channel
	StreamID  *int64     `json:"stream_id"` // channel: which one
	Label     string     `json:"label"`     // channel: its name when it was sent
	SentBy    string     `json:"sent_by"`   // the account's name ("" = gone, or the API token)
	SenderID  *int64     `json:"-"`
	CreatedAt time.Time  `json:"created_at"`
	NotBefore time.Time  `json:"not_before"` // a mass action hands its commands out in turns
	ExpiresAt time.Time  `json:"expires_at"`
	TakenAt   *time.Time `json:"taken_at"`
	TakenBy   string     `json:"taken_by"` // portal | events: how the box asked
	DoneAt    *time.Time `json:"done_at"`
	OldAt     *time.Time `json:"old_at"` // a box asked whose portal page is older than the commands
	// waiting | sent | confirmed | offline (no box asked in time) | too_old (the
	// box cannot do it, or asked with a page that knows no commands)
	State string `json:"state"`
}

const boxCommandCols = `c.id, c.kind, c.stream_id, c.label, COALESCE(a.username, ''), c.sent_by, c.created_at, c.not_before, c.expires_at,
	c.taken_at, c.taken_by, c.done_at, c.old_at,
	CASE WHEN c.result = 'unsupported' THEN 'too_old' WHEN c.done_at IS NOT NULL THEN 'confirmed' WHEN c.taken_at IS NOT NULL THEN 'sent'
	     WHEN c.old_at IS NOT NULL THEN 'too_old' WHEN c.expires_at <= now() THEN 'offline' ELSE 'waiting' END`

// SendBoxCommand queues a command for the box of a line, to be handed out
// after a time (a mass action's turns). by nil: the API token. The same command is not queued twice while it waits, and a restart
// not again within BoxRestartGap, whoever asks: a box can never be kept
// restarting.
func (s *Store) SendBoxCommand(ctx context.Context, userID int64, kind string, streamID *int64, label string, by *int64, after time.Duration) (*BoxCommand, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	// one at a time per line, so that two senders do not both pass the checks
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID).Scan(&userID); err != nil {
		return nil, mapErr(err)
	}
	var waiting, recent bool
	if err := tx.QueryRow(ctx, `SELECT
			EXISTS (SELECT 1 FROM box_commands WHERE user_id = $1 AND kind = $2 AND stream_id IS NOT DISTINCT FROM $3 AND taken_at IS NULL AND expires_at > now()),
			EXISTS (SELECT 1 FROM box_commands WHERE user_id = $1 AND kind = 'restart' AND created_at > now() - make_interval(secs => $4))`,
		userID, kind, streamID, BoxRestartGap.Seconds()).Scan(&waiting, &recent); err != nil {
		return nil, err
	}
	if kind == "restart" && recent {
		return nil, ErrBoxRestartRecent
	}
	if waiting {
		return nil, ErrBoxCommandWaiting
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO box_commands (user_id, kind, stream_id, label, sent_by, not_before, expires_at)
		VALUES ($1, $2, $3, $4, $5, now() + make_interval(secs => $6), now() + make_interval(secs => $6 + $7)) RETURNING id`,
		userID, kind, streamID, label, by, after.Seconds(), BoxCommandWait.Seconds()).Scan(&id); err != nil {
		return nil, mapErr(err)
	}
	rows, err := tx.Query(ctx, `SELECT `+boxCommandCols+` FROM box_commands c LEFT JOIN admins a ON a.id = c.sent_by WHERE c.id = $1`, id)
	if err != nil {
		return nil, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByPos[BoxCommand])
	if err != nil {
		return nil, mapErr(err)
	}
	return c, tx.Commit(ctx)
}

// BoxCommands lists the commands of a line, newest first.
func (s *Store) BoxCommands(ctx context.Context, userID int64) ([]BoxCommand, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+boxCommandCols+` FROM box_commands c LEFT JOIN admins a ON a.id = c.sent_by
		WHERE c.user_id = $1 ORDER BY c.id DESC LIMIT 50`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[BoxCommand])
}

// BoxCommandsWaiting tells whether a command still waits for the line's box,
// one whose turn has not come included.
func (s *Store) BoxCommandsWaiting(ctx context.Context, userID int64) (waiting bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM box_commands WHERE user_id = $1 AND taken_at IS NULL AND expires_at > now())`, userID).Scan(&waiting)
	return waiting, err
}

// TakeBoxCommand hands out the oldest command of a line whose turn has come
// and notes how the box asked (by); no command is handed out twice.
// ErrNotFound: none is due.
func (s *Store) TakeBoxCommand(ctx context.Context, userID int64, by string) (*BoxCommand, error) {
	c := BoxCommand{State: "sent", TakenBy: by}
	err := s.pool.QueryRow(ctx, `UPDATE box_commands SET taken_at = now(), taken_by = $2 WHERE id = (
			SELECT id FROM box_commands WHERE user_id = $1 AND taken_at IS NULL AND expires_at > now() AND not_before <= now()
			ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, kind, stream_id, label, created_at, not_before, expires_at, taken_at`, userID, by).
		Scan(&c.ID, &c.Kind, &c.StreamID, &c.Label, &c.CreatedAt, &c.NotBefore, &c.ExpiresAt, &c.TakenAt)
	if err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

// ConfirmBoxCommand notes what the box said about a command it took: done, or
// (unsupported) that it cannot do it. false: no such command of the line was
// open.
func (s *Store) ConfirmBoxCommand(ctx context.Context, userID, id int64, unsupported bool) (bool, error) {
	result := "done"
	if unsupported {
		result = "unsupported"
	}
	tag, err := s.pool.Exec(ctx, `UPDATE box_commands SET done_at = now(), result = $3
		WHERE id = $2 AND user_id = $1 AND taken_at IS NOT NULL AND done_at IS NULL`, userID, id, result)
	return err == nil && tag.RowsAffected() == 1, err
}

// MarkBoxCommandsOld notes on the line's waiting commands that a box asked
// which does not know commands.
func (s *Store) MarkBoxCommandsOld(ctx context.Context, userID int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE box_commands SET old_at = now()
		WHERE user_id = $1 AND taken_at IS NULL AND old_at IS NULL AND expires_at > now() AND not_before <= now()`, userID)
	return err
}

// PruneBoxCommands drops old commands.
func (s *Store) PruneBoxCommands(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM box_commands WHERE expires_at < now() - make_interval(days => $1)`, boxCommandKeep)
	return err
}

// BoxSettings is what the viewer chose on a box (keys and values: package
// xtream, boxsettings.go); nil = nothing yet.
func (s *Store) BoxSettings(ctx context.Context, deviceID int64) (map[string]string, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT settings FROM box_settings WHERE device_id = $1`, deviceID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out map[string]string
	return out, json.Unmarshal(raw, &out)
}

// SaveBoxSettings stores the settings of a box.
func (s *Store) SaveBoxSettings(ctx context.Context, deviceID int64, v map[string]string) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO box_settings (device_id, settings) VALUES ($1, $2)
		ON CONFLICT (device_id) DO UPDATE SET settings = EXCLUDED.settings, updated_at = now()`, deviceID, raw)
	return mapErr(err)
}
