package store

import (
	"context"
	"errors"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/jackc/pgx/v5"
)

// ---- unlimited plans ------------------------------------------------------------------

// UnlimitedPlan is a monthly flat rate for a reseller tree (migration 0052).
type UnlimitedPlan struct {
	ID              int           `json:"id"`
	Name            string        `json:"name"`
	MaxLines        int           `json:"max_lines"`
	IncludedSubs    int           `json:"included_subs"`
	ExtraSubCredits credit.Amount `json:"extra_sub_credits"`
	MonthlyCredits  credit.Amount `json:"monthly_credits"`
	Description     string        `json:"description"`
	Enabled         bool          `json:"enabled"`
	SortOrder       int           `json:"sort_order"`
	CreatedAt       time.Time     `json:"created_at"`
	InUse           int           `json:"in_use"` // accounts on the plan
}

const planCols = `p.id, p.name, p.max_lines, p.included_subs, p.extra_sub_credits, p.monthly_credits, p.description, p.enabled,
	p.sort_order, p.created_at, (SELECT count(*) FROM account_plans ap WHERE ap.plan_id = p.id)`

func scanPlan(row interface{ Scan(...any) error }) (*UnlimitedPlan, error) {
	var p UnlimitedPlan
	if err := row.Scan(&p.ID, &p.Name, &p.MaxLines, &p.IncludedSubs, &p.ExtraSubCredits, &p.MonthlyCredits, &p.Description,
		&p.Enabled, &p.SortOrder, &p.CreatedAt, &p.InUse); err != nil {
		return nil, mapErr(err)
	}
	return &p, nil
}

func (s *Store) ListUnlimitedPlans(ctx context.Context, onlyEnabled bool) ([]UnlimitedPlan, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+planCols+` FROM unlimited_plans p WHERE NOT $1 OR p.enabled
		ORDER BY p.sort_order, p.monthly_credits, p.id`, onlyEnabled)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UnlimitedPlan{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) UnlimitedPlanByID(ctx context.Context, id int) (*UnlimitedPlan, error) {
	return scanPlan(s.pool.QueryRow(ctx, `SELECT `+planCols+` FROM unlimited_plans p WHERE p.id = $1`, id))
}

// SaveUnlimitedPlan creates (id == 0) or replaces a plan.
func (s *Store) SaveUnlimitedPlan(ctx context.Context, id int, p UnlimitedPlan) (*UnlimitedPlan, error) {
	var newID int
	var err error
	if id == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO unlimited_plans (name, max_lines, included_subs, extra_sub_credits, monthly_credits,
			description, enabled, sort_order) VALUES ($1, $2, $3, $4, $5, $6, $7, (SELECT COALESCE(max(sort_order), 0) + 1 FROM unlimited_plans))
			RETURNING id`, p.Name, p.MaxLines, p.IncludedSubs, p.ExtraSubCredits, p.MonthlyCredits, p.Description, p.Enabled).Scan(&newID)
	} else {
		newID = id
		var tag interface{ RowsAffected() int64 }
		tag, err = s.pool.Exec(ctx, `UPDATE unlimited_plans SET name = $2, max_lines = $3, included_subs = $4, extra_sub_credits = $5,
			monthly_credits = $6, description = $7, enabled = $8 WHERE id = $1`,
			id, p.Name, p.MaxLines, p.IncludedSubs, p.ExtraSubCredits, p.MonthlyCredits, p.Description, p.Enabled)
		if err == nil && tag.RowsAffected() == 0 {
			err = ErrNotFound
		}
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return s.UnlimitedPlanByID(ctx, newID)
}

// DeleteUnlimitedPlan removes a plan nobody is on (ErrInvalidRef otherwise).
func (s *Store) DeleteUnlimitedPlan(ctx context.Context, id int) error {
	return s.exec1(ctx, `DELETE FROM unlimited_plans WHERE id = $1`, id)
}

// ---- an account's plan --------------------------------------------------------------------

// AccountPlan is the plan of a reseller tree and its state.
type AccountPlan struct {
	AccountID    int64         `json:"account_id"` // the account the plan belongs to (top of the tree)
	AccountName  string        `json:"account_name"`
	Plan         UnlimitedPlan `json:"plan"`
	Status       string        `json:"status"` // active | overdue | suspended
	PaidUntil    time.Time     `json:"paid_until"`
	OverdueSince *time.Time    `json:"overdue_since"`
	RemindedFor  *time.Time    `json:"-"`
	StartedAt    time.Time     `json:"started_at"`
	// Usage and the next fee.
	LinesActive int           `json:"lines_active"`
	SubAccounts int           `json:"sub_accounts"`
	Fee         credit.Amount `json:"fee"`     // credits of the next month
	Credits     credit.Amount `json:"credits"` // balance of the plan's account
}

// planOf finds the plan that covers an account: its own, or the one of the
// nearest account above it.
const planOf = `
	WITH RECURSIVE up AS (
		SELECT id, parent_id, 0 AS depth FROM admins WHERE id = $1
		UNION ALL
		SELECT a.id, a.parent_id, up.depth + 1 FROM admins a JOIN up ON a.id = up.parent_id
	)
	SELECT ap.account_id, a.username, ap.status, ap.paid_until, ap.overdue_since, ap.reminded_for, ap.started_at, a.credits, ` + planCols + `
	  FROM up JOIN account_plans ap ON ap.account_id = up.id
	  JOIN admins a ON a.id = ap.account_id
	  JOIN unlimited_plans p ON p.id = ap.plan_id
	 ORDER BY up.depth LIMIT 1`

// PlanFor returns the plan covering an account (nil = it pays per line in credits).
func (s *Store) PlanFor(ctx context.Context, accountID int64) (*AccountPlan, error) {
	ap, err := s.scanAccountPlan(ctx, s.pool.QueryRow(ctx, planOf, accountID))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return ap, err
}

var (
	// ErrPlanOverdue: the plan is not paid: no new lines or extensions.
	ErrPlanOverdue = errors.New("plan not paid")
	// ErrPlanLineLimit: the tree has as many active lines as the plan allows.
	ErrPlanLineLimit = errors.New("plan line limit reached")
)

// PlanAccess decides whether an account creates and extends lines on an
// unlimited plan (nil = none: it pays per line in credits). adding: a line
// starts to count towards the plan's limit.
func (s *Store) PlanAccess(ctx context.Context, accountID int64, adding bool) (*AccountPlan, error) {
	ap, err := s.PlanFor(ctx, accountID)
	if err != nil || ap == nil {
		return nil, err
	}
	if ap.Status != "active" {
		return ap, ErrPlanOverdue
	}
	if adding && ap.LinesActive >= ap.Plan.MaxLines {
		return ap, ErrPlanLineLimit
	}
	return ap, nil
}

func (s *Store) scanAccountPlan(ctx context.Context, row pgx.Row) (*AccountPlan, error) {
	ap := &AccountPlan{}
	p := &ap.Plan
	if err := row.Scan(&ap.AccountID, &ap.AccountName, &ap.Status, &ap.PaidUntil, &ap.OverdueSince, &ap.RemindedFor, &ap.StartedAt, &ap.Credits,
		&p.ID, &p.Name, &p.MaxLines, &p.IncludedSubs, &p.ExtraSubCredits, &p.MonthlyCredits, &p.Description,
		&p.Enabled, &p.SortOrder, &p.CreatedAt, &p.InUse); err != nil {
		return nil, mapErr(err)
	}
	var err error
	if ap.SubAccounts, ap.LinesActive, err = planTree(ctx, s.pool, ap.AccountID); err != nil {
		return nil, err
	}
	ap.Fee = PlanFee(p, ap.SubAccounts)
	return ap, nil
}

// planTree counts the accounts below an account and the running lines of all of them.
func planTree(ctx context.Context, q querier, account int64) (subs, lines int, err error) {
	err = q.QueryRow(ctx, `
		WITH RECURSIVE t AS (
			SELECT id FROM admins WHERE parent_id = $1
			UNION ALL
			SELECT a.id FROM admins a JOIN t ON a.parent_id = t.id
		)
		SELECT (SELECT count(*) FROM t),
		       (SELECT count(*) FROM users u WHERE (u.owner_id = $1 OR u.owner_id IN (SELECT id FROM t))
		           AND u.status = 'active' AND (u.exp_date IS NULL OR u.exp_date > now()))`, account).Scan(&subs, &lines)
	return subs, lines, err
}

// PlanFee is the monthly fee of a plan with subs sub-accounts.
func PlanFee(p *UnlimitedPlan, subs int) credit.Amount {
	fee := p.MonthlyCredits
	if extra := subs - p.IncludedSubs; extra > 0 {
		fee += credit.Amount(extra) * p.ExtraSubCredits
	}
	return fee
}

// AccountPlans lists every plan subscription (team, and the renewal job).
func (s *Store) AccountPlans(ctx context.Context) ([]AccountPlan, error) {
	rows, err := s.pool.Query(ctx, `SELECT account_id FROM account_plans ORDER BY paid_until`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []AccountPlan{}
	for _, id := range ids {
		ap, err := s.PlanFor(ctx, id)
		if err != nil {
			return nil, err
		}
		if ap != nil && ap.AccountID == id {
			out = append(out, *ap)
		}
	}
	return out, nil
}

// addMonth is the time a month after t, on the given day of the month or the
// last one of a shorter month (31 January, 28 February, 31 March).
func addMonth(t time.Time, day int) time.Time {
	first := time.Date(t.Year(), t.Month()+1, 1, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
	return first.AddDate(0, 0, min(day, first.AddDate(0, 1, -1).Day())-1)
}

// StartPlan puts an account (top of its tree) on a plan. With charge the
// first month (from the given time on) is booked from its balance at once
// (ErrInsufficientCredits when it is short), else it is free.
func (s *Store) StartPlan(ctx context.Context, accountID int64, planID int, charge bool, from time.Time, actorID *int64) error {
	paidUntil := addMonth(from, from.Day())
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM account_plans WHERE account_id = $1)`, accountID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrConflict
		}
		if charge {
			p, err := scanPlan(tx.QueryRow(ctx, `SELECT `+planCols+` FROM unlimited_plans p WHERE p.id = $1`, planID))
			if err != nil {
				return err
			}
			var subs int
			if err := tx.QueryRow(ctx, `WITH RECURSIVE t AS (SELECT id FROM admins WHERE parent_id = $1
				UNION ALL SELECT a.id FROM admins a JOIN t ON a.parent_id = t.id) SELECT count(*) FROM t`, accountID).Scan(&subs); err != nil {
				return err
			}
			if _, err := book(ctx, tx, Booking{Account: accountID, Delta: -PlanFee(p, subs), Reason: "plan_fee",
				Note: p.Name + " · " + from.Format("2006-01-02") + " – " + paidUntil.Format("2006-01-02"), System: SysConsumption, ActorID: actorID}); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO account_plans (account_id, plan_id, paid_until, anchor_day) VALUES ($1, $2, $3, $4)`, accountID, planID, paidUntil, from.Day())
		return mapErr(err)
	})
}

// ChangePlan moves an account to another plan (from its next month on; the
// paid time stays).
func (s *Store) ChangePlan(ctx context.Context, accountID int64, planID int) error {
	return s.exec1(ctx, `UPDATE account_plans SET plan_id = $2, updated_at = now() WHERE account_id = $1`, accountID, planID)
}

// EndPlan takes an account off its plan: it pays per line in credits again.
func (s *Store) EndPlan(ctx context.Context, accountID int64) error {
	return s.exec1(ctx, `DELETE FROM account_plans WHERE account_id = $1`, accountID)
}

// RenewPlan books one month of the plan from the account's balance and moves
// paid_until from base by a month; the plan is active again.
func (s *Store) RenewPlan(ctx context.Context, ap *AccountPlan, base time.Time, actorID *int64) (time.Time, error) {
	var until time.Time
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var current time.Time
		var anchor *int
		if err := tx.QueryRow(ctx, `SELECT paid_until, anchor_day FROM account_plans WHERE account_id=$1 AND plan_id=$2 FOR UPDATE`, ap.AccountID, ap.Plan.ID).Scan(&current, &anchor); err != nil {
			return mapErr(err)
		}
		if !current.Equal(ap.PaidUntil) {
			until = current
			return nil
		}
		day := base.Day() // a new start (after a suspension), or a plan of before
		if anchor != nil && base.Equal(current) {
			day = *anchor
		}
		until = addMonth(base, day)
		if _, err := book(ctx, tx, Booking{Account: ap.AccountID, Delta: -ap.Fee, Reason: "plan_fee",
			Note: ap.Plan.Name + " · " + base.Format("2006-01-02") + " – " + until.Format("2006-01-02"), System: SysConsumption, ActorID: actorID}); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE account_plans SET paid_until = $2, anchor_day = $3, status = 'active', overdue_since = NULL, updated_at = now()
			WHERE account_id = $1`, ap.AccountID, until, day)
		return err
	})
	return until, err
}

// SetPlanStatus records overdue / suspended.
func (s *Store) SetPlanStatus(ctx context.Context, accountID int64, status string, expected ...time.Time) error {
	var due *time.Time
	if len(expected) > 0 {
		due = &expected[0]
	}
	tag, err := s.pool.Exec(ctx, `UPDATE account_plans SET status = $2,
		overdue_since = CASE WHEN $2 = 'active' THEN NULL ELSE COALESCE(overdue_since, now()) END, updated_at = now()
		WHERE account_id = $1 AND status<>$2 AND ($3::timestamptz IS NULL OR paid_until=$3)`, accountID, status, due)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// SetPlanReminded remembers that the "balance too low" reminder for the
// current period was sent.
func (s *Store) SetPlanReminded(ctx context.Context, accountID int64, forUntil time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE account_plans SET reminded_for = $2 WHERE account_id = $1`, accountID, forUntil)
	return err
}
