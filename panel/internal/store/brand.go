package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// White label down the reseller tree: an account's brand and domain come
// from the nearest account (itself or above) that may brand itself and has
// one. An account may brand itself when it has the permission "brand" (its
// group's value or its override), and every account above it too.

// MayBrand reports whether a sets its own brand and domain.
func (a *Admin) MayBrand() bool { return a.BrandRight }

// mayBrandSQL is MayBrand in SQL for a row of admins (alias prefix p, "" or "a.").
func mayBrandSQL(p string) string {
	return "reseller_right(" + p + "id, 'brand')"
}

// EffectiveBrand is the brand an account shows and where it comes from.
type EffectiveBrand struct {
	Name       string `json:"name"`
	Logo       string `json:"logo"`
	Color      string `json:"color"`
	Support    string `json:"support"`
	SourceID   *int64 `json:"source_id"`   // the account the brand belongs to (nil = the operator's)
	SourceName string `json:"source_name"` //
	Own        bool   `json:"own"`         // the account's own brand
	Allowed    bool   `json:"allowed"`     // it may set its own
	DNS        string `json:"dns"`         // effective domain of its lines
}

// brandUp walks from an account up the tree; a row counts for the brand when
// the account may brand itself and has a brand name, for the DNS when it
// may brand itself and has a DNS.
var brandUp = `
	WITH RECURSIVE up AS (
		SELECT id, parent_id, username, dns, brand_name, brand_logo, brand_color, brand_support,
		       ` + mayBrandSQL("") + ` AS may, 0 AS depth
		  FROM admins WHERE id = $1
		UNION ALL
		SELECT a.id, a.parent_id, a.username, a.dns, a.brand_name, a.brand_logo, a.brand_color, a.brand_support,
		       ` + mayBrandSQL("a.") + `, up.depth + 1
		  FROM admins a JOIN up ON a.id = up.parent_id
	)`

func (s *Store) EffectiveBrandOf(ctx context.Context, accountID int64) (*EffectiveBrand, error) {
	b := &EffectiveBrand{}
	var src *int64
	err := s.pool.QueryRow(ctx, brandUp+`
		SELECT id, username, brand_name, brand_logo, brand_color, brand_support
		  FROM up WHERE may AND brand_name <> '' ORDER BY depth LIMIT 1`, accountID).
		Scan(&src, &b.SourceName, &b.Name, &b.Logo, &b.Color, &b.Support)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	b.SourceID = src
	b.Own = src != nil && *src == accountID
	if err := s.pool.QueryRow(ctx, brandUp+`
		SELECT COALESCE((SELECT dns FROM up WHERE may AND dns <> '' ORDER BY depth LIMIT 1), ''),
		       (SELECT may FROM up WHERE depth = 0)`, accountID).Scan(&b.DNS, &b.Allowed); err != nil {
		return nil, mapErr(err)
	}
	return b, nil
}
