package store

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---- categories ------------------------------------------------------------

type Category struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"category_type"`
	SortOrder   int    `json:"sort_order"`
	StreamCount int    `json:"stream_count"`
	ItemCount   int    `json:"item_count"` // library movies / series placed in it by hand
	// BouquetCount: bouquets that contain it (deleting it takes it out of them)
	BouquetCount int `json:"bouquet_count"`
	// PlayoutCount: 24/7 channels that follow it (deleting it leaves them
	// the titles they have)
	PlayoutCount int  `json:"playout_count"`
	IsAdult      bool `json:"is_adult"`
	NumberStart  *int `json:"number_start"` // first channel number in the apps (nil: count on)
	// Auto: an automatic category of a library (its rule; nil = made by hand)
	Auto    *AutoRule `json:"auto,omitempty"`
	AutoKey string    `json:"auto_key,omitempty"`
	// ContentLanguage: the TMDB language of its titles' metadata (#516; "" =
	// the library's language). Movie and series categories only.
	ContentLanguage string `json:"content_language"`
	// Live categories: the language their channels' guide is shown in, of
	// those the panel keeps ("" = the guide's first title), and the
	// placeholder programme of their channels without a guide: blocks of
	// EPGFill hours (0 = none) titled EPGFillText ("" = the channel's name;
	// {channel} stands for it).
	EPGLanguage string `json:"epg_language"`
	EPGFill     int    `json:"epg_fill"`
	EPGFillText string `json:"epg_fill_text"`
}

// SetCategoryGuide sets how the guide of a live category's channels is shown
// (nil: unchanged).
func (s *Store) SetCategoryGuide(ctx context.Context, id int, lang *string, fill *int, text *string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE categories SET epg_language = COALESCE($2, epg_language), epg_fill = COALESCE($3, epg_fill),
		epg_fill_text = COALESCE($4, epg_fill_text) WHERE id = $1 AND category_type = 'live'`, id, lang, fill, text)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	s.lists.invalidate()
	return nil
}

// categoryCache keeps the (small) category table in memory for the XC API,
// which needs category order on every get_*_categories call.
type categoryCache struct {
	mu      sync.Mutex
	gen     uint64
	expires time.Time
	list    []Category
}

func (s *Store) ListCategories(ctx context.Context) ([]Category, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.name, c.category_type, c.sort_order, count(sc.stream_id),
		       (SELECT count(*) FROM vod_item_categories ic WHERE ic.category_id = c.id),
		       (SELECT count(*) FROM bouquet_categories bc WHERE bc.category_id = c.id), c.is_adult, c.number_start,
		       COALESCE(c.auto_key, ''), c.auto_rule, c.content_language, c.epg_language, c.epg_fill, c.epg_fill_text,
		       (SELECT count(DISTINCT p.stream_id) FROM playout_sets p WHERE p.category_id = c.id)
		  FROM categories c LEFT JOIN stream_categories sc ON sc.category_id = c.id
		 GROUP BY c.id
		 ORDER BY c.category_type, c.sort_order, c.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var c Category
		var rule []byte
		if err := rows.Scan(&c.ID, &c.Name, &c.Type, &c.SortOrder, &c.StreamCount, &c.ItemCount, &c.BouquetCount, &c.IsAdult, &c.NumberStart, &c.AutoKey, &rule, &c.ContentLanguage, &c.EPGLanguage, &c.EPGFill, &c.EPGFillText, &c.PlayoutCount); err != nil {
			return nil, err
		}
		if len(rule) > 0 {
			c.Auto = &AutoRule{}
			_ = json.Unmarshal(rule, c.Auto)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CachedCategories returns categories from a 30s in-process cache that is
// invalidated together with the stream list cache.
func (s *Store) CachedCategories(ctx context.Context) ([]Category, error) {
	c := s.cats
	gen := s.lists.gen.Load()
	c.mu.Lock()
	if c.list != nil && c.gen == gen && time.Now().Before(c.expires) {
		list := c.list
		c.mu.Unlock()
		return list, nil
	}
	c.mu.Unlock()
	list, err := s.ListCategories(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.list, c.gen, c.expires = list, gen, time.Now().Add(30*time.Second)
	c.mu.Unlock()
	return list, nil
}

// CreateCategory adds a category; lang is its content language (live: ignored).
func (s *Store) CreateCategory(ctx context.Context, name, typ string, sortOrder *int, adult bool, lang string) (*Category, error) {
	var c Category
	if typ == "live" {
		lang = ""
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO categories (name, category_type, sort_order, is_adult, content_language)
		VALUES ($1, $2, COALESCE($3, (SELECT COALESCE(max(sort_order), 0) + 1 FROM categories WHERE category_type = $2)), $4, $5)
		RETURNING id, name, category_type, sort_order, is_adult, content_language`, name, typ, sortOrder, adult, lang).Scan(&c.ID, &c.Name, &c.Type, &c.SortOrder, &c.IsAdult, &c.ContentLanguage)
	if err != nil {
		return nil, mapErr(err)
	}
	s.lists.invalidate()
	return &c, nil
}

// UpdateCategory changes a category (nil: unchanged). A new content language
// queues the metadata of its library titles again, now in that language
// (requeued: how many).
func (s *Store) UpdateCategory(ctx context.Context, id int, name *string, sortOrder *int, adult *bool, lang *string) (c *Category, requeued int64, err error) {
	c = &Category{}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback(ctx)
	var old string
	if err := tx.QueryRow(ctx, `SELECT content_language FROM categories WHERE id = $1 FOR UPDATE`, id).Scan(&old); err != nil {
		return nil, 0, mapErr(err)
	}
	err = tx.QueryRow(ctx, `
		UPDATE categories SET name = COALESCE($2, name), sort_order = COALESCE($3, sort_order), is_adult = COALESCE($4, is_adult),
		       content_language = CASE WHEN category_type = 'live' THEN '' ELSE COALESCE($5, content_language) END
		 WHERE id = $1 RETURNING id, name, category_type, sort_order, is_adult, content_language`, id, name, sortOrder, adult, lang).
		Scan(&c.ID, &c.Name, &c.Type, &c.SortOrder, &c.IsAdult, &c.ContentLanguage)
	if err != nil {
		return nil, 0, mapErr(err)
	}
	if c.ContentLanguage != old {
		tag, err := tx.Exec(ctx, `UPDATE vod_items SET metadata_at = NULL, metadata_error = '', metadata_queued = true
			WHERE id IN (SELECT item_id FROM vod_item_categories WHERE category_id = $1 AND main) AND metadata_at IS NOT NULL`, id)
		if err != nil {
			return nil, 0, err
		}
		requeued = tag.RowsAffected()
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, 0, err
	}
	s.lists.invalidate()
	return c, requeued, nil
}

// DeleteCategory removes a category; its streams become uncategorized, its
// library titles go back to their automatic genre category, and the bouquets
// that contain it lose it (no longer give its channels).
func (s *Store) DeleteCategory(ctx context.Context, id int) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM categories WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	s.lists.invalidate()
	return nil
}

// ReorderCategories sets sort_order to the position of each id in ids.
func (s *Store) ReorderCategories(ctx context.Context, ids []int) error {
	ids32 := make([]int32, len(ids))
	for i, id := range ids {
		ids32[i] = int32(id)
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE categories c SET sort_order = t.ord
		  FROM unnest($1::int[]) WITH ORDINALITY AS t(id, ord)
		 WHERE c.id = t.id`, ids32)
	if err == nil {
		s.lists.invalidate()
	}
	return err
}

// ---- bouquets ----------------------------------------------------------------

type Bouquet struct {
	ID            int       `json:"id"`
	Name          string    `json:"name"`
	SortOrder     int       `json:"sort_order"`
	StreamCount   int       `json:"stream_count"`   // individually added streams
	CategoryCount int       `json:"category_count"` // whole categories
	ChannelCount  int       `json:"channel_count"`  // effective distinct streams
	UserCount     int       `json:"user_count"`
	LibraryCount  int       `json:"library_count"` // whole libraries (movies / series)
	TitleCount    int       `json:"title_count"`   // titles of those libraries
	MovieCount    int       `json:"movie_count"`   // library movies a line with it sees (its libraries and categories)
	SeriesCount   int       `json:"series_count"`  // library series likewise
	CreatedAt     time.Time `json:"created_at"`
	VODLanguage   string    `json:"vod_language"` // content language of its films and series ("" = none; titleworks.go)
	StreamIDs     []int64   `json:"stream_ids,omitempty"`
	CategoryIDs   []int     `json:"category_ids,omitempty"`
	LibraryIDs    []int     `json:"library_ids,omitempty"`
}

const bouquetSelect = `SELECT b.id, b.name, b.sort_order, b.created_at, b.vod_language,
	(SELECT count(*) FROM bouquet_streams bs WHERE bs.bouquet_id = b.id),
	(SELECT count(*) FROM bouquet_categories bc WHERE bc.bouquet_id = b.id),
	(SELECT count(*) FROM (
		SELECT stream_id FROM bouquet_streams WHERE bouquet_id = b.id
		UNION
		SELECT sc.stream_id FROM bouquet_categories bc JOIN stream_categories sc ON sc.category_id = bc.category_id WHERE bc.bouquet_id = b.id
	) x),
	(SELECT count(*) FROM user_bouquets ub WHERE ub.bouquet_id = b.id),
	(SELECT count(*) FROM bouquet_libraries bl WHERE bl.bouquet_id = b.id),
	(SELECT count(*) FROM vod_items i JOIN bouquet_libraries bl ON bl.library_id = i.library_id
		WHERE bl.bouquet_id = b.id AND EXISTS (SELECT 1 FROM vod_files f WHERE f.item_id = i.id)),
	COALESCE(t.movies, 0), COALESCE(t.series, 0)
	FROM bouquets b
	LEFT JOIN LATERAL (SELECT count(*) FILTER (WHERE l.kind = 'movie') AS movies, count(*) FILTER (WHERE l.kind = 'series') AS series
		FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id
		WHERE EXISTS (SELECT 1 FROM vod_files f WHERE f.item_id = i.id)
		AND (i.library_id IN (SELECT library_id FROM bouquet_libraries WHERE bouquet_id = b.id)
		     OR i.id IN (SELECT ic.item_id FROM vod_item_categories ic JOIN bouquet_categories bc ON bc.category_id = ic.category_id WHERE bc.bouquet_id = b.id))) t ON true`

func (s *Store) ListBouquets(ctx context.Context) ([]Bouquet, error) {
	rows, err := s.pool.Query(ctx, bouquetSelect+` ORDER BY b.sort_order, b.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Bouquet{}
	for rows.Next() {
		var b Bouquet
		if err := rows.Scan(&b.ID, &b.Name, &b.SortOrder, &b.CreatedAt, &b.VODLanguage, &b.StreamCount, &b.CategoryCount, &b.ChannelCount, &b.UserCount, &b.LibraryCount, &b.TitleCount, &b.MovieCount, &b.SeriesCount); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) GetBouquet(ctx context.Context, id int) (*Bouquet, error) {
	var b Bouquet
	if err := s.pool.QueryRow(ctx, bouquetSelect+` WHERE b.id = $1`, id).
		Scan(&b.ID, &b.Name, &b.SortOrder, &b.CreatedAt, &b.VODLanguage, &b.StreamCount, &b.CategoryCount, &b.ChannelCount, &b.UserCount, &b.LibraryCount, &b.TitleCount, &b.MovieCount, &b.SeriesCount); err != nil {
		return nil, mapErr(err)
	}
	b.StreamIDs = []int64{}
	rows, err := s.pool.Query(ctx, `SELECT stream_id FROM bouquet_streams WHERE bouquet_id = $1 ORDER BY stream_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sid int64
		if err := rows.Scan(&sid); err != nil {
			return nil, err
		}
		b.StreamIDs = append(b.StreamIDs, sid)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var cats []int32
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(array_agg(category_id ORDER BY category_id), '{}')
		FROM bouquet_categories WHERE bouquet_id = $1`, id).Scan(&cats); err != nil {
		return nil, err
	}
	b.CategoryIDs = make([]int, len(cats))
	for i, c := range cats {
		b.CategoryIDs[i] = int(c)
	}
	var libs []int32
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(array_agg(library_id ORDER BY library_id), '{}') FROM bouquet_libraries WHERE bouquet_id = $1`, id).Scan(&libs); err != nil {
		return nil, err
	}
	b.LibraryIDs = make([]int, len(libs))
	for i, l := range libs {
		b.LibraryIDs[i] = int(l)
	}
	return &b, nil
}

// SaveBouquet creates (id == 0) or updates a bouquet. A nil streamIDs,
// categoryIDs or libraryIDs keeps the current set; a non-nil slice replaces it.
func (s *Store) SaveBouquet(ctx context.Context, id int, name *string, streamIDs []int64, categoryIDs []int, libraryIDs []int) (*Bouquet, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if id == 0 {
		if err := tx.QueryRow(ctx, `
			INSERT INTO bouquets (name, sort_order)
			VALUES ($1, (SELECT COALESCE(max(sort_order), 0) + 1 FROM bouquets)) RETURNING id`, *name).Scan(&id); err != nil {
			return nil, mapErr(err)
		}
	} else {
		tag, err := tx.Exec(ctx, `UPDATE bouquets SET name = COALESCE($2, name) WHERE id = $1`, id, name)
		if err != nil {
			return nil, mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return nil, ErrNotFound
		}
	}
	if streamIDs != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM bouquet_streams WHERE bouquet_id = $1`, id); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO bouquet_streams (bouquet_id, stream_id)
			SELECT $1, unnest($2::bigint[]) ON CONFLICT DO NOTHING`, id, streamIDs); err != nil {
			return nil, mapErr(err)
		}
	}
	if categoryIDs != nil {
		ids := make([]int32, len(categoryIDs))
		for i, c := range categoryIDs {
			ids[i] = int32(c)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM bouquet_categories WHERE bouquet_id = $1`, id); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO bouquet_categories (bouquet_id, category_id)
			SELECT $1, unnest($2::int[]) ON CONFLICT DO NOTHING`, id, ids); err != nil {
			return nil, mapErr(err)
		}
	}
	if libraryIDs != nil {
		ids := make([]int32, len(libraryIDs))
		for i, l := range libraryIDs {
			ids[i] = int32(l)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM bouquet_libraries WHERE bouquet_id = $1`, id); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO bouquet_libraries (bouquet_id, library_id) SELECT $1, unnest($2::int[]) ON CONFLICT DO NOTHING`, id, ids); err != nil {
			return nil, mapErr(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.lists.invalidate()
	return s.GetBouquet(ctx, id)
}

// BouquetInUseError: the bouquet is the only one of lines or packages –
// without it they would see every channel ("no bouquets = all").
type BouquetInUseError struct{ Lines, Packages int }

func (e *BouquetInUseError) Error() string {
	return fmt.Sprintf("bouquet is the only bouquet of %d lines and %d packages", e.Lines, e.Packages)
}

// DeleteBouquet removes a bouquet unless it is the only one of a line or a
// (restream) package; lines and packages with other bouquets just lose it.
// AddBouquetToAllPackages puts a bouquet into every package (lines' and
// restream) that does not have it yet – how many got it – and gives it to the
// lines of those packages (pkgfollow.go: not to a line without bouquets, which
// sees everything).
func (s *Store) AddBouquetToAllPackages(ctx context.Context, id int) (int, error) {
	n := 0
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		for _, k := range []struct{ link, pkgs, col string }{
			{"package_bouquets", "packages", "package_id"},
			{"restream_package_bouquets", "restream_packages", "restream_package_id"},
		} {
			var got []int32
			if err := tx.QueryRow(ctx, `WITH ins AS (INSERT INTO `+k.link+` (package_id, bouquet_id) SELECT p.id, $1 FROM `+k.pkgs+` p ON CONFLICT DO NOTHING RETURNING package_id)
				SELECT COALESCE(array_agg(package_id), '{}') FROM ins`, id).Scan(&got); err != nil {
				return err
			}
			n += len(got)
			if len(got) == 0 {
				continue
			}
			if err := followLines(ctx, tx, `u.`+k.col+` = ANY($1::int[])`, got, []int32{int32(id)}, nil, nil); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	s.lists.invalidate()
	return n, nil
}

func (s *Store) DeleteBouquet(ctx context.Context, id int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Locks the bouquet's links so none is added while counting.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM bouquets WHERE id = $1 FOR UPDATE`, id); err != nil {
		return err
	}
	var lines, pkgs int
	err = tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM user_bouquets x WHERE x.bouquet_id = $1
		   AND NOT EXISTS (SELECT 1 FROM user_bouquets o WHERE o.user_id = x.user_id AND o.bouquet_id <> $1)),
		(SELECT count(*) FROM package_bouquets x WHERE x.bouquet_id = $1
		   AND NOT EXISTS (SELECT 1 FROM package_bouquets o WHERE o.package_id = x.package_id AND o.bouquet_id <> $1))
		+ (SELECT count(*) FROM restream_package_bouquets x WHERE x.bouquet_id = $1
		   AND NOT EXISTS (SELECT 1 FROM restream_package_bouquets o WHERE o.package_id = x.package_id AND o.bouquet_id <> $1))`,
		id).Scan(&lines, &pkgs)
	if err != nil {
		return err
	}
	if lines > 0 || pkgs > 0 {
		return &BouquetInUseError{Lines: lines, Packages: pkgs}
	}
	tag, err := tx.Exec(ctx, `DELETE FROM bouquets WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.lists.invalidate()
	return nil
}

// UserBouquets returns bouquet ids per user (users without bouquets are absent).
func (s *Store) UserBouquets(ctx context.Context) (map[int64][]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT user_id, array_agg(bouquet_id ORDER BY bouquet_id) FROM user_bouquets GROUP BY user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int{}
	for rows.Next() {
		var uid int64
		var ids []int32
		if err := rows.Scan(&uid, &ids); err != nil {
			return nil, err
		}
		for _, id := range ids {
			out[uid] = append(out[uid], int(id))
		}
	}
	return out, rows.Err()
}

// LineBouquetIDs returns the bouquets of one line (empty = every channel).
func (s *Store) LineBouquetIDs(ctx context.Context, userID int64) ([]int, error) {
	var ids []int32
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(array_agg(bouquet_id ORDER BY bouquet_id), '{}') FROM user_bouquets WHERE user_id = $1`, userID).Scan(&ids); err != nil {
		return nil, err
	}
	out := make([]int, len(ids))
	for i, id := range ids {
		out[i] = int(id)
	}
	return out, nil
}

// BouquetNames maps every bouquet's id to its name.
func (s *Store) BouquetNames(ctx context.Context) (map[int]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name FROM bouquets`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]string{}
	for rows.Next() {
		var id int
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// SetUserBouquets replaces a user's bouquets (empty = sees every channel).
func (s *Store) SetUserBouquets(ctx context.Context, userID int64, ids []int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := setUserBouquets(ctx, tx, userID, ids); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.lists.invalidate()
	return nil
}

func setUserBouquets(ctx context.Context, tx pgx.Tx, userID int64, ids []int) error {
	ids32 := make([]int32, len(ids))
	for i, id := range ids {
		ids32[i] = int32(id)
	}
	// one that stays keeps its place in the line's own order
	if _, err := tx.Exec(ctx, `DELETE FROM user_bouquets WHERE user_id = $1 AND NOT (bouquet_id = ANY($2))`, userID, ids32); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO user_bouquets (user_id, bouquet_id)
		SELECT $1, unnest($2::int[]) ON CONFLICT DO NOTHING`, userID, ids32); err != nil {
		return mapErr(err)
	}
	return nil
}

// StreamBouquet describes how a bouquet contains one stream: directly
// (bouquet_streams) and/or through some of the stream's categories.
type StreamBouquet struct {
	ID     int      `json:"id"`
	Name   string   `json:"name"`
	Direct bool     `json:"direct"`
	Via    []string `json:"via"` // category names that pull the stream in
}

// StreamBouquets lists every bouquet with the stream's membership in it.
func (s *Store) StreamBouquets(ctx context.Context, streamID int64) ([]StreamBouquet, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT b.id, b.name,
		       EXISTS (SELECT 1 FROM bouquet_streams bs WHERE bs.bouquet_id = b.id AND bs.stream_id = $1),
		       COALESCE((SELECT array_agg(c.name ORDER BY c.name)
		                 FROM bouquet_categories bc
		                 JOIN stream_categories sc ON sc.category_id = bc.category_id AND sc.stream_id = $1
		                 JOIN categories c ON c.id = bc.category_id
		                 WHERE bc.bouquet_id = b.id), '{}')
		FROM bouquets b ORDER BY b.sort_order, b.name`, streamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StreamBouquet{}
	for rows.Next() {
		var b StreamBouquet
		if err := rows.Scan(&b.ID, &b.Name, &b.Direct, &b.Via); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// SetStreamBouquets replaces the bouquets that contain the stream directly.
func (s *Store) SetStreamBouquets(ctx context.Context, streamID int64, bouquetIDs []int) error {
	ids := make([]int32, len(bouquetIDs))
	for i, b := range bouquetIDs {
		ids[i] = int32(b)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM bouquet_streams WHERE stream_id = $1`, streamID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO bouquet_streams (bouquet_id, stream_id)
		SELECT unnest($2::int[]), $1 ON CONFLICT DO NOTHING`, streamID, ids); err != nil {
		return mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.lists.invalidate()
	return nil
}
