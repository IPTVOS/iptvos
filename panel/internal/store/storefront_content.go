package store

import (
	"context"
	"time"
)

// What a storefront holds besides its pages: uploaded images, posts (blog,
// news, offers, help), reviews of buyers and the counts of its A/B tests.

// ---- assets ----------------------------------------------------------------------

// StorefrontAsset is an uploaded image of a storefront.
type StorefrontAsset struct {
	ID           int64     `json:"id"`
	StorefrontID int64     `json:"storefront_id"`
	Path         string    `json:"path"` // /sf/media/<slug>/<sha>.<ext>
	Kind         string    `json:"kind"` // logo | hero | section | og | favicon | post
	Width        int       `json:"width"`
	Height       int       `json:"height"`
	Bytes        int       `json:"bytes"`
	CreatedAt    time.Time `json:"created_at"`
}

const assetCols = `id, storefront_id, path, kind, width, height, bytes, created_at`

func scanAsset(row interface{ Scan(...any) error }) (*StorefrontAsset, error) {
	var a StorefrontAsset
	if err := row.Scan(&a.ID, &a.StorefrontID, &a.Path, &a.Kind, &a.Width, &a.Height, &a.Bytes, &a.CreatedAt); err != nil {
		return nil, mapErr(err)
	}
	return &a, nil
}

// AddStorefrontAsset records an uploaded file (the same file twice: the
// existing record).
func (s *Store) AddStorefrontAsset(ctx context.Context, a StorefrontAsset) (*StorefrontAsset, error) {
	return scanAsset(s.pool.QueryRow(ctx, `INSERT INTO storefront_assets (storefront_id, path, kind, width, height, bytes)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (path) DO UPDATE SET kind = storefront_assets.kind RETURNING `+assetCols,
		a.StorefrontID, a.Path, a.Kind, a.Width, a.Height, a.Bytes))
}

func (s *Store) StorefrontAssets(ctx context.Context, storefrontID int64) ([]StorefrontAsset, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+assetCols+` FROM storefront_assets WHERE storefront_id = $1 ORDER BY id DESC`, storefrontID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StorefrontAsset{}
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// DeleteStorefrontAsset removes the record and returns it (the caller
// deletes the file).
func (s *Store) DeleteStorefrontAsset(ctx context.Context, storefrontID, id int64) (*StorefrontAsset, error) {
	return scanAsset(s.pool.QueryRow(ctx, `DELETE FROM storefront_assets WHERE id = $1 AND storefront_id = $2 RETURNING `+assetCols, id, storefrontID))
}

// StorefrontAssetBytes is the size of a storefront's uploads.
func (s *Store) StorefrontAssetBytes(ctx context.Context, storefrontID int64) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(bytes), 0) FROM storefront_assets WHERE storefront_id = $1`, storefrontID).Scan(&n)
	return n, err
}

// ---- posts -----------------------------------------------------------------------

// StorefrontPost is an article of a storefront: blog, news, an offer or a
// help text, in one language.
type StorefrontPost struct {
	ID           int64      `json:"id"`
	StorefrontID int64      `json:"storefront_id"`
	Kind         string     `json:"kind"` // blog | news | offer | help
	Slug         string     `json:"slug"`
	Lang         string     `json:"lang"`
	Title        string     `json:"title"`
	Summary      string     `json:"summary"`
	Body         string     `json:"body"` // sanitised HTML
	Cover        string     `json:"cover"`
	Status       string     `json:"status"` // draft | published
	PublishedAt  *time.Time `json:"published_at"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	// Sample: a demo post of a new storefront, in the preview only, until
	// it is rewritten (the panel cannot set it).
	Sample bool `json:"sample"`
}

const postCols = `id, storefront_id, kind, slug, lang, title, summary, body, cover, status, published_at, created_at, updated_at, sample`

func scanPost(row interface{ Scan(...any) error }) (*StorefrontPost, error) {
	var p StorefrontPost
	if err := row.Scan(&p.ID, &p.StorefrontID, &p.Kind, &p.Slug, &p.Lang, &p.Title, &p.Summary, &p.Body, &p.Cover, &p.Status, &p.PublishedAt, &p.CreatedAt, &p.UpdatedAt, &p.Sample); err != nil {
		return nil, mapErr(err)
	}
	return &p, nil
}

// PostFilter selects posts ("" / 0 = any).
type PostFilter struct {
	Kind      string
	Lang      string
	Published bool // only published ones, newest first
	Samples   bool // with Published: the demo posts too (the preview)
	Limit     int
}

// StorefrontPosts lists posts without their bodies.
func (s *Store) StorefrontPosts(ctx context.Context, storefrontID int64, f PostFilter) ([]StorefrontPost, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 500
	}
	rows, err := s.pool.Query(ctx, `SELECT id, storefront_id, kind, slug, lang, title, summary, '', cover, status, published_at, created_at, updated_at, sample
		FROM storefront_posts WHERE storefront_id = $1 AND ($2 = '' OR kind = $2) AND ($3 = '' OR lang = $3)
		  AND (NOT $4 OR (status = 'published' AND published_at <= now() AND (NOT sample OR $6)))
		ORDER BY COALESCE(published_at, created_at) DESC, id DESC LIMIT $5`, storefrontID, f.Kind, f.Lang, f.Published, f.Limit, f.Samples)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StorefrontPost{}
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) StorefrontPostByID(ctx context.Context, storefrontID, id int64) (*StorefrontPost, error) {
	return scanPost(s.pool.QueryRow(ctx, `SELECT `+postCols+` FROM storefront_posts WHERE id = $1 AND storefront_id = $2`, id, storefrontID))
}

// StorefrontPostBySlug finds a published post for the public page (a demo
// post only with samples: the preview).
func (s *Store) StorefrontPostBySlug(ctx context.Context, storefrontID int64, kind, slug, lang string, samples bool) (*StorefrontPost, error) {
	return scanPost(s.pool.QueryRow(ctx, `SELECT `+postCols+` FROM storefront_posts
		WHERE storefront_id = $1 AND kind = $2 AND slug = $3 AND lang = $4 AND status = 'published' AND published_at <= now() AND (NOT sample OR $5)`,
		storefrontID, kind, slug, lang, samples))
}

// SaveStorefrontPost creates (ID 0) or replaces a post. Publishing sets the
// date once (or keeps the one given: a post may be dated ahead). A demo post
// stays one while its title, summary and text are the same.
func (s *Store) SaveStorefrontPost(ctx context.Context, p StorefrontPost) (*StorefrontPost, error) {
	if p.ID == 0 {
		out, err := scanPost(s.pool.QueryRow(ctx, `INSERT INTO storefront_posts (storefront_id, kind, slug, lang, title, summary, body, cover, status, published_at, sample)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, CASE WHEN $9 = 'published' THEN COALESCE($10, now()) ELSE $10 END, $11)
			RETURNING `+postCols, p.StorefrontID, p.Kind, p.Slug, p.Lang, p.Title, p.Summary, p.Body, p.Cover, p.Status, p.PublishedAt, p.Sample))
		return out, err
	}
	return scanPost(s.pool.QueryRow(ctx, `UPDATE storefront_posts SET kind = $3, slug = $4, lang = $5, title = $6, summary = $7, body = $8,
			cover = $9, status = $10, published_at = CASE WHEN $10 = 'published' THEN COALESCE($11, published_at, now()) ELSE $11 END, updated_at = now(),
			sample = sample AND title = $6 AND summary = $7 AND body = $8
		WHERE id = $1 AND storefront_id = $2 RETURNING `+postCols,
		p.ID, p.StorefrontID, p.Kind, p.Slug, p.Lang, p.Title, p.Summary, p.Body, p.Cover, p.Status, p.PublishedAt))
}

func (s *Store) DeleteStorefrontPost(ctx context.Context, storefrontID, id int64) error {
	return s.exec1(ctx, `DELETE FROM storefront_posts WHERE id = $1 AND storefront_id = $2`, id, storefrontID)
}

// ---- reviews ---------------------------------------------------------------------

// StorefrontReview is the review of a buyer: asked for by e-mail after a paid
// order (the link carries a token), shown after the owner's look.
type StorefrontReview struct {
	ID           int64      `json:"id"`
	StorefrontID int64      `json:"storefront_id"`
	CustomerID   *int64     `json:"customer_id"`
	OrderID      *int64     `json:"order_id"`
	Stars        *int       `json:"stars"`
	Name         string     `json:"name"`
	Body         string     `json:"body"`
	Lang         string     `json:"lang"`
	Status       string     `json:"status"` // invited | pending | published | hidden
	Reply        string     `json:"reply"`
	InvitedAt    time.Time  `json:"invited_at"`
	WrittenAt    *time.Time `json:"written_at"`
	// Sample: a demo review of a new storefront – in the preview only, never
	// on the live site; it can only be deleted.
	Sample bool `json:"sample"`
	// For the panel's list:
	Email string `json:"email,omitempty"`
}

const reviewCols = `r.id, r.storefront_id, r.customer_id, r.order_id, r.stars, r.name, r.body, r.lang, r.status, r.reply, r.invited_at, r.written_at, r.sample`

func scanReview(row interface{ Scan(...any) error }, email bool) (*StorefrontReview, error) {
	var r StorefrontReview
	dst := []any{&r.ID, &r.StorefrontID, &r.CustomerID, &r.OrderID, &r.Stars, &r.Name, &r.Body, &r.Lang, &r.Status, &r.Reply, &r.InvitedAt, &r.WrittenAt, &r.Sample}
	if email {
		dst = append(dst, &r.Email)
	}
	if err := row.Scan(dst...); err != nil {
		return nil, mapErr(err)
	}
	return &r, nil
}

// InviteReview notes that the buyer of an order is asked for a review;
// false when the order was asked before.
func (s *Store) InviteReview(ctx context.Context, storefrontID int64, customerID *int64, orderID int64, tokenHash, lang string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `INSERT INTO storefront_reviews (storefront_id, customer_id, order_id, token_hash, lang)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (storefront_id, order_id) DO NOTHING`, storefrontID, customerID, orderID, tokenHash, lang)
	if err != nil {
		return false, mapErr(err)
	}
	return tag.RowsAffected() == 1, nil
}

// ReviewByToken finds the invitation of a review link.
func (s *Store) ReviewByToken(ctx context.Context, tokenHash string) (*StorefrontReview, error) {
	return scanReview(s.pool.QueryRow(ctx, `SELECT `+reviewCols+` FROM storefront_reviews r WHERE r.token_hash = $1`, tokenHash), false)
}

// WriteReview stores what the buyer wrote (once, or again while it waits
// for the owner's look); it then waits as pending.
func (s *Store) WriteReview(ctx context.Context, id int64, stars int, name, body, lang string) error {
	return s.exec1(ctx, `UPDATE storefront_reviews SET stars = $2, name = $3, body = $4, lang = $5, status = 'pending', written_at = now()
		WHERE id = $1 AND status IN ('invited', 'pending')`, id, stars, name, body, lang)
}

// StorefrontReviews lists reviews: for the public page the published ones
// (newest first; the demo ones only with samples – the preview), for the
// panel every written one with the buyer's e-mail.
func (s *Store) StorefrontReviews(ctx context.Context, storefrontID int64, published, samples bool, limit int) ([]StorefrontReview, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	rows, err := s.pool.Query(ctx, `SELECT `+reviewCols+`, COALESCE(c.email, '') FROM storefront_reviews r
		LEFT JOIN customers c ON c.id = r.customer_id
		WHERE r.storefront_id = $1 AND (CASE WHEN $2 THEN r.status = 'published' AND (NOT r.sample OR $4) ELSE r.status <> 'invited' END)
		ORDER BY r.written_at DESC NULLS LAST, r.id DESC LIMIT $3`, storefrontID, published, limit, samples)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StorefrontReview{}
	for rows.Next() {
		r, err := scanReview(rows, true)
		if err != nil {
			return nil, err
		}
		if published {
			r.Email = ""
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// ModerateReview publishes or hides a written review and sets the shop's
// answer (reply nil = unchanged).
func (s *Store) ModerateReview(ctx context.Context, storefrontID, id int64, status string, reply *string) error {
	return s.exec1(ctx, `UPDATE storefront_reviews SET status = $3, reply = COALESCE($4, reply)
		WHERE id = $1 AND storefront_id = $2 AND status <> 'invited'`, id, storefrontID, status, reply)
}

// AddSampleReview stores a demo review of a new storefront: published and
// marked as sample, without an order or a buyer (its link token is random
// and never sent).
func (s *Store) AddSampleReview(ctx context.Context, storefrontID int64, stars int, name, body, lang, tokenHash string, writtenAt time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO storefront_reviews (storefront_id, token_hash, stars, name, body, lang, status, invited_at, written_at, sample)
		VALUES ($1, $2, $3, $4, $5, $6, 'published', $7, $7, true)`, storefrontID, tokenHash, stars, name, body, lang, writtenAt)
	return mapErr(err)
}

// SampleContent counts the demo posts and reviews of a storefront.
func (s *Store) SampleContent(ctx context.Context, storefrontID int64) (posts, reviews int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM storefront_posts WHERE storefront_id = $1 AND sample),
		(SELECT count(*) FROM storefront_reviews WHERE storefront_id = $1 AND sample)`, storefrontID).Scan(&posts, &reviews)
	return posts, reviews, err
}

// HasPostsOrReviews reports whether a storefront has any post or written review.
func (s *Store) HasPostsOrReviews(ctx context.Context, storefrontID int64) (posts, reviews bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM storefront_posts WHERE storefront_id = $1),
		EXISTS (SELECT 1 FROM storefront_reviews WHERE storefront_id = $1 AND status <> 'invited')`, storefrontID).Scan(&posts, &reviews)
	return posts, reviews, err
}

func (s *Store) DeleteReview(ctx context.Context, storefrontID, id int64) error {
	return s.exec1(ctx, `DELETE FROM storefront_reviews WHERE id = $1 AND storefront_id = $2`, id, storefrontID)
}

// ReviewOrder is a paid order whose buyer can be asked for a review.
type ReviewOrder struct {
	OrderID      int64
	StorefrontID int64
	CustomerID   *int64
	Email        string
	Lang         string
	Description  string
}

// OrdersToReview are paid line orders of storefronts, paid between from and
// to, whose buyers were not asked yet.
func (s *Store) OrdersToReview(ctx context.Context, from, to time.Time) ([]ReviewOrder, error) {
	rows, err := s.pool.Query(ctx, `SELECT o.id, o.storefront_id, o.customer_id, o.email, COALESCE(c.lang, ''), o.description
		FROM orders o LEFT JOIN customers c ON c.id = o.customer_id
		WHERE o.status = 'paid' AND o.kind = 'line' AND o.storefront_id IS NOT NULL AND o.email <> ''
		  AND o.paid_at >= $1 AND o.paid_at < $2 AND o.method <> 'free'
		  AND NOT EXISTS (SELECT 1 FROM storefront_reviews r WHERE r.storefront_id = o.storefront_id AND r.order_id = o.id)
		  AND NOT EXISTS (SELECT 1 FROM storefront_reviews r WHERE r.storefront_id = o.storefront_id AND r.customer_id = o.customer_id)
		ORDER BY o.id LIMIT 200`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReviewOrder
	for rows.Next() {
		var r ReviewOrder
		if err := rows.Scan(&r.OrderID, &r.StorefrontID, &r.CustomerID, &r.Email, &r.Lang, &r.Description); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- A/B tests -------------------------------------------------------------------

// CountAB adds to today's counts of a test variant.
func (s *Store) CountAB(ctx context.Context, storefrontID int64, test, variant string, views, clicks, orders int) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO storefront_ab (storefront_id, test, variant, views, clicks, orders)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (storefront_id, test, variant, day) DO UPDATE SET views = storefront_ab.views + $4,
			clicks = storefront_ab.clicks + $5, orders = storefront_ab.orders + $6`, storefrontID, test, variant, views, clicks, orders)
	return err
}

// ABResult is the sum of a test variant.
type ABResult struct {
	Test    string `json:"test"`
	Variant string `json:"variant"`
	Views   int    `json:"views"`
	Clicks  int    `json:"clicks"`
	Orders  int    `json:"orders"`
}

// ABResults sums the test variants' counts since the test's counts were
// last reset (its texts changed): a test is read as a whole, whatever period
// the page beside it shows.
func (s *Store) ABResults(ctx context.Context, storefrontID int64) ([]ABResult, error) {
	rows, err := s.pool.Query(ctx, `SELECT test, variant, sum(views), sum(clicks), sum(orders) FROM storefront_ab
		WHERE storefront_id = $1 GROUP BY test, variant ORDER BY test, variant`, storefrontID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ABResult{}
	for rows.Next() {
		var r ABResult
		if err := rows.Scan(&r.Test, &r.Variant, &r.Views, &r.Clicks, &r.Orders); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ResetAB forgets the counts of a test (its texts changed).
func (s *Store) ResetAB(ctx context.Context, storefrontID int64, test string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM storefront_ab WHERE storefront_id = $1 AND test = $2`, storefrontID, test)
	return err
}

// ---- figures ---------------------------------------------------------------------

// StorefrontSales are the paid orders of a storefront in a period.
type StorefrontSales struct {
	StorefrontID int64  `json:"storefront_id"`
	Orders       int    `json:"orders"`
	Cents        int    `json:"cents"`
	Currency     string `json:"currency"`
	Customers    int    `json:"customers"`
}

// StorefrontSalesSince sums the paid orders per storefront (and currency)
// since a time; ids filters to these storefronts (nil = every storefront).
func (s *Store) StorefrontSalesSince(ctx context.Context, since time.Time, ids []int64) ([]StorefrontSales, error) {
	return s.StorefrontSalesBetween(ctx, since, time.Now().Add(time.Hour), ids)
}

// StorefrontSalesBetween sums the paid orders per storefront (and currency)
// paid in [from, to).
func (s *Store) StorefrontSalesBetween(ctx context.Context, from, to time.Time, ids []int64) ([]StorefrontSales, error) {
	rows, err := s.pool.Query(ctx, `SELECT o.storefront_id, count(*), COALESCE(sum(COALESCE(o.paid_cents, o.amount_cents)), 0), o.currency,
			count(DISTINCT o.customer_id)
		FROM orders o WHERE o.status = 'paid' AND o.storefront_id IS NOT NULL AND o.paid_at >= $1 AND o.paid_at < $2
		  AND ($3::bigint[] IS NULL OR o.storefront_id = ANY($3))
		GROUP BY o.storefront_id, o.currency ORDER BY o.storefront_id`, from, to, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StorefrontSales{}
	for rows.Next() {
		var r StorefrontSales
		if err := rows.Scan(&r.StorefrontID, &r.Orders, &r.Cents, &r.Currency, &r.Customers); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// StorefrontFunnelCounts are the steps to a sale of a storefront in a
// period. The first three count daily unique visitors of its site (added up
// over the days), the last two orders.
type StorefrontFunnelCounts struct {
	Visitors int // of its pages
	Package  int // chose a package (the page's "package" event)
	Checkout int // opened the checkout (its event, or a view of the checkout page)
	Orders   int // orders made
	Paid     int // of them paid
}

// StorefrontFunnel reads the funnel of [from, to) from the hits of the
// storefront's site (hits.site = site; withDC: those from data-centre
// networks too) and its orders: one pass over the hits, one over the orders.
func (s *Store) StorefrontFunnel(ctx context.Context, storefrontID int64, site string, from, to time.Time, withDC bool) (StorefrontFunnelCounts, error) {
	var f StorefrontFunnelCounts
	if err := s.pool.QueryRow(ctx, `SELECT count(DISTINCT visitor),
			count(DISTINCT visitor) FILTER (WHERE event = 'package'),
			count(DISTINCT visitor) FILTER (WHERE event = 'checkout' OR (event = 'view' AND path LIKE '/shop/checkout%'))
		FROM hits WHERE site = $1 AND at >= $2 AND at < $3 AND (NOT dc OR $4)`, site, from, to, withDC).Scan(&f.Visitors, &f.Package, &f.Checkout); err != nil {
		return f, err
	}
	err := s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE status = 'paid') FROM orders
		WHERE storefront_id = $1 AND created_at >= $2 AND created_at < $3 AND kind IN ('line', 'renew', 'line_addons')`, storefrontID, from, to).Scan(&f.Orders, &f.Paid)
	return f, err
}
