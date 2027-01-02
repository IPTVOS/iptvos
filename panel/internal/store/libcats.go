package store

import (
	"context"
	"errors"
	"time"
)

// ---- manual categories of library titles ---------------------------------------------
//
// A library series can be put into a category of type 'series', a library
// movie into one of type 'vod' (vod_item_categories, one per title). Titles
// without one stay in their automatic genre category in the apps.

// ItemCategoryAssignments returns item id → manual category for every assigned title.
func (s *Store) ItemCategoryAssignments(ctx context.Context) (map[int64]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT item_id, category_id FROM vod_item_categories`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var cat int
		if err := rows.Scan(&id, &cat); err != nil {
			return nil, err
		}
		out[id] = cat
	}
	return out, rows.Err()
}

// ItemCategoryMark changes whenever an assignment does (ItemCategoryAssignments).
func (s *Store) ItemCategoryMark(ctx context.Context) (string, error) {
	var mark string
	err := s.pool.QueryRow(ctx, `SELECT count(*) || ':' || COALESCE(sum(hashint8(item_id * 1000003 + category_id)), 0) FROM vod_item_categories`).Scan(&mark)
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

// ItemCategory returns the manual category of a title (nil: automatic).
func (s *Store) ItemCategory(ctx context.Context, itemID int64) (*int, error) {
	var cat *int
	err := s.pool.QueryRow(ctx, `SELECT category_id FROM vod_item_categories WHERE item_id = $1`, itemID).Scan(&cat)
	if err != nil {
		if err = mapErr(err); errors.Is(err, ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return cat, nil
}

// SetItemsCategory puts titles into a manual category (categoryID 0: back to
// the automatic one). Only titles whose kind fits the category type move
// (series → 'series', movies → 'vod'); returns how many were changed.
func (s *Store) SetItemsCategory(ctx context.Context, itemIDs []int64, categoryID int) (int64, error) {
	return s.setItemsCategory(ctx, itemIDs, categoryID, true)
}

// GiveItemsCategory is SetItemsCategory for an import: a title that is in a
// category already – by hand or by an earlier import – stays there.
func (s *Store) GiveItemsCategory(ctx context.Context, itemIDs []int64, categoryID int) (int64, error) {
	if categoryID == 0 {
		return 0, nil
	}
	return s.setItemsCategory(ctx, itemIDs, categoryID, false)
}

func (s *Store) setItemsCategory(ctx context.Context, itemIDs []int64, categoryID int, move bool) (int64, error) {
	if len(itemIDs) == 0 {
		return 0, nil
	}
	if categoryID == 0 {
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
	tag, err := s.pool.Exec(ctx, `INSERT INTO vod_item_categories (item_id, category_id)
		SELECT i.id, $2 FROM vod_items i WHERE i.id = ANY($1) AND i.kind = $3
		ON CONFLICT (item_id) DO UPDATE SET category_id = EXCLUDED.category_id WHERE $4`, itemIDs, categoryID, kind, move)
	if err != nil {
		return 0, mapErr(err)
	}
	s.lists.invalidate()
	return tag.RowsAffected(), nil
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

// RemoveFromCategory sends titles of a category back to their automatic one.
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
	CategoryID   *int      `json:"category_id"`
	CategoryName string    `json:"category_name"`
	AddedAt      time.Time `json:"added_at"`
}

const titleCols = `SELECT i.id, i.kind, i.title, i.year, i.poster, i.library_id, l.name, i.genres,
	ic.category_id, COALESCE(c.name, ''), i.added_at
	FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id
	LEFT JOIN vod_item_categories ic ON ic.item_id = i.id LEFT JOIN categories c ON c.id = ic.category_id`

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
			&t.CategoryID, &t.CategoryName, &t.AddedAt); err != nil {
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
	return s.queryTitles(ctx, titleCols+` WHERE ic.category_id = $1 ORDER BY i.title, i.year`, categoryID)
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
