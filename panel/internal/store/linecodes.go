package store

import (
	"context"
	"time"
)

// Activation codes: lines made in one go whose time starts when they are
// first played (users.start_hours). Until then exp_date is the day by which a
// code has to be used, so every check of a line's end holds for it too.

// StartLines starts the time of those of the lines that wait for it: from now,
// for the hours they were made with. It returns the ones it started.
func (s *Store) StartLines(ctx context.Context, ids []int64) ([]User, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		UPDATE users SET exp_date = now() + make_interval(hours => start_hours), start_hours = NULL
		 WHERE id = ANY($1) AND start_hours IS NOT NULL AND exp_date > now()
		RETURNING `+userCols, ids)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	if len(out) > 0 {
		s.lists.invalidate()
	}
	return out, rows.Err()
}

// CreateUsers makes lines and charges each, all or none.
func (s *Store) CreateUsers(ctx context.Context, list []NewUser, charge *LineCharge) ([]User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	out := make([]User, 0, len(list))
	for _, in := range list {
		u, err := createUserTx(ctx, tx, in, charge)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.lists.invalidate()
	return out, nil
}

// PlayableUntil is the end a player or its customer is shown: of a code that
// has not started, the one it would get now.
func (u *User) PlayableUntil() *time.Time {
	if u.StartHours == nil {
		return u.ExpDate
	}
	t := time.Now().Add(time.Duration(*u.StartHours) * time.Hour)
	return &t
}
