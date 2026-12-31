package store

import (
	"context"
	"time"
)

// OutboxEvent is a webhook event that waits for its delivery (0279).
type OutboxEvent struct {
	ID        int64
	WebhookID int64
	Event     string
	EventID   string
	Body      []byte
	Tries     int        // attempts that failed
	Due       *time.Time // the next attempt (nil: its turn)
	Created   time.Time
}

// AddOutbox keeps an event for each of the hooks and returns the rows' ids by
// hook; a hook deleted meanwhile has none.
func (s *Store) AddOutbox(ctx context.Context, hooks []int64, e OutboxEvent) (map[int64]int64, error) {
	rows, err := s.pool.Query(ctx, `INSERT INTO webhook_outbox (webhook_id, event, event_id, body, created_at)
		SELECT id, $2, $3, $4, $5 FROM webhooks WHERE id = ANY($1) RETURNING webhook_id, id`,
		hooks, e.Event, e.EventID, string(e.Body), e.Created)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var hook, id int64
		if err := rows.Scan(&hook, &id); err != nil {
			return nil, err
		}
		out[hook] = id
	}
	return out, rows.Err()
}

// Outbox lists the events that wait, in their order.
func (s *Store) Outbox(ctx context.Context) ([]OutboxEvent, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, webhook_id, event, event_id, body, tries, due_at, created_at FROM webhook_outbox ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboxEvent
	for rows.Next() {
		var e OutboxEvent
		var body string
		if err := rows.Scan(&e.ID, &e.WebhookID, &e.Event, &e.EventID, &body, &e.Tries, &e.Due, &e.Created); err != nil {
			return nil, err
		}
		e.Body = []byte(body)
		out = append(out, e)
	}
	return out, rows.Err()
}

// RetryOutbox plans the next attempt of an event.
func (s *Store) RetryOutbox(ctx context.Context, id int64, tries int, due time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE webhook_outbox SET tries = $2, due_at = $3 WHERE id = $1`, id, tries, due)
	return err
}

// DeleteOutbox removes events that are done.
func (s *Store) DeleteOutbox(ctx context.Context, ids ...int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM webhook_outbox WHERE id = ANY($1)`, ids)
	return err
}

// DeleteOldOutbox removes the events from before a time and counts them.
func (s *Store) DeleteOldOutbox(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM webhook_outbox WHERE created_at < $1`, before)
	return tag.RowsAffected(), err
}
