package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Cards over the picture (tables cards, card_seen, card_counts,
// card_reminders, card_reminder_off; migration 0331). What a card is and who
// sees it: package cards.

// Card is an announcement.
type Card struct {
	ID        int64             `json:"id"`
	Name      string            `json:"name"`
	Texts     map[string]string `json:"texts"` // language → text
	StartsAt  *time.Time        `json:"starts_at"`
	EndsAt    *time.Time        `json:"ends_at"`
	PerDay    int               `json:"per_day"`
	Seconds   int               `json:"seconds"`
	Position  string            `json:"position"`
	Enabled   bool              `json:"enabled"`
	Audience  CardAudience      `json:"audience"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
	// Viewers: lines that saw it, each counted once a day; Shows: how often
	// it was on a line's screen (both since it exists, at most 90 days).
	Viewers int64 `json:"viewers"`
	Shows   int64 `json:"shows"`
}

// CardAudience narrows who sees an announcement; an empty list does not.
type CardAudience struct {
	Packages  []int64  `json:"packages"`
	Bouquets  []int64  `json:"bouquets"`
	Resellers []int64  `json:"resellers"`
	Servers   []int64  `json:"servers"`
	Countries []string `json:"countries"`
	Channels  []int64  `json:"channels"`
}

// CardReminderOff are the lines, packages and resellers without a reminder.
type CardReminderOff struct {
	Lines     []int64 `json:"lines"`
	Packages  []int64 `json:"packages"`
	Resellers []int64 `json:"resellers"`
}

// CardOwnReminder is a reseller's own reminder text and renewal address.
type CardOwnReminder struct {
	Texts map[string]string `json:"texts"`
	URL   string            `json:"url"`
}

// CardLine is what the cards need to know of a line.
type CardLine struct {
	ID        int64
	Lang      string
	Kind      string
	Trial     bool
	Status    string
	Owner     int64 // the reseller it belongs to (0: the operator's)
	Package   int64
	ExpDate   *time.Time
	NotBegun  bool // made with an activation code, not played yet: its end date is not its end
	Bouquets  []int64
	FetchedAt time.Time
}

const (
	cardSeenKeep   = 2  // days of card_seen
	cardCountsKeep = 90 // days of card_counts
	CardsMax       = 50 // announcements at once
)

// ErrCardsFull: there are CardsMax announcements already.
var ErrCardsFull = errors.New("too many cards")

const cardCols = `c.id, c.name, c.texts, c.starts_at, c.ends_at, c.per_day, c.seconds, c.position, c.enabled, c.audience, c.created_at, c.updated_at,
	COALESCE((SELECT sum(viewers) FROM card_counts n WHERE n.card_id = c.id), 0), COALESCE((SELECT sum(shows) FROM card_counts n WHERE n.card_id = c.id), 0)`

func scanCard(row pgx.Row) (*Card, error) {
	var c Card
	var texts, audience []byte
	if err := row.Scan(&c.ID, &c.Name, &texts, &c.StartsAt, &c.EndsAt, &c.PerDay, &c.Seconds, &c.Position, &c.Enabled, &audience,
		&c.CreatedAt, &c.UpdatedAt, &c.Viewers, &c.Shows); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal(texts, &c.Texts)
	_ = json.Unmarshal(audience, &c.Audience)
	c.Audience.fill()
	if c.Texts == nil {
		c.Texts = map[string]string{}
	}
	return &c, nil
}

// fill makes the lists non-nil (JSON: [] rather than null).
func (a *CardAudience) fill() {
	for _, l := range []*[]int64{&a.Packages, &a.Bouquets, &a.Resellers, &a.Servers, &a.Channels} {
		if *l == nil {
			*l = []int64{}
		}
	}
	if a.Countries == nil {
		a.Countries = []string{}
	}
}

// Cards lists the announcements, newest first.
func (s *Store) Cards(ctx context.Context) ([]Card, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+cardCols+` FROM cards c ORDER BY c.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Card{}
	for rows.Next() {
		c, err := scanCard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// Card returns one announcement.
func (s *Store) Card(ctx context.Context, id int64) (*Card, error) {
	return scanCard(s.pool.QueryRow(ctx, `SELECT `+cardCols+` FROM cards c WHERE c.id = $1`, id))
}

// SaveCard creates (ID 0) or changes an announcement.
func (s *Store) SaveCard(ctx context.Context, c *Card) (*Card, error) {
	c.Audience.fill()
	texts, _ := json.Marshal(c.Texts)
	audience, _ := json.Marshal(c.Audience)
	if c.ID == 0 {
		var id int64
		err := s.pool.QueryRow(ctx, `INSERT INTO cards (name, texts, starts_at, ends_at, per_day, seconds, position, enabled, audience)
			SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9 WHERE (SELECT count(*) FROM cards) < $10 RETURNING id`,
			c.Name, texts, c.StartsAt, c.EndsAt, c.PerDay, c.Seconds, c.Position, c.Enabled, audience, CardsMax).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCardsFull
		}
		if err != nil {
			return nil, err
		}
		return s.Card(ctx, id)
	}
	tag, err := s.pool.Exec(ctx, `UPDATE cards SET name = $2, texts = $3, starts_at = $4, ends_at = $5, per_day = $6, seconds = $7,
		position = $8, enabled = $9, audience = $10, updated_at = now() WHERE id = $1`,
		c.ID, c.Name, texts, c.StartsAt, c.EndsAt, c.PerDay, c.Seconds, c.Position, c.Enabled, audience)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return s.Card(ctx, c.ID)
}

// DeleteCard removes an announcement with its counts.
func (s *Store) DeleteCard(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM cards WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	_, err = s.pool.Exec(ctx, `WITH a AS (DELETE FROM card_seen WHERE card_id = $1) DELETE FROM card_counts WHERE card_id = $1`, id)
	return err
}

// CardTimes is how often a line saw a card on a day, and when last.
type CardTimes struct {
	Line, Card int64
	N          int
	At         time.Time
	Today      bool // the day asked for; else an earlier one
}

// CardSeenSince returns what the lines saw on day, and what they saw on an
// earlier one after since.
func (s *Store) CardSeenSince(ctx context.Context, day, since time.Time) ([]CardTimes, error) {
	rows, err := s.pool.Query(ctx, `SELECT user_id, card_id, n, at, day = $1 FROM card_seen WHERE day = $1 OR at > $2`, day.Format(time.DateOnly), since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CardTimes
	for rows.Next() {
		var t CardTimes
		if err := rows.Scan(&t.Line, &t.Card, &t.N, &t.At, &t.Today); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CardSeen notes that the lines saw a card at the time day: once more each on
// that day, and in the card's count. Lines that are gone are left out.
func (s *Store) CardSeen(ctx context.Context, card int64, lines []int64, day time.Time) error {
	if len(lines) == 0 {
		return nil
	}
	d := day.Format(time.DateOnly)
	_, err := s.pool.Exec(ctx, `WITH seen AS (
			INSERT INTO card_seen (card_id, user_id, day, at)
			SELECT $1, u.id, $3, $4 FROM users u WHERE u.id = ANY($2)
			ON CONFLICT (card_id, user_id, day) DO UPDATE SET n = card_seen.n + 1, at = EXCLUDED.at
			RETURNING n)
		INSERT INTO card_counts (card_id, day, viewers, shows)
		SELECT $1, $3, count(*) FILTER (WHERE n = 1), count(*) FROM seen HAVING count(*) > 0
		ON CONFLICT (card_id, day) DO UPDATE SET viewers = card_counts.viewers + EXCLUDED.viewers, shows = card_counts.shows + EXCLUDED.shows`,
		card, lines, d, day)
	return err
}

// CardCount returns the count of a card (0: the reminder).
func (s *Store) CardCount(ctx context.Context, card int64) (viewers, shows int64, err error) {
	err = s.pool.QueryRow(ctx, `SELECT COALESCE(sum(viewers), 0), COALESCE(sum(shows), 0) FROM card_counts WHERE card_id = $1`, card).Scan(&viewers, &shows)
	return
}

// PruneCards removes what "times a day" no longer needs and old counts.
func (s *Store) PruneCards(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM card_seen WHERE day < CURRENT_DATE - $1::int`, cardSeenKeep); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM card_counts WHERE day < CURRENT_DATE - $1::int`, cardCountsKeep)
	return err
}

// CardLines returns what the cards need of the lines ids (missing: gone).
func (s *Store) CardLines(ctx context.Context, ids []int64) ([]CardLine, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.id, u.lang_preference, u.kind, u.is_trial, u.status,
			COALESCE((SELECT a.id FROM admins a WHERE a.id = u.owner_id AND a.role IN ('reseller', 'sub_reseller')), 0), COALESCE(u.package_id, 0),
			u.exp_date, u.start_hours IS NOT NULL AND u.started_at IS NULL,
			COALESCE((SELECT array_agg(b.bouquet_id::bigint) FROM user_bouquets b WHERE b.user_id = u.id), '{}')
		FROM users u WHERE u.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now()
	out := make([]CardLine, 0, len(ids))
	for rows.Next() {
		l := CardLine{FetchedAt: now}
		if err := rows.Scan(&l.ID, &l.Lang, &l.Kind, &l.Trial, &l.Status, &l.Owner, &l.Package, &l.ExpDate, &l.NotBegun, &l.Bouquets); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// CardReminderOff lists who gets no reminder.
func (s *Store) CardReminderOff(ctx context.Context) (CardReminderOff, error) {
	out := CardReminderOff{Lines: []int64{}, Packages: []int64{}, Resellers: []int64{}}
	rows, err := s.pool.Query(ctx, `SELECT kind, ref_id FROM card_reminder_off ORDER BY kind, ref_id`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var id int64
		if err := rows.Scan(&kind, &id); err != nil {
			return out, err
		}
		switch kind {
		case "line":
			out.Lines = append(out.Lines, id)
		case "package":
			out.Packages = append(out.Packages, id)
		case "reseller":
			out.Resellers = append(out.Resellers, id)
		}
	}
	return out, rows.Err()
}

// SetCardReminderOff replaces the list of one kind (line, package, reseller).
func (s *Store) SetCardReminderOff(ctx context.Context, kind string, ids []int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM card_reminder_off WHERE kind = $1`, kind); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO card_reminder_off (kind, ref_id) SELECT $1, x FROM unnest($2::bigint[]) x ON CONFLICT DO NOTHING`, kind, ids); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SetCardReminderLine switches the reminder of one line off or on again.
func (s *Store) SetCardReminderLine(ctx context.Context, line int64, off bool) error {
	q := `DELETE FROM card_reminder_off WHERE kind = 'line' AND ref_id = $1`
	if off {
		q = `INSERT INTO card_reminder_off (kind, ref_id) VALUES ('line', $1) ON CONFLICT DO NOTHING`
	}
	_, err := s.pool.Exec(ctx, q, line)
	return err
}

// CardOwnReminders returns the resellers' own reminder texts by account.
func (s *Store) CardOwnReminders(ctx context.Context) (map[int64]CardOwnReminder, error) {
	rows, err := s.pool.Query(ctx, `SELECT admin_id, texts, url FROM card_reminders`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]CardOwnReminder{}
	for rows.Next() {
		var id int64
		var texts []byte
		var o CardOwnReminder
		if err := rows.Scan(&id, &texts, &o.URL); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(texts, &o.Texts)
		out[id] = o
	}
	return out, rows.Err()
}

// SetCardOwnReminder saves an account's own reminder text and address;
// nothing in either removes it.
func (s *Store) SetCardOwnReminder(ctx context.Context, admin int64, o CardOwnReminder) error {
	empty := o.URL == ""
	for _, t := range o.Texts {
		empty = empty && t == ""
	}
	if empty {
		_, err := s.pool.Exec(ctx, `DELETE FROM card_reminders WHERE admin_id = $1`, admin)
		return err
	}
	texts, _ := json.Marshal(o.Texts)
	_, err := s.pool.Exec(ctx, `INSERT INTO card_reminders (admin_id, texts, url) VALUES ($1, $2, $3)
		ON CONFLICT (admin_id) DO UPDATE SET texts = EXCLUDED.texts, url = EXCLUDED.url, updated_at = now()`, admin, texts, o.URL)
	return err
}

// Named is an id with its name, for the page's pickers.
type Named struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (s *Store) cardNamed(ctx context.Context, sql string, args ...any) ([]Named, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Named{}
	for rows.Next() {
		var n Named
		if err := rows.Scan(&n.ID, &n.Name); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// LineNames returns the usernames of the lines ids (missing: gone).
func (s *Store) LineNames(ctx context.Context, ids []int64) ([]Named, error) {
	return s.cardNamed(ctx, `SELECT id, username FROM users WHERE id = ANY($1) ORDER BY username`, ids)
}

// CardResellers are the accounts that sell lines.
func (s *Store) CardResellers(ctx context.Context) ([]Named, error) {
	return s.cardNamed(ctx, `SELECT id, username FROM admins WHERE role IN ('reseller', 'sub_reseller') ORDER BY username`)
}

// CardChannels returns the live channels of a name (q, 30 at most) or the
// ones with the ids.
func (s *Store) CardChannels(ctx context.Context, q string, ids []int64) ([]Named, error) {
	if ids != nil {
		return s.cardNamed(ctx, `SELECT id, name FROM streams WHERE id = ANY($1) ORDER BY name, id`, ids)
	}
	return s.cardNamed(ctx, `SELECT id, name FROM streams WHERE stream_type = 'live' AND ($1 = '' OR position(lower($1) in lower(name)) > 0)
		ORDER BY position(lower($1) in lower(name)), name, id LIMIT 30`, q)
}
