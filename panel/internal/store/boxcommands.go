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
	boxCommandKeep = 30               // days a command stays listed
)

// BoxCommandKinds are the commands a box can be sent.
var BoxCommandKinds = []string{"reload", "restart", "channel"}

// BoxCommandGap is the time that has to pass before the box of a line is
// sent the same kind of command again, whoever sends it: a restart takes a
// box away for a minute, a reload for some seconds, a channel change is what
// a viewer does with the remote.
func BoxCommandGap(kind string) time.Duration {
	switch kind {
	case "restart":
		return 10 * time.Minute
	case "reload":
		return 2 * time.Minute
	}
	return 10 * time.Second
}

var (
	// ErrBoxCommandWaiting: a command already waits for the line's box.
	ErrBoxCommandWaiting = errors.New("a command already waits for the box")
	// ErrBoxCommandRecent: the line's box was sent this kind of command a moment ago.
	ErrBoxCommandRecent = errors.New("the box was sent this command a moment ago")
)

// BoxCommand is a command sent to the box of a line.
type BoxCommand struct {
	ID          int64      `json:"id"`
	Kind        string     `json:"kind"`      // reload | restart | channel
	StreamID    *int64     `json:"stream_id"` // channel: which one
	Label       string     `json:"label"`     // channel: its name when it was sent
	SentBy      string     `json:"sent_by"`   // the account's name ("" = gone, or the API token)
	SenderID    *int64     `json:"-"`
	CreatedAt   time.Time  `json:"created_at"`
	NotBefore   time.Time  `json:"not_before"` // a mass action hands its commands out in turns
	ExpiresAt   time.Time  `json:"expires_at"`
	TakenAt     *time.Time `json:"taken_at"`
	TakenBy     string     `json:"taken_by"` // portal | events: how the box asked
	DoneAt      *time.Time `json:"done_at"`
	OldAt       *time.Time `json:"old_at"` // a box asked whose portal page is older than the commands
	CancelledAt *time.Time `json:"cancelled_at"`
	// waiting | sent | confirmed | offline (no box asked in time) | too_old (the
	// box cannot do it, or asked with a page that knows no commands) | gone (the
	// channel is no longer in the box's list) | cancelled (withdrawn before a box took it)
	State string `json:"state"`
}

const boxCommandCols = `c.id, c.kind, c.stream_id, c.label, COALESCE(a.username, ''), c.sent_by, c.created_at, c.not_before, c.expires_at,
	c.taken_at, c.taken_by, c.done_at, c.old_at, c.cancelled_at,
	CASE WHEN c.cancelled_at IS NOT NULL THEN 'cancelled' WHEN c.result = 'unsupported' THEN 'too_old' WHEN c.result = 'gone' THEN 'gone'
	     WHEN c.done_at IS NOT NULL THEN 'confirmed' WHEN c.taken_at IS NOT NULL THEN 'sent'
	     WHEN c.old_at IS NOT NULL THEN 'too_old' WHEN c.expires_at <= now() THEN 'offline' ELSE 'waiting' END`

// boxCommandOpen: the command still waits for its box.
const boxCommandOpen = `taken_at IS NULL AND cancelled_at IS NULL AND expires_at > now()`

// SendBoxCommand queues a command for the box of a line, to be handed out
// after a time (the turns of a mass action, whose id is job). by nil: the API
// token. One command waits per line at a time, and the same kind is not sent
// again within BoxCommandGap of the moment the last one was due or taken,
// whichever is later, whoever asks: a box can never be kept restarting,
// reloading or zapping.
func (s *Store) SendBoxCommand(ctx context.Context, userID int64, kind string, streamID *int64, label string, by *int64, after time.Duration, job string) (*BoxCommand, error) {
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
			EXISTS (SELECT 1 FROM box_commands WHERE user_id = $1 AND `+boxCommandOpen+`),
			EXISTS (SELECT 1 FROM box_commands WHERE user_id = $1 AND kind = $2 AND cancelled_at IS NULL
				AND GREATEST(not_before, COALESCE(taken_at, not_before)) > now() - make_interval(secs => $3))`,
		userID, kind, BoxCommandGap(kind).Seconds()).Scan(&waiting, &recent); err != nil {
		return nil, err
	}
	if waiting {
		return nil, ErrBoxCommandWaiting
	}
	if recent {
		return nil, ErrBoxCommandRecent
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO box_commands (user_id, kind, stream_id, label, sent_by, not_before, expires_at, job)
		VALUES ($1, $2, $3, $4, $5, now() + make_interval(secs => $6), now() + make_interval(secs => $6 + $7), $8) RETURNING id`,
		userID, kind, streamID, label, by, after.Seconds(), BoxCommandWait.Seconds(), job).Scan(&id); err != nil {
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

// BoxCommandDue tells whether a command waits for the line's box, and from
// when it may be handed out.
func (s *Store) BoxCommandDue(ctx context.Context, userID int64) (due time.Time, waiting bool, err error) {
	var at *time.Time
	err = s.pool.QueryRow(ctx, `SELECT min(not_before) FROM box_commands WHERE user_id = $1 AND `+boxCommandOpen, userID).Scan(&at)
	if err != nil || at == nil {
		return time.Time{}, false, err
	}
	return *at, true, nil
}

// TakeBoxCommand hands out the command of a line whose turn has come and
// notes how the box asked (by); no command is handed out twice.
// ErrNotFound: none is due.
func (s *Store) TakeBoxCommand(ctx context.Context, userID int64, by string) (*BoxCommand, error) {
	c := BoxCommand{State: "sent", TakenBy: by}
	err := s.pool.QueryRow(ctx, `UPDATE box_commands SET taken_at = now(), taken_by = $2 WHERE id = (
			SELECT id FROM box_commands WHERE user_id = $1 AND `+boxCommandOpen+` AND not_before <= now()
			ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, kind, stream_id, label, created_at, not_before, expires_at, taken_at`, userID, by).
		Scan(&c.ID, &c.Kind, &c.StreamID, &c.Label, &c.CreatedAt, &c.NotBefore, &c.ExpiresAt, &c.TakenAt)
	if err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

// ConfirmBoxCommand notes what the box said about a command it took: done,
// unsupported (it cannot do it) or gone (the channel is not in its list).
// false: no such command of the line was open.
func (s *Store) ConfirmBoxCommand(ctx context.Context, userID, id int64, result string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE box_commands SET done_at = now(), result = $3
		WHERE id = $2 AND user_id = $1 AND taken_at IS NOT NULL AND done_at IS NULL`, userID, id, result)
	return err == nil && tag.RowsAffected() == 1, err
}

// CancelBoxCommand withdraws a command no box has taken yet. false: it was
// taken, withdrawn or over already.
func (s *Store) CancelBoxCommand(ctx context.Context, userID, id int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE box_commands SET cancelled_at = now() WHERE id = $2 AND user_id = $1 AND `+boxCommandOpen, userID, id)
	return err == nil && tag.RowsAffected() == 1, err
}

// CancelBoxCommandsOfJob withdraws what no box has taken yet of a mass
// action's commands, and tells how many.
func (s *Store) CancelBoxCommandsOfJob(ctx context.Context, job string) (int64, error) {
	if job == "" {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE box_commands SET cancelled_at = now() WHERE job = $1 AND `+boxCommandOpen, job)
	return tag.RowsAffected(), err
}

// CountBoxLines counts the lines among ids that have a set-top box, of the
// owners in scope (nil: all).
func (s *Store) CountBoxLines(ctx context.Context, ids, scope []int64) (n int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*) FROM users u WHERE u.id = ANY($1) AND u.kind = 'mag'
		AND ($2::bigint[] IS NULL OR u.owner_id = ANY($2)) AND EXISTS (SELECT 1 FROM stb_devices d WHERE d.user_id = u.id)`, ids, scope).Scan(&n)
	return n, err
}

// MarkBoxCommandsOld notes on the line's waiting commands that a box asked
// which does not know commands.
func (s *Store) MarkBoxCommandsOld(ctx context.Context, userID int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE box_commands SET old_at = now()
		WHERE user_id = $1 AND old_at IS NULL AND not_before <= now() AND `+boxCommandOpen, userID)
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
