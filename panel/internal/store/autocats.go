package store

import (
	"context"
	"encoding/json"
	"slices"
	"time"
)

// Automatic categories (migration 0110): rules that place library titles.

// AutoRule fills an automatic category. Type genre: TMDB genre Genre; years:
// From..To (0 = open); smart: one of SmartRows. Library: the library it is for.
type AutoRule struct {
	Library int    `json:"library"`
	Type    string `json:"type"` // genre | years | smart
	Genre   int    `json:"genre,omitempty"`
	Studio  string `json:"studio,omitempty"` // type studio: Adult Scenes, by the studio (the item)
	From    int    `json:"from,omitempty"`
	To      int    `json:"to,omitempty"`
	Smart   string `json:"smart,omitempty"`
	Top     int    `json:"top,omitempty"` // genre: only a title's first Top genres count (0 = all)
}

// SmartRows are the smart categories a library can have, in their order on top.
var SmartRows = []string{"recent", "this_year", "top_rated", "uhd", "family", "documentary", "classics"}

// TMDB genre ids the smart rows use (movie and TV ids differ for some).
var (
	familyGenres      = []int{10751, 16, 10762} // Family, Animation, Kids (TV)
	documentaryGenres = []int{99}
)

const recentDays = 14

// Match: the title belongs in the category.
func (r *AutoRule) Match(it *VODItem, now time.Time) bool {
	if r == nil || it.LibraryID != r.Library {
		return false
	}
	year := 0
	if it.Year != nil {
		year = *it.Year
	}
	switch r.Type {
	case "genre":
		ids := it.GenreIDs
		if r.Top > 0 && len(ids) > r.Top {
			ids = ids[:r.Top]
		}
		return slices.Contains(ids, r.Genre)
	case "studio":
		return it.Title == r.Studio
	case "years":
		return year > 0 && (r.From == 0 || year >= r.From) && (r.To == 0 || year <= r.To)
	case "smart":
		switch r.Smart {
		case "recent":
			return now.Sub(it.ContentAt) <= recentDays*24*time.Hour
		case "this_year":
			return year >= now.Year()
		case "top_rated":
			return it.Rating >= 7.5
		case "uhd":
			return it.MaxResolution >= 2160
		case "family":
			return slices.ContainsFunc(it.GenreIDs, func(g int) bool { return slices.Contains(familyGenres, g) })
		case "documentary":
			return slices.ContainsFunc(it.GenreIDs, func(g int) bool { return slices.Contains(documentaryGenres, g) })
		case "classics":
			return year > 0 && year < 1990 && it.Rating >= 7.5
		}
	}
	return false
}

// YearRange is a year category of a library.
type YearRange struct {
	From  int    `json:"from"` // 0 = open
	To    int    `json:"to"`   // 0 = open
	Label string `json:"label"`
}

// DefaultYears: the ranges a library gets until it sets its own.
func DefaultYears(now time.Time) []YearRange {
	y := now.Year()
	return []YearRange{
		{From: y, To: 0, Label: itoa(y)},
		{From: 2021, To: y - 1, Label: "2021–" + itoa(y-1)},
		{From: 2011, To: 2020, Label: "2011–2020"},
		{From: 2000, To: 2010, Label: "2000–2010"},
		{From: 1990, To: 1999, Label: "1990–1999"},
		{From: 0, To: 1989, Label: "≤ 1989"},
	}
}

// AutoCategory: an automatic category as the sync sees it.
type AutoCategory struct {
	ID   int
	Key  string
	Rule AutoRule
}

// AutoCategoriesOf: the automatic categories of a library, by key.
func (s *Store) AutoCategoriesOf(ctx context.Context, libraryID int) (map[string]AutoCategory, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, auto_key, auto_rule FROM categories WHERE auto_key IS NOT NULL AND (auto_rule->>'library')::int = $1`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]AutoCategory{}
	for rows.Next() {
		var c AutoCategory
		var raw []byte
		if err := rows.Scan(&c.ID, &c.Key, &raw); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &c.Rule)
		out[c.Key] = c
	}
	return out, rows.Err()
}

// CreateAutoCategory adds an automatic category at the end of its type (a
// name taken by another category gets the library's name added) and puts it
// in the bouquets that hold its library.
func (s *Store) CreateAutoCategory(ctx context.Context, name, typ, key string, rule AutoRule, libName string) (int, error) {
	rj, _ := json.Marshal(rule)
	var id int
	for i, n := range []string{name, name + " (" + libName + ")", name + " (" + libName + " " + itoa(rule.Library) + ")"} {
		err := s.pool.QueryRow(ctx, `INSERT INTO categories (name, category_type, sort_order, auto_key, auto_rule)
			VALUES ($1, $2, (SELECT COALESCE(max(sort_order), 0) + 1 FROM categories WHERE category_type = $2), $3, $4)
			ON CONFLICT (name, category_type) DO NOTHING RETURNING id`, n, typ, key, rj).Scan(&id)
		if err == nil {
			break
		}
		if i == 2 {
			return 0, mapErr(err)
		}
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO bouquet_categories (bouquet_id, category_id)
		SELECT bouquet_id, $1 FROM bouquet_libraries WHERE library_id = $2 ON CONFLICT DO NOTHING`, id, rule.Library); err != nil {
		return id, err
	}
	s.lists.invalidate()
	return id, nil
}

// MarkLibraryCategoriesAdult: the automatic categories of a library follow its adult setting.
func (s *Store) MarkLibraryCategoriesAdult(ctx context.Context, libraryID int, adult bool) error {
	tag, err := s.pool.Exec(ctx, `UPDATE categories SET is_adult = $2 WHERE auto_rule IS NOT NULL AND (auto_rule->>'library')::int = $1 AND is_adult <> $2`, libraryID, adult)
	if err == nil && tag.RowsAffected() > 0 {
		s.lists.invalidate()
	}
	return err
}

// SetAutoRule changes the rule of an automatic category (the library's setting changed).
func (s *Store) SetAutoRule(ctx context.Context, id int, rule AutoRule) error {
	rj, _ := json.Marshal(rule)
	_, err := s.pool.Exec(ctx, `UPDATE categories SET auto_rule = $2 WHERE id = $1`, id, rj)
	s.lists.invalidate()
	return err
}

// RenewAutoCategory gives an automatic category another key and rule. Its name
// follows from oldName to name (with the library's name behind it, if it has
// that), unless it was renamed or the new name is taken.
func (s *Store) RenewAutoCategory(ctx context.Context, id int, key string, rule AutoRule, oldName, name string) error {
	rj, _ := json.Marshal(rule)
	_, err := s.pool.Exec(ctx, `UPDATE categories c SET auto_key = $2, auto_rule = $3, name = CASE WHEN n.name IS NULL
			OR EXISTS (SELECT 1 FROM categories o WHERE o.name = n.name AND o.category_type = c.category_type) THEN c.name ELSE n.name END
		FROM (SELECT id, CASE WHEN name = $4 OR starts_with(name, $4 || ' (') THEN $5 || substr(name, length($4) + 1) END AS name FROM categories) n
		WHERE c.id = $1 AND n.id = c.id`, id, key, rj, oldName, name)
	s.lists.invalidate()
	return err
}

// DeleteCategories removes categories (automatic ones the sync no longer wants).
func (s *Store) DeleteCategories(ctx context.Context, ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM categories WHERE id = ANY($1) AND auto_key IS NOT NULL`, ids)
	s.lists.invalidate()
	return err
}

// LibraryGenre: a TMDB genre of a library with its name and how many titles have it.
type LibraryGenre struct {
	ID    int
	Name  string
	Count int
}

// LibraryGenres: the genres of a library's titles (with files), most used
// first; top > 0 counts only each title's first top genres.
func (s *Store) LibraryGenres(ctx context.Context, libraryID, top int) ([]LibraryGenre, error) {
	rows, err := s.pool.Query(ctx, `SELECT g.id, max(g.name), count(*) FROM vod_items i
		CROSS JOIN LATERAL unnest(i.genre_ids, i.genres) WITH ORDINALITY AS g(id, name, n)
		WHERE i.library_id = $1 AND g.id IS NOT NULL AND ($2 = 0 OR g.n <= $2) AND EXISTS (SELECT 1 FROM vod_files f WHERE f.item_id = i.id)
		GROUP BY g.id ORDER BY count(*) DESC, max(g.name)`, libraryID, top)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LibraryGenre
	for rows.Next() {
		var g LibraryGenre
		var name *string
		if err := rows.Scan(&g.ID, &name, &g.Count); err != nil {
			return nil, err
		}
		if name != nil {
			g.Name = *name
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ItemGenreNames: titles of a library with genre names but no genre ids yet
// (from before migration 0110): id → names.
func (s *Store) ItemGenreNames(ctx context.Context, libraryID int) (map[int64][]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, genres FROM vod_items WHERE library_id = $1 AND cardinality(genre_ids) = 0 AND cardinality(genres) > 0`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]string{}
	for rows.Next() {
		var id int64
		var g []string
		if err := rows.Scan(&id, &g); err != nil {
			return nil, err
		}
		out[id] = g
	}
	return out, rows.Err()
}

func (s *Store) SetGenreIDs(ctx context.Context, id int64, ids []int) error {
	_, err := s.pool.Exec(ctx, `UPDATE vod_items SET genre_ids = $2 WHERE id = $1`, id, ids)
	return err
}

// DeleteAutoCategoriesOf removes a (deleted) library's automatic categories.
func (s *Store) DeleteAutoCategoriesOf(ctx context.Context, libraryID int) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM categories WHERE auto_key IS NOT NULL AND (auto_rule->>'library')::int = $1`, libraryID)
	s.lists.invalidate()
	return err
}
