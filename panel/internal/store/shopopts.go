package store

import (
	"context"
	"encoding/json"
	"time"
)

// ShopOptions: how the shop page and the checkout look and behave, set in
// the panel (Shop & Payment → Shop). Flags are "hide" so that an empty
// record means the full shop.
type ShopOptions struct {
	HideStats   bool `json:"hide_stats"`   // the catalogue figures strip
	HideLogos   bool `json:"hide_logos"`   // the channel logo band
	HideHow     bool `json:"hide_how"`     // "how it works"
	HideDevices bool `json:"hide_devices"` // the devices section
	HidePayment bool `json:"hide_payment"` // the payment strip
	HideFAQ     bool `json:"hide_faq"`     // the FAQ teaser and page
	HideUpsell  bool `json:"hide_upsell"`  // "upgrade & save" in the checkout
	HideCoupon  bool `json:"hide_coupon"`  // the coupon field in the checkout
	NoMAG       bool `json:"no_mag"`       // no MAG boxes in the checkout
	NoApp       bool `json:"no_app"`       // no app / Smart TV lines (MAG only)
	// A bar above the shop (a promotion, a notice), until a date.
	Announcement struct {
		Enabled bool              `json:"enabled"`
		Text    map[string]string `json:"text"` // per language, "en" the main one
		Link    string            `json:"link"`
		Tone    string            `json:"tone"` // primary | success | warning
		Until   *time.Time        `json:"until"`
	} `json:"announcement"`
	// Links and texts the checkout shows.
	Legal struct {
		TermsURL   string            `json:"terms_url"`
		PrivacyURL string            `json:"privacy_url"`
		Refund     map[string]string `json:"refund"` // a line under the order summary
	} `json:"legal"`
	SuccessNote map[string]string `json:"success_note"` // on the paid order page
	// Abandoned checkouts: one e-mail after N hours with the link (and a coupon).
	Recovery struct {
		Enabled bool   `json:"enabled"`
		Hours   int    `json:"hours"`
		Coupon  string `json:"coupon"`
	} `json:"recovery"`
}

func (s *Store) ShopOptions(ctx context.Context) (ShopOptions, error) {
	var raw []byte
	var o ShopOptions
	if err := s.pool.QueryRow(ctx, `SELECT shop_options FROM billing_config WHERE id = 1`).Scan(&raw); err != nil {
		return o, mapErr(err)
	}
	_ = json.Unmarshal(raw, &o)
	return o, nil
}

func (s *Store) SaveShopOptions(ctx context.Context, o ShopOptions) error {
	b, _ := json.Marshal(o)
	_, err := s.pool.Exec(ctx, `UPDATE billing_config SET shop_options = $1, updated_at = now() WHERE id = 1`, b)
	return err
}

// OrdersToRecover: unpaid orders of customers with an address, opened
// between the two moments, not written to yet – new lines and renewals (their
// address is the customer's), unless the customer has paid for the same since.
// Up to 50, those after order after.
func (s *Store) OrdersToRecover(ctx context.Context, newerThan, olderThan time.Time, after int64) ([]Order, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+orderCols+orderFrom+`
		WHERE o.status = 'pending' AND o.method <> 'btcpay' AND o.recovery_sent_at IS NULL AND (o.email <> '' OR c.email <> '') AND o.kind IN ('line', 'renew')
		AND NOT EXISTS (SELECT 1 FROM orders p WHERE p.customer_id = o.customer_id AND p.status = 'paid' AND p.kind = o.kind
			AND (o.kind = 'line' OR p.user_id = o.user_id) AND p.paid_at > o.created_at)
		AND o.created_at > $1 AND o.created_at < $2 AND o.id > $3 ORDER BY o.id LIMIT 50`, newerThan, olderThan, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Order
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

func (s *Store) MarkRecovered(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE orders SET recovery_sent_at = now() WHERE id = $1`, id)
	return err
}

// ExpireRewards drops balances untouched for days (0 = never).
func (s *Store) ExpireRewards(ctx context.Context, days int) (int, error) {
	if days <= 0 {
		return 0, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.reward_cents FROM customers c WHERE c.reward_cents > 0
		AND COALESCE((SELECT max(created_at) FROM reward_log l WHERE l.customer_id = c.id), c.created_at) < now() - make_interval(days => $1)`, days)
	if err != nil {
		return 0, err
	}
	type row struct {
		id    int64
		cents int
	}
	var list []row
	for rows.Next() {
		var r row
		if rows.Scan(&r.id, &r.cents) == nil {
			list = append(list, r)
		}
	}
	rows.Close()
	n := 0
	for _, r := range list {
		if _, err := s.GrantReward(ctx, r.id, -r.cents, "expired", nil, nil, ""); err == nil {
			n++
		}
	}
	return n, nil
}
