package store

import (
	"context"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
)

// usedReasons are the bookings that count as "credits used", on every page:
// lines made, extended and moved to another package, their add-ons, less what
// came back, and the fees of unlimited plans and for sub-resellers.
const usedReasons = `('line_create', 'line_extend', 'line_package', 'line_addon', 'line_refund', 'plan_fee', 'sub_fee')`

// ResellerReport sums up one reseller account over a period.
type ResellerReport struct {
	AccountID     int64         `json:"account_id"`
	Username      string        `json:"username"`
	Role          string        `json:"role"`
	Group         string        `json:"group"` // its reseller group
	ParentID      *int64        `json:"parent_id"`
	Balance       credit.Amount `json:"balance"`        // credits now
	CreditsIn     credit.Amount `json:"credits_in"`     // top-ups, purchases, transfers received
	CreditsUsed   credit.Amount `json:"credits_used"`   // spent on lines and plans (usedReasons)
	CreditsOut    credit.Amount `json:"credits_out"`    // passed on to sub-resellers
	LinesCreated  int           `json:"lines_created"`  // in the period, charged or free (free ones since 2.0.7)
	LinesExtended int           `json:"lines_extended"` // the same
	LinesActive   int           `json:"lines_active"`   // now
	LinesTotal    int           `json:"lines_total"`    // now
	PaidCents     int           `json:"paid_cents"`     // credit packs paid in the period, whatever their currency (for sorting)
	Paid          []MoneySum    `json:"paid"`           // the same per currency
}

// ResellerReports returns the report of every reseller account in
// scope (nil = all) for [from, to).
func (s *Store) ResellerReports(ctx context.Context, scope []int64, from, to time.Time) ([]ResellerReport, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.username, a.role, COALESCE((SELECT g.name FROM reseller_groups g WHERE g.id = a.group_id), ''), a.parent_id, a.credits,
		  COALESCE(SUM(l.delta) FILTER (WHERE l.delta > 0 AND l.reason IN ('topup', 'purchase', 'transfer_in')), 0),
		  COALESCE(-SUM(l.delta) FILTER (WHERE l.reason IN `+usedReasons+`), 0),
		  COALESCE(-SUM(l.delta) FILTER (WHERE l.reason IN ('transfer_out', 'sale') AND NOT `+takenBack+`), 0),
		  COUNT(l.id) FILTER (WHERE l.reason = 'line_create')
		    + (SELECT count(*) FROM free_line_actions f WHERE f.account_id = a.id AND f.action = 'line_create' AND f.created_at >= $2 AND f.created_at < $3),
		  COUNT(l.id) FILTER (WHERE l.reason = 'line_extend')
		    + (SELECT count(*) FROM free_line_actions f WHERE f.account_id = a.id AND f.action = 'line_extend' AND f.created_at >= $2 AND f.created_at < $3),
		  (SELECT count(*) FROM users u WHERE u.owner_id = a.id AND u.status = 'active' AND (u.exp_date IS NULL OR u.exp_date > now())),
		  (SELECT count(*) FROM users u WHERE u.owner_id = a.id),
		  COALESCE((SELECT sum(o.amount_cents) FROM orders o WHERE o.account_id = a.id AND o.status = 'paid'
		    AND o.paid_at >= $2 AND o.paid_at < $3), 0),
		  `+paidSums+`WHERE o.account_id = a.id AND o.status = 'paid' AND o.paid_at >= $2 AND o.paid_at < $3 GROUP BY o.currency) m)
		FROM admins a
		LEFT JOIN credit_log l ON l.account_id = a.id AND l.created_at >= $2 AND l.created_at < $3
		WHERE a.role = 'reseller' AND ($1::bigint[] IS NULL OR a.id = ANY($1))
		GROUP BY a.id ORDER BY a.username`, scope, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ResellerReport{}
	for rows.Next() {
		var r ResellerReport
		if err := rows.Scan(&r.AccountID, &r.Username, &r.Role, &r.Group, &r.ParentID, &r.Balance, &r.CreditsIn, &r.CreditsUsed, &r.CreditsOut,
			&r.LinesCreated, &r.LinesExtended, &r.LinesActive, &r.LinesTotal, &r.PaidCents, &r.Paid); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MonthlyCredits is the credit use of one month (chart).
type MonthlyCredits struct {
	Month string        `json:"month"` // YYYY-MM
	In    credit.Amount `json:"in"`
	Used  credit.Amount `json:"used"`
	Lines int           `json:"lines"` // lines created
}

// CreditMonths returns the last n months (by the calendar of tz) of credit movement in scope.
func (s *Store) CreditMonths(ctx context.Context, scope []int64, n int, tz string) ([]MonthlyCredits, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT to_char(m, 'YYYY-MM'),
		  COALESCE(SUM(l.delta) FILTER (WHERE l.delta > 0 AND l.reason IN ('topup', 'purchase', 'transfer_in')), 0),
		  COALESCE(-SUM(l.delta) FILTER (WHERE l.reason IN `+usedReasons+`), 0),
		  COUNT(l.id) FILTER (WHERE l.reason = 'line_create')
		    + (SELECT count(*) FROM free_line_actions f WHERE f.action = 'line_create'
		         AND f.created_at >= m AT TIME ZONE $3 AND f.created_at < (m + interval '1 month') AT TIME ZONE $3
		         AND ($1::bigint[] IS NULL OR f.account_id = ANY($1)))
		FROM generate_series(date_trunc('month', now() AT TIME ZONE $3) - make_interval(months => $2 - 1), date_trunc('month', now() AT TIME ZONE $3), interval '1 month') AS m
		LEFT JOIN credit_log l ON l.created_at >= m AT TIME ZONE $3 AND l.created_at < (m + interval '1 month') AT TIME ZONE $3
		  AND ($1::bigint[] IS NULL OR l.account_id = ANY($1))
		  AND l.account_id IN (SELECT id FROM admins WHERE role = 'reseller')
		GROUP BY m ORDER BY m`, scope, n, tz)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MonthlyCredits{}
	for rows.Next() {
		var m MonthlyCredits
		if err := rows.Scan(&m.Month, &m.In, &m.Used, &m.Lines); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
