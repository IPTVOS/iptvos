package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// RestreamPackage is what a restream customer buys: connections (relayed
// channels at the same time) for a price per month, 1-6 months ahead. Kept
// apart from the line packages (migration 0054).
type RestreamPackage struct {
	ID             int       `json:"id"`
	Name           string    `json:"name"`
	MaxConnections int       `json:"max_connections"`
	PriceCents     int       `json:"price_cents"` // per month
	Enabled        bool      `json:"enabled"`
	InShop         bool      `json:"in_shop"`
	SortOrder      int       `json:"sort_order"`
	CreatedAt      time.Time `json:"created_at"`
	BouquetIDs     []int     `json:"bouquet_ids"` // none = every channel
	LineCount      int       `json:"line_count"`
	// Shop presentation.
	ShopCategoryID *int   `json:"shop_category_id"`
	Featured       bool   `json:"featured"`
	Features       string `json:"features"`
	// live channels or vod (movies, series); a trial runs TrialDays days for its price.
	Kind         string       `json:"kind"`
	TrialDays    int          `json:"trial_days"`
	Translations Translations `json:"translations"`
	// Live packages: % off a VOD package bought with it (the add-on in the checkout).
	VODDiscount int `json:"vod_discount"`
	// Prices in further currencies (cents per month by currency code).
	Prices map[string]int `json:"prices"`
	// PeriodDiscounts: percent off for a period paid ahead (months -> percent;
	// a period without its own value takes the one below it). nil = unchanged
	// on save.
	PeriodDiscounts map[string]int `json:"period_discounts"`
	// In a storefront (not stored): the periods it is sold for, with their prices.
	Periods []Period `json:"periods,omitempty"`
}

const restreamPackageSelect = `SELECT p.id, p.name, p.max_connections, p.price_cents, p.enabled, p.in_shop, p.sort_order, p.created_at,
	COALESCE((SELECT array_agg(bouquet_id ORDER BY bouquet_id) FROM restream_package_bouquets pb WHERE pb.package_id = p.id), '{}'),
	(SELECT count(*) FROM users u WHERE u.restream_package_id = p.id), p.shop_category_id, p.featured, p.features,
	p.kind, p.trial_days, p.translations, p.vod_discount, p.prices, p.period_discounts
	FROM restream_packages p`

func scanRestreamPackage(row interface{ Scan(...any) error }) (*RestreamPackage, error) {
	var p RestreamPackage
	var b []int32
	if err := row.Scan(&p.ID, &p.Name, &p.MaxConnections, &p.PriceCents, &p.Enabled, &p.InShop, &p.SortOrder, &p.CreatedAt, &b, &p.LineCount, &p.ShopCategoryID, &p.Featured, &p.Features, &p.Kind, &p.TrialDays, &p.Translations, &p.VODDiscount, &p.Prices, &p.PeriodDiscounts); err != nil {
		return nil, mapErr(err)
	}
	if p.Prices == nil {
		p.Prices = map[string]int{}
	}
	if p.PeriodDiscounts == nil {
		p.PeriodDiscounts = map[string]int{}
	}
	p.BouquetIDs = make([]int, len(b))
	for i, v := range b {
		p.BouquetIDs[i] = int(v)
	}
	return &p, nil
}

// ListRestreamPackages lists every restream package (onSale: only the
// enabled ones offered in the shop).
func (s *Store) ListRestreamPackages(ctx context.Context, onSale bool) ([]RestreamPackage, error) {
	rows, err := s.pool.Query(ctx, restreamPackageSelect+` WHERE NOT $1 OR (p.enabled AND p.in_shop)
		ORDER BY p.sort_order, p.max_connections, p.id`, onSale)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RestreamPackage{}
	for rows.Next() {
		p, err := scanRestreamPackage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) RestreamPackageByID(ctx context.Context, id int) (*RestreamPackage, error) {
	return scanRestreamPackage(s.pool.QueryRow(ctx, restreamPackageSelect+` WHERE p.id = $1`, id))
}

// SaveRestreamPackage creates (id == 0) or replaces a restream package.
func (s *Store) SaveRestreamPackage(ctx context.Context, id int, p RestreamPackage) (*RestreamPackage, error) {
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if id == 0 {
			if err := tx.QueryRow(ctx, `INSERT INTO restream_packages (name, max_connections, price_cents, enabled, in_shop, sort_order, shop_category_id, featured, features, kind, trial_days, translations, vod_discount)
				VALUES ($1, $2, $3, $4, $5, (SELECT COALESCE(max(sort_order), 0) + 1 FROM restream_packages), $6, $7, $8, $9, $10, COALESCE($11::jsonb, '{}'::jsonb), $12) RETURNING id`,
				p.Name, p.MaxConnections, p.PriceCents, p.Enabled, p.InShop, p.ShopCategoryID, p.Featured, p.Features, p.Kind, p.TrialDays, p.Translations, p.VODDiscount).Scan(&id); err != nil {
				return mapErr(err)
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE restream_packages SET name = $2, max_connections = $3, price_cents = $4, enabled = $5, in_shop = $6,
				shop_category_id = $7, featured = $8, features = $9, kind = $10, trial_days = $11, translations = COALESCE($12, translations),
				vod_discount = $13 WHERE id = $1`, id, p.Name, p.MaxConnections, p.PriceCents, p.Enabled, p.InShop,
				p.ShopCategoryID, p.Featured, p.Features, p.Kind, p.TrialDays, p.Translations, p.VODDiscount)
			if err != nil {
				return mapErr(err)
			}
			if tag.RowsAffected() == 0 {
				return ErrNotFound
			}
		}
		if p.Prices != nil { // prices in further currencies (nil = unchanged)
			if _, err := tx.Exec(ctx, `UPDATE restream_packages SET prices = $2 WHERE id = $1`, id, p.Prices); err != nil {
				return mapErr(err)
			}
		}
		if p.PeriodDiscounts != nil { // nil = unchanged
			if _, err := tx.Exec(ctx, `UPDATE restream_packages SET period_discounts = $2 WHERE id = $1`, id, p.PeriodDiscounts); err != nil {
				return mapErr(err)
			}
		}
		now := make([]int32, len(p.BouquetIDs))
		for i, b := range p.BouquetIDs {
			now[i] = int32(b)
		}
		if err := followPackageBouquets(ctx, tx, "restream_package_bouquets", "restream_package_id", id, now); err != nil { // its lines follow (pkgfollow.go)
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM restream_package_bouquets WHERE package_id = $1`, id); err != nil {
			return err
		}
		if len(p.BouquetIDs) > 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO restream_package_bouquets (package_id, bouquet_id)
				SELECT $1, unnest($2::int[]) ON CONFLICT DO NOTHING`, id, p.BouquetIDs); err != nil {
				return mapErr(err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.lists.invalidate() // the lines' bouquets may have followed
	return s.RestreamPackageByID(ctx, id)
}

func (s *Store) DeleteRestreamPackage(ctx context.Context, id int) error {
	return s.exec1(ctx, `DELETE FROM restream_packages WHERE id = $1`, id)
}

// applyRestreamPackageTx gives a restream line its package: connections and
// channels. The line is paid from then on, no trial.
func applyRestreamPackageTx(ctx context.Context, tx pgx.Tx, userID int64, p *RestreamPackage) error {
	if _, err := tx.Exec(ctx, `UPDATE users SET restream_package_id = $2, max_connections = $3,
		trial_converted_at = CASE WHEN is_trial THEN now() ELSE trial_converted_at END, is_trial = false, updated_at = now() WHERE id = $1`,
		userID, p.ID, p.MaxConnections); err != nil {
		return mapErr(err)
	}
	return setUserBouquets(ctx, tx, userID, p.BouquetIDs)
}

// CustomerRestreamTrial reports whether a customer bought (or ordered) a
// restream trial of a kind already: one per customer and kind.
func (s *Store) CustomerRestreamTrial(ctx context.Context, customerID int64, kind string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM orders o JOIN restream_packages r ON r.id = o.restream_package_id
		WHERE o.customer_id = $1 AND r.trial_days > 0 AND r.kind = $2 AND o.status IN ('pending', 'paid'))`, customerID, kind).Scan(&ok)
	return ok, err
}
