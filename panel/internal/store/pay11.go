package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

type Pay11Connection struct {
	ID       string `json:"id"`
	SellerID *int64 `json:"-"`
	Origin   string `json:"origin"`
	StoreID  string `json:"store_id"`
	Name     string `json:"name"`
	KeyEnc   string `json:"-"`
	HookID   string `json:"-"`
	HookEnc  string `json:"-"`
	Enabled  bool   `json:"enabled"`
	Revision int64  `json:"revision"`
}

const pay11Cols = `id,seller_id,origin,store_id,store_name,key_enc,hook_id,hook_enc,enabled,revision`

func scanPay11(row pgx.Row) (*Pay11Connection, error) {
	var c Pay11Connection
	err := row.Scan(&c.ID, &c.SellerID, &c.Origin, &c.StoreID, &c.Name, &c.KeyEnc, &c.HookID, &c.HookEnc, &c.Enabled, &c.Revision)
	if err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

func (s *Store) SelectedPay11(ctx context.Context, seller *int64) (*Pay11Connection, error) {
	return scanPay11(s.pool.QueryRow(ctx, `SELECT `+pay11Cols+` FROM pay11_connections WHERE selected AND seller_id IS NOT DISTINCT FROM $1`, seller))
}

func (s *Store) Pay11ByID(ctx context.Context, id string) (*Pay11Connection, error) {
	return scanPay11(s.pool.QueryRow(ctx, `SELECT `+pay11Cols+` FROM pay11_connections WHERE id=$1`, id))
}

func (s *Store) Pay11ByStore(ctx context.Context, seller *int64, origin, id string) (*Pay11Connection, error) {
	return scanPay11(s.pool.QueryRow(ctx, `SELECT `+pay11Cols+` FROM pay11_connections WHERE origin=$1 AND store_id=$2 AND seller_id IS NOT DISTINCT FROM $3`, origin, id, seller))
}

// A stale form cannot change the store or enable payments after a disable.
func (s *Store) SavePay11(ctx context.Context, c *Pay11Connection, previous string, revision int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	old, err := scanPay11(tx.QueryRow(ctx, `SELECT `+pay11Cols+` FROM pay11_connections WHERE selected AND seller_id IS NOT DISTINCT FROM $1 FOR UPDATE`, c.SellerID))
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if old == nil {
		if previous != "" || revision != 0 || c.Enabled {
			return ErrConflict
		}
	} else {
		if previous != old.ID || revision != old.Revision {
			return ErrConflict
		}
		if c.ID != old.ID {
			if old.Enabled || c.Enabled {
				return ErrConflict
			}
			if _, err = tx.Exec(ctx, `UPDATE pay11_connections SET selected=false,revision=revision+1 WHERE id=$1`, old.ID); err != nil {
				return err
			}
		}
	}
	tag, err := tx.Exec(ctx, `INSERT INTO pay11_connections (id,seller_id,origin,store_id,store_name,key_enc,hook_id,hook_enc,enabled)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
ON CONFLICT (id) DO UPDATE SET selected=true,enabled=EXCLUDED.enabled,store_name=EXCLUDED.store_name,
key_enc=EXCLUDED.key_enc,hook_id=EXCLUDED.hook_id,hook_enc=EXCLUDED.hook_enc,revision=pay11_connections.revision+1
WHERE pay11_connections.seller_id IS NOT DISTINCT FROM EXCLUDED.seller_id AND pay11_connections.origin=EXCLUDED.origin
AND pay11_connections.store_id=EXCLUDED.store_id AND pay11_connections.revision=$10`, c.ID, c.SellerID, c.Origin, c.StoreID, c.Name, c.KeyEnc, c.HookID, c.HookEnc, c.Enabled, c.Revision)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return tx.Commit(ctx)
}

func (s *Store) Pay11Order(ctx context.Context, c *Pay11Connection, invoice string) (*Order, error) {
	return scanOrder(s.pool.QueryRow(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.method='11pay' AND o.pay11_connection=$1 AND o.invoice_id=$2 AND o.seller_id IS NOT DISTINCT FROM $3 AND o.by_seller=($3::bigint IS NOT NULL)`, c.ID, invoice, c.SellerID))
}
