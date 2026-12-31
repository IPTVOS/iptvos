package store

import (
	"context"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
)

// AccountHealth are the figures behind the traffic light of an account in the
// reseller tree: balance, use of the last 30 days and activity.
type AccountHealth struct {
	AccountID   int64         `json:"account_id"`
	Credits     credit.Amount `json:"credits"`
	Used30      credit.Amount `json:"used_30d"`      // credits spent on lines (net of refunds)
	Passed30    credit.Amount `json:"passed_30d"`    // credits handed to sub-accounts (sales, transfers)
	LinesActive int           `json:"lines_active"`  // lines that play now
	LinesTotal  int           `json:"lines_total"`   //
	Expiring7   int           `json:"expiring_7d"`   // active lines that expire within 7 days
	LastLogin   *time.Time    `json:"last_login_at"` //
	DaysLeft    *float64      `json:"days_left"`     // balance / daily use (nil = no use)
	Plan        string        `json:"plan"`          // unlimited plan status: active | overdue | suspended ("" = credits)
	Light       string        `json:"light"`         // green | yellow | red
	Reasons     []string      `json:"reasons"`       // why yellow / red (i18n key suffixes)
}

// AccountHealthOf returns the health of every reseller account in ids (nil =
// all reseller accounts).
func (s *Store) AccountHealthOf(ctx context.Context, ids []int64) (map[int64]*AccountHealth, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.credits, a.disabled, a.last_login_at,
		  COALESCE((SELECT -sum(l.delta) FROM credit_log l WHERE l.account_id = a.id
		     AND l.reason IN ('line_create', 'line_extend', 'line_package', 'line_refund', 'plan_fee') AND l.created_at > now() - interval '30 days'), 0),
		  COALESCE((SELECT -sum(l.delta) FROM credit_log l WHERE l.account_id = a.id
		     AND l.reason IN ('sale', 'transfer_out') AND NOT `+takenBack+` AND l.created_at > now() - interval '30 days'), 0),
		  (SELECT count(*) FROM users u WHERE u.owner_id = a.id AND u.status = 'active' AND (u.exp_date IS NULL OR u.exp_date > now())),
		  (SELECT count(*) FROM users u WHERE u.owner_id = a.id),
		  (SELECT count(*) FROM users u WHERE u.owner_id = a.id AND u.status = 'active' AND u.exp_date > now() AND u.exp_date < now() + interval '7 days'),
		  COALESCE((SELECT status FROM account_plans ap WHERE ap.account_id = a.id), '')
		FROM admins a
		WHERE a.role = 'reseller' AND ($1::bigint[] IS NULL OR a.id = ANY($1))`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]*AccountHealth{}
	for rows.Next() {
		h := &AccountHealth{Reasons: []string{}}
		var disabled bool
		if err := rows.Scan(&h.AccountID, &h.Credits, &disabled, &h.LastLogin, &h.Used30, &h.Passed30,
			&h.LinesActive, &h.LinesTotal, &h.Expiring7, &h.Plan); err != nil {
			return nil, err
		}
		judge(h, disabled)
		out[h.AccountID] = h
	}
	return out, rows.Err()
}

// judge sets the traffic light: red = disabled or out of credits while
// selling / credits for less than 3 days; yellow = credits for less than 14
// days, no sign-in for 30 days, or many lines expiring this week.
func judge(h *AccountHealth, disabled bool) {
	daily := float64(h.Used30+h.Passed30) / 30
	if daily > 0 {
		d := float64(h.Credits) / daily
		h.DaysLeft = &d
	}
	red, yellow := false, false
	if disabled {
		red = true
		h.Reasons = append(h.Reasons, "disabled")
	}
	switch {
	case h.DaysLeft != nil && *h.DaysLeft < 3:
		red = true
		h.Reasons = append(h.Reasons, "credits_out")
	case h.DaysLeft != nil && *h.DaysLeft < 14:
		yellow = true
		h.Reasons = append(h.Reasons, "credits_low")
	case h.Credits == 0 && h.LinesActive > 0:
		yellow = true
		h.Reasons = append(h.Reasons, "credits_zero")
	}
	switch h.Plan {
	case "suspended":
		red = true
		h.Reasons = append(h.Reasons, "plan_suspended")
	case "overdue":
		yellow = true
		h.Reasons = append(h.Reasons, "plan_overdue")
	}
	if h.LastLogin == nil || time.Since(*h.LastLogin) > 30*24*time.Hour {
		yellow = true
		h.Reasons = append(h.Reasons, "inactive")
	}
	if h.LinesActive > 0 && h.Expiring7*4 >= h.LinesActive && h.Expiring7 >= 3 {
		yellow = true
		h.Reasons = append(h.Reasons, "expiring")
	}
	switch {
	case red:
		h.Light = "red"
	case yellow:
		h.Light = "yellow"
	default:
		h.Light = "green"
	}
}

// SellerMargin are the figures of the margin calculator of a seller.
type SellerMargin struct {
	CostPerCredit *float64      `json:"cost_per_credit_cents"` // what the seller paid per credit (last 90 days; nil = unknown, or paid in another currency)
	BoughtCredits credit.Amount `json:"bought_credits_90d"`
	Sold30        credit.Amount `json:"sold_30d"`    // credits sold to sub-accounts
	Revenue30     int64         `json:"revenue_30d"` // money booked with those sales (cents)
	Used30        credit.Amount `json:"used_30d"`    // credits spent on own lines
	Currency      string        `json:"currency"`    // of all amounts: the seller's own
}

func (s *Store) SellerMarginOf(ctx context.Context, accountID int64) (*SellerMargin, error) {
	cur, err := s.MoneyCurrency(ctx, &accountID)
	if err != nil {
		return nil, err
	}
	m := &SellerMargin{Currency: cur}
	var value int64
	if err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(sum(delta) FILTER (WHERE value_cents IS NOT NULL), 0), COALESCE(sum(value_cents), 0)
		  FROM credit_log
		 WHERE account_id = $1 AND delta > 0 AND reason IN ('purchase', 'topup', 'transfer_in') AND created_at > now() - interval '90 days' AND currency = $2`,
		accountID, cur).Scan(&m.BoughtCredits, &value); err != nil {
		return nil, err
	}
	if m.BoughtCredits > 0 && value > 0 {
		c := float64(value) / m.BoughtCredits.Float() // cents per whole credit
		m.CostPerCredit = &c
	}
	err = s.pool.QueryRow(ctx, `
		SELECT COALESCE(-sum(delta) FILTER (WHERE reason IN ('sale', 'transfer_out') AND NOT `+takenBack+`), 0),
		       COALESCE(sum(value_cents) FILTER (WHERE reason IN ('sale', 'transfer_out') AND currency = $2), 0),
		       COALESCE(-sum(delta) FILTER (WHERE reason IN ('line_create', 'line_extend', 'line_package', 'line_refund')), 0)
		  FROM credit_log l WHERE account_id = $1 AND created_at > now() - interval '30 days'`, accountID, cur).Scan(&m.Sold30, &m.Revenue30, &m.Used30)
	return m, err
}
