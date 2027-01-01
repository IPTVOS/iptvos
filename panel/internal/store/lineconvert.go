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

// LineToMAG makes a line the MAG line of the box mac: one connection (the
// trigger of migration 0073 sees to it), a portal URL of its own, and a new
// login that no app knows. A MAC of another line gives ErrConflict, a taken
// username ErrUsernameTaken.
func (s *Store) LineToMAG(ctx context.Context, id int64, mac, username, passwordHash, passwordEnc string) (*User, error) {
	var u *User
	err := s.inTx(ctx, func(tx pgx.Tx) (err error) {
		u, err = scanUser(tx.QueryRow(ctx, `UPDATE users SET kind = 'mag', username = $2, password = $3, password_enc = $4,
			max_connections = 1, portal_token = $5, updated_at = now() WHERE id = $1 AND kind = 'line' RETURNING `+userCols,
			id, username, passwordHash, passwordEnc, NewPortalToken()))
		if errors.Is(err, ErrNotFound) {
			return ErrLineKind
		}
		if err != nil {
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
// package again (without a package: one).
func (s *Store) MAGToLine(ctx context.Context, id int64, username, passwordHash, passwordEnc string) (u *User, boxes []int64, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) (err error) {
		boxes = boxes[:0]
		u, err = scanUser(tx.QueryRow(ctx, `UPDATE users SET kind = 'line', username = $2, password = $3, password_enc = $4,
			portal_token = NULL, parent_pin = '', updated_at = now(),
			max_connections = COALESCE((SELECT CASE WHEN p.max_connections = 0 THEN 0 ELSE p.max_connections + users.extra_connections END
			                              FROM packages p WHERE p.id = users.package_id), 1)
			WHERE id = $1 AND kind = 'mag' RETURNING `+userCols, id, username, passwordHash, passwordEnc))
		if errors.Is(err, ErrNotFound) {
			return ErrLineKind
		}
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
