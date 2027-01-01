package store

import (
	"context"
	"time"
)

// Customer is an end customer's account in the customer area: it holds the
// customer's lines (bought in the shop or added with their login).
type Customer struct {
	ID            int64      `json:"id"`
	Email         string     `json:"email"`
	Name          string     `json:"name"`
	PasswordHash  string     `json:"-"`
	Lang          string     `json:"lang"`
	Status        string     `json:"status"` // active | disabled
	EmailVerified bool       `json:"email_verified"`
	Notes         string     `json:"notes"`
	CreatedAt     time.Time  `json:"created_at"`
	LastLoginAt   *time.Time `json:"last_login_at"`
	TrialAt       *time.Time `json:"trial_at"`     // free trial used
	RefCode       string     `json:"ref_code"`     // invitation code ("" until first shown)
	ReferredBy    *int64     `json:"referred_by"`  // the inviter
	RewardCents   int        `json:"reward_cents"` // the reward balance
	SignupIP      string     `json:"-"`
	News          bool       `json:"news"` // agreed to the newsletter
	// For lists:
	LineCount  int        `json:"line_count"`
	PaidCents  int        `json:"paid_cents"` // sum of paid orders, whatever their currency (for sorting)
	Paid       []MoneySum `json:"paid"`       // the same per currency
	OrderCount int        `json:"order_count"`
}

const customerCols = `c.id, c.email, c.name, c.password_hash, c.lang, c.status, c.email_verified, c.notes, c.created_at, c.last_login_at, c.trial_at,
	COALESCE(c.ref_code, ''), c.referred_by, c.reward_cents, c.signup_ip, c.news_ok,
	(SELECT count(*) FROM users u WHERE u.customer_id = c.id),
	(SELECT COALESCE(sum(amount_cents), 0) FROM orders o WHERE o.customer_id = c.id AND o.status = 'paid'),
	` + paidSums + `WHERE o.customer_id = c.id AND o.status = 'paid' GROUP BY o.currency) m),
	(SELECT count(*) FROM orders o WHERE o.customer_id = c.id AND o.status = 'paid')`

// MoneySum is an amount in one currency: orders keep the currency they were
// paid in, and sums of different ones cannot be added up.
type MoneySum struct {
	Currency string `json:"currency"`
	Cents    int64  `json:"cents"`
}

// paidSums starts a subquery of the orders o's money per currency.
const paidSums = `(SELECT COALESCE(jsonb_agg(jsonb_build_object('currency', m.currency, 'cents', m.cents) ORDER BY m.cents DESC, m.currency), '[]')
	FROM (SELECT o.currency, sum(o.amount_cents) AS cents FROM orders o `

func scanCustomer(row interface{ Scan(...any) error }) (*Customer, error) {
	var c Customer
	if err := row.Scan(&c.ID, &c.Email, &c.Name, &c.PasswordHash, &c.Lang, &c.Status, &c.EmailVerified, &c.Notes,
		&c.CreatedAt, &c.LastLoginAt, &c.TrialAt, &c.RefCode, &c.ReferredBy, &c.RewardCents, &c.SignupIP, &c.News, &c.LineCount, &c.PaidCents, &c.Paid, &c.OrderCount); err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

// CreateCustomer adds an account; a taken e-mail gives ErrConflict.
func (s *Store) CreateCustomer(ctx context.Context, email, name, passwordHash, lang string, verified bool, ip string) (*Customer, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO customers (email, name, password_hash, lang, email_verified, signup_ip)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, email, name, passwordHash, lang, verified, ip).Scan(&id)
	if err != nil {
		return nil, mapErr(err)
	}
	return s.CustomerByID(ctx, id)
}

func (s *Store) CustomerByID(ctx context.Context, id int64) (*Customer, error) {
	return scanCustomer(s.pool.QueryRow(ctx, `SELECT `+customerCols+` FROM customers c WHERE c.id = $1`, id))
}

func (s *Store) CustomerByEmail(ctx context.Context, email string) (*Customer, error) {
	return scanCustomer(s.pool.QueryRow(ctx, `SELECT `+customerCols+` FROM customers c WHERE lower(c.email) = lower($1)`, email))
}

// ListCustomers are the newest 5,000 accounts (the list without a page).
func (s *Store) ListCustomers(ctx context.Context) ([]Customer, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+customerCols+` FROM customers c ORDER BY c.id DESC LIMIT 5000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Customer{}
	for rows.Next() {
		c, err := scanCustomer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// CustomerQuery is a page of the customer list.
type CustomerQuery struct {
	Q             string // part of the e-mail, name or notes
	Sort          string // a key of customerSorts ("" = created)
	Desc          bool
	Limit, Offset int
}

// customerSorts are the columns the list sorts by; equal ones by id.
var customerSorts = map[string]string{
	"email":   `lower(c.email)`,
	"lines":   `(SELECT count(*) FROM users u WHERE u.customer_id = c.id)`,
	"paid":    `(SELECT COALESCE(sum(o.amount_cents), 0) FROM orders o WHERE o.customer_id = c.id AND o.status = 'paid')`,
	"created": `c.created_at`,
	"login":   `COALESCE(c.last_login_at, '-infinity')`,
}

// CustomerPage returns a page of the customers and how many match.
func (s *Store) CustomerPage(ctx context.Context, q CustomerQuery) ([]Customer, int, error) {
	const match = ` WHERE $1 = '' OR position(lower($1) in lower(c.email || ' ' || c.name || ' ' || c.notes)) > 0`
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM customers c`+match, q.Q).Scan(&total); err != nil {
		return nil, 0, err
	}
	by, ok := customerSorts[q.Sort]
	if !ok {
		by = customerSorts["created"]
	}
	dir := ""
	if q.Desc {
		dir = " DESC"
	}
	// the page first, then its figures
	rows, err := s.pool.Query(ctx, `SELECT `+customerCols+` FROM (SELECT c.id AS pid, row_number() OVER (ORDER BY `+by+dir+`, c.id`+dir+`) AS n
			FROM customers c`+match+` ORDER BY n LIMIT $2 OFFSET $3) p
		JOIN customers c ON c.id = p.pid ORDER BY p.n`, q.Q, q.Limit, q.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Customer{}
	for rows.Next() {
		c, err := scanCustomer(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *c)
	}
	return out, total, rows.Err()
}

// CustomerPatch changes an account (nil = keep).
type CustomerPatch struct {
	Name          *string
	Lang          *string
	Status        *string
	Notes         *string
	EmailVerified *bool
	PasswordHash  *string
}

func (s *Store) UpdateCustomer(ctx context.Context, id int64, p CustomerPatch) (*Customer, error) {
	if err := s.exec1(ctx, `UPDATE customers SET name = COALESCE($2, name), lang = COALESCE($3, lang),
		status = COALESCE($4, status), notes = COALESCE($5, notes), email_verified = COALESCE($6, email_verified),
		password_hash = COALESCE($7, password_hash), password_set_at = CASE WHEN $7::text IS NULL THEN password_set_at ELSE now() END WHERE id = $1`,
		id, p.Name, p.Lang, p.Status, p.Notes, p.EmailVerified, p.PasswordHash); err != nil {
		return nil, err
	}
	return s.CustomerByID(ctx, id)
}

// ResetCustomerPassword sets the password only while it is still old
// (ErrNotFound otherwise). The link came by e-mail: the address works.
func (s *Store) ResetCustomerPassword(ctx context.Context, id int64, old, hash string) error {
	return s.exec1(ctx, `UPDATE customers SET password_hash = $3, password_set_at = now(), email_verified = true WHERE id = $1 AND password_hash = $2`, id, old, hash)
}

// CustomerPasswordSet: the password was set since 2.0.4.
func (s *Store) CustomerPasswordSet(ctx context.Context, id int64) (set bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT password_set_at IS NOT NULL FROM customers WHERE id = $1`, id).Scan(&set)
	return set, err
}

func (s *Store) TouchCustomerLogin(ctx context.Context, id int64) {
	_, _ = s.pool.Exec(ctx, `UPDATE customers SET last_login_at = now() WHERE id = $1`, id)
}

// DeleteCustomer removes the account; its lines stay (without account).
func (s *Store) DeleteCustomer(ctx context.Context, id int64) error {
	return s.exec1(ctx, `DELETE FROM customers WHERE id = $1`, id)
}

// CustomerLines are the lines of an account.
func (s *Store) CustomerLines(ctx context.Context, customerID int64) ([]User, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+userCols+` FROM users WHERE customer_id = $1 ORDER BY id`, customerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

// SetLineCustomer adds a line to an account (customerID) or takes it out
// (nil). Adding fails with ErrConflict when the line belongs to another account.
func (s *Store) SetLineCustomer(ctx context.Context, userID int64, customerID *int64) error {
	var tag interface{ RowsAffected() int64 }
	var err error
	if customerID == nil {
		tag, err = s.pool.Exec(ctx, `UPDATE users SET customer_id = NULL WHERE id = $1`, userID)
	} else {
		tag, err = s.pool.Exec(ctx, `UPDATE users SET customer_id = $2 WHERE id = $1 AND (customer_id IS NULL OR customer_id = $2)`, userID, *customerID)
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if customerID == nil {
			return ErrNotFound
		}
		return ErrConflict
	}
	return nil
}

// CustomerEmails maps account ids to e-mails (line lists).
func (s *Store) CustomerEmails(ctx context.Context) (map[int64]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.email FROM customers c WHERE EXISTS (SELECT 1 FROM users u WHERE u.customer_id = c.id)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var e string
		if err := rows.Scan(&id, &e); err != nil {
			return nil, err
		}
		out[id] = e
	}
	return out, rows.Err()
}
