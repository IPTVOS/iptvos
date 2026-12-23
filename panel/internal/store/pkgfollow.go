package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
)

// A package's lines follow its bouquets. A line takes its package's bouquets
// when it is made (admin/lines.go) and may be given others on top; when the
// package's bouquets change afterwards
//
//	a bouquet added    is given to every line of the package
//	a bouquet removed  is taken from them
//
// and what a single line was given besides stays. Two things are left alone
// on purpose: a line without any bouquet sees every channel and keeps doing
// so (one bouquet would cut it down to that), and a line that would be left
// with none after a removal takes what its package has now instead (none
// would open every channel to it).

// followPackageBouquets brings the lines of a package (lineCol: package_id or
// restream_package_id) in step with its new bouquets; called before linkTable
// (package_bouquets, restream_package_bouquets) is rewritten, in its
// transaction.
func followPackageBouquets(ctx context.Context, tx pgx.Tx, linkTable, lineCol string, pkgID int, now []int32) error {
	var old []int32
	if err := tx.QueryRow(ctx, `SELECT COALESCE(array_agg(bouquet_id), '{}') FROM `+linkTable+` WHERE package_id = $1`, pkgID).Scan(&old); err != nil {
		return err
	}
	var added, removed []int32
	for _, b := range now {
		if !slices.Contains(old, b) {
			added = append(added, b)
		}
	}
	for _, b := range old {
		if !slices.Contains(now, b) {
			removed = append(removed, b)
		}
	}
	if len(added) == 0 && len(removed) == 0 {
		return nil
	}
	return followLines(ctx, tx, `u.`+lineCol+` = $1`, pkgID, added, removed, now)
}

// followLines: the lines matching where (with its one argument) that have
// bouquets get added, lose removed and, left with none, take fallback.
func followLines(ctx context.Context, tx pgx.Tx, where string, arg any, added, removed, fallback []int32) error {
	var lines []int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(array_agg(u.id), '{}') FROM users u
		WHERE `+where+` AND EXISTS (SELECT 1 FROM user_bouquets x WHERE x.user_id = u.id)`, arg).Scan(&lines); err != nil {
		return err
	}
	if len(lines) == 0 {
		return nil
	}
	if len(added) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO user_bouquets (user_id, bouquet_id)
			SELECT u, b FROM unnest($1::bigint[]) u, unnest($2::int[]) b ON CONFLICT DO NOTHING`, lines, added); err != nil {
			return mapErr(err)
		}
	}
	if len(removed) > 0 {
		if _, err := tx.Exec(ctx, `DELETE FROM user_bouquets WHERE user_id = ANY($1) AND bouquet_id = ANY($2)`, lines, removed); err != nil {
			return err
		}
		if len(fallback) > 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO user_bouquets (user_id, bouquet_id)
				SELECT u, b FROM unnest($1::bigint[]) u, unnest($2::int[]) b
				WHERE NOT EXISTS (SELECT 1 FROM user_bouquets x WHERE x.user_id = u) ON CONFLICT DO NOTHING`, lines, fallback); err != nil {
				return mapErr(err)
			}
		}
	}
	return nil
}
