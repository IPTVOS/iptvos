package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// CatalogContent is what a template makes: categories, and bouquets that
// hold some of them. Order is the order in the lists.
type CatalogContent struct {
	Categories []TemplateCategory `json:"categories"`
	Bouquets   []TemplateBouquet  `json:"bouquets"`
}

type TemplateCategory struct {
	Name  string `json:"name"`
	Type  string `json:"type"` // live | vod | series
	Adult bool   `json:"adult,omitempty"`
	// Language: the content language of a movie / series category ("" = the default)
	Language string `json:"language,omitempty"`
}

// TemplateBouquet holds categories by their position in Categories.
type TemplateBouquet struct {
	Name       string `json:"name"`
	Categories []int  `json:"categories"`
}

// CatalogTemplate is a template the operator saved.
type CatalogTemplate struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	CatalogContent
}

func (s *Store) CatalogTemplates(ctx context.Context) ([]CatalogTemplate, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, created_at, content FROM catalog_templates ORDER BY lower(name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CatalogTemplate{}
	for rows.Next() {
		var t CatalogTemplate
		if err := rows.Scan(&t.ID, &t.Name, &t.CreatedAt, &t.CatalogContent); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SaveCatalogTemplate keeps the categories made by hand and the bouquets with
// those they hold as a template (a library's automatic categories come with
// the library, so they stay out).
func (s *Store) SaveCatalogTemplate(ctx context.Context, name string) (*CatalogTemplate, error) {
	t := CatalogTemplate{Name: name, CatalogContent: CatalogContent{Categories: []TemplateCategory{}, Bouquets: []TemplateBouquet{}}}
	rows, err := s.pool.Query(ctx, `SELECT id, name, category_type, is_adult, content_language FROM categories
		WHERE auto_rule IS NULL ORDER BY category_type, sort_order, name`)
	if err != nil {
		return nil, err
	}
	pos := map[int]int{}
	for rows.Next() {
		var id int
		var c TemplateCategory
		if err := rows.Scan(&id, &c.Name, &c.Type, &c.Adult, &c.Language); err != nil {
			rows.Close()
			return nil, err
		}
		pos[id] = len(t.Categories)
		t.Categories = append(t.Categories, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `SELECT b.name, COALESCE(array_agg(bc.category_id) FILTER (WHERE bc.category_id IS NOT NULL), '{}')
		  FROM bouquets b LEFT JOIN bouquet_categories bc ON bc.bouquet_id = b.id GROUP BY b.id ORDER BY b.sort_order, b.name`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		b := TemplateBouquet{Categories: []int{}}
		var ids []int
		if err := rows.Scan(&b.Name, &ids); err != nil {
			rows.Close()
			return nil, err
		}
		for _, id := range ids {
			if p, ok := pos[id]; ok {
				b.Categories = append(b.Categories, p)
			}
		}
		t.Bouquets = append(t.Bouquets, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(t.Categories)+len(t.Bouquets) == 0 {
		return nil, ErrNotFound
	}
	if err := s.pool.QueryRow(ctx, `INSERT INTO catalog_templates (name, content) VALUES ($1, $2) RETURNING id, created_at`,
		name, t.CatalogContent).Scan(&t.ID, &t.CreatedAt); err != nil {
		return nil, mapErr(err)
	}
	return &t, nil
}

func (s *Store) DeleteCatalogTemplate(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM catalog_templates WHERE id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ApplyCatalogContent makes the categories and bouquets that do not exist yet
// (the name decides, upper and lower case alike); what is there stays as it
// is, and a new bouquet takes existing categories too. All or nothing.
func (s *Store) ApplyCatalogContent(ctx context.Context, in CatalogContent) (categories, bouquets int, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback(ctx)
	ids := make([]int, len(in.Categories))
	for i, c := range in.Categories {
		err := tx.QueryRow(ctx, `SELECT id FROM categories WHERE category_type = $2 AND lower(name) = lower($1) ORDER BY name = $1 DESC LIMIT 1`, c.Name, c.Type).Scan(&ids[i])
		if errors.Is(err, pgx.ErrNoRows) {
			if c.Type == "live" {
				c.Language = ""
			}
			err = tx.QueryRow(ctx, `INSERT INTO categories (name, category_type, sort_order, is_adult, content_language)
				VALUES ($1, $2, (SELECT COALESCE(max(sort_order), 0) + 1 FROM categories WHERE category_type = $2), $3, $4) RETURNING id`,
				c.Name, c.Type, c.Adult, c.Language).Scan(&ids[i])
			categories++
		}
		if err != nil {
			return 0, 0, mapErr(err)
		}
	}
	for _, b := range in.Bouquets {
		var id int
		err := tx.QueryRow(ctx, `INSERT INTO bouquets (name, sort_order)
			SELECT $1, (SELECT COALESCE(max(sort_order), 0) + 1 FROM bouquets) WHERE NOT EXISTS (SELECT 1 FROM bouquets WHERE lower(name) = lower($1))
			RETURNING id`, b.Name).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, 0, mapErr(err)
		}
		bouquets++
		for _, p := range b.Categories {
			if _, err := tx.Exec(ctx, `INSERT INTO bouquet_categories (bouquet_id, category_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, ids[p]); err != nil {
				return 0, 0, mapErr(err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, err
	}
	s.lists.invalidate()
	return categories, bouquets, nil
}
