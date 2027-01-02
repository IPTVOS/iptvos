package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// The content as the Reseller API v1 lists it: what an account's lines may
// contain. The rules are those of the lines themselves (visibleWith,
// wholeLibrary): a bouquet holds channels, whole categories and whole
// libraries, and no bouquet at all means everything.

// ContentScope is the content an account sees.
type ContentScope struct {
	All      bool  // everything: one of its packages or lines has no bouquets
	Bouquets []int // else what these hold (none: nothing)
	Team     bool  // disabled channels and adult libraries too
}

// TeamContent is the whole content.
var TeamContent = ContentScope{All: true, Team: true}

// ContentOf is the content of a reseller: the bouquets of the packages it
// may sell, and those of the lines of accounts (its own and the ones below
// it).
func (s *Store) ContentOf(ctx context.Context, packages []Package, accounts []int64) (ContentScope, error) {
	var c ContentScope
	seen := map[int]bool{}
	for _, p := range packages {
		if len(p.BouquetIDs) == 0 {
			c.All = true
		}
		for _, id := range p.BouquetIDs {
			seen[id] = true
		}
	}
	if !c.All {
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users u WHERE u.owner_id = ANY($1)
			AND NOT EXISTS (SELECT 1 FROM user_bouquets ub WHERE ub.user_id = u.id))`, accounts).Scan(&c.All); err != nil {
			return ContentScope{}, err
		}
	}
	if c.All {
		return ContentScope{All: true}, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ub.bouquet_id FROM user_bouquets ub JOIN users u ON u.id = ub.user_id WHERE u.owner_id = ANY($1)`, accounts)
	if err != nil {
		return ContentScope{}, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		return ContentScope{}, err
	}
	for _, id := range ids {
		seen[id] = true
	}
	c.Bouquets = make([]int, 0, len(seen))
	for id := range seen {
		c.Bouquets = append(c.Bouquets, id)
	}
	slices.Sort(c.Bouquets)
	return c, nil
}

// args are a scope's parameters in the conditions below: $1 all, $2 the
// bouquets, $3 the team.
func (c ContentScope) args(more ...any) []any {
	b := c.Bouquets
	if b == nil {
		b = []int{}
	}
	return append([]any{c.All, b, c.Team}, more...)
}

// streamInScope: channel s is in the scope.
const streamInScope = `((s.enabled OR $3::bool) AND ($1::bool
	OR EXISTS (SELECT 1 FROM bouquet_streams bs WHERE bs.bouquet_id = ANY($2::int[]) AND bs.stream_id = s.id)
	OR EXISTS (SELECT 1 FROM bouquet_categories bc JOIN stream_categories sc ON sc.category_id = bc.category_id
	           WHERE bc.bouquet_id = ANY($2::int[]) AND sc.stream_id = s.id)))`

// itemInScope: title i of library l is in the scope (an adult library only
// through a bouquet, as for lines).
const itemInScope = `(l.enabled AND ($3::bool OR ($1::bool AND NOT l.adult)
	OR EXISTS (SELECT 1 FROM bouquet_libraries bl WHERE bl.bouquet_id = ANY($2::int[]) AND bl.library_id = l.id)
	OR EXISTS (SELECT 1 FROM bouquet_categories bc JOIN vod_item_categories ic ON ic.category_id = bc.category_id
	           WHERE bc.bouquet_id = ANY($2::int[]) AND ic.item_id = i.id)))`

// ChannelFilter filters the channels; the zero value is every one.
type ChannelFilter struct {
	Category int    // 0 = any
	Search   string // in the name
	// Only: these channels alone (nil: any); Not: none of these.
	Only, Not []int64
	Enabled   *bool
	Stopped   *bool
	AfterID   int64
	Limit     int
}

// PageChannels are the live channels of a scope by id, a page at a time;
// more: there are others after it.
func (s *Store) PageChannels(ctx context.Context, c ContentScope, f ChannelFilter) (list []Stream, more bool, err error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	list, err = s.queryStreams(ctx, streamSelect+` WHERE s.stream_type = 'live' AND `+streamInScope+`
		AND s.id > $4 AND ($5 = 0 OR EXISTS (SELECT 1 FROM stream_categories fc WHERE fc.stream_id = s.id AND fc.category_id = $5))
		AND ($6 = '' OR position(lower($6) IN lower(s.name)) > 0)
		AND ($7::bigint[] IS NULL OR s.id = ANY($7)) AND ($8::bigint[] IS NULL OR s.id <> ALL($8))
		AND ($9::bool IS NULL OR s.enabled = $9) AND ($10::bool IS NULL OR (s.stopped_at IS NOT NULL) = $10)
		ORDER BY s.id LIMIT $11`,
		c.args(f.AfterID, f.Category, f.Search, f.Only, f.Not, f.Enabled, f.Stopped, limit+1)...)
	if err != nil {
		return nil, false, err
	}
	if len(list) > limit {
		return list[:limit], true, nil
	}
	return list, false, nil
}

// ContentChannels are the enabled live channels of a scope as a line with
// all of it gets them (from the lines' list cache: shared, not to be
// changed), and their order.
func (s *Store) ContentChannels(ctx context.Context, c ContentScope) ([]Stream, *Ordering, error) {
	base, err := s.orderBase(ctx)
	if err != nil {
		return nil, nil, err
	}
	ord := &Ordering{pos: base.pos, start: base.start}
	if !c.All && len(c.Bouquets) == 0 { // no bouquets would mean every channel
		return nil, ord, nil
	}
	r := lineRights{}
	if !c.All {
		for _, id := range c.Bouquets {
			r.bouquets = append(r.bouquets, int32(id))
		}
	}
	list, err := s.streamsWith(ctx, r, "live")
	return list, ord, err
}

// ChannelSwitch is what the team set for a live channel.
type ChannelSwitch struct{ Enabled, Stopped bool }

// ChannelSwitches are the live channels by id.
func (s *Store) ChannelSwitches(ctx context.Context) (map[int64]ChannelSwitch, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, enabled, stopped_at IS NOT NULL FROM streams WHERE stream_type = 'live'`)
	if err != nil {
		return nil, err
	}
	out := map[int64]ChannelSwitch{}
	var id int64
	var c ChannelSwitch
	_, err = pgx.ForEachRow(rows, []any{&id, &c.Enabled, &c.Stopped}, func() error { out[id] = c; return nil })
	return out, err
}

// ContentBouquets are the bouquets of a scope, in the panel's order.
func (s *Store) ContentBouquets(ctx context.Context, c ContentScope) ([]Bouquet, error) {
	list, err := s.ListBouquets(ctx)
	if err != nil || c.All {
		return list, err
	}
	return slices.DeleteFunc(list, func(b Bouquet) bool { return !slices.Contains(c.Bouquets, b.ID) }), nil
}

// ContentCategory is a category with how much of the scope it holds.
type ContentCategory struct {
	ID       int
	Name     string
	Type     string // live | vod | series
	IsAdult  bool
	Channels int // live channels (and VOD streams not in the library yet)
	Titles   int // library titles
}

// ContentCategories are the categories of a scope, in the panel's order; but
// for the team, those without anything of the scope in them are left out.
func (s *Store) ContentCategories(ctx context.Context, c ContentScope) ([]ContentCategory, error) {
	rows, err := s.pool.Query(ctx, `WITH ch AS (SELECT sc.category_id, count(*) AS n FROM stream_categories sc JOIN streams s ON s.id = sc.stream_id
			WHERE `+streamInScope+` GROUP BY 1),
		ti AS (SELECT ic.category_id, count(*) AS n FROM vod_item_categories ic JOIN vod_items i ON i.id = ic.item_id JOIN vod_libraries l ON l.id = i.library_id
			WHERE EXISTS (SELECT 1 FROM vod_files vf WHERE vf.item_id = i.id) AND `+itemInScope+` GROUP BY 1)
		SELECT c.id, c.name, c.category_type, c.is_adult, COALESCE(ch.n, 0)::int, COALESCE(ti.n, 0)::int
		FROM categories c LEFT JOIN ch ON ch.category_id = c.id LEFT JOIN ti ON ti.category_id = c.id
		WHERE $3::bool OR ch.n > 0 OR ti.n > 0
		ORDER BY c.category_type, c.sort_order, c.name, c.id`, c.args()...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ContentCategory])
}

// ContentTitle is a movie or series of the library.
type ContentTitle struct {
	ID            int64
	Kind          string // movie | series
	Title         string
	OriginalTitle string
	Year          *int
	TMDB          int // 0 = not matched
	Rating        float64
	Genres        []string
	Episodes      int // series: episodes that can be played
	IsAdult       bool
	CategoryIDs   []int
	AddedAt       time.Time
	UpdatedAt     time.Time // when it last got something to watch
}

// ContentTitleFilter filters the titles; the zero value is every one.
type ContentTitleFilter struct {
	Kind         string // "" | movie | series
	Search       string // in the title and the original one
	Category     int
	UpdatedSince *time.Time
	AfterID      int64
	Limit        int
}

// PageTitles are the library titles of a scope that can be played, by id, a
// page at a time; more: there are others after it.
func (s *Store) PageTitles(ctx context.Context, c ContentScope, f ContentTitleFilter) (list []ContentTitle, more bool, err error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `SELECT i.id, l.kind, i.title, COALESCE(i.original_title, ''), i.year, COALESCE(i.tmdb_id, 0), COALESCE(i.rating, 0)::float8, COALESCE(i.genres, '{}'),
			CASE WHEN l.kind = 'series' THEN (SELECT count(DISTINCT vf.episode_id) FROM vod_files vf WHERE vf.item_id = i.id) ELSE 0 END::int,
			l.adult, ARRAY(SELECT ic.category_id FROM vod_item_categories ic WHERE ic.item_id = i.id ORDER BY ic.main DESC, 1),
			i.added_at, GREATEST(i.added_at, i.content_at)
		FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id
		WHERE EXISTS (SELECT 1 FROM vod_files vf WHERE vf.item_id = i.id) AND `+itemInScope+`
			AND i.id > $4 AND ($5 = '' OR l.kind = $5)
			AND ($6 = '' OR position(lower($6) IN lower(i.title)) > 0 OR position(lower($6) IN lower(COALESCE(i.original_title, ''))) > 0)
			AND ($7 = 0 OR EXISTS (SELECT 1 FROM vod_item_categories fc WHERE fc.item_id = i.id AND fc.category_id = $7))
			AND ($8::timestamptz IS NULL OR GREATEST(i.added_at, i.content_at) >= $8)
		ORDER BY i.id LIMIT $9`, c.args(f.AfterID, f.Kind, f.Search, f.Category, f.UpdatedSince, limit+1)...)
	if err != nil {
		return nil, false, err
	}
	list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ContentTitle])
	if err != nil {
		return nil, false, err
	}
	if len(list) > limit {
		return list[:limit], true, nil
	}
	return list, false, nil
}
