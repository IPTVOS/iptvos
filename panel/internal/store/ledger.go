package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ---- credit ledger ---------------------------------------------------------------
//
// credit_log is an immutable double-entry ledger: every booking is a
// transaction (tx_id) of rows that add up to zero – the account row and its
// counter row (another account, or a system account: issue, consumption,
// refund). admins.credits is the cache of an account's rows and is changed
// in the same transaction. The database chains the rows by hash and refuses
// UPDATE / DELETE (migration 0047).

var (
	ErrInsufficientCredits = errors.New("insufficient credits")
	// ErrNothingToRefund: no charge of the line is within the refund window.
	ErrNothingToRefund = errors.New("nothing to refund")
)

// System accounts of the ledger (counter side of a booking).
const (
	SysIssue       = "issue"       // credits created: operator grant, payment
	SysConsumption = "consumption" // credits spent: lines
	SysRefund      = "refund"      // charges given back
)

type CreditEntry struct {
	ID               int64         `json:"id"`
	TxID             int64         `json:"tx_id"`
	Delta            credit.Amount `json:"delta"`
	Balance          credit.Amount `json:"balance"`
	Reason           string        `json:"reason"`
	Note             string        `json:"note"`
	ActorID          *int64        `json:"actor_id"`
	ActorName        string        `json:"actor_name"`
	LineID           *int64        `json:"line_id"`
	LineName         string        `json:"line_name"`
	CounterpartyID   *int64        `json:"counterparty_id"`
	CounterpartyName string        `json:"counterparty_name"`
	OrderID          *int64        `json:"order_id"`
	ValueCents       *int64        `json:"value_cents"`
	Currency         string        `json:"currency"`
	RefundOf         *int64        `json:"refund_of"`
	Refunded         bool          `json:"refunded"`
	CreatedAt        time.Time     `json:"created_at"`
}

// Booking is one movement of credits on an account. The counter side is the
// account Counter (a transfer) or the system account System.
type Booking struct {
	Account int64
	Delta   credit.Amount
	Reason  string
	Note    string
	// Counter side: another account (then CounterReason names its row) or a system account.
	Counter       *int64
	CounterReason string
	System        string

	ActorID    *int64
	LineID     *int64
	OrderID    *int64
	ValueCents *int64 // money paid for the credits
	Currency   string
	RefundOf   *int64
}

// book writes b inside tx and returns the new balance of b.Account. A
// negative delta fails with ErrInsufficientCredits when the balance would go
// below zero. The chain row is locked first so that all bookings take their
// locks in the same order (chain, then accounts): no deadlocks.
func book(ctx context.Context, tx pgx.Tx, b Booking) (credit.Amount, error) {
	if b.Delta == 0 {
		return 0, errors.New("empty booking")
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM credit_chain FOR UPDATE`); err != nil {
		return 0, err
	}
	var txID int64
	if err := tx.QueryRow(ctx, `SELECT nextval('credit_tx_seq')`).Scan(&txID); err != nil {
		return 0, err
	}
	// Balances: the account (and the counter account) in id order.
	type side struct {
		id    int64
		delta credit.Amount
	}
	sides := []side{{b.Account, b.Delta}}
	if b.Counter != nil {
		sides = append(sides, side{*b.Counter, -b.Delta})
		if *b.Counter < b.Account {
			sides[0], sides[1] = sides[1], sides[0]
		}
	}
	bal := map[int64]credit.Amount{}
	for _, sd := range sides {
		var n credit.Amount
		err := tx.QueryRow(ctx, `UPDATE admins SET credits = credits + $2 WHERE id = $1 AND credits + $2 >= 0 RETURNING credits`,
			sd.id, sd.delta).Scan(&n)
		if errors.Is(err, pgx.ErrNoRows) {
			if sd.delta < 0 {
				var exists bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM admins WHERE id = $1)`, sd.id).Scan(&exists); err == nil && exists {
					return 0, ErrInsufficientCredits
				}
			}
			return 0, ErrNotFound
		}
		if err != nil {
			return 0, err
		}
		bal[sd.id] = n
	}
	// Ledger rows: the account first, then its counter row.
	insert := func(account *int64, system string, delta, balance credit.Amount, reason string, counterparty *int64) error {
		var sys *string
		if system != "" {
			sys = &system
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO credit_log (tx_id, account_id, system, account_name, delta, balance, reason, note,
			                        actor_id, actor_name, line_id, line_name, counterparty_id, order_id, value_cents, currency, refund_of)
			VALUES ($1, $2::bigint, $3, COALESCE((SELECT username FROM admins WHERE id = $2::bigint), ''), $4, $5, $6, $7,
			        $8::bigint, COALESCE((SELECT username FROM admins WHERE id = $8::bigint), ''),
			        $9::bigint, COALESCE((SELECT username FROM users WHERE id = $9::bigint), ''), $10, $11, $12, $13, $14)`,
			txID, account, sys, delta, balance, reason, b.Note, b.ActorID, b.LineID, counterparty, b.OrderID, b.ValueCents, b.Currency, b.RefundOf)
		return err
	}
	acc := b.Account
	if err := insert(&acc, "", b.Delta, bal[b.Account], b.Reason, b.Counter); err != nil {
		return 0, err
	}
	if b.Counter != nil {
		reason := b.CounterReason
		if reason == "" {
			reason = b.Reason
		}
		c := *b.Counter
		if err := insert(&c, "", -b.Delta, bal[c], reason, &acc); err != nil {
			return 0, err
		}
	} else {
		sys := b.System
		if sys == "" {
			sys = SysIssue
			if b.Delta < 0 {
				sys = SysConsumption
			}
		}
		if err := insert(nil, sys, -b.Delta, 0, b.Reason, nil); err != nil {
			return 0, err
		}
	}
	return bal[b.Account], nil
}

// changeCredits books delta on an account against the system (issue for
// credits added, consumption for credits spent).
func changeCredits(ctx context.Context, tx pgx.Tx, accountID int64, delta credit.Amount, reason, note string, actorID, lineID *int64) (credit.Amount, error) {
	return book(ctx, tx, Booking{Account: accountID, Delta: delta, Reason: reason, Note: note, ActorID: actorID, LineID: lineID})
}

// retryDeadlock runs a transaction again that Postgres stopped because it and
// another one waited for each other.
func retryDeadlock(run func() error) (err error) {
	for range 4 {
		var pg *pgconn.PgError
		if err = run(); !errors.As(err, &pg) || pg.Code != "40P01" {
			return err
		}
	}
	return err
}

func (s *Store) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Grant is a manual booking by staff or a reseller: credits handed out (or
// taken back by staff) with a note and, for a manual payment, the money received.
type Grant struct {
	Amount     credit.Amount
	Note       string
	ActorID    *int64
	ValueCents *int64
	Currency   string
}

// AdjustCredits books a staff grant (> 0, created by the operator) or a
// correction (< 0) on an account.
func (s *Store) AdjustCredits(ctx context.Context, accountID int64, g Grant) (credit.Amount, error) {
	reason := "topup"
	if g.Amount < 0 {
		reason = "adjust"
	}
	var bal credit.Amount
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var err error
		bal, err = book(ctx, tx, Booking{Account: accountID, Delta: g.Amount, Reason: reason, Note: g.Note, ActorID: g.ActorID,
			System: SysIssue, ValueCents: g.ValueCents, Currency: g.Currency})
		return err
	})
	return bal, err
}

// TransferCredits moves g.Amount (> 0) from one account to another: a
// reseller hands its own credits to an account directly below it
// (ErrNotFound otherwise, checked in the same transaction). Returns the new
// balance of the receiving account.
func (s *Store) TransferCredits(ctx context.Context, fromID, toID int64, g Grant) (credit.Amount, error) {
	if g.Amount <= 0 {
		return 0, errors.New("transfer amount must be positive")
	}
	actor := g.ActorID
	if actor == nil {
		actor = &fromID
	}
	var bal credit.Amount
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var below bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM admins WHERE id = $1 AND parent_id = $2)`, toID, fromID).Scan(&below); err != nil {
			return err
		}
		if !below {
			return ErrNotFound
		}
		var err error
		bal, err = book(ctx, tx, Booking{Account: toID, Delta: g.Amount, Reason: "transfer_in", Note: g.Note,
			Counter: &fromID, CounterReason: "transfer_out", ActorID: actor, ValueCents: g.ValueCents, Currency: g.Currency})
		return err
	})
	return bal, err
}

// TakeBackCredits moves g.Amount (> 0) from a sub-account back to the
// account directly above it: the reverse of TransferCredits (the
// sub-account's row is transfer_out, the parent's transfer_in). The parent
// link and the balance are checked in the same transaction: ErrNotFound when
// subID is not directly below parentID, ErrInsufficientCredits when the
// sub-account has fewer than g.Amount credits. Returns the new balance of the
// sub-account.
func (s *Store) TakeBackCredits(ctx context.Context, parentID, subID int64, g Grant) (credit.Amount, error) {
	if g.Amount <= 0 {
		return 0, errors.New("take-back amount must be positive")
	}
	actor := g.ActorID
	if actor == nil {
		actor = &parentID
	}
	var bal credit.Amount
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var below bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM admins WHERE id = $1 AND parent_id = $2)`, subID, parentID).Scan(&below); err != nil {
			return err
		}
		if !below {
			return ErrNotFound
		}
		var err error
		bal, err = book(ctx, tx, Booking{Account: subID, Delta: -g.Amount, Reason: "transfer_out", Note: g.Note,
			Counter: &parentID, CounterReason: "transfer_in", ActorID: actor})
		return err
	})
	return bal, err
}

// takenBack: ledger row l is what the account above took back (TakeBackCredits),
// not credits the account passed on – a transfer_out made by its receiver.
const takenBack = `(l.reason = 'transfer_out' AND l.actor_id IS NOT NULL AND l.actor_id IS NOT DISTINCT FROM l.counterparty_id)`

const creditEntryCols = `l.id, l.tx_id, l.delta, l.balance, l.reason, l.note, l.actor_id, l.actor_name, l.line_id, l.line_name,
	l.counterparty_id, COALESCE(c.username, ''), l.order_id, l.value_cents, l.currency, l.refund_of,
	EXISTS (SELECT 1 FROM credit_log r WHERE r.refund_of = l.id AND r.account_id IS NOT NULL), l.created_at`

func scanCreditEntries(rows pgx.Rows) ([]CreditEntry, error) {
	defer rows.Close()
	out := []CreditEntry{}
	for rows.Next() {
		var e CreditEntry
		if err := rows.Scan(&e.ID, &e.TxID, &e.Delta, &e.Balance, &e.Reason, &e.Note, &e.ActorID, &e.ActorName, &e.LineID, &e.LineName,
			&e.CounterpartyID, &e.CounterpartyName, &e.OrderID, &e.ValueCents, &e.Currency, &e.RefundOf, &e.Refunded, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// CreditLog is the newest part of an account's history. The counterparty
// name comes from the counter row (it keeps the name of a deleted account).
func (s *Store) CreditLog(ctx context.Context, accountID int64, limit int) ([]CreditEntry, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+creditEntryCols+`
		  FROM credit_log l
		  LEFT JOIN LATERAL (SELECT x.account_name AS username FROM credit_log x
		                      WHERE x.tx_id = l.tx_id AND x.id <> l.id AND x.account_id = l.counterparty_id LIMIT 1) c ON true
		 WHERE l.account_id = $1 ORDER BY l.id DESC LIMIT $2`, accountID, limit)
	if err != nil {
		return nil, err
	}
	return scanCreditEntries(rows)
}

// refundLineTx gives back every charge of a line booked within the last
// minutes that was not given back yet. Returns the credits refunded.
func refundLineTx(ctx context.Context, tx pgx.Tx, lineID int64, minutes int, actorID *int64) (credit.Amount, error) {
	if minutes <= 0 {
		return 0, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT l.id, l.account_id, -l.delta FROM credit_log l
		 WHERE l.line_id = $1 AND l.account_id IS NOT NULL AND l.delta < 0 AND l.reason IN ('line_create', 'line_extend', 'line_package', 'line_addon')
		   AND l.created_at > now() - make_interval(mins => $2)
		   AND NOT EXISTS (SELECT 1 FROM credit_log r WHERE r.refund_of = l.id)
		 ORDER BY l.id`, lineID, minutes)
	if err != nil {
		return 0, err
	}
	type charge struct {
		id, account int64
		credits     credit.Amount
	}
	var charges []charge
	for rows.Next() {
		var c charge
		if err := rows.Scan(&c.id, &c.account, &c.credits); err != nil {
			rows.Close()
			return 0, err
		}
		charges = append(charges, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var total credit.Amount
	for _, c := range charges {
		id := c.id
		_, err := book(ctx, tx, Booking{Account: c.account, Delta: c.credits, Reason: "line_refund", System: SysRefund,
			ActorID: actorID, LineID: &lineID, RefundOf: &id})
		if errors.Is(err, ErrNotFound) {
			continue // the account was deleted since
		}
		if err != nil {
			return 0, err
		}
		total += c.credits
	}
	return total, nil
}

// RefundableCredits is what deleting the line now would give back.
func (s *Store) RefundableCredits(ctx context.Context, lineID int64, minutes int) (credit.Amount, error) {
	if minutes <= 0 {
		return 0, nil
	}
	var n credit.Amount
	err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(-sum(l.delta), 0) FROM credit_log l
		 WHERE l.line_id = $1 AND l.account_id IS NOT NULL AND l.delta < 0 AND l.reason IN ('line_create', 'line_extend', 'line_package', 'line_addon')
		   AND l.created_at > now() - make_interval(mins => $2)
		   AND NOT EXISTS (SELECT 1 FROM credit_log r WHERE r.refund_of = l.id)`, lineID, minutes).Scan(&n)
	return n, err
}

// DeleteUserRefund deletes a line and gives back its charges of the last
// refundMinutes in one transaction. Returns the line and the credits refunded.
func (s *Store) DeleteUserRefund(ctx context.Context, id int64, refundMinutes int, actorID *int64) (*User, credit.Amount, error) {
	var u *User
	var refunded credit.Amount
	err := retryDeadlock(func() error { // with a payment for the line (FulfilOrder)
		return s.inTx(ctx, func(tx pgx.Tx) error {
			// the line first: a charge for it at the same moment (an add-on, a
			// renewal) waits and then finds no line, instead of being booked
			// after the refund was worked out
			if err := lockLine(ctx, tx, id); err != nil {
				return err
			}
			var err error
			if refunded, err = refundLineTx(ctx, tx, id, refundMinutes, actorID); err != nil {
				return err
			}
			u, err = scanUser(tx.QueryRow(ctx, `DELETE FROM users WHERE id = $1 RETURNING `+userCols, id))
			return err
		})
	})
	if err != nil {
		return nil, 0, err
	}
	s.lists.invalidate()
	return u, refunded, nil
}

// closeAccountTx books a remaining balance out before an account is deleted
// (the credits are gone with it; the ledger keeps why).
func closeAccountTx(ctx context.Context, tx pgx.Tx, id int64, actorID *int64) error {
	var credits credit.Amount
	if err := tx.QueryRow(ctx, `SELECT credits FROM admins WHERE id = $1`, id).Scan(&credits); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if credits <= 0 {
		return nil
	}
	_, err := book(ctx, tx, Booking{Account: id, Delta: -credits, Reason: "account_closed", System: SysIssue, ActorID: actorID})
	return err
}

// ---- check -----------------------------------------------------------------------

// LedgerCheck is the result of the daily ledger check.
type LedgerCheck struct {
	OK         bool      `json:"ok"`
	Rows       int64     `json:"rows"`
	BrokenAt   *int64    `json:"broken_at"`  // first row whose hash does not match (-1: rows at the end are missing)
	Unbalanced []int64   `json:"unbalanced"` // transactions whose rows do not add up to zero
	Mismatch   []int64   `json:"mismatch"`   // accounts whose cached balance differs from their rows
	CheckedAt  time.Time `json:"checked_at"`
}

// CheckLedger verifies the hash chain, that every transaction adds up to
// zero and that every cached balance equals the sum of its account's rows.
func (s *Store) CheckLedger(ctx context.Context) (*LedgerCheck, error) {
	c := &LedgerCheck{Unbalanced: []int64{}, Mismatch: []int64{}, CheckedAt: time.Now()}
	if err := s.pool.QueryRow(ctx, `SELECT count(*), credit_ledger_verify() FROM credit_log`).Scan(&c.Rows, &c.BrokenAt); err != nil {
		return nil, err
	}
	collect := func(sql string, into *[]int64) error {
		rows, err := s.pool.Query(ctx, sql)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			*into = append(*into, id)
		}
		return rows.Err()
	}
	if err := collect(`SELECT tx_id FROM credit_log GROUP BY tx_id HAVING sum(delta) <> 0 ORDER BY tx_id LIMIT 50`, &c.Unbalanced); err != nil {
		return nil, err
	}
	if err := collect(`
		SELECT a.id FROM admins a
		  LEFT JOIN (SELECT account_id, sum(delta) AS sum FROM credit_log WHERE account_id IS NOT NULL GROUP BY account_id) s ON s.account_id = a.id
		 WHERE a.credits <> COALESCE(s.sum, 0) ORDER BY a.id LIMIT 50`, &c.Mismatch); err != nil {
		return nil, err
	}
	c.OK = c.BrokenAt == nil && len(c.Unbalanced) == 0 && len(c.Mismatch) == 0
	return c, nil
}

// LedgerRow is a row of the whole ledger (team view).
type LedgerRow struct {
	CreditEntry
	AccountID   *int64 `json:"account_id"`
	AccountName string `json:"account_name"`
	System      string `json:"system"`
}

// LedgerFilter narrows the team's ledger view.
type LedgerFilter struct {
	AccountID *int64
	Reason    string
	Search    string // account, line or note
	Limit     int
	BeforeID  int64 // paging: rows older than this id
}

// Ledger lists account rows of the ledger, newest first (the system counter
// rows are implied: every row has one in the same transaction).
func (s *Store) Ledger(ctx context.Context, f LedgerFilter) ([]LedgerRow, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+creditEntryCols+`, l.account_id, l.account_name, COALESCE(l.system, '')
		  FROM credit_log l
		  LEFT JOIN LATERAL (SELECT x.account_name AS username FROM credit_log x
		                      WHERE x.tx_id = l.tx_id AND x.id <> l.id AND x.account_id = l.counterparty_id LIMIT 1) c ON true
		 WHERE l.account_id IS NOT NULL
		   AND ($1::bigint IS NULL OR l.account_id = $1)
		   AND ($2 = '' OR l.reason = $2)
		   AND ($3 = '' OR l.account_name ILIKE '%' || $3 || '%' OR l.line_name ILIKE '%' || $3 || '%' OR l.note ILIKE '%' || $3 || '%')
		   AND ($4::bigint = 0 OR l.id < $4)
		 ORDER BY l.id DESC LIMIT $5`, f.AccountID, f.Reason, f.Search, f.BeforeID, f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LedgerRow{}
	for rows.Next() {
		var e LedgerRow
		if err := rows.Scan(&e.ID, &e.TxID, &e.Delta, &e.Balance, &e.Reason, &e.Note, &e.ActorID, &e.ActorName, &e.LineID, &e.LineName,
			&e.CounterpartyID, &e.CounterpartyName, &e.OrderID, &e.ValueCents, &e.Currency, &e.RefundOf, &e.Refunded, &e.CreatedAt,
			&e.AccountID, &e.AccountName, &e.System); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// LedgerTotals are the system accounts' sums: credits created, spent and
// given back since the start (the balances of all accounts are their sum).
type LedgerTotals struct {
	Issued      credit.Amount `json:"issued"`
	Consumed    credit.Amount `json:"consumed"`
	Refunded    credit.Amount `json:"refunded"`
	Opening     credit.Amount `json:"opening"`
	Closed      credit.Amount `json:"closed"`      // booked out with deleted accounts
	Outstanding credit.Amount `json:"outstanding"` // credits on accounts now
	// Values: the money booked with credits (payments, manual payments), per
	// currency. ValueCents adds them up whatever the currency: only for clients
	// of before 2.0.4.
	Values     []LedgerMoney `json:"values"`
	ValueCents int64         `json:"value_cents"`
}

// LedgerMoney is an amount in one currency.
type LedgerMoney struct {
	Currency string `json:"currency"`
	Cents    int64  `json:"cents"`
}

func (s *Store) LedgerTotals(ctx context.Context) (*LedgerTotals, error) {
	t := LedgerTotals{Values: []LedgerMoney{}}
	err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(-sum(delta) FILTER (WHERE system = 'issue' AND reason <> 'account_closed'), 0),
		       COALESCE(sum(delta) FILTER (WHERE system = 'consumption'), 0),
		       COALESCE(-sum(delta) FILTER (WHERE system = 'refund'), 0),
		       COALESCE(-sum(delta) FILTER (WHERE system = 'opening'), 0),
		       COALESCE(sum(delta) FILTER (WHERE system = 'issue' AND reason = 'account_closed'), 0),
		       COALESCE(sum(delta) FILTER (WHERE account_id IS NOT NULL), 0)
		  FROM credit_log`).Scan(&t.Issued, &t.Consumed, &t.Refunded, &t.Opening, &t.Closed, &t.Outstanding)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT COALESCE(currency, ''), sum(value_cents)::bigint FROM credit_log
		 WHERE account_id IS NOT NULL AND delta > 0 AND reason IN ('purchase', 'topup') AND value_cents IS NOT NULL
		 GROUP BY 1 ORDER BY 2 DESC, 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m LedgerMoney
		if err := rows.Scan(&m.Currency, &m.Cents); err != nil {
			return nil, err
		}
		t.Values = append(t.Values, m)
		t.ValueCents += m.Cents
	}
	return &t, rows.Err()
}

// ResetLedger starts the ledger anew (go-live after testing): all bookings
// are removed and the chain restarts. With keepBalances every account keeps
// its balance as an opening booking; otherwise all balances become 0.
// Only for the command line (iptv-core ledger-reset): the triggers that make
// the ledger immutable are switched off for this one transaction.
func (s *Store) ResetLedger(ctx context.Context, keepBalances bool) (int64, error) {
	var removed int64
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM credit_log`).Scan(&removed); err != nil {
			return err
		}
		for _, q := range []string{
			`LOCK TABLE credit_chain IN EXCLUSIVE MODE`,
			`ALTER TABLE credit_log DISABLE TRIGGER credit_log_no_truncate`,
			`TRUNCATE credit_log RESTART IDENTITY`,
			`ALTER TABLE credit_log ENABLE TRIGGER credit_log_no_truncate`,
			`UPDATE credit_chain SET last_id = 0, last_hash = ''`,
			`ALTER SEQUENCE credit_tx_seq RESTART`,
			// the rows that paid for add-ons are gone; their numbers will be given to other bookings
			`UPDATE line_addons SET charge_ids = '{}' WHERE charge_ids <> '{}'`,
		} {
			if _, err := tx.Exec(ctx, q); err != nil {
				return err
			}
		}
		if !keepBalances {
			_, err := tx.Exec(ctx, `UPDATE admins SET credits = 0 WHERE credits <> 0`)
			return err
		}
		// Each balance as an opening booking: the account row, then its counter row.
		_, err := tx.Exec(ctx, `
			DO $$
			DECLARE a RECORD; t BIGINT;
			BEGIN
				FOR a IN SELECT id, username, credits FROM admins WHERE credits <> 0 ORDER BY id LOOP
					t := nextval('credit_tx_seq');
					INSERT INTO credit_log (tx_id, account_id, account_name, delta, balance, reason, note)
					VALUES (t, a.id, a.username, a.credits, a.credits, 'opening', 'Ledger reset');
					INSERT INTO credit_log (tx_id, system, delta, balance, reason, note)
					VALUES (t, 'opening', -a.credits, 0, 'opening', 'Ledger reset');
				END LOOP;
			END $$`)
		return err
	})
	return removed, err
}

// Fee is one charge of a paid module (docs/modules.md): Amount credits (> 0)
// leave From and go to To – the account above it – or, with To nil, to the
// consumption account (the operator's). Reason names the module's charge and
// starts with "module_"; To's row gets the same reason with "_in".
type Fee struct {
	From   int64
	To     *int64
	Amount credit.Amount
	Reason string
	Note   string
}

// BookFees books fees in one transaction – all or none – and then runs then
// (may be nil) in the same transaction, so a module records what the charge
// paid for together with the charge. ErrInsufficientCredits when one payer
// has too few credits; nothing is booked then.
func (s *Store) BookFees(ctx context.Context, fees []Fee, then func(pgx.Tx) error) error {
	for _, f := range fees {
		if f.Amount <= 0 || !strings.HasPrefix(f.Reason, "module_") || len(f.Reason) > 64 {
			return fmt.Errorf("store: bad module fee %+v", f)
		}
	}
	return s.inTx(ctx, func(tx pgx.Tx) error {
		for _, f := range fees {
			b := Booking{Account: f.From, Delta: -f.Amount, Reason: f.Reason, Note: f.Note, System: SysConsumption}
			if f.To != nil {
				b.Counter, b.CounterReason, b.System = f.To, f.Reason+"_in", ""
			}
			if _, err := book(ctx, tx, b); err != nil {
				return err
			}
		}
		if then != nil {
			return then(tx)
		}
		return nil
	})
}
