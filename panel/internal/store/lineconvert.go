package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// A line turns into a MAG line and back. It stays the same line: its
// package, expiry, bouquets, owner, customer, rules, ledger and history keep
// their place; what changes is how it is signed in to.

// ErrLineKind: the line is not of the kind the change starts from.
var ErrLineKind = errors.New("the line is not of that kind")

// ErrLineExtras: the line has extra connections; as a MAG line it would
// lose them. ErrLineOrder: an open order buys some for it.
var (
	ErrLineExtras = errors.New("the line has extra connections")
	ErrLineOrder  = errors.New("an open order buys extra connections for the line")
)

// LineOrdersExtras reports whether an open, unpaid order buys extra
// connections for the line.
func (s *Store) LineOrdersExtras(ctx context.Context, id int64) (bool, error) {
	return lineOrdersExtras(ctx, s.pool, id)
}

func lineOrdersExtras(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id int64) (ordered bool, err error) {
	err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM orders WHERE user_id = $1 AND status = 'pending' AND extra_connections > 0)`, id).Scan(&ordered)
	return ordered, err
}

// lockLineKind locks the line for the change and says what it is now.
func lockLineKind(ctx context.Context, tx pgx.Tx, id int64, from string) (extra int, err error) {
	var kind string
	if err := tx.QueryRow(ctx, `SELECT kind, extra_connections FROM users WHERE id = $1 FOR UPDATE`, id).Scan(&kind, &extra); err != nil {
		return 0, mapErr(err)
	}
	if kind != from {
		return 0, ErrLineKind
	}
	return extra, nil
}

// LineToMAG makes a line the MAG line of the box mac: one connection (the
// trigger of migration 0073 sees to it), a portal URL of its own, and a new
// login that no app knows. Its allowed apps go (a box is no app) and so do
// the apps paired with it. A MAC of another line gives ErrConflict, a taken
// username ErrUsernameTaken. Decided on the locked row: a line with extra
// connections gives ErrLineExtras, one with an open order that buys some
// ErrLineOrder – it would be paid for connections a box cannot have.
func (s *Store) LineToMAG(ctx context.Context, id int64, mac, username, passwordHash, passwordEnc string) (*User, error) {
	var u *User
	err := s.inTx(ctx, func(tx pgx.Tx) (err error) {
		extra, err := lockLineKind(ctx, tx, id, "line")
		if err != nil {
			return err
		}
		if extra > 0 {
			return ErrLineExtras
		}
		if ordered, err := lineOrdersExtras(ctx, tx, id); err != nil || ordered {
			if err == nil {
				err = ErrLineOrder
			}
			return err
		}
		u, err = scanUser(tx.QueryRow(ctx, `UPDATE users SET kind = 'mag', username = $2, password = $3, password_enc = $4,
			max_connections = 1, portal_token = $5, allowed_uas = '{}', package_rules = array_remove(package_rules, 'apps') || '{apps}'::text[],
			updated_at = now() WHERE id = $1 RETURNING `+userCols,
			id, username, passwordHash, passwordEnc, NewPortalToken()))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM app_devices WHERE user_id = $1`, id); err != nil {
			return err
		}
		return insertDevices(ctx, tx, id, []string{mac})
	})
	if err != nil {
		return nil, err
	}
	s.lists.invalidate()
	return u, nil
}

// MAGToLine makes a MAG line a line with a user name and a password: its
// box is removed (boxes: the removed devices, whose sessions end), the portal
// URL and the box's parental PIN go, and it gets the connections of its
// package again (without a package: one) and, unless it has apps of its own,
// the package's allowed apps.
func (s *Store) MAGToLine(ctx context.Context, id int64, username, passwordHash, passwordEnc string) (u *User, boxes []int64, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) (err error) {
		boxes = boxes[:0]
		if _, err := lockLineKind(ctx, tx, id, "mag"); err != nil {
			return err
		}
		u, err = scanUser(tx.QueryRow(ctx, `UPDATE users SET kind = 'line', username = $2, password = $3, password_enc = $4,
			portal_token = NULL, parent_pin = '', updated_at = now(),
			allowed_uas = CASE WHEN 'apps' = ANY(package_rules)
				THEN COALESCE((SELECT p.allowed_uas FROM packages p WHERE p.id = users.package_id), '{}') ELSE allowed_uas END,
			max_connections = COALESCE((SELECT CASE WHEN p.max_connections = 0 THEN 0 ELSE p.max_connections + users.extra_connections END
			                              FROM packages p WHERE p.id = users.package_id), 1)
			WHERE id = $1 RETURNING `+userCols, id, username, passwordHash, passwordEnc))
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `DELETE FROM stb_devices WHERE user_id = $1 RETURNING id`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d int64
			if err := rows.Scan(&d); err != nil {
				return err
			}
			boxes = append(boxes, d)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, nil, err
	}
	s.lists.invalidate()
	return u, boxes, nil
}
