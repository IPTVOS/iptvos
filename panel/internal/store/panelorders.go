package store

import (
	"context"
	"time"
)

// LineOrder is a panel order (shop, renewal, extra connections, add-on) on a
// line that a billing system manages (external_ref set): the WHMCS module's
// reconciliation flags it, because such a line should only be billed there.
type LineOrder struct {
	ID          int64      `json:"id"`
	LineID      int64      `json:"line_id"`
	ExternalRef string     `json:"external_ref"`
	Kind        string     `json:"kind"`   // line | renew
	Status      string     `json:"status"` // pending | paid
	Method      string     `json:"method"` // 11pay | manual | free
	AmountCents int        `json:"amount_cents"`
	Currency    string     `json:"currency"`
	CreatedAt   time.Time  `json:"created_at"`
	PaidAt      *time.Time `json:"paid_at"`
}

// PageLineOrders lists the pending and paid orders on lines with an
// external_ref, by order id a page at a time (limit 1-500, default 100);
// owners != nil limits them to lines owned by those accounts. more: there
// are orders after the page.
func (s *Store) PageLineOrders(ctx context.Context, owners []int64, afterID int64, limit int) (list []LineOrder, more bool, err error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `SELECT o.id, u.id, u.external_ref,
			CASE o.kind WHEN 'line_addons' THEN 'renew' ELSE o.kind END, -- v1 knows line and renew: add-ons for a line come under renew, as its text says
			o.status, o.method, o.amount_cents, o.currency, o.created_at, o.paid_at
		FROM orders o JOIN users u ON u.id = COALESCE(o.user_id, o.addon_user_id)
		WHERE u.external_ref <> '' AND o.kind <> 'credits' AND o.status IN ('pending', 'paid')
		  AND ($1::bigint[] IS NULL OR u.owner_id = ANY($1)) AND o.id > $2
		ORDER BY o.id LIMIT $3`, owners, afterID, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	list = []LineOrder{}
	for rows.Next() {
		var o LineOrder
		if err := rows.Scan(&o.ID, &o.LineID, &o.ExternalRef, &o.Kind, &o.Status, &o.Method, &o.AmountCents, &o.Currency, &o.CreatedAt, &o.PaidAt); err != nil {
			return nil, false, err
		}
		list = append(list, o)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(list) > limit {
		return list[:limit], true, nil
	}
	return list, false, nil
}
