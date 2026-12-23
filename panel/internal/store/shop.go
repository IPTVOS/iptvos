package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// ShopCategory groups packages in the shop's top navigation (migration 0055).
type ShopCategory struct {
	ID          int       `json:"id"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	Icon        string    `json:"icon"`
	Headline    string    `json:"headline"`
	Description string    `json:"description"`
	Enabled     bool      `json:"enabled"`
	SortOrder   int       `json:"sort_order"`
	CreatedAt   time.Time `json:"created_at"`
	Packages    int       `json:"packages"` // line and restream packages in it
	// Name, headline, description in other languages.
	Translations Translations `json:"translations"`
}

const shopCategoryCols = `c.id, c.name, c.slug, c.icon, c.headline, c.description, c.enabled, c.sort_order, c.created_at,
	(SELECT count(*) FROM packages p WHERE p.shop_category_id = c.id) + (SELECT count(*) FROM restream_packages r WHERE r.shop_category_id = c.id), c.translations`

func scanShopCategory(row interface{ Scan(...any) error }) (*ShopCategory, error) {
	var c ShopCategory
	if err := row.Scan(&c.ID, &c.Name, &c.Slug, &c.Icon, &c.Headline, &c.Description, &c.Enabled, &c.SortOrder, &c.CreatedAt, &c.Packages, &c.Translations); err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

func (s *Store) ListShopCategories(ctx context.Context, onlyEnabled bool) ([]ShopCategory, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+shopCategoryCols+` FROM shop_categories c WHERE NOT $1 OR c.enabled
		ORDER BY c.sort_order, c.id`, onlyEnabled)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ShopCategory{}
	for rows.Next() {
		c, err := scanShopCategory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// SaveShopCategory creates (id == 0) or replaces a category.
func (s *Store) SaveShopCategory(ctx context.Context, id int, c ShopCategory) (*ShopCategory, error) {
	var err error
	if id == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO shop_categories (name, slug, icon, headline, description, enabled, sort_order, translations)
			VALUES ($1, $2, $3, $4, $5, $6, (SELECT COALESCE(max(sort_order), 0) + 1 FROM shop_categories), COALESCE($7::jsonb, '{}'::jsonb)) RETURNING id`,
			c.Name, c.Slug, c.Icon, c.Headline, c.Description, c.Enabled, c.Translations).Scan(&id)
	} else {
		tag, e := s.pool.Exec(ctx, `UPDATE shop_categories SET name = $2, slug = $3, icon = $4, headline = $5, description = $6, enabled = $7,
			translations = COALESCE($8, translations) WHERE id = $1`, id, c.Name, c.Slug, c.Icon, c.Headline, c.Description, c.Enabled, c.Translations)
		if err = e; err == nil && tag.RowsAffected() == 0 {
			err = ErrNotFound
		}
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return scanShopCategory(s.pool.QueryRow(ctx, `SELECT `+shopCategoryCols+` FROM shop_categories c WHERE c.id = $1`, id))
}

func (s *Store) DeleteShopCategory(ctx context.Context, id int) error {
	return s.exec1(ctx, `DELETE FROM shop_categories WHERE id = $1`, id)
}

// MoveShopCategories sets the order of the categories (ids in their new order).
func (s *Store) MoveShopCategories(ctx context.Context, ids []int) error {
	_, err := s.pool.Exec(ctx, `UPDATE shop_categories c SET sort_order = o.n
		FROM unnest($1::int[]) WITH ORDINALITY AS o(id, n) WHERE c.id = o.id`, ids)
	return err
}

// Translations of shop content: language -> field -> text (English is the
// main text; a missing translation falls back to it).
type Translations map[string]map[string]string

// Text returns the translation of field in lang, or fallback.
func (t Translations) Text(lang, field, fallback string) string {
	if v := t[lang][field]; v != "" {
		return v
	}
	return fallback
}

// ShopText are the shop page texts in another language.
type ShopText struct {
	Headline string    `json:"headline,omitempty"`
	Subline  string    `json:"subline,omitempty"`
	Trust    string    `json:"trust,omitempty"`
	FAQ      []ShopFAQ `json:"faq,omitempty"`
}

// ShopFAQ is a question of the shop's FAQ.
type ShopFAQ struct {
	Q string `json:"q"`
	A string `json:"a"`
}

// ChannelCount is the number of live channels a package's bouquets show
// (none = every enabled live channel), without adult channels: the shop's
// "N channels".
func (s *Store) ChannelCount(ctx context.Context, bouquetIDs []int) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM streams s
		 WHERE s.stream_type = 'live' AND s.enabled
		   AND (cardinality($1::int[]) = 0
		        OR s.id IN (SELECT bs.stream_id FROM bouquet_streams bs WHERE bs.bouquet_id = ANY($1))
		        OR s.id IN (SELECT sc.stream_id FROM bouquet_categories bc JOIN stream_categories sc ON sc.category_id = bc.category_id
		                     WHERE bc.bouquet_id = ANY($1)))
		   AND NOT EXISTS (SELECT 1 FROM stream_categories sx JOIN categories cx ON cx.id = sx.category_id
		                    WHERE sx.stream_id = s.id AND cx.is_adult)`,
		bouquetIDs).Scan(&n)
	return n, err
}

// CatalogStats are the shop's figures (real counts, adult categories left out).
type CatalogStats struct {
	Channels       int `json:"channels"`
	LiveCategories int `json:"live_categories"`
	Channels247    int `json:"channels_247"`
	Movies         int `json:"movies"`
	Series         int `json:"series"`
	Episodes       int `json:"episodes"`
	VODCategories  int `json:"vod_categories"`
}

func (s *Store) CatalogCounts(ctx context.Context) (c CatalogStats, err error) {
	err = s.pool.QueryRow(ctx, `
		WITH live AS (SELECT s.id FROM streams s WHERE s.stream_type = 'live' AND s.enabled
		          AND NOT EXISTS (SELECT 1 FROM stream_categories sx JOIN categories cx ON cx.id = sx.category_id WHERE sx.stream_id = s.id AND cx.is_adult))
		SELECT (SELECT count(*) FROM live),
		       (SELECT count(DISTINCT sc.category_id) FROM stream_categories sc JOIN live ON live.id = sc.stream_id),
		       (SELECT count(*) FROM playout_channels p JOIN live ON live.id = p.stream_id),
		       (SELECT count(*) FROM vod_items WHERE kind = 'movie'),
		       (SELECT count(*) FROM vod_items WHERE kind = 'series'),
		       (SELECT count(*) FROM vod_episodes),
		       (SELECT count(*) FROM categories WHERE category_type IN ('vod', 'series') AND NOT is_adult)`).
		Scan(&c.Channels, &c.LiveCategories, &c.Channels247, &c.Movies, &c.Series, &c.Episodes, &c.VODCategories)
	return
}

// ShopShowcase picks real artwork for the shop: posters of library titles and
// logos of live channels (no adult categories), a different choice each day.
func (s *Store) ShopShowcase(ctx context.Context) (posters, logos []string, err error) {
	posters, logos = []string{}, []string{}
	rows, err := s.pool.Query(ctx, `SELECT poster FROM vod_items WHERE poster <> ''
		ORDER BY md5(id::text || current_date::text) LIMIT 30`)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var p string
		if rows.Scan(&p) == nil {
			posters = append(posters, strings.Replace(p, "/t/p/w500/", "/t/p/w342/", 1)) // the wall needs no large posters
		}
	}
	rows.Close()
	rows, err = s.pool.Query(ctx, `SELECT DISTINCT ON (s.logo_url) s.logo_url FROM streams s
		WHERE s.enabled AND s.stream_type = 'live' AND s.logo_url LIKE 'https://%' -- http would be blocked on the https shop
		  AND NOT EXISTS (SELECT 1 FROM stream_categories sx JOIN categories cx ON cx.id = sx.category_id WHERE sx.stream_id = s.id AND cx.is_adult)
		ORDER BY s.logo_url, s.id LIMIT 200`)
	if err != nil {
		return nil, nil, err
	}
	all := []string{}
	for rows.Next() {
		var l string
		if rows.Scan(&l) == nil {
			all = append(all, l)
		}
	}
	rows.Close()
	// a daily mix of the logos
	day := time.Now().YearDay()
	for i := 0; i < len(all) && len(logos) < 24; i++ {
		logos = append(logos, all[(i*7+day)%len(all)])
	}
	return posters, dedupe(logos), rows.Err()
}

// The logos the operator picked for the shop (stream ids in order, settings
// table); none picked: the daily automatic choice.
const (
	ShopLogosMain     = "shop_logos_main"     // band on the plan pages
	ShopLogosRestream = "shop_logos_restream" // feed wall of the restream page
)

// ShopLogo is a channel with its logo, for picking.
type ShopLogo struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Logo string `json:"logo"`
}

// ShopLogoIDs returns the picked stream ids of a place.
func (s *Store) ShopLogoIDs(ctx context.Context, key string) ([]int64, error) {
	raw, err := s.Setting(ctx, key, "[]")
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	_ = json.Unmarshal([]byte(raw), &ids)
	return ids, nil
}

func (s *Store) SetShopLogoIDs(ctx context.Context, key string, ids []int64) error {
	if ids == nil {
		ids = []int64{}
	}
	raw, _ := json.Marshal(ids)
	return s.SetSetting(ctx, key, string(raw))
}

// ShopLogosByID returns the channels in the given order (deleted channels and
// those without a logo are left out).
func (s *Store) ShopLogosByID(ctx context.Context, ids []int64) ([]ShopLogo, error) {
	out := []ShopLogo{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT s.id, s.name, s.logo_url FROM unnest($1::bigint[]) WITH ORDINALITY AS x(id, n)
		JOIN streams s ON s.id = x.id WHERE s.logo_url <> '' ORDER BY x.n`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var l ShopLogo
		if err := rows.Scan(&l.ID, &l.Name, &l.Logo); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SearchShopLogos lists live channels with a logo for the picker (no adult
// categories; one channel per logo).
func (s *Store) SearchShopLogos(ctx context.Context, q string, limit int) ([]ShopLogo, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, logo_url FROM (
		SELECT DISTINCT ON (s.logo_url) s.id, s.name, s.logo_url FROM streams s
		WHERE s.stream_type = 'live' AND s.logo_url <> '' AND ($1 = '' OR s.name ILIKE '%' || $1 || '%')
		  AND NOT EXISTS (SELECT 1 FROM stream_categories sx JOIN categories cx ON cx.id = sx.category_id WHERE sx.stream_id = s.id AND cx.is_adult)
		ORDER BY s.logo_url, s.enabled DESC, s.id) x
		ORDER BY lower(name) LIMIT $2`, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ShopLogo{}
	for rows.Next() {
		var l ShopLogo
		if err := rows.Scan(&l.ID, &l.Name, &l.Logo); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ShopPickedLogos returns the logo URLs picked for a place (empty: none picked).
func (s *Store) ShopPickedLogos(ctx context.Context, key string) []string {
	ids, err := s.ShopLogoIDs(ctx, key)
	if err != nil || len(ids) == 0 {
		return nil
	}
	list, err := s.ShopLogosByID(ctx, ids)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, l := range list {
		out = append(out, l.Logo)
	}
	return dedupe(out)
}

func dedupe(v []string) []string {
	seen := map[string]bool{}
	out := v[:0]
	for _, x := range v {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
