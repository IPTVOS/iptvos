package store

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Rewards of the shop: invite a friend (both get a reward when the friend's
// first order is paid), a share of every paid order (loyalty), a balance
// that pays part of the next order.

// RewardConfig: the rules (billing_config.rewards).
type RewardConfig struct {
	Enabled         bool `json:"enabled"`
	ReferrerCents   int  `json:"referrer_cents"`    // the inviter gets, once per friend
	ReferredCents   int  `json:"referred_cents"`    // the friend gets with the first paid order
	LoyaltyPercent  int  `json:"loyalty_percent"`   // of every paid order (0 = off)
	MinOrderCents   int  `json:"min_order_cents"`   // a first order below this earns no referral reward
	MaxPerCustomer  int  `json:"max_per_customer"`  // cap of referral rewards per inviter in cents (0 = none)
	MaxSpendPercent int  `json:"max_spend_percent"` // at most this share of an order from the balance (0 = 100)
	SharePercent    int  `json:"share_percent"`     // of a friend\'s later paid orders to the inviter (0 = off)
	ShareMonths     int  `json:"share_months"`      // for this long after the friend signed up (0 = always)
	ExpireDays      int  `json:"expire_days"`       // a balance untouched this long is dropped (0 = never)
}

// RewardEntry is a line of the log.
type RewardEntry struct {
	ID        int64     `json:"id"`
	Delta     int       `json:"delta"`
	Balance   int       `json:"balance"`
	Reason    string    `json:"reason"`
	OrderRef  string    `json:"order_ref,omitempty"`
	OtherMail string    `json:"other,omitempty"` // the friend's e-mail, masked for customers by the caller
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// RewardStats: what a customer earned and who they invited.
type RewardStats struct {
	Balance  int `json:"balance_cents"`
	Earned   int `json:"earned_cents"`
	Invited  int `json:"invited"`  // friends who signed up
	Rewarded int `json:"rewarded"` // friends whose first order was paid
}

var ErrRewardBalance = errors.New("not enough reward balance")

func (s *Store) RewardConfig(ctx context.Context) (RewardConfig, error) {
	var raw []byte
	var c RewardConfig
	if err := s.pool.QueryRow(ctx, `SELECT rewards FROM billing_config WHERE id = 1`).Scan(&raw); err != nil {
		return c, mapErr(err)
	}
	_ = json.Unmarshal(raw, &c)
	return c, nil
}

func (s *Store) SaveRewardConfig(ctx context.Context, c RewardConfig) error {
	b, _ := json.Marshal(c)
	_, err := s.pool.Exec(ctx, `UPDATE billing_config SET rewards = $1, updated_at = now() WHERE id = 1`, b)
	return err
}

const refChars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// CustomerRefCode: the customer's invitation code (made on first use).
func (s *Store) CustomerRefCode(ctx context.Context, id int64) (string, error) {
	var code *string
	if err := s.pool.QueryRow(ctx, `SELECT ref_code FROM customers WHERE id = $1`, id).Scan(&code); err != nil {
		return "", mapErr(err)
	}
	if code != nil && *code != "" {
		return *code, nil
	}
	for try := 0; try < 5; try++ {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		for i := range b {
			b[i] = refChars[int(b[i])%len(refChars)]
		}
		tag, err := s.pool.Exec(ctx, `UPDATE customers SET ref_code = $2 WHERE id = $1 AND ref_code IS NULL`, id, string(b))
		if err == nil && tag.RowsAffected() == 1 {
			return string(b), nil
		}
		if err == nil { // somebody set it meanwhile
			return s.CustomerRefCode(ctx, id)
		}
	}
	return "", errors.New("no free code")
}

// CustomerByRefCode finds the inviter.
func (s *Store) CustomerByRefCode(ctx context.Context, code string) (*Customer, error) {
	return scanCustomer(s.pool.QueryRow(ctx, `SELECT `+customerCols+` FROM customers c WHERE c.ref_code = $1 AND c.status = 'active'`, code))
}

// SetReferredBy records who invited a customer (only once).
func (s *Store) SetReferredBy(ctx context.Context, id, by int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE customers SET referred_by = $2 WHERE id = $1 AND referred_by IS NULL AND id <> $2`, id, by)
	return err
}

// GrantReward changes a balance (delta may be negative: spent) and logs it.
func (s *Store) GrantReward(ctx context.Context, customerID int64, delta int, reason string, orderID, otherID *int64, note string) (int, error) {
	var balance int
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var err error
		balance, err = rewardTx(ctx, tx, customerID, delta, reason, orderID, otherID, note)
		return err
	})
	return balance, err
}

func rewardTx(ctx context.Context, tx pgx.Tx, customerID int64, delta int, reason string, orderID, otherID *int64, note string) (int, error) {
	var balance int
	if err := tx.QueryRow(ctx, `SELECT reward_cents FROM customers WHERE id=$1 FOR NO KEY UPDATE`, customerID).Scan(&balance); err != nil {
		return 0, mapErr(err)
	}
	if orderID != nil && delta > 0 && reason != "released" {
		var done bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM reward_log WHERE customer_id=$1 AND reason=$2 AND
 (order_id=$3 OR ($2='referred') OR ($2='referral' AND other_id=$4)))`, customerID, reason, *orderID, otherID).Scan(&done); err != nil {
			return 0, err
		}
		if done {
			return balance, nil
		}
	}
	balance += delta
	if balance < 0 {
		return 0, ErrRewardBalance
	}
	if _, err := tx.Exec(ctx, `UPDATE customers SET reward_cents=$2 WHERE id=$1`, customerID, balance); err != nil {
		return 0, err
	}
	_, err := tx.Exec(ctx, `INSERT INTO reward_log (customer_id,delta,balance,reason,order_id,other_id,note) VALUES ($1,$2,$3,$4,$5,$6,$7)`, customerID, delta, balance, reason, orderID, otherID, note)
	return balance, err
}

func rewardSpent(ctx context.Context, tx pgx.Tx, id, customer int64) (int, error) {
	var spent int
	err := tx.QueryRow(ctx, `SELECT -COALESCE(sum(delta),0) FROM reward_log WHERE order_id=$1 AND customer_id=$2 AND reason IN ('spent','released')`, id, customer).Scan(&spent)
	return spent, err
}

// CloseUnpaidOrder serializes refunds with settlement and other callbacks.
func (s *Store) CloseUnpaidOrder(ctx context.Context, id int64, status, msg string) error {
	_, err := s.closeUnpaid(ctx, id, status, msg, "")
	return err
}

// Conditions of closeUnpaid, checked under the order's lock.
const (
	noInvoice     = ` AND status='pending' AND method IN ('btcpay','11pay','free') AND invoice_id=''`
	pendingManual = ` AND status='pending' AND method='manual'`
)

// CloseManualOrder closes an open manual order; closed is false when it is
// not one (any more): paid, closed, or paid through 11Pay.
func (s *Store) CloseManualOrder(ctx context.Context, id int64, status, msg string) (closed bool, err error) {
	return s.closeUnpaid(ctx, id, status, msg, pendingManual)
}

// CloseOldManualOrders closes the manual orders nobody paid within age; the
// coupon and the reward balance they held are free again.
func (s *Store) CloseOldManualOrders(ctx context.Context, age time.Duration, msg string) error {
	rows, err := s.pool.Query(ctx, `SELECT id FROM orders WHERE status='pending' AND method='manual' AND created_at < $1 ORDER BY created_at LIMIT 1000`, time.Now().Add(-age))
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := s.CloseManualOrder(ctx, id, "expired", msg); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) closeUnpaid(ctx context.Context, id int64, status, msg, only string) (closed bool, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		var customer *int64
		err := tx.QueryRow(ctx, `UPDATE orders SET status=$2,error=$3,updated_at=now() WHERE id=$1 AND status<>'paid'`+only+` RETURNING customer_id`, id, status, msg).Scan(&customer)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		closed = err == nil
		if err != nil || customer == nil {
			return err
		}
		spent, err := rewardSpent(ctx, tx, id, *customer)
		if err != nil || spent <= 0 {
			return err
		}
		_, err = rewardTx(ctx, tx, *customer, spent, "released", &id, nil, "")
		return err
	})
	return closed && err == nil, err
}

// RewardLog: the last entries of a customer.
func (s *Store) RewardLog(ctx context.Context, customerID int64, limit int) ([]RewardEntry, error) {
	rows, err := s.pool.Query(ctx, `SELECT l.id, l.delta, l.balance, l.reason, COALESCE(o.ref, ''), COALESCE(c.email, ''), l.note, l.created_at
		FROM reward_log l LEFT JOIN orders o ON o.id = l.order_id LEFT JOIN customers c ON c.id = l.other_id
		WHERE l.customer_id = $1 ORDER BY l.id DESC LIMIT $2`, customerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RewardEntry{}
	for rows.Next() {
		var e RewardEntry
		if err := rows.Scan(&e.ID, &e.Delta, &e.Balance, &e.Reason, &e.OrderRef, &e.OtherMail, &e.Note, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) RewardStats(ctx context.Context, customerID int64) (RewardStats, error) {
	var st RewardStats
	err := s.pool.QueryRow(ctx, `SELECT c.reward_cents,
		(SELECT COALESCE(sum(delta), 0) FROM reward_log WHERE customer_id = c.id AND delta > 0 AND reason <> 'released'),
		(SELECT count(*) FROM customers x WHERE x.referred_by = c.id),
		(SELECT count(*) FROM reward_log WHERE customer_id = c.id AND reason = 'referral')
		FROM customers c WHERE c.id = $1`, customerID).Scan(&st.Balance, &st.Earned, &st.Invited, &st.Rewarded)
	return st, mapErr(err)
}

// Referral is what a friend's paid order may bring: the friend's reward and
// the inviter's (0 = none).
type Referral struct {
	Friend, Inviter, Order    int64
	FriendCents, InviterCents int
	MaxPerInviter             int  // all referral rewards of an inviter together (0 = no limit)
	TooSmall                  bool // below the minimum of a first order: nobody gets anything
	Note                      string
}

// ReferralResult: First is false for a later order, which brings no referral.
type ReferralResult struct {
	First          bool
	InviterGot     bool
	InviterBalance int
}

// GrantReferral gives the rewards of a friend's first paid order: the one paid
// first of all its orders, as long as nothing was given for the friend yet.
// Orders settled at the same time are judged one after the other.
func (s *Store) GrantReferral(ctx context.Context, in Referral) (ReferralResult, error) {
	var out ReferralResult
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		out = ReferralResult{}
		// a statement of its own: the next one sees what it waited for
		if _, err := tx.Exec(ctx, `SELECT 1 FROM customers WHERE id = $1 FOR NO KEY UPDATE`, in.Friend); err != nil {
			return err
		}
		var given, here bool // for the friend at all, by this order
		if err := tx.QueryRow(ctx, `SELECT count(*) > 0, COALESCE(bool_or(order_id = $3), false) FROM reward_log
				WHERE reason = 'referral' AND customer_id = $2 AND other_id = $1 OR reason = 'referred' AND customer_id = $1`,
			in.Friend, in.Inviter, in.Order).Scan(&given, &here); err != nil || given {
			out.First = here
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM orders o, orders me WHERE me.id = $2 AND o.id <> me.id
				AND o.customer_id = $1 AND o.status = 'paid' AND o.method <> 'free'
				AND (COALESCE(o.paid_at, o.created_at), o.id) < (COALESCE(me.paid_at, me.created_at), me.id))`,
			in.Friend, in.Order).Scan(&out.First); err != nil {
			return err
		}
		if !out.First || in.TooSmall {
			return nil
		}
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM customers WHERE id = $1 FOR NO KEY UPDATE`, in.Inviter).Scan(&status); err != nil {
			return mapErr(err)
		}
		if status != "active" {
			return nil
		}
		if in.FriendCents > 0 {
			if _, err := rewardTx(ctx, tx, in.Friend, in.FriendCents, "referred", &in.Order, &in.Inviter, in.Note); err != nil {
				return err
			}
		}
		if in.InviterCents <= 0 {
			return nil
		}
		var earned int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(delta), 0) FROM reward_log WHERE customer_id = $1 AND reason = 'referral'`, in.Inviter).Scan(&earned); err != nil {
			return err
		}
		if in.MaxPerInviter > 0 && earned+in.InviterCents > in.MaxPerInviter {
			return nil
		}
		var err error
		out.InviterBalance, err = rewardTx(ctx, tx, in.Inviter, in.InviterCents, "referral", &in.Order, &in.Friend, in.Note)
		out.InviterGot = err == nil
		return err
	})
	return out, err
}

// PaidOrders of a customer (money orders, free ones left out).
func (s *Store) PaidOrders(ctx context.Context, customerID int64) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM orders WHERE customer_id = $1 AND status = 'paid' AND method <> 'free'`, customerID).Scan(&n)
	return n, err
}

// RecoverInvoiceStarts releases reservations left behind by an interrupted
// invoice setup. Check the invoice again under the same lock as settlement.
func (s *Store) RecoverInvoiceStarts(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT id FROM orders WHERE status='pending' AND invoice_id='' AND method IN ('btcpay','11pay','free') AND created_at < now()-interval '30 minutes' ORDER BY id LIMIT 100`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := s.closeUnpaid(ctx, id, "failed", "checkout setup timed out", noInvoice); err != nil {
			return err
		}
	}
	return nil
}
