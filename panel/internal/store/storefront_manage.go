package store

import (
	"context"
	"time"
)

// What the panel's storefront screens need besides the storefronts
// themselves: their domains with the state of DNS and certificate, the
// visitor figures of their sites, restoring a closed one and the list of
// closed ones whose 30 days are over.

// StorefrontDomain is a domain as the storefront screens show it.
type StorefrontDomain struct {
	ID           int64      `json:"id"`
	Host         string     `json:"host"`
	Primary      bool       `json:"primary"`
	Status       string     `json:"status"` // "" = not checked yet | ok | dns_missing | dns_mismatch | tls | unreachable | other_service
	TLS          string     `json:"tls"`    // ok | pending | error
	Enabled      bool       `json:"enabled"`
	Detail       string     `json:"detail,omitempty"`
	CertExpires  *time.Time `json:"cert_expires,omitempty"`
	OwnerID      *int64     `json:"owner_id,omitempty"`
	StorefrontID *int64     `json:"storefront_id,omitempty"`
	Roles        []string   `json:"-"`
}

const sfDomainCols = `id, host, primary_host, status, enabled, status_detail, cert_expires, owner_id, storefront_id, roles`

func scanSFDomain(row interface{ Scan(...any) error }) (*StorefrontDomain, error) {
	var d StorefrontDomain
	if err := row.Scan(&d.ID, &d.Host, &d.Primary, &d.Status, &d.Enabled, &d.Detail, &d.CertExpires, &d.OwnerID, &d.StorefrontID, &d.Roles); err != nil {
		return nil, mapErr(err)
	}
	switch d.Status {
	case "ok":
		d.TLS = "ok"
	case "tls":
		d.TLS = "error"
	default:
		d.TLS = "pending"
	}
	return &d, nil
}

func (s *Store) sfDomains(ctx context.Context, q string, args ...any) ([]StorefrontDomain, error) {
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StorefrontDomain{}
	for rows.Next() {
		d, err := scanSFDomain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

// StorefrontDomains lists the domains of a storefront, its main address
// first (also the ones that wait for the operator: not enabled yet).
func (s *Store) StorefrontDomains(ctx context.Context, storefrontID int64) ([]StorefrontDomain, error) {
	return s.sfDomains(ctx, `SELECT `+sfDomainCols+` FROM domains WHERE storefront_id = $1 ORDER BY primary_host DESC, id`, storefrontID)
}

// BindableDomains lists the enabled domains that belong to no storefront
// and do not serve the panels: the operator's (owner nil) or an account's own.
func (s *Store) BindableDomains(ctx context.Context, owner *int64) ([]StorefrontDomain, error) {
	return s.sfDomains(ctx, `SELECT `+sfDomainCols+` FROM domains
		WHERE storefront_id IS NULL AND enabled AND NOT ('panel' = ANY(roles)) AND NOT ('delivery' = ANY(roles)) AND NOT ('login' = ANY(roles))
		  AND owner_id IS NOT DISTINCT FROM $1 ORDER BY host`, owner)
}

// StorefrontDomainByID finds a domain for the storefront screens.
func (s *Store) StorefrontDomainByID(ctx context.Context, id int64) (*StorefrontDomain, error) {
	return scanSFDomain(s.pool.QueryRow(ctx, `SELECT `+sfDomainCols+` FROM domains WHERE id = $1`, id))
}

// StorefrontDomainByHost finds a domain by its host name.
func (s *Store) StorefrontDomainByHost(ctx context.Context, host string) (*StorefrontDomain, error) {
	return scanSFDomain(s.pool.QueryRow(ctx, `SELECT `+sfDomainCols+` FROM domains WHERE host = $1`, host))
}

// AddStorefrontDomain creates a shop domain for a storefront: the
// operator's are enabled at once, an account's (owner) waits until the
// operator enables it. It becomes the main address when it is the first or
// primary is set.
func (s *Store) AddStorefrontDomain(ctx context.Context, storefrontID int64, host string, owner *int64, enabled bool, note string, primary bool) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO domains (host, roles, owner_id, enabled, note) VALUES ($1, ARRAY['shop'], $2, $3, $4) RETURNING id`,
		host, owner, enabled, note).Scan(&id)
	if err != nil {
		return 0, mapErr(err)
	}
	if err := s.BindStorefrontDomain(ctx, id, storefrontID, primary); err != nil {
		_, _ = s.pool.Exec(ctx, `DELETE FROM domains WHERE id = $1`, id)
		return 0, err
	}
	return id, nil
}

// MakeShopDomain gives a domain the shop role (a storefront's domain opens the shop).
func (s *Store) MakeShopDomain(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE domains SET roles = array_append(roles, 'shop') WHERE id = $1 AND NOT ('shop' = ANY(roles))`, id)
	return err
}

// UnbindStorefrontDomain takes a domain from its storefront; when it was the
// main address the oldest remaining one becomes it. With remove the row is
// deleted (a domain an account added for its storefront).
func (s *Store) UnbindStorefrontDomain(ctx context.Context, storefrontID, domainID int64, remove bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := `UPDATE domains SET storefront_id = NULL, primary_host = false WHERE id = $1 AND storefront_id = $2`
	if remove {
		q = `DELETE FROM domains WHERE id = $1 AND storefront_id = $2`
	}
	tag, err := tx.Exec(ctx, q, domainID, storefrontID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `UPDATE domains SET primary_host = true
		WHERE id = (SELECT id FROM domains WHERE storefront_id = $1 ORDER BY enabled DESC, id LIMIT 1)
		  AND NOT EXISTS (SELECT 1 FROM domains WHERE storefront_id = $1 AND primary_host)`, storefrontID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RestoreStorefront reopens a closed storefront as a draft. Storefronts are
// free and open (K-97, K-128): there is no limit on how many an account runs.
func (s *Store) RestoreStorefront(ctx context.Context, id int64) error {
	var status string
	if err := s.pool.QueryRow(ctx, `SELECT status FROM storefronts WHERE id = $1`, id).Scan(&status); err != nil {
		return mapErr(err)
	}
	if status != "disabled" {
		return ErrConflict
	}
	return s.exec1(ctx, `UPDATE storefronts SET status = 'draft', disabled_at = NULL, disabled_by = NULL, updated_at = now()
		WHERE id = $1 AND status = 'disabled'`, id)
}

// ClosedStorefront is a storefront whose time after closing is over.
type ClosedStorefront struct {
	ID   int64
	Slug string
}

// StorefrontsToPurge lists the storefronts closed more than 30 days ago
// (the caller deletes them and their media).
func (s *Store) StorefrontsToPurge(ctx context.Context) ([]ClosedStorefront, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, slug FROM storefronts WHERE status = 'disabled' AND NOT is_default
		AND disabled_at IS NOT NULL AND disabled_at < now() - interval '30 days' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ClosedStorefront
	for rows.Next() {
		var c ClosedStorefront
		if err := rows.Scan(&c.ID, &c.Slug); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// StorefrontVisitorsSince counts the daily unique visitors of sites
// (hits.site) since a time, added up over the days, by site. Hits from
// data-centre networks are left out, as in the reports.
func (s *Store) StorefrontVisitorsSince(ctx context.Context, sites []string, since time.Time) (map[string]int, error) {
	out := map[string]int{}
	if len(sites) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT site, count(DISTINCT visitor) FROM hits WHERE site = ANY($1) AND at >= $2 AND NOT dc GROUP BY site`, sites, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var site string
		var n int
		if err := rows.Scan(&site, &n); err != nil {
			return nil, err
		}
		out[site] = n
	}
	return out, rows.Err()
}

// StorefrontUsesAsset reports whether an uploaded file is still used by the
// storefront: as a logo or image of the storefront, in a page or in a post.
func (s *Store) StorefrontUsesAsset(ctx context.Context, storefrontID int64, path string) (bool, error) {
	var used bool
	err := s.pool.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM storefronts WHERE id = $1 AND $2 IN (logo, logo_dark, favicon, og_image))
		OR EXISTS (SELECT 1 FROM storefront_pages WHERE storefront_id = $1 AND position($2 in sections::text) > 0)
		OR EXISTS (SELECT 1 FROM storefront_posts WHERE storefront_id = $1 AND (cover = $2 OR position($2 in body) > 0))`,
		storefrontID, path).Scan(&used)
	return used, err
}

// StorefrontPageCount is the number of pages of a storefront.
func (s *Store) StorefrontPageCount(ctx context.Context, storefrontID int64) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM storefront_pages WHERE storefront_id = $1`, storefrontID).Scan(&n)
	return n, err
}

// ReviewByID finds a review of a storefront, with the buyer's e-mail.
func (s *Store) ReviewByID(ctx context.Context, storefrontID, id int64) (*StorefrontReview, error) {
	return scanReview(s.pool.QueryRow(ctx, `SELECT `+reviewCols+`, COALESCE(c.email, '') FROM storefront_reviews r
		LEFT JOIN customers c ON c.id = r.customer_id WHERE r.id = $1 AND r.storefront_id = $2`, id, storefrontID), true)
}
