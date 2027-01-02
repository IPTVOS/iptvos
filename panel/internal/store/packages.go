package store

import (
	"context"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/jackc/pgx/v5"
)

// Package defines what a line gets and costs when a reseller creates or
// extends it: duration, connections, bouquets and price in credits – and,
// for the operator's own customers, a price in money (shop, renewals).
type Package struct {
	ID             int           `json:"id"`
	Name           string        `json:"name"`
	DurationDays   int           `json:"duration_days"`
	MaxConnections int           `json:"max_connections"`
	Credits        credit.Amount `json:"credits"`
	IsTrial        bool          `json:"is_trial"`
	Enabled        bool          `json:"enabled"`
	SortOrder      int           `json:"sort_order"`
	CreatedAt      time.Time     `json:"created_at"`
	BouquetIDs     []int         `json:"bouquet_ids"`
	LineCount      int           `json:"line_count"`
	PriceCents     int           `json:"price_cents"` // price for customers (shop, renewal); 0 = not for sale
	InShop         bool          `json:"in_shop"`     // offered in the shop and for renewals
	// Shop presentation: category, "most popular", feature points (one per line).
	ShopCategoryID *int   `json:"shop_category_id"`
	Featured       bool   `json:"featured"`
	Features       string `json:"features"`
	// Checkout option: extra connections (price each for the package's duration; 0 = none).
	ExtraConnCents int          `json:"extra_conn_cents"`
	ExtraConnMax   int          `json:"extra_conn_max"`
	Translations   Translations `json:"translations"` // name, features, badge, tagline
	TrialHours     *int         `json:"trial_hours"`  // trial packages: runtime in hours (nil = duration_days)
	// Shop presentation and who may buy.
	Badge        string `json:"badge"`         // a pill on the card ("Best value"); featured without one shows "Most popular"
	Tagline      string `json:"tagline"`       // a line under the name
	CompareCents int    `json:"compare_cents"` // crossed-out price (0 = none)
	FirstOnly    bool   `json:"first_only"`    // only for a customer's first paid order
	RenewOnly    bool   `json:"renew_only"`    // only for renewals, not for new lines
	// Prices in further currencies (cents by currency code; PriceCents is the
	// base currency's) and the lowest price a reseller may ask in its storefront.
	Prices    map[string]int `json:"prices"`
	MinPrices map[string]int `json:"min_prices"`
	// OrderURL: in a storefront that sells through another shop, where the
	// package is ordered (not stored; "" = the checkout).
	OrderURL string `json:"order_url,omitempty"`
	// In a storefront (not stored): the periods it is sold for, or – one
	// plan per period (ExpandPeriods) – the period this copy is (0 = its own
	// term that is not whole months).
	Periods []Period `json:"periods,omitempty"`
	Months  int      `json:"months,omitempty"`
	// Rules: the access rules a line made with the package starts with
	// (linerules.go). Not part of the package's JSON: the shop shows packages
	// to everybody; the panel adds them where its team and resellers read.
	Rules LineRules `json:"-"`
	// LineKinds: the kinds of line the package is for: all, line (app lines
	// only) or mag (MAG lines only).
	LineKinds string `json:"line_kinds"`
	// IsAddon: an add-on (addons.go), not a package a line is made with:
	// Credits is its price for a month, DurationDays is not
	// used, LineCount is the lines that have it. FitsPackageIDs: the packages
	// it can be added to (empty = every package).
	IsAddon        bool  `json:"is_addon"`
	FitsPackageIDs []int `json:"fits_package_ids"`
}

const packageSelect = `SELECT p.id, p.name, p.duration_days, p.max_connections, p.credits, p.is_trial, p.enabled,
	p.sort_order, p.created_at,
	COALESCE((SELECT array_agg(bouquet_id ORDER BY bouquet_id) FROM package_bouquets pb WHERE pb.package_id = p.id), '{}'),
	(SELECT count(*) FROM users u WHERE u.package_id = p.id) + (SELECT count(*) FROM line_addons la JOIN users u ON u.id = la.user_id WHERE la.addon_id = p.id AND ` + addonRuns + `), p.price_cents, p.in_shop, p.shop_category_id, p.featured, p.features,
	p.extra_conn_cents, p.extra_conn_max, p.translations, p.trial_hours, p.badge, p.tagline, p.compare_cents, p.first_only, p.renew_only, p.prices, p.min_prices,
	p.allowed_countries, p.allowed_uas, p.isp_lock, p.allow_vpn, p.line_kinds,
	COALESCE(p.prefer_server, 0), p.out_formats, p.conn_rule, p.is_addon, p.fits_package_ids
	FROM packages p`

func scanPackage(row interface{ Scan(...any) error }) (*Package, error) {
	var p Package
	var b, fits []int32
	if err := row.Scan(&p.ID, &p.Name, &p.DurationDays, &p.MaxConnections, &p.Credits, &p.IsTrial, &p.Enabled,
		&p.SortOrder, &p.CreatedAt, &b, &p.LineCount, &p.PriceCents, &p.InShop, &p.ShopCategoryID, &p.Featured, &p.Features, &p.ExtraConnCents, &p.ExtraConnMax, &p.Translations, &p.TrialHours, &p.Badge, &p.Tagline, &p.CompareCents, &p.FirstOnly, &p.RenewOnly, &p.Prices, &p.MinPrices,
		&p.Rules.AllowedCountries, &p.Rules.AllowedUAs, &p.Rules.ISPLock, &p.Rules.AllowVPN, &p.LineKinds,
		&p.Rules.PreferServer, &p.Rules.OutFormats, &p.Rules.ConnRule, &p.IsAddon, &fits); err != nil {
		return nil, mapErr(err)
	}
	if p.Prices == nil {
		p.Prices = map[string]int{}
	}
	if p.MinPrices == nil {
		p.MinPrices = map[string]int{}
	}
	p.BouquetIDs = make([]int, len(b))
	for i, v := range b {
		p.BouquetIDs[i] = int(v)
	}
	p.FitsPackageIDs = make([]int, len(fits))
	for i, v := range fits {
		p.FitsPackageIDs[i] = int(v)
	}
	return &p, nil
}

// ListPackages lists the packages lines are made with; the add-ons are not
// among them (ListAddons).
func (s *Store) ListPackages(ctx context.Context, onlyEnabled bool) ([]Package, error) {
	return s.listPackages(ctx, onlyEnabled, false)
}

func (s *Store) listPackages(ctx context.Context, onlyEnabled, addons bool) ([]Package, error) {
	rows, err := s.pool.Query(ctx, packageSelect+` WHERE (NOT $1 OR p.enabled) AND p.is_addon = $2 ORDER BY p.is_trial DESC, p.sort_order, p.duration_days, p.id`, onlyEnabled, addons)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Package{}
	for rows.Next() {
		p, err := scanPackage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// PackageByID: a package a line can have; an add-on's id is not one
// (ErrNotFound; AddonByID).
func (s *Store) PackageByID(ctx context.Context, id int) (*Package, error) {
	return scanPackage(s.pool.QueryRow(ctx, packageSelect+` WHERE p.id = $1 AND NOT p.is_addon`, id))
}

type PackageInput struct {
	Name           *string
	DurationDays   *int
	MaxConnections *int
	Credits        *credit.Amount
	IsTrial        *bool
	Enabled        *bool
	BouquetIDs     *[]int
	PriceCents     *int
	InShop         *bool
	// Shop: category (0 = none), featured, feature points.
	ShopCategoryID *int
	Featured       *bool
	Features       *string
	ExtraConnCents *int
	ExtraConnMax   *int
	Translations   Translations // nil = unchanged
	TrialHours     *int         // 0 = none (runtime in days)
	Badge          *string
	Tagline        *string
	CompareCents   *int
	FirstOnly      *bool
	RenewOnly      *bool
	Prices         map[string]int // nil = unchanged
	MinPrices      map[string]int // nil = unchanged
	// The defaults of its lines' access rules and the kinds of line it is for.
	AllowedCountries *[]string
	AllowedUAs       *[]string
	ISPLock          *bool
	AllowVPN         *bool
	LineKinds        *string
	// Addon: the row is an add-on (set when it is made; a package never
	// becomes one, nor the other way round). FitsPackageIDs: nil = unchanged.
	Addon          bool
	FitsPackageIDs *[]int
	// … and of how they are served (linedelivery.go).
	PreferServer *int // 0 = none
	OutFormats   *[]string
	ConnRule     *string
}

// SavePackage creates (id == 0) or updates a package, or an add-on (in.Addon).
func (s *Store) SavePackage(ctx context.Context, id int, in PackageInput) (*Package, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if id == 0 {
		err = tx.QueryRow(ctx, `
			INSERT INTO packages (name, duration_days, max_connections, credits, is_trial, enabled, sort_order, price_cents, in_shop, is_addon)
			VALUES ($1, $2, COALESCE($3, 1), COALESCE($4, 0), COALESCE($5, false), COALESCE($6, true),
			        (SELECT COALESCE(max(sort_order), 0) + 1 FROM packages), COALESCE($7, 0), COALESCE($8, false), $9)
			RETURNING id`, in.Name, in.DurationDays, in.MaxConnections, in.Credits, in.IsTrial, in.Enabled, in.PriceCents, in.InShop, in.Addon).Scan(&id)
		if err == nil {
			err = setPackageShop(ctx, tx, id, in)
		}
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = tx.Exec(ctx, `
			UPDATE packages SET name = COALESCE($2, name), duration_days = COALESCE($3, duration_days),
				max_connections = COALESCE($4, max_connections), credits = COALESCE($5, credits),
				is_trial = COALESCE($6, is_trial), enabled = COALESCE($7, enabled),
				price_cents = COALESCE($8, price_cents), in_shop = COALESCE($9, in_shop)
			WHERE id = $1 AND is_addon = $10`, id, in.Name, in.DurationDays, in.MaxConnections, in.Credits, in.IsTrial, in.Enabled, in.PriceCents, in.InShop, in.Addon)
		if err == nil {
			err = setPackageShop(ctx, tx, id, in)
		}
		if err == nil && tag.RowsAffected() == 0 {
			return nil, ErrNotFound
		}
	}
	if err != nil {
		return nil, mapErr(err)
	}
	if in.TrialHours != nil {
		if _, err := tx.Exec(ctx, `UPDATE packages SET trial_hours = NULLIF($2, 0) WHERE id = $1`, id, *in.TrialHours); err != nil {
			return nil, mapErr(err)
		}
	}
	if in.Prices != nil || in.MinPrices != nil {
		if _, err := tx.Exec(ctx, `UPDATE packages SET prices = COALESCE($2, prices), min_prices = COALESCE($3, min_prices) WHERE id = $1`, id, in.Prices, in.MinPrices); err != nil {
			return nil, mapErr(err)
		}
	}
	if in.AllowedCountries != nil || in.AllowedUAs != nil || in.ISPLock != nil || in.AllowVPN != nil || in.LineKinds != nil {
		// the lines of the package keep what they have (ApplyPackageRules)
		if _, err := tx.Exec(ctx, `UPDATE packages SET allowed_countries = COALESCE($2::text[], allowed_countries),
			allowed_uas = COALESCE($3::text[], allowed_uas), isp_lock = COALESCE($4, isp_lock), allow_vpn = COALESCE($5, allow_vpn),
			line_kinds = COALESCE($6, line_kinds) WHERE id = $1`, id, in.AllowedCountries, in.AllowedUAs, in.ISPLock, in.AllowVPN, in.LineKinds); err != nil {
			return nil, mapErr(err)
		}
	}
	if in.FitsPackageIDs != nil {
		if _, err := tx.Exec(ctx, `UPDATE packages SET fits_package_ids = COALESCE($2::int[], '{}') WHERE id = $1`, id, *in.FitsPackageIDs); err != nil {
			return nil, mapErr(err)
		}
	}
	if in.PreferServer != nil || in.OutFormats != nil || in.ConnRule != nil {
		if _, err := tx.Exec(ctx, `UPDATE packages SET prefer_server = CASE WHEN $2::int IS NULL THEN prefer_server ELSE NULLIF($2, 0) END,
			out_formats = COALESCE($3::text[], out_formats), conn_rule = COALESCE($4, conn_rule) WHERE id = $1`,
			id, in.PreferServer, in.OutFormats, in.ConnRule); err != nil {
			return nil, mapErr(err)
		}
	}
	if in.BouquetIDs != nil {
		ids := make([]int32, len(*in.BouquetIDs))
		for i, v := range *in.BouquetIDs {
			ids[i] = int32(v)
		}
		if err := followPackageBouquets(ctx, tx, "package_bouquets", "package_id", id, ids); err != nil { // its lines follow (pkgfollow.go)
			return nil, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM package_bouquets WHERE package_id = $1`, id); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO package_bouquets (package_id, bouquet_id)
			SELECT $1, unnest($2::int[]) ON CONFLICT DO NOTHING`, id, ids); err != nil {
			return nil, mapErr(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	if in.BouquetIDs != nil {
		s.lists.invalidate() // the lines' bouquets may have followed
	}
	return scanPackage(s.pool.QueryRow(ctx, packageSelect+` WHERE p.id = $1`, id))
}

// ShopPackages are the packages customers can buy or renew with (enabled,
// in the shop, with a price, no trial).
func (s *Store) ShopPackages(ctx context.Context) ([]Package, error) {
	all, err := s.ListPackages(ctx, true)
	if err != nil {
		return nil, err
	}
	out := []Package{}
	for _, p := range all {
		if p.InShop && p.PriceCents > 0 && !p.IsTrial {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *Store) DeletePackage(ctx context.Context, id int) error {
	return s.exec1(ctx, `DELETE FROM packages WHERE id = $1 AND NOT is_addon`, id)
}

// setPackageShop stores the shop presentation of a package (nil = unchanged;
// category 0 = none).
func setPackageShop(ctx context.Context, tx pgx.Tx, id int, in PackageInput) error {
	if in.ShopCategoryID == nil && in.Featured == nil && in.Features == nil && in.ExtraConnCents == nil && in.ExtraConnMax == nil && in.Translations == nil &&
		in.Badge == nil && in.Tagline == nil && in.CompareCents == nil && in.FirstOnly == nil && in.RenewOnly == nil {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE packages SET
		shop_category_id = CASE WHEN $2::int IS NULL THEN shop_category_id ELSE NULLIF($2, 0) END,
		featured = COALESCE($3, featured), features = COALESCE($4, features),
		extra_conn_cents = COALESCE($5, extra_conn_cents), extra_conn_max = COALESCE($6, extra_conn_max),
		translations = COALESCE($7, translations), badge = COALESCE($8, badge), tagline = COALESCE($9, tagline),
		compare_cents = COALESCE($10, compare_cents), first_only = COALESCE($11, first_only), renew_only = COALESCE($12, renew_only) WHERE id = $1`,
		id, in.ShopCategoryID, in.Featured, in.Features, in.ExtraConnCents, in.ExtraConnMax, in.Translations, in.Badge, in.Tagline, in.CompareCents, in.FirstOnly, in.RenewOnly)
	return mapErr(err)
}
