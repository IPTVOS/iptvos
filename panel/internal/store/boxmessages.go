package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
)

// Messages on the screens of set-top boxes (tables box_messages, box_notices).

const (
	BoxMessageMax     = 500 // characters of one message, like the broadcast
	BoxMessagePending = 5   // messages a line may have waiting
	boxMessageKeep    = 30  // days a message stays listed after it was delivered or expired
	boxNoticeKeep     = 180 // days a shown notice is remembered (the current broadcast: always)
)

// ErrBoxMessagesFull: the line already has BoxMessagePending messages waiting.
var ErrBoxMessagesFull = errors.New("too many messages are waiting for this line")

// BoxMessage is a message sent to the box of a line.
type BoxMessage struct {
	ID          int64      `json:"id"`
	Text        string     `json:"text"`
	SentBy      string     `json:"sent_by"` // the account's name ("" = gone, or the API token)
	SenderID    *int64     `json:"-"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	DeliveredAt *time.Time `json:"delivered_at"`
	State       string     `json:"state"` // pending | delivered | expired
}

// CleanBoxText is a text as plain text: one kind of line break, no other
// control or invisible formatting characters, no space around it.
func CleanBoxText(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", " ", "\u2028", "\n", "\u2029", "\n").Replace(strings.ToValidUTF8(s, ""))
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\u200c' || r == '\u200d' { // the joiners belong to some scripts and to emoji
			return r
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// BroadcastNotice and ExpiryNotice name a notice in box_notices: a changed
// text, or another end date, is another notice.
func BroadcastNotice(text string) string {
	sum := sha256.Sum256([]byte(CleanBoxText(text)))
	return "b:" + hex.EncodeToString(sum[:12])
}

func ExpiryNotice(end time.Time) string { return "x:" + end.UTC().Format("2006-01-02T15:04") }

// SendBoxMessage queues a message for the box of a line. by nil: the API
// token. ErrBoxMessagesFull when too many wait already.
func (s *Store) SendBoxMessage(ctx context.Context, userID int64, text string, by *int64, expires time.Time) (*BoxMessage, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	// one at a time per line, so that two senders do not both take the last place
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID).Scan(&userID); err != nil {
		return nil, mapErr(err)
	}
	var waiting int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM box_messages WHERE user_id = $1 AND delivered_at IS NULL AND expires_at > now()`, userID).Scan(&waiting); err != nil {
		return nil, err
	}
	if waiting >= BoxMessagePending {
		return nil, ErrBoxMessagesFull
	}
	m := BoxMessage{Text: text, State: "pending"}
	if err := tx.QueryRow(ctx, `INSERT INTO box_messages (user_id, text, sent_by, expires_at) VALUES ($1, $2, $3, $4)
		RETURNING id, created_at, expires_at, sent_by, COALESCE((SELECT username FROM admins WHERE id = sent_by), '')`, userID, text, by, expires).
		Scan(&m.ID, &m.CreatedAt, &m.ExpiresAt, &m.SenderID, &m.SentBy); err != nil {
		return nil, mapErr(err)
	}
	return &m, tx.Commit(ctx)
}

// BoxMessages lists the messages of a line, newest first.
func (s *Store) BoxMessages(ctx context.Context, userID int64) ([]BoxMessage, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.id, m.text, COALESCE(a.username, ''), m.sent_by, m.created_at, m.expires_at, m.delivered_at,
			CASE WHEN m.delivered_at IS NOT NULL THEN 'delivered' WHEN m.expires_at <= now() THEN 'expired' ELSE 'pending' END
		FROM box_messages m LEFT JOIN admins a ON a.id = m.sent_by WHERE m.user_id = $1 ORDER BY m.id DESC LIMIT 50`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[BoxMessage])
}

// BoxWaiting tells whether messages wait for the line and which of keys
// (notices) its box has shown.
func (s *Store) BoxWaiting(ctx context.Context, userID int64, keys []string) (waiting bool, shown []string, err error) {
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM box_messages WHERE user_id = $1 AND delivered_at IS NULL AND expires_at > now()),
		ARRAY(SELECT key FROM box_notices WHERE user_id = $1 AND key = ANY($2))`, userID, keys).Scan(&waiting, &shown)
	return waiting, shown, err
}

// TakeBoxMessage hands out the oldest waiting message of a line and notes it
// as delivered; no message is handed out twice. ErrNotFound: none waits.
func (s *Store) TakeBoxMessage(ctx context.Context, userID int64) (*BoxMessage, error) {
	m := BoxMessage{State: "delivered"}
	err := s.pool.QueryRow(ctx, `UPDATE box_messages SET delivered_at = now() WHERE id = (
			SELECT id FROM box_messages WHERE user_id = $1 AND delivered_at IS NULL AND expires_at > now() ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, text, created_at, expires_at, delivered_at`, userID).Scan(&m.ID, &m.Text, &m.CreatedAt, &m.ExpiresAt, &m.DeliveredAt)
	if err != nil {
		return nil, mapErr(err)
	}
	return &m, nil
}

// TakeBoxNotice notes a notice as shown on the line's box; false: it was before.
func (s *Store) TakeBoxNotice(ctx context.Context, userID int64, key string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `INSERT INTO box_notices (user_id, key) VALUES ($1, $2) ON CONFLICT DO NOTHING`, userID, key)
	return err == nil && tag.RowsAffected() == 1, mapErr(err)
}

// PruneBoxMessages drops old messages and the notices nobody shows any more;
// broadcast is the current one, which stays noted.
func (s *Store) PruneBoxMessages(ctx context.Context, broadcast string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM box_messages WHERE expires_at < now() - make_interval(days => $1)
		OR delivered_at < now() - make_interval(days => $1)`, boxMessageKeep); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM box_notices WHERE shown_at < now() - make_interval(days => $1) AND key <> $2`, boxNoticeKeep, BroadcastNotice(broadcast))
	return err
}
