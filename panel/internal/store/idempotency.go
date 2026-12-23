package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// IdempotencyTTL is how long the response to an Idempotency-Key is kept.
const IdempotencyTTL = 48 * time.Hour

// IdempotentResponse is the saved answer to a write with an Idempotency-Key
// (Status 0 = the first request is still running).
type IdempotentResponse struct {
	RequestHash string
	Status      int
	ContentType string
	Body        []byte
}

// ClaimIdempotency reserves key for the account. claimed is true when the
// caller is the first and must run the request; otherwise prev is the
// earlier request (its response, or Status 0 while it still runs). A key
// older than IdempotencyTTL counts as new.
func (s *Store) ClaimIdempotency(ctx context.Context, accountID int64, key, requestHash string) (prev *IdempotentResponse, claimed bool, err error) {
	for try := 0; ; try++ {
		prev, claimed, err = s.claimIdempotency(ctx, accountID, key, requestHash)
		if !errors.Is(err, pgx.ErrNoRows) || try > 0 { // ErrNoRows: purged in between, try once more
			return prev, claimed, err
		}
	}
}

func (s *Store) claimIdempotency(ctx context.Context, accountID int64, key, requestHash string) (*IdempotentResponse, bool, error) {
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO api_idempotency (account_id, key, request_hash) VALUES ($1, $2, $3)
		ON CONFLICT (account_id, key) DO UPDATE
		   SET request_hash = EXCLUDED.request_hash, status = 0, content_type = '', body = '', created_at = now()
		 WHERE api_idempotency.created_at < now() - make_interval(secs => $4)`,
		accountID, key, requestHash, IdempotencyTTL.Seconds())
	if err != nil {
		return nil, false, err
	}
	if tag.RowsAffected() == 1 {
		return nil, true, nil
	}
	var r IdempotentResponse
	err = s.pool.QueryRow(ctx, `SELECT request_hash, status, content_type, body FROM api_idempotency
		WHERE account_id = $1 AND key = $2`, accountID, key).Scan(&r.RequestHash, &r.Status, &r.ContentType, &r.Body)
	if err != nil {
		return nil, false, err
	}
	return &r, false, nil
}

// FinishIdempotency saves the response of a claimed key.
func (s *Store) FinishIdempotency(ctx context.Context, accountID int64, key string, status int, contentType string, body []byte) error {
	_, err := s.pool.Exec(ctx, `UPDATE api_idempotency SET status = $3, content_type = $4, body = $5
		WHERE account_id = $1 AND key = $2`, accountID, key, status, contentType, body)
	return err
}

// ReleaseIdempotency forgets a claimed key, so a retry runs the request
// again (the request failed without changing anything).
func (s *Store) ReleaseIdempotency(ctx context.Context, accountID int64, key string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM api_idempotency WHERE account_id = $1 AND key = $2`, accountID, key)
	return err
}

// PurgeIdempotency deletes keys older than IdempotencyTTL.
func (s *Store) PurgeIdempotency(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM api_idempotency WHERE created_at < now() - make_interval(secs => $1)`, IdempotencyTTL.Seconds())
	return tag.RowsAffected(), err
}
