package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ---- manual categories of library titles ---------------------------------------------
//
// A library series can be put into a category of type 'series', a library
// movie into one of type 'vod' – several of them, one being its main one
// (vod_item_categories.main, migration 0339). Titles without any stay in their
// automatic genre category in the apps.

// ItemCategoryAssignments returns item id → its manual categories for every
// assigned title: the main one first, the others in the panel's order. The
// lists are shared between titles: they are only read. A player's request
// reads all of them, so the database neither joins nor sorts, and a title
// with one category costs no list of its own.
func (s *Store) ItemCategoryAssignments(ctx context.Context) (map[int64][]int, error) {
	// one number says both, the category and whether it is the main one: fewer bytes to read
	rows, err := s.pool.Query(ctx, `SELECT item_id, CASE WHEN main THEN category_id ELSE -category_id END FROM vod_item_categories`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, alone := make(map[int64][]int, s.placedTitles.Load()), map[int][]int{} // as large as last time: it need not grow
	var several []int64
	for rows.Next() {
		var id int64
		var cat int
		if err := rows.Scan(&id, &cat); err != nil {
			return nil, err
		}
		main := cat > 0
		if !main {
			cat = -cat
		}
		have := out[id]
		if len(have) == 1 {
			several = append(several, id)
		}
		switch {
		case len(have) == 0:
			one, ok := alone[cat]
			if !ok {
				one = []int{cat}
				alone[cat] = one
			}
			out[id] = one
		case main:
			out[id] = append([]int{cat}, have...)
		default:
			out[id] = append(slices.Clip(have), cat)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.placedTitles.Store(int64(len(out)))
	if len(several) == 0 {
		return out, nil
	}
	var order []int
	if order, err = s.categoryOrder(ctx); err != nil {
		return nil, err
	}
	place := make(map[int]int, len(order))
	for i, id := range order {
		place[id] = i
	}
	for _, id := range several {
		slices.SortFunc(out[id][1:], func(a, b int) int { return place[a] - place[b] })
	}
	return out, nil
}

// categoryOrder: the ids of all categories in the panel's order.
func (s *Store) categoryOrder(ctx context.Context) ([]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM categories ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int])
}

// ItemCategoryMark changes whenever an assignment does (ItemCategoryAssignments).
func (s *Store) ItemCategoryMark(ctx context.Context) (string, error) {
	var mark string
	err := s.pool.QueryRow(ctx, `SELECT count(*) || ':' || COALESCE(sum(hashint8(item_id * 1000003 + category_id * 2 + main::int)), 0) FROM vod_item_categories`).Scan(&mark)
	return mark, err
}

// LibraryCategoryGrants: movie / series categories included in the line's
// bouquets. Their titles are visible to the line even when their library is
// not in its bouquets (as whole channel categories are for channels).
func (s *Store) LibraryCategoryGrants(ctx context.Context, userID int64) (map[int]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT bc.category_id
		FROM user_bouquets ub JOIN bouquet_categories bc ON bc.bouquet_id = ub.bouquet_id
		JOIN categories c ON c.id = bc.category_id AND c.category_type IN ('vod', 'series')
		WHERE ub.user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// LibrariesOfCategories: enabled libraries holding titles of the given
// categories – placed by hand, or the library an automatic one is of – without
// their counters.
func (s *Store) LibrariesOfCategories(ctx context.Context, cats []int) ([]Library, error) {
	ids := make([]int32, len(cats))
	for i, c := range cats {
		ids[i] = int32(c)
	}
	rows, err := s.pool.Query(ctx, libraryHead+` WHERE l.enabled AND l.id IN (
		SELECT i.library_id FROM vod_item_categories ic JOIN vod_items i ON i.id = ic.item_id WHERE ic.category_id = ANY($1)
		UNION SELECT (c.auto_rule->>'library')::int FROM categories c WHERE c.id = ANY($1) AND c.auto_rule IS NOT NULL)
		ORDER BY l.sort_order, l.name`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Library{}
	for rows.Next() {
		l, err := scanLibrary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

// ItemCategory returns the main manual category of a title (nil: automatic).
func (s *Store) ItemCategory(ctx context.Context, itemID int64) (*int, error) {
	var cat *int
	err := s.pool.QueryRow(ctx, `SELECT category_id FROM vod_item_categories WHERE item_id = $1 AND main`, itemID).Scan(&cat)
	if err != nil {
		if err = mapErr(err); errors.Is(err, ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return cat, nil
}

// ItemCategories returns the manual categories of a title, the main one first.
func (s *Store) ItemCategories(ctx context.Context, itemID int64) ([]int, error) {
	rows, err := s.pool.Query(ctx, strings.Replace(itemCategoriesOf, "$2", "$1", 1), itemID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if out == nil {
		out = []int{}
	}
	return out, err
}

// itemCategoriesOf: the manual categories of title $2, the main one first.
const itemCategoriesOf = `SELECT ic.category_id FROM vod_item_categories ic JOIN categories c ON c.id = ic.category_id
	WHERE ic.item_id = $2 ORDER BY ic.main DESC, c.sort_order, c.id`

// How titles are put into manual categories.
const (
	CategoryReplace = "replace" // these titles are in this category alone (0: in none, the automatic ones stay)
	CategoryAdd     = "add"     // also in this category; the main one of a title that had none
	CategoryRemove  = "remove"  // out of this category; another one becomes the main one
	CategoryMain    = "main"    // in this category, as the main one
	categoryGive    = "give"    // an import: only titles that are in no category yet
)

// SetItemsCategory puts titles into one manual category alone (categoryID 0:
// back to the automatic ones). Only titles whose kind fits the category type
// move (series → 'series', movies → 'vod'); returns how many were changed.
func (s *Store) SetItemsCategory(ctx context.Context, itemIDs []int64, categoryID int) (int64, error) {
	return s.ChangeItemsCategory(ctx, itemIDs, categoryID, CategoryReplace)
}

// GiveItemsCategory is SetItemsCategory for an import: a title that is in a
// category already – by hand or by an earlier import – stays as it is.
func (s *Store) GiveItemsCategory(ctx context.Context, itemIDs []int64, categoryID int) (int64, error) {
	if categoryID == 0 {
		return 0, nil
	}
	return s.ChangeItemsCategory(ctx, itemIDs, categoryID, categoryGive)
}

// ChangeItemsCategory changes the manual categories of titles (how: one of
// the Category… ways) and returns how many titles were changed. Titles whose
// kind does not fit the category type are left alone.
func (s *Store) ChangeItemsCategory(ctx context.Context, itemIDs []int64, categoryID int, how string) (int64, error) {
	if len(itemIDs) == 0 {
		return 0, nil
	}
	if categoryID == 0 {
		if how != CategoryReplace {
			return 0, ErrInvalid
		}
		tag, err := s.pool.Exec(ctx, `DELETE FROM vod_item_categories WHERE item_id = ANY($1)`, itemIDs)
		if err != nil {
			return 0, err
		}
		s.lists.invalidate()
		return tag.RowsAffected(), nil
	}
	var typ string
	if err := s.pool.QueryRow(ctx, `SELECT category_type FROM categories WHERE id = $1`, categoryID).Scan(&typ); err != nil {
		return 0, mapErr(err)
	}
	if typ != "vod" && typ != "series" {
		return 0, ErrInvalid
	}
	kind := "series"
	if typ == "vod" {
		kind = "movie"
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockItems(ctx, tx, itemIDs); err != nil {
		return 0, err
	}
	// the titles of the right kind
	const fit = `(SELECT i.id FROM vod_items i WHERE i.id = ANY($1) AND i.kind = $3)`
	var tag pgconn.CommandTag
	switch how {
	case CategoryRemove:
		tag, err = tx.Exec(ctx, `DELETE FROM vod_item_categories WHERE category_id = $2 AND item_id = ANY($1)`, itemIDs, categoryID)
	case CategoryAdd:
		tag, err = tx.Exec(ctx, `INSERT INTO vod_item_categories (item_id, category_id) SELECT id, $2 FROM `+fit+` f ON CONFLICT DO NOTHING`, itemIDs, categoryID, kind)
	case categoryGive:
		tag, err = tx.Exec(ctx, `INSERT INTO vod_item_categories (item_id, category_id) SELECT id, $2 FROM `+fit+` f
			WHERE NOT EXISTS (SELECT 1 FROM vod_item_categories h WHERE h.item_id = f.id) ON CONFLICT DO NOTHING`, itemIDs, categoryID, kind)
	case CategoryReplace, CategoryMain: // counted: every title of the right kind
		first := `UPDATE vod_item_categories SET main = false WHERE main AND category_id <> $2 AND item_id IN ` + fit
		if how == CategoryReplace {
			first = `DELETE FROM vod_item_categories WHERE category_id <> $2 AND item_id IN ` + fit
		}
		if _, err = tx.Exec(ctx, first, itemIDs, categoryID, kind); err == nil {
			tag, err = tx.Exec(ctx, `INSERT INTO vod_item_categories (item_id, category_id, main) SELECT id, $2, true FROM `+fit+` f
				ON CONFLICT (item_id, category_id) DO UPDATE SET main = true`, itemIDs, categoryID, kind)
		}
	default:
		return 0, ErrInvalid
	}
	if err != nil {
		return 0, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	s.lists.invalidate()
	return tag.RowsAffected(), nil
}

// lockItems lets the changes of a title's categories wait for each other: two
// people who choose a main one at once get one after the other's, no error.
func lockItems(ctx context.Context, tx pgx.Tx, ids []int64) error {
	_, err := tx.Exec(ctx, `SELECT id FROM vod_items WHERE id = ANY($1) ORDER BY id FOR NO KEY UPDATE`, ids)
	return err
}

// SetItemCategories gives one title exactly these manual categories (all of
// its kind's type; none: back to the automatic ones), main being the main one
// (0: the first). from are those the caller saw, the main one first; when the
// title has others by now, nothing is saved (ErrChangedMeanwhile). nil: not
// checked.
func (s *Store) SetItemCategories(ctx context.Context, itemID int64, from, categoryIDs []int, main int) error {
	if main == 0 && len(categoryIDs) > 0 {
		main = categoryIDs[0]
	}
	if main != 0 && !slices.Contains(categoryIDs, main) {
		return ErrInvalid
	}
	ids := make([]int32, len(categoryIDs))
	for i, c := range categoryIDs {
		ids[i] = int32(c)
	}
	want := slices.Compact(slices.Sorted(slices.Values(ids)))
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockItems(ctx, tx, []int64{itemID}); err != nil {
		return err
	}
	if from != nil {
		rows, err := tx.Query(ctx, strings.Replace(itemCategoriesOf, "$2", "$1", 1), itemID)
		if err != nil {
			return err
		}
		have, err := pgx.CollectRows(rows, pgx.RowTo[int])
		if err != nil {
			return err
		}
		if !sameCategories(have, from) {
			return ErrChangedMeanwhile
		}
	}
	var fit int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM categories c JOIN vod_items i ON i.id = $1
		WHERE c.id = ANY($2) AND c.category_type = CASE WHEN i.kind = 'movie' THEN 'vod' ELSE 'series' END`, itemID, want).Scan(&fit); err != nil {
		return err
	}
	if fit != len(want) {
		return ErrInvalid
	}
	if _, err := tx.Exec(ctx, `DELETE FROM vod_item_categories WHERE item_id = $1`, itemID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO vod_item_categories (item_id, category_id, main) SELECT $1, c, c = $3 FROM unnest($2::int[]) c`, itemID, want, main); err != nil {
		return mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.lists.invalidate()
	return nil
}

// sameCategories: the same main category (the first) and the same others,
// whose order is only the panel's.
func sameCategories(a, b []int) bool {
	if len(a) != len(b) || len(a) > 0 && a[0] != b[0] {
		return false
	}
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// PutCategoryInBouquets keeps a movie / series category in these bouquets
// (the ones that exist); it is taken out of none.
func (s *Store) PutCategoryInBouquets(ctx context.Context, categoryID int, bouquetIDs []int) error {
	if len(bouquetIDs) == 0 {
		return nil
	}
	ids := make([]int32, len(bouquetIDs))
	for i, b := range bouquetIDs {
		ids[i] = int32(b)
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO bouquet_categories (bouquet_id, category_id)
		SELECT b.id, c.id FROM bouquets b, categories c WHERE b.id = ANY($1) AND c.id = $2 AND c.category_type IN ('vod', 'series')
		ON CONFLICT DO NOTHING`, ids, categoryID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() > 0 {
		s.lists.invalidate()
	}
	return nil
}

// RemoveFromCategory takes titles out of a category; a title left without
// any is back in its automatic ones.
func (s *Store) RemoveFromCategory(ctx context.Context, categoryID int, itemIDs []int64) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM vod_item_categories WHERE category_id = $1 AND item_id = ANY($2)`, categoryID, itemIDs)
	if err != nil {
		return 0, err
	}
	s.lists.invalidate()
	return tag.RowsAffected(), nil
}

// LibraryTitle is a library movie / series in the category pickers of the panel.
type LibraryTitle struct {
	ID           int64     `json:"id"`
	Kind         string    `json:"kind"`
	Title        string    `json:"title"`
	Year         *int      `json:"year"`
	Poster       string    `json:"poster"`
	LibraryID    int       `json:"library_id"`
	LibraryName  string    `json:"library_name"`
	Genres       []string  `json:"genres"`
	CategoryID   *int      `json:"category_id"` // its main manual category
	CategoryName string    `json:"category_name"`
	CategoryIDs  []int     `json:"category_ids"` // every manual one
	AddedAt      time.Time `json:"added_at"`
}

const titleCols = `SELECT i.id, i.kind, i.title, i.year, i.poster, i.library_id, l.name, i.genres,
	ic.category_id, COALESCE(c.name, ''), ARRAY(SELECT a.category_id FROM vod_item_categories a WHERE a.item_id = i.id ORDER BY a.main DESC, 1), i.added_at
	FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id
	LEFT JOIN vod_item_categories ic ON ic.item_id = i.id AND ic.main LEFT JOIN categories c ON c.id = ic.category_id`

func (s *Store) queryTitles(ctx context.Context, sql string, args ...any) ([]LibraryTitle, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LibraryTitle{}
	for rows.Next() {
		var t LibraryTitle
		if err := rows.Scan(&t.ID, &t.Kind, &t.Title, &t.Year, &t.Poster, &t.LibraryID, &t.LibraryName, &t.Genres,
			&t.CategoryID, &t.CategoryName, &t.CategoryIDs, &t.AddedAt); err != nil {
			return nil, err
		}
		if t.Genres == nil {
			t.Genres = []string{}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CategoryTitles lists the library titles placed in a category.
func (s *Store) CategoryTitles(ctx context.Context, categoryID int) ([]LibraryTitle, error) {
	return s.queryTitles(ctx, titleCols+` WHERE i.id IN (SELECT a.item_id FROM vod_item_categories a WHERE a.category_id = $1) ORDER BY i.title, i.year`, categoryID)
}

// SearchTitles finds library titles of a kind (movie | series) in every library by title.
func (s *Store) SearchTitles(ctx context.Context, kind, q string, limit int) ([]LibraryTitle, error) {
	return s.queryTitles(ctx, titleCols+` WHERE i.kind = $1
		AND ($2 = '' OR i.title ILIKE '%' || $2 || '%' OR i.original_title ILIKE '%' || $2 || '%' OR i.folder ILIKE '%' || $2 || '%')
		ORDER BY i.title, i.year LIMIT $3`, kind, q, limit)
}

// CategoryGrantsOfBouquets: movie / series categories in these bouquets.
func (s *Store) CategoryGrantsOfBouquets(ctx context.Context, bouquetIDs []int) (map[int]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT bc.category_id FROM bouquet_categories bc
		JOIN categories c ON c.id = bc.category_id AND c.category_type IN ('vod', 'series')
		WHERE bc.bouquet_id = ANY($1)`, bouquetIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
