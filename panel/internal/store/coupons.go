package store

import (
	"context"
	"time"
)

// Coupon is a discount code for credit packs, renewals and the shop.
type Coupon struct {
	ID           int        `json:"id"`
	Code         string     `json:"code"`
	Kind         string     `json:"kind"`  // percent | fixed
	Value        int        `json:"value"` // percent (1-100) or cents
	Scope        string     `json:"scope"` // all | credits | renew | shop
	MaxUses      int        `json:"max_uses"`
	Used         int        `json:"used"`
	OncePerBuyer bool       `json:"once_per_buyer"`
	ValidUntil   *time.Time `json:"valid_until"`
	Enabled      bool       `json:"enabled"`
	Note         string     `json:"note"`
	CreatedAt    time.Time  `json:"created_at"`
	// OwnerID: the seller it belongs to (nil = the operator): a reseller's coupons
	// work in every storefront of that reseller. Currency: of a fixed amount
	// ("" = the seller's base currency).
	OwnerID  *int64 `json:"owner_id"`
	Currency string `json:"currency"`
}

const couponCols = `id, code, kind, value, scope, max_uses, used, once_per_buyer, valid_until, enabled, note, created_at, owner_id, currency`

func scanCoupon(row interface{ Scan(...any) error }) (*Coupon, error) {
	var c Coupon
	if err := row.Scan(&c.ID, &c.Code, &c.Kind, &c.Value, &c.Scope, &c.MaxUses, &c.Used, &c.OncePerBuyer, &c.ValidUntil, &c.Enabled, &c.Note, &c.CreatedAt, &c.OwnerID, &c.Currency); err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

// ListCoupons lists the operator's coupons; ListCouponsOf those of a seller.
func (s *Store) ListCoupons(ctx context.Context) ([]Coupon, error) { return s.ListCouponsOf(ctx, nil) }

func (s *Store) ListCouponsOf(ctx context.Context, owner *int64) ([]Coupon, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+couponCols+` FROM coupons WHERE owner_id IS NOT DISTINCT FROM $1 ORDER BY id DESC`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Coupon{}
	for rows.Next() {
		c, err := scanCoupon(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// CouponByCode finds a coupon (codes are stored upper case).
func (s *Store) CouponByCode(ctx context.Context, code string) (*Coupon, error) {
	return s.CouponByCodeOf(ctx, nil, code)
}

// CouponByCodeOf finds a coupon of a seller (nil = the operator).
func (s *Store) CouponByCodeOf(ctx context.Context, owner *int64, code string) (*Coupon, error) {
	return scanCoupon(s.pool.QueryRow(ctx, `SELECT `+couponCols+` FROM coupons WHERE code = $1 AND owner_id IS NOT DISTINCT FROM $2`, code, owner))
}

// SaveCoupon creates (id 0) or replaces a coupon; the use count stays.
func (s *Store) SaveCoupon(ctx context.Context, id int, c Coupon) (*Coupon, error) {
	if id == 0 {
		return scanCoupon(s.pool.QueryRow(ctx, `INSERT INTO coupons (code, kind, value, scope, max_uses, once_per_buyer, valid_until, enabled, note, owner_id, currency)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING `+couponCols,
			c.Code, c.Kind, c.Value, c.Scope, c.MaxUses, c.OncePerBuyer, c.ValidUntil, c.Enabled, c.Note, c.OwnerID, c.Currency))
	}
	return scanCoupon(s.pool.QueryRow(ctx, `UPDATE coupons SET code = $2, kind = $3, value = $4, scope = $5, max_uses = $6,
		once_per_buyer = $7, valid_until = $8, enabled = $9, note = $10, currency = $12
		WHERE id = $1 AND owner_id IS NOT DISTINCT FROM $11 RETURNING `+couponCols,
		id, c.Code, c.Kind, c.Value, c.Scope, c.MaxUses, c.OncePerBuyer, c.ValidUntil, c.Enabled, c.Note, c.OwnerID, c.Currency))
}

func (s *Store) DeleteCoupon(ctx context.Context, id int) error {
	return s.DeleteCouponOf(ctx, nil, id)
}

// DeleteCouponOf deletes a coupon of a seller (nil = the operator).
func (s *Store) DeleteCouponOf(ctx context.Context, owner *int64, id int) error {
	return s.exec1(ctx, `DELETE FROM coupons WHERE id = $1 AND owner_id IS NOT DISTINCT FROM $2`, id, owner)
}

// CouponUsedBy counts the open orders with a coupon and tells whether the
// buyer has a paid or an open one with it (reserveCoupon counts the same).
func (s *Store) CouponUsedBy(ctx context.Context, couponID int, accountID, customerID, userID *int64) (pending int, used bool, err error) {
	err = s.pool.QueryRow(ctx, couponUses, couponID, accountID, customerID, userID).Scan(&pending, &used)
	return pending, used, err
}

const couponUses = `SELECT count(*) FILTER (WHERE status = 'pending'),
	COALESCE(bool_or(account_id = $2 OR customer_id = $3 OR user_id = $4), false)
	FROM orders WHERE coupon_id = $1 AND status IN ('paid', 'pending')`

// ---- renewal reminders ------------------------------------------------------------------

// ReminderLine is an operator line with a customer account that expires soon.
type ReminderLine struct {
	UserID   int64
	Username string
	ExpDate  time.Time
	Name     string // the customer's
	Email    string
	Lang     string
}

// LinesToRemind returns lines of customer accounts that are due a reminder of
// this expiry date: days lists how long before it there is one. A line that
// comes into several steps at once, or missed one, is due one reminder only:
// it is due when none was sent since the latest step began. A test line counts when it
// runs at least trialHours (0 = any, -1 = none), and not before half of its
// time is over: a day's test would hear of its end right after it began.
func (s *Store) LinesToRemind(ctx context.Context, days []int, trialHours int) ([]ReminderLine, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT u.id, u.username, u.exp_date, c.name, c.email, c.lang
		FROM users u JOIN customers c ON c.id = u.customer_id
		CROSS JOIN LATERAL (SELECT min(d) AS days FROM unnest($1::int[]) d WHERE u.exp_date - make_interval(days => d) < now()) step
		WHERE u.owner_id IS NULL AND u.status = 'active' AND c.status = 'active' AND c.email_verified
		  AND u.exp_date > now() AND u.start_hours IS NULL AND step.days IS NOT NULL
		  AND (NOT u.is_trial OR ($2 >= 0 AND now() >= u.created_at + (u.exp_date - u.created_at) / 2
		       -- its end is set a moment before the line is saved
		       AND u.exp_date - u.created_at >= make_interval(hours => $2) - interval '5 minutes'))
		  AND NOT EXISTS (SELECT 1 FROM renewal_reminders rr WHERE rr.user_id = u.id AND rr.exp_date = u.exp_date
		       AND rr.sent_at >= u.exp_date - make_interval(days => step.days))
		ORDER BY u.exp_date LIMIT 500`, days, trialHours)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReminderLine
	for rows.Next() {
		var l ReminderLine
		if err := rows.Scan(&l.UserID, &l.Username, &l.ExpDate, &l.Name, &l.Email, &l.Lang); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// MarkReminded records a sent reminder.
func (s *Store) MarkReminded(ctx context.Context, userID int64, exp time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO renewal_reminders (user_id, exp_date) VALUES ($1, $2)
		ON CONFLICT (user_id, exp_date) DO UPDATE SET sent_at = now()`, userID, exp)
	return err
}
