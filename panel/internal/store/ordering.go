package store

import (
	"context"
	"sync"
	"time"
)

// Ordering is how the apps of one line see the channels: categories in the
// order of the line's bouquets (its own order, else the global one; inside a
// bouquet the category order), channels by their position in the category,
// numbers counting on – or starting at a category's fixed number.
type Ordering struct {
	bouquetRank map[int]int // category → rank of the first bouquet of the line containing it (nil: global order)
	pos         map[posKey]int
	start       map[int]int // category → first channel number
}

type posKey struct {
	cat    int
	stream int64
}

// CategoryRank is the bouquet rank of a category for the line (0 for every category when the line has no bouquets).
func (o *Ordering) CategoryRank(cat int) int {
	if o == nil || o.bouquetRank == nil {
		return 0
	}
	if r, ok := o.bouquetRank[cat]; ok {
		return r
	}
	return 1 << 30
}

// Position of a channel inside a category (0: unknown, before the numbered ones).
func (o *Ordering) Position(cat int, stream int64) int {
	if o == nil {
		return 0
	}
	return o.pos[posKey{cat, stream}]
}

// NumberStart is the fixed first channel number of a category (0: count on).
func (o *Ordering) NumberStart(cat int) int {
	if o == nil {
		return 0
	}
	return o.start[cat]
}

// orderCache keeps what is the same for every line (positions, number starts,
// the categories of each bouquet) until the catalog changes.
type orderCache struct {
	mu          sync.Mutex
	gen         uint64
	expires     time.Time
	pos         map[posKey]int
	start       map[int]int
	bouquetCats map[int][]int
}

func (s *Store) orderBase(ctx context.Context) (*orderCache, error) {
	c := s.order
	gen := s.lists.gen.Load()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pos != nil && c.gen == gen && time.Now().Before(c.expires) {
		return c, nil
	}
	pos := map[posKey]int{}
	rows, err := s.pool.Query(ctx, `SELECT category_id, stream_id, position FROM stream_categories`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k posKey
		var p int
		if err := rows.Scan(&k.cat, &k.stream, &p); err != nil {
			rows.Close()
			return nil, err
		}
		pos[k] = p
	}
	rows.Close()
	if err := rows.Err(); err != nil { // cut off: not the whole order
		return nil, err
	}
	start := map[int]int{}
	rows, err = s.pool.Query(ctx, `SELECT id, number_start FROM categories WHERE number_start IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, n int
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return nil, err
		}
		start[id] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil { // cut off: not the whole order
		return nil, err
	}
	bc := map[int][]int{}
	rows, err = s.pool.Query(ctx, `SELECT bouquet_id, category_id FROM bouquet_categories
		UNION SELECT bs.bouquet_id, sc.category_id FROM bouquet_streams bs JOIN stream_categories sc ON sc.stream_id = bs.stream_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var b, cat int
		if err := rows.Scan(&b, &cat); err != nil {
			rows.Close()
			return nil, err
		}
		bc[b] = append(bc[b], cat)
	}
	rows.Close()
	if err := rows.Err(); err != nil { // cut off: not the whole order
		return nil, err
	}
	c.pos, c.start, c.bouquetCats, c.gen, c.expires = pos, start, bc, gen, time.Now().Add(time.Minute)
	return c, nil
}

// OrderingFor is the order the line's apps get.
func (s *Store) OrderingFor(ctx context.Context, userID int64) (*Ordering, error) {
	base, err := s.orderBase(ctx)
	if err != nil {
		return nil, err
	}
	o := &Ordering{pos: base.pos, start: base.start}
	bqs, err := s.LineBouquetOrder(ctx, userID)
	if err != nil || len(bqs) == 0 {
		return o, err
	}
	o.bouquetRank = map[int]int{}
	for rank, b := range bqs {
		for _, cat := range base.bouquetCats[b] {
			if _, ok := o.bouquetRank[cat]; !ok {
				o.bouquetRank[cat] = rank
			}
		}
	}
	return o, nil
}

// LineBouquetOrder lists the bouquets of a line in the order its apps show
// them: the line's own order when set, else the global bouquet order. The
// bouquets of its add-ons (line_bouquets) come after those it ordered itself.
func (s *Store) LineBouquetOrder(ctx context.Context, userID int64) ([]int, error) {
	return s.bouquetOrder(ctx, "line_bouquets", userID)
}

// LineOwnBouquetOrder is LineBouquetOrder without the add-ons' bouquets: what
// the line can put in an order of its own (SetLineBouquetOrder).
func (s *Store) LineOwnBouquetOrder(ctx context.Context, userID int64) ([]int, error) {
	return s.bouquetOrder(ctx, "user_bouquets", userID)
}

func (s *Store) bouquetOrder(ctx context.Context, table string, userID int64) ([]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT ub.bouquet_id FROM `+table+` ub JOIN bouquets b ON b.id = ub.bouquet_id
		WHERE ub.user_id = $1 ORDER BY ub.position NULLS LAST, b.sort_order, b.name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// LineHasOwnOrder tells whether the line orders its bouquets itself.
func (s *Store) LineHasOwnOrder(ctx context.Context, userID int64) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_bouquets WHERE user_id = $1 AND position IS NOT NULL)`, userID).Scan(&ok)
	return ok, err
}

// SetLineBouquetOrder stores the line's own bouquet order (ids of its
// bouquets, first = top); an empty list goes back to the global order.
func (s *Store) SetLineBouquetOrder(ctx context.Context, userID int64, ids []int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE user_bouquets SET position = NULL WHERE user_id = $1`, userID); err != nil {
		return err
	}
	if len(ids) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE user_bouquets ub SET position = x.pos
			FROM unnest($2::int[]) WITH ORDINALITY AS x(id, pos) WHERE ub.user_id = $1 AND ub.bouquet_id = x.id`, userID, ids); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.lists.invalidate()
	return nil
}

// ReorderBouquets sets the global bouquet order; resetLines drops the lines' own orders.
func (s *Store) ReorderBouquets(ctx context.Context, ids []int, resetLines bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE bouquets b SET sort_order = x.pos
		FROM unnest($1::int[]) WITH ORDINALITY AS x(id, pos) WHERE b.id = x.id`, ids); err != nil {
		return err
	}
	if resetLines {
		if _, err := tx.Exec(ctx, `UPDATE user_bouquets SET position = NULL WHERE position IS NOT NULL`); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.lists.invalidate()
	return nil
}

// CategoryChannel is a channel in the order editor of a category.
type CategoryChannel struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Logo     string `json:"logo"`
	Enabled  bool   `json:"enabled"`
	Position int    `json:"position"`
}

// CategoryChannels lists a category's channels in their order.
func (s *Store) CategoryChannels(ctx context.Context, categoryID int) ([]CategoryChannel, error) {
	rows, err := s.pool.Query(ctx, `SELECT s.id, s.name, s.logo_url, s.enabled, sc.position FROM stream_categories sc
		JOIN streams s ON s.id = sc.stream_id WHERE sc.category_id = $1 ORDER BY sc.position, s.sort_order, s.id`, categoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CategoryChannel{}
	for rows.Next() {
		var c CategoryChannel
		if err := rows.Scan(&c.ID, &c.Name, &c.Logo, &c.Enabled, &c.Position); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ReorderCategoryChannels sets the channel order of a category (ids first = top)
// and its first channel number (nil: count on from the category before).
func (s *Store) ReorderCategoryChannels(ctx context.Context, categoryID int, ids []int64, numberStart *int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE stream_categories sc SET position = x.pos
		FROM unnest($2::bigint[]) WITH ORDINALITY AS x(id, pos) WHERE sc.category_id = $1 AND sc.stream_id = x.id`, categoryID, ids); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE categories SET number_start = $2 WHERE id = $1`, categoryID, numberStart); err != nil {
		return mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.lists.invalidate()
	return nil
}

// NewOrdering builds an Ordering by hand (tests): bouquet rank per category,
// channel ids per category in their order, first numbers per category.
func NewOrdering(bouquetRank map[int]int, channels map[int][]int64, start map[int]int) *Ordering {
	o := &Ordering{bouquetRank: bouquetRank, pos: map[posKey]int{}, start: start}
	for cat, ids := range channels {
		for i, id := range ids {
			o.pos[posKey{cat, id}] = i + 1
		}
	}
	return o
}
