package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// EPGSuggestion is a guide channel the matcher proposes for a channel without
// being sure (epg/match.go): a person decides.
type EPGSuggestion struct {
	StreamID  int64  `json:"stream_id"`
	Stream    string `json:"stream"`
	Category  string `json:"category"`
	ChannelID string `json:"channel_id"`
	EPGName   string `json:"epg_name"`
	Source    string `json:"source"`
	Why       string `json:"why"`
	Score     int    `json:"score"`
	OwnID     string `json:"-"` // the EPG id the channel has now (its provider's)
}

// ReplaceEPGSuggestions puts the suggestions of a run of the matcher in the
// place of those before.
func (s *Store) ReplaceEPGSuggestions(ctx context.Context, list []EPGSuggestion) error {
	ids, chans, whys, scores := make([]int64, len(list)), make([]string, len(list)), make([]string, len(list)), make([]int32, len(list))
	for i, g := range list {
		ids[i], chans[i], whys[i], scores[i] = g.StreamID, g.ChannelID, g.Why, int32(g.Score)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// one that stays keeps its age: the list does not move under the reader
		if _, err := tx.Exec(ctx, `DELETE FROM epg_suggestions g WHERE NOT EXISTS (
			SELECT 1 FROM unnest($1::bigint[], $2::text[]) x(id, ch) WHERE x.id = g.stream_id AND x.ch = g.channel_id)`, ids, chans); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO epg_suggestions (stream_id, channel_id, why, score)
			SELECT x.id, x.ch, x.why, x.score FROM unnest($1::bigint[], $2::text[], $3::text[], $4::int[]) x(id, ch, why, score)
			JOIN streams s ON s.id = x.id
			ON CONFLICT (stream_id) DO UPDATE SET why = EXCLUDED.why, score = EXCLUDED.score`, ids, chans, whys, scores)
		return err
	})
}

// suggestionsFrom: the suggestions whose guide channel an enabled source
// still has, with its name there ($1: a search in the channel's and the
// guide's name, $2: only these channels, NULL = all).
const suggestionsFrom = ` FROM epg_suggestions g JOIN streams s ON s.id = g.stream_id LEFT JOIN categories c ON c.id = s.category_id
	JOIN LATERAL (SELECT ec.name, es.name AS source FROM epg_channels ec JOIN epg_sources es ON es.id = ec.source_id AND es.enabled
		WHERE ec.channel_id = g.channel_id ORDER BY es.priority, es.id LIMIT 1) e ON true
	WHERE ($1 = '' OR s.name ILIKE '%' || $1 || '%' OR e.name ILIKE '%' || $1 || '%' OR g.channel_id ILIKE '%' || $1 || '%')
		AND ($2::bigint[] IS NULL OR g.stream_id = ANY($2))`

// EPGSuggestions lists the suggestions, the surest first, and counts them.
func (s *Store) EPGSuggestions(ctx context.Context, q string, limit, offset int) ([]EPGSuggestion, int, error) {
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*)`+suggestionsFrom, likeEscape(q), nil).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT g.stream_id, s.name, COALESCE(c.name, ''), g.channel_id, e.name, e.source, g.why, g.score, s.epg_channel_id`+suggestionsFrom+`
		ORDER BY g.score DESC, s.name, g.stream_id LIMIT $3 OFFSET $4`, likeEscape(q), nil, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[EPGSuggestion])
	return list, total, err
}

// EPGSuggestionsOf returns the suggestions of these channels (nil: of all
// that match q).
func (s *Store) EPGSuggestionsOf(ctx context.Context, ids []int64, q string) ([]EPGSuggestion, error) {
	rows, err := s.pool.Query(ctx, `SELECT g.stream_id, s.name, COALESCE(c.name, ''), g.channel_id, e.name, e.source, g.why, g.score, s.epg_channel_id`+suggestionsFrom, likeEscape(q), ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[EPGSuggestion])
}

// EPGDecision is what a person decided for one channel: its guide (Chosen,
// "" = none chosen) and the guide channel that is not it (Refused, "" =
// none). NameKey is the name the decision is remembered under ("" = it is
// not remembered).
type EPGDecision struct {
	StreamID int64
	NameKey  string
	Name     string
	Chosen   string
	Refused  string
}

// DecideEPG carries out decisions: the chosen guide becomes the channel's, by
// hand, so that no automatic mapping changes it; both answers are remembered
// for channels of the same name; the channels' suggestions go.
func (s *Store) DecideEPG(ctx context.Context, list []EPGDecision) error {
	if len(list) == 0 {
		return nil
	}
	var ids, setIDs []int64
	var setTo []string
	var keys, chans, names []string
	var refused []bool
	put := func(d EPGDecision, ch string, no bool) {
		if d.NameKey != "" && ch != "" {
			keys, chans, names, refused = append(keys, d.NameKey), append(chans, ch), append(names, d.Name), append(refused, no)
		}
	}
	for _, d := range list {
		ids = append(ids, d.StreamID)
		if d.Chosen != "" {
			setIDs, setTo = append(setIDs, d.StreamID), append(setTo, d.Chosen)
			put(d, d.Chosen, false)
		}
		if d.Refused != d.Chosen {
			put(d, d.Refused, true)
		}
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE streams s SET epg_channel_id = x.v, epg_by_hand = true, updated_at = now()
			FROM unnest($1::bigint[], $2::text[]) AS x(id, v) WHERE s.id = x.id`, setIDs, setTo); err != nil {
			return err
		}
		// a name has one guide: the one chosen last
		if _, err := tx.Exec(ctx, `DELETE FROM epg_aliases a USING unnest($1::text[], $2::bool[]) x(k, no)
			WHERE NOT x.no AND a.name_key = x.k AND NOT a.refused`, keys, refused); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO epg_aliases (name_key, channel_id, refused, name)
			SELECT DISTINCT ON (x.k, x.ch) x.k, x.ch, x.no, x.name FROM unnest($1::text[], $2::text[], $3::bool[], $4::text[]) WITH ORDINALITY x(k, ch, no, name, n)
			ORDER BY x.k, x.ch, x.n DESC
			ON CONFLICT (name_key, channel_id) DO UPDATE SET refused = EXCLUDED.refused, name = EXCLUDED.name, created_at = now()`, keys, chans, refused, names); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM epg_suggestions WHERE stream_id = ANY($1)`, ids)
		return err
	})
	if err == nil && len(setIDs) > 0 {
		s.lists.invalidate()
	}
	return err
}

// EPGAlias is a remembered decision (DecideEPG).
type EPGAlias struct {
	NameKey   string    `json:"name_key"`
	ChannelID string    `json:"channel_id"`
	Refused   bool      `json:"refused"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// EPGAliases returns every remembered decision (for the matcher).
func (s *Store) EPGAliases(ctx context.Context) ([]EPGAlias, error) {
	rows, err := s.pool.Query(ctx, `SELECT name_key, channel_id, refused, name, created_at FROM epg_aliases`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[EPGAlias])
}

// ListEPGAliases lists remembered decisions, the newest first, and counts them.
func (s *Store) ListEPGAliases(ctx context.Context, q string, limit, offset int) ([]EPGAlias, int, error) {
	const where = ` FROM epg_aliases WHERE ($1 = '' OR name ILIKE '%' || $1 || '%' OR channel_id ILIKE '%' || $1 || '%')`
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*)`+where, likeEscape(q)).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT name_key, channel_id, refused, name, created_at`+where+`
		ORDER BY created_at DESC, name_key, channel_id LIMIT $2 OFFSET $3`, likeEscape(q), limit, offset)
	if err != nil {
		return nil, 0, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[EPGAlias])
	return list, total, err
}

// ForgetEPGAliases forgets decisions (keys and channels in pairs; none: every
// one) and tells how many. The channels keep the guide they have.
func (s *Store) ForgetEPGAliases(ctx context.Context, keys, channels []string) (int, error) {
	sql, args := `DELETE FROM epg_aliases`, []any{}
	if len(keys) > 0 {
		sql, args = `DELETE FROM epg_aliases a USING unnest($1::text[], $2::text[]) x(k, ch) WHERE a.name_key = x.k AND a.channel_id = x.ch`, []any{keys, channels}
	}
	tag, err := s.pool.Exec(ctx, sql, args...)
	return int(tag.RowsAffected()), err
}
