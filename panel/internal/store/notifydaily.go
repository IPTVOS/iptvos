package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// DailyChannels is the day of the daily channel report as it was last saved:
// since when it counts (zero: never saved) and its channels by link.
func (s *Store) DailyChannels(ctx context.Context) (since time.Time, day map[string]json.RawMessage, err error) {
	err = s.pool.QueryRow(ctx, `SELECT since FROM notify_daily`).Scan(&since)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil, nil
	}
	if err != nil {
		return time.Time{}, nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT link, data FROM notify_daily_channels`)
	if err != nil {
		return time.Time{}, nil, err
	}
	defer rows.Close()
	day = map[string]json.RawMessage{}
	for rows.Next() {
		var link string
		var data json.RawMessage
		if err := rows.Scan(&link, &data); err != nil {
			return time.Time{}, nil, err
		}
		day[link] = data
	}
	return since, day, rows.Err()
}

// SaveDailyChannels writes the channels that changed; whole replaces all of
// them (a new day).
func (s *Store) SaveDailyChannels(ctx context.Context, since time.Time, changed map[string]json.RawMessage, whole bool) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO notify_daily (since) VALUES ($1) ON CONFLICT (one) DO UPDATE SET since = EXCLUDED.since`, since); err != nil {
			return err
		}
		if whole {
			if _, err := tx.Exec(ctx, `DELETE FROM notify_daily_channels`); err != nil {
				return err
			}
		}
		links, data := make([]string, 0, len(changed)), make([]string, 0, len(changed))
		for l, d := range changed {
			links, data = append(links, l), append(data, string(d))
		}
		_, err := tx.Exec(ctx, `INSERT INTO notify_daily_channels (link, data) SELECT l, d::jsonb FROM unnest($1::text[], $2::text[]) AS t(l, d)
			ON CONFLICT (link) DO UPDATE SET data = EXCLUDED.data`, links, data)
		return err
	})
}
