package store

import (
	"context"
	"errors"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/emailblock"
	"github.com/jackc/pgx/v5"
)

// ---- credit packs ---------------------------------------------------------------

// CreditPack is an amount of credits resellers can buy.
type CreditPack struct {
	ID         int           `json:"id"`
	Name       string        `json:"name"`
	Credits    credit.Amount `json:"credits"`
	PriceCents int           `json:"price_cents"`
	Enabled    bool          `json:"enabled"`
	SortOrder  int           `json:"sort_order"`
	CreatedAt  time.Time     `json:"created_at"`
	OwnerID    *int64        `json:"owner_id"` // the selling reseller account (nil = the operator)
}

const packCols = `id, name, credits, price_cents, enabled, sort_order, created_at, owner_id`

func scanPack(row interface{ Scan(...any) error }) (*CreditPack, error) {
	var p CreditPack
	if err := row.Scan(&p.ID, &p.Name, &p.Credits, &p.PriceCents, &p.Enabled, &p.SortOrder, &p.CreatedAt, &p.OwnerID); err != nil {
		return nil, mapErr(err)
	}
	return &p, nil
}

// ListCreditPacks lists the packs of a seller (owner nil = the operator).
func (s *Store) ListCreditPacks(ctx context.Context, owner *int64, onlyEnabled bool) ([]CreditPack, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+packCols+` FROM credit_packs
		WHERE (NOT $1 OR enabled) AND owner_id IS NOT DISTINCT FROM $2
		ORDER BY sort_order, credits, id`, onlyEnabled, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CreditPack{}
	for rows.Next() {
		p, err := scanPack(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) CreditPackByID(ctx context.Context, id int) (*CreditPack, error) {
	return scanPack(s.pool.QueryRow(ctx, `SELECT `+packCols+` FROM credit_packs WHERE id = $1`, id))
}

type CreditPackInput struct {
	Name       *string
	Credits    *credit.Amount
	PriceCents *int
	Enabled    *bool
}

// SaveCreditPack creates (id == 0) or updates a credit pack of a seller
// (owner nil = the operator); a pack of another seller is not found.
func (s *Store) SaveCreditPack(ctx context.Context, owner *int64, id int, in CreditPackInput) (*CreditPack, error) {
	if id == 0 {
		return scanPack(s.pool.QueryRow(ctx, `INSERT INTO credit_packs (name, credits, price_cents, enabled, sort_order, owner_id)
			VALUES ($1, $2, $3, COALESCE($4, true), (SELECT COALESCE(max(sort_order), 0) + 1 FROM credit_packs), $5)
			RETURNING `+packCols, in.Name, in.Credits, in.PriceCents, in.Enabled, owner))
	}
	return scanPack(s.pool.QueryRow(ctx, `UPDATE credit_packs SET name = COALESCE($2, name), credits = COALESCE($3, credits),
		price_cents = COALESCE($4, price_cents), enabled = COALESCE($5, enabled)
		WHERE id = $1 AND owner_id IS NOT DISTINCT FROM $6 RETURNING `+packCols,
		id, in.Name, in.Credits, in.PriceCents, in.Enabled, owner))
}

func (s *Store) DeleteCreditPack(ctx context.Context, owner *int64, id int) error {
	return s.exec1(ctx, `DELETE FROM credit_packs WHERE id = $1 AND owner_id IS NOT DISTINCT FROM $2`, id, owner)
}

// ---- BTCPay connection ------------------------------------------------------------

// BillingConfig is the payment setup (one row). Secrets stay sealed here.
type BillingConfig struct {
	BTCPayPaused     bool   `json:"-"`
	ServerURL        string `json:"server_url"`
	StoreID          string `json:"store_id"`
	APIKeyEnc        string `json:"-"`
	WebhookID        string `json:"webhook_id"`
	WebhookSecretEnc string `json:"-"`
	Currency         string `json:"currency"`
	CreditsEnabled   bool   `json:"credits_enabled"`
	RenewEnabled     bool   `json:"renew_enabled"`
	ShopEnabled      bool   `json:"shop_enabled"`
	ShopInfo         string `json:"shop_info"`
	SignupEnabled    bool   `json:"signup_enabled"` // customers may create an account
	ManualEnabled    bool   `json:"manual_enabled"` // bank transfer etc., confirmed by the team
	ManualInfo       string `json:"manual_info"`    // payment details shown to the buyer
	ReminderDays     int    `json:"reminder_days"`  // renewal reminder e-mail N days before expiry (0 = off)
	// Restream packages on sale (their discount per period: each package).
	RestreamEnabled bool `json:"restream_enabled"`
	// Shop page texts in other languages.
	ShopTranslations map[string]ShopText `json:"shop_translations"`
	ShopColor        string              `json:"shop_color"` // brand colour of the shop ("" = default)
	// Shop page: headline, subline, trust points (one per line), FAQ.
	ShopHeadline string    `json:"shop_headline"`
	ShopSubline  string    `json:"shop_subline"`
	ShopTrust    string    `json:"shop_trust"`
	ShopFAQ      []ShopFAQ `json:"shop_faq"`
	UpdatedAt    time.Time `json:"updated_at"`
	// Further currencies (operator): units per unit of Currency, and how
	// converted prices are rounded (none | 00 | 49_99 | 90 | 99).
	FX         map[string]float64 `json:"fx"`
	PriceRound string             `json:"price_round"`
	// Live rates: which currencies take theirs from a public source, and
	// what the last daily fetch brought.
	FXLive FXLive `json:"fx_live"`
	// A reseller account's setup: its storefronts may sell lines.
	SellerShop bool `json:"seller_shop,omitempty"`
}

func (s *Store) BillingConfig(ctx context.Context) (*BillingConfig, error) {
	var c BillingConfig
	err := s.pool.QueryRow(ctx, `SELECT server_url, store_id, api_key_enc, webhook_id, webhook_secret_enc, currency,
		credits_enabled, renew_enabled, shop_enabled, shop_info, signup_enabled, manual_enabled, manual_info, reminder_days, updated_at,
		restream_enabled, shop_headline, shop_subline, shop_trust, shop_faq, shop_translations, shop_color, fx, price_round, fx_live, btcpay_paused
		FROM billing_config WHERE id = 1`).Scan(
		&c.ServerURL, &c.StoreID, &c.APIKeyEnc, &c.WebhookID, &c.WebhookSecretEnc, &c.Currency,
		&c.CreditsEnabled, &c.RenewEnabled, &c.ShopEnabled, &c.ShopInfo, &c.SignupEnabled, &c.ManualEnabled, &c.ManualInfo, &c.ReminderDays, &c.UpdatedAt,
		&c.RestreamEnabled, &c.ShopHeadline, &c.ShopSubline, &c.ShopTrust, &c.ShopFAQ, &c.ShopTranslations, &c.ShopColor, &c.FX, &c.PriceRound, &c.FXLive, &c.BTCPayPaused)
	if err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

// FXLive is the live-rate setup of the shop's currencies and the state of
// the daily fetch.
type FXLive struct {
	// MaxMovePct: a rate that moved more than this in a day is held until
	// the operator confirms it (0 = the default, DefaultFXMaxMove).
	MaxMovePct float64              `json:"max_move_pct"`
	Currencies map[string]FXLiveCur `json:"currencies"`
	CheckedAt  *time.Time           `json:"checked_at,omitempty"` // the last fetch
	Error      string               `json:"error,omitempty"`      // what failed in it ("" = fine)
}

// DefaultFXMaxMove is the daily move (percent) a live rate may make without
// the operator's confirmation.
const DefaultFXMaxMove = 5.0

// MaxMove is the hold limit in use.
func (l FXLive) MaxMove() float64 {
	if l.MaxMovePct <= 0 {
		return DefaultFXMaxMove
	}
	return l.MaxMovePct
}

// AnyLive reports whether a currency takes live rates.
func (l FXLive) AnyLive() bool {
	for _, c := range l.Currencies {
		if c.Live {
			return true
		}
	}
	return false
}

// FXLiveCur is one currency: live or manual, its markup, and the market
// rate last taken (its day and source). Held is a newer rate that moved too
// far and waits for the operator.
type FXLiveCur struct {
	Live      bool    `json:"live"`
	MarkupPct float64 `json:"markup_pct"`
	Rate      float64 `json:"rate,omitempty"`
	Date      string  `json:"date,omitempty"`
	Source    string  `json:"source,omitempty"`
	Held      *FXHeld `json:"held,omitempty"`
	Failed    bool    `json:"failed,omitempty"` // the last fetch had no rate for it
}

// FXHeld is a fetched rate that waits for the operator's confirmation.
type FXHeld struct {
	Rate    float64 `json:"rate"`
	Date    string  `json:"date"`
	Source  string  `json:"source"`
	MovePct float64 `json:"move_pct"`
}

// SaveFXLive stores the live-rate state together with the rates in use.
func (s *Store) SaveFXLive(ctx context.Context, live FXLive, fx map[string]float64) error {
	if fx == nil {
		fx = map[string]float64{}
	}
	if live.Currencies == nil {
		live.Currencies = map[string]FXLiveCur{}
	}
	_, err := s.pool.Exec(ctx, `UPDATE billing_config SET fx_live = $1, fx = $2, updated_at = now() WHERE id = 1`, live, fx)
	return err
}

// SaveCurrencies stores the operator's exchange table and price rounding.
func (s *Store) SaveCurrencies(ctx context.Context, fx map[string]float64, round string) error {
	if fx == nil {
		fx = map[string]float64{}
	}
	_, err := s.pool.Exec(ctx, `UPDATE billing_config SET fx = $1, price_round = $2, updated_at = now() WHERE id = 1`, fx, round)
	return err
}

func (s *Store) SaveBillingConfig(ctx context.Context, c *BillingConfig) error {
	_, err := s.pool.Exec(ctx, `UPDATE billing_config SET server_url = $1, store_id = $2, api_key_enc = $3, webhook_id = $4,
		webhook_secret_enc = $5, currency = $6, credits_enabled = $7, renew_enabled = $8, shop_enabled = $9, shop_info = $10,
		signup_enabled = $11, manual_enabled = $12, manual_info = $13, reminder_days = $14,
		restream_enabled = $15,
		shop_headline = $16, shop_subline = $17, shop_trust = $18, shop_faq = COALESCE($19, shop_faq),
		shop_translations = COALESCE($20, shop_translations), shop_color = $21, updated_at = now() WHERE id = 1`,
		c.ServerURL, c.StoreID, c.APIKeyEnc, c.WebhookID, c.WebhookSecretEnc, c.Currency,
		c.CreditsEnabled, c.RenewEnabled, c.ShopEnabled, c.ShopInfo, c.SignupEnabled, c.ManualEnabled, c.ManualInfo, c.ReminderDays,
		c.RestreamEnabled, c.ShopHeadline, c.ShopSubline, c.ShopTrust, c.ShopFAQ, c.ShopTranslations, c.ShopColor)
	return err
}

// SellerBillingConfig is the payment setup of a reseller account that sells
// credits to the accounts below it (an empty setup when there is none yet).
// Only the fields a seller uses are set.
func (s *Store) SellerBillingConfig(ctx context.Context, accountID int64) (*BillingConfig, error) {
	c := BillingConfig{Currency: "EUR"}
	err := s.pool.QueryRow(ctx, `SELECT server_url, store_id, api_key_enc, webhook_id, webhook_secret_enc, currency,
		credits_enabled, manual_enabled, manual_info, updated_at, shop_enabled,
        (SELECT btcpay_paused FROM billing_config WHERE id=1) FROM seller_billing WHERE account_id = $1`, accountID).Scan(
		&c.ServerURL, &c.StoreID, &c.APIKeyEnc, &c.WebhookID, &c.WebhookSecretEnc, &c.Currency,
		&c.CreditsEnabled, &c.ManualEnabled, &c.ManualInfo, &c.UpdatedAt, &c.SellerShop, &c.BTCPayPaused)
	if errors.Is(mapErr(err), ErrNotFound) {
		return &c, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) SaveSellerBillingConfig(ctx context.Context, accountID int64, c *BillingConfig) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO seller_billing (account_id, server_url, store_id, api_key_enc, webhook_id,
		webhook_secret_enc, currency, credits_enabled, manual_enabled, manual_info, shop_enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (account_id) DO UPDATE SET server_url = $2, store_id = $3, api_key_enc = $4, webhook_id = $5,
		webhook_secret_enc = $6, currency = $7, credits_enabled = $8, manual_enabled = $9, manual_info = $10, shop_enabled = $11, updated_at = now()`,
		accountID, c.ServerURL, c.StoreID, c.APIKeyEnc, c.WebhookID, c.WebhookSecretEnc, c.Currency,
		c.CreditsEnabled, c.ManualEnabled, c.ManualInfo, c.SellerShop)
	return err
}

// ---- orders -------------------------------------------------------------------------

// Order is a payment: credits for a reseller, a renewal or a new line.
type Order struct {
	Pay11Connection string        `json:"-"`
	ID              int64         `json:"id"`
	Ref             string        `json:"ref"`
	Kind            string        `json:"kind"`   // credits | renew | line
	Status          string        `json:"status"` // pending | paid | expired | invalid | failed
	AccountID       *int64        `json:"account_id"`
	CustomerID      *int64        `json:"customer_id"`
	UserID          *int64        `json:"user_id"`
	PackageID       *int          `json:"package_id"`
	PackID          *int          `json:"pack_id"`
	Description     string        `json:"description"`
	Credits         credit.Amount `json:"credits"`
	Days            int           `json:"days"`
	Months          int           `json:"months"` // restream: paid months (the line runs that many calendar months)
	// Restream orders: the restream package (instead of PackageID).
	RestreamPackageID *int `json:"restream_package_id"`
	// Checkout options: extra connections (line packages); a VOD restream line
	// bought with a live one (its package, and the line once delivered).
	ExtraConnections int        `json:"extra_connections"`
	AddonPackageID   *int       `json:"addon_package_id"`
	AddonUserID      *int64     `json:"addon_user_id"`
	AmountCents      int        `json:"amount_cents"`
	Currency         string     `json:"currency"`
	Email            string     `json:"email"`
	LineKind         string     `json:"line_kind"`
	MAC              string     `json:"mac"`
	IP               string     `json:"ip"`
	InvoiceID        string     `json:"invoice_id"`
	InvoiceStatus    string     `json:"invoice_status"` // last BTCPay status
	CheckoutURL      string     `json:"checkout_url"`
	Error            string     `json:"error"`
	CreatedAt        time.Time  `json:"created_at"`
	PaidAt           *time.Time `json:"paid_at"`
	CouponID         *int       `json:"coupon_id"`
	DiscountCents    int        `json:"discount_cents"`
	Method           string     `json:"method"` // btcpay | manual | free
	CouponCode       string     `json:"coupon_code"`
	SellerID         *int64     `json:"seller_id"` // the selling reseller account (nil = the operator)
	BySeller         bool       `json:"by_seller"` // sold by a reseller account (also after it was deleted)
	SellerName       string     `json:"seller_name"`
	PaidCents        *int       `json:"paid_cents"`   // money received (set when paid; BTCPay: over- or partial payment)
	RewardCents      int        `json:"reward_cents"` // paid from the reward balance
	// The storefront the order was made in (nil = before storefronts, or
	// credits) and the A/B variants the buyer saw there ({"<test>": "a"}).
	StorefrontID   *int64            `json:"storefront_id"`
	StorefrontName string            `json:"storefront_name"`
	AB             map[string]string `json:"ab,omitempty"`
	// CouponOverLimit: set by FulfilOrder when the coupon was already used up
	// (parallel orders); the paid order is delivered, the use not counted.
	CouponOverLimit bool `json:"-"`
	// For lists:
	AccountName   string `json:"account_name"`
	Username      string `json:"username"`
	CustomerEmail string `json:"customer_email"`
}

const orderCols = `o.id, o.ref, o.kind, o.status, o.account_id, o.customer_id, o.user_id, o.package_id, o.pack_id, o.description,
	o.credits, o.days, o.amount_cents, o.currency, o.email, o.line_kind, o.mac, o.ip, o.invoice_id, o.invoice_status, o.checkout_url,
	o.error, o.created_at, o.paid_at, COALESCE(a.username, ''), COALESCE(u.username, ''), COALESCE(c.email, ''),
	o.coupon_id, o.discount_cents, o.method, COALESCE(cp.code, ''), o.paid_cents, o.seller_id, o.by_seller, COALESCE(sl.username, ''), o.months, o.restream_package_id, o.extra_connections, o.addon_package_id, o.addon_user_id, o.reward_cents,
	o.storefront_id, COALESCE(sf.name, ''), o.ab,COALESCE(o.pay11_connection,'')`

const orderFrom = ` FROM orders o LEFT JOIN admins a ON a.id = o.account_id LEFT JOIN users u ON u.id = o.user_id
	LEFT JOIN customers c ON c.id = o.customer_id LEFT JOIN coupons cp ON cp.id = o.coupon_id LEFT JOIN admins sl ON sl.id = o.seller_id
	LEFT JOIN storefronts sf ON sf.id = o.storefront_id`

func scanOrder(row interface{ Scan(...any) error }) (*Order, error) {
	var o Order
	if err := row.Scan(&o.ID, &o.Ref, &o.Kind, &o.Status, &o.AccountID, &o.CustomerID, &o.UserID, &o.PackageID, &o.PackID, &o.Description,
		&o.Credits, &o.Days, &o.AmountCents, &o.Currency, &o.Email, &o.LineKind, &o.MAC, &o.IP, &o.InvoiceID, &o.InvoiceStatus, &o.CheckoutURL,
		&o.Error, &o.CreatedAt, &o.PaidAt, &o.AccountName, &o.Username, &o.CustomerEmail,
		&o.CouponID, &o.DiscountCents, &o.Method, &o.CouponCode, &o.PaidCents, &o.SellerID, &o.BySeller, &o.SellerName, &o.Months, &o.RestreamPackageID, &o.ExtraConnections, &o.AddonPackageID, &o.AddonUserID, &o.RewardCents,
		&o.StorefrontID, &o.StorefrontName, &o.AB, &o.Pay11Connection); err != nil {
		return nil, mapErr(err)
	}
	return &o, nil
}

var ErrBTCPayPaused = errors.New("BTCPay checkout paused")

// CreateOrder stores a new pending order (the invoice is attached afterwards).
func (s *Store) CreateOrder(ctx context.Context, o *Order) (*Order, error) {
	var id int64
	if o.Method == "" {
		o.Method = "btcpay"
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if o.Method == "btcpay" {
		// Serialize against a host pause before reserving coupons or rewards.
		// A pause waits for admitted orders to commit, including orders that
		// have not received an upstream invoice ID yet.
		var paused bool
		if err := tx.QueryRow(ctx, `SELECT btcpay_paused FROM billing_config WHERE id=1 FOR SHARE`).Scan(&paused); err != nil {
			return nil, err
		}
		if paused {
			return nil, ErrBTCPayPaused
		}
	}
	if o.Method == "11pay" {
		var id string
		if err = tx.QueryRow(ctx, `SELECT id FROM pay11_connections WHERE id=$1 AND seller_id IS NOT DISTINCT FROM $2 AND selected AND enabled FOR SHARE`, o.Pay11Connection, o.SellerID).Scan(&id); err != nil {
			return nil, mapErr(err)
		}
	}
	if o.CouponID != nil {
		if err = reserveCoupon(ctx, tx, o); err != nil {
			return nil, err
		}
	}
	err = tx.QueryRow(ctx, `INSERT INTO orders (ref, kind, account_id, user_id, package_id, pack_id, description,
		credits, days, amount_cents, currency, email, line_kind, mac, ip, customer_id, coupon_id, discount_cents, method, seller_id, by_seller, months, restream_package_id, extra_connections, addon_package_id, reward_cents, storefront_id, ab,pay11_connection)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $20::bigint IS NOT NULL, $21, $22, $23, $24, $25, $26, COALESCE($27::jsonb, '{}'),NULLIF($28,'')) RETURNING id`,
		o.Ref, o.Kind, o.AccountID, o.UserID, o.PackageID, o.PackID, o.Description, o.Credits, o.Days,
		o.AmountCents, o.Currency, o.Email, o.LineKind, o.MAC, o.IP, o.CustomerID, o.CouponID, o.DiscountCents, o.Method, o.SellerID, o.Months, o.RestreamPackageID, o.ExtraConnections, o.AddonPackageID, o.RewardCents, o.StorefrontID, o.AB, o.Pay11Connection).Scan(&id)
	if err != nil {
		return nil, mapErr(err)
	}
	if o.RewardCents > 0 {
		if o.CustomerID == nil {
			return nil, ErrRewardBalance
		}
		if _, err := rewardTx(ctx, tx, *o.CustomerID, -o.RewardCents, "spent", &id, nil, o.Ref[:min(8, len(o.Ref))]); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.OrderByID(ctx, id)
}

func (s *Store) OrderByID(ctx context.Context, id int64) (*Order, error) {
	return scanOrder(s.pool.QueryRow(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = $1`, id))
}

func (s *Store) OrderByRef(ctx context.Context, ref string) (*Order, error) {
	return scanOrder(s.pool.QueryRow(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.ref = $1`, ref))
}

// OrderByInvoice finds the order of an invoice in a seller's store (seller
// nil = the operator's store).
func (s *Store) OrderByInvoice(ctx context.Context, seller *int64, invoiceID string) (*Order, error) {
	if invoiceID == "" {
		return nil, ErrNotFound
	}
	return scanOrder(s.pool.QueryRow(ctx, `SELECT `+orderCols+orderFrom+`
		WHERE o.method='btcpay' AND o.invoice_id = $1 AND o.seller_id IS NOT DISTINCT FROM $2 AND o.by_seller = ($2::bigint IS NOT NULL)`, invoiceID, seller))
}

// SetInvoiceStatus remembers the last status BTCPay reported.
func (s *Store) SetInvoiceStatus(ctx context.Context, id int64, status string) error {
	_, err := s.pool.Exec(ctx, `UPDATE orders SET invoice_status = $2, updated_at = now() WHERE id = $1 AND invoice_status <> $2`, id, status)
	return err
}

func (s *Store) SetOrderInvoice(ctx context.Context, id int64, invoiceID, checkoutURL string) error {
	return s.exec1(ctx, `UPDATE orders SET invoice_id = $2, checkout_url = $3, updated_at = now() WHERE id = $1 AND status = 'pending'`, id, invoiceID, checkoutURL)
}

// SetOrderStatus moves an unpaid order to expired / invalid / failed. A paid
// order never changes.
func (s *Store) SetOrderStatus(ctx context.Context, id int64, status, errText string) error {
	_, err := s.pool.Exec(ctx, `UPDATE orders SET status = $2, error = $3, updated_at = now()
		WHERE id = $1 AND status <> 'paid'`, id, status, errText)
	return err
}

// OrderFilter selects orders for lists (zero values = no filter).
type OrderFilter struct {
	// Seller: whose sales (nil = the operator's own orders, including the
	// purchases and lines of its resellers). AllSellers lists every order.
	SellerID   *int64
	AllSellers bool
	AccountIDs []int64 // reseller scope
	AccountID  *int64
	UserID     *int64
	CustomerID *int64
	Status     string
	Limit      int
}

func (s *Store) ListOrders(ctx context.Context, f OrderFilter) ([]Order, error) {
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 200
	}
	rows, err := s.pool.Query(ctx, `SELECT `+orderCols+orderFrom+`
		WHERE ($1::bigint[] IS NULL OR o.account_id = ANY($1) OR u.owner_id = ANY($1))
		  AND ($2::bigint IS NULL OR o.account_id = $2)
		  AND ($3::bigint IS NULL OR o.user_id = $3)
		  AND ($4 = '' OR o.status = $4)
		  AND ($6::bigint IS NULL OR o.customer_id = $6)
		  AND ($8 OR (o.seller_id IS NOT DISTINCT FROM $7 AND o.by_seller = ($7::bigint IS NOT NULL)))
		ORDER BY o.id DESC LIMIT $5`, f.AccountIDs, f.AccountID, f.UserID, f.Status, f.Limit, f.CustomerID, f.SellerID, f.AllSellers)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

// OpenStorefrontOrders counts the customers' unpaid orders of a storefront
// (withOlder: also those of before storefronts, which have none).
func (s *Store) OpenStorefrontOrders(ctx context.Context, id int64, withOlder bool) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM orders
		WHERE status = 'pending' AND kind <> 'credits' AND (storefront_id = $1 OR ($2 AND storefront_id IS NULL))`, id, withOlder).Scan(&n)
	return n, err
}

// PendingOrders are unpaid orders with an invoice created after since.
func (s *Store) PendingOrders(ctx context.Context, since time.Time) ([]Order, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+orderCols+orderFrom+`
		WHERE o.status IN ('pending', 'expired') AND o.invoice_id <> '' AND o.created_at > $1 ORDER BY o.id`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

// SetOrderPaidCents notes the money received for an order that was not
// delivered (an invoice that expired partly paid).
func (s *Store) SetOrderPaidCents(ctx context.Context, id int64, paid int) error {
	_, err := s.pool.Exec(ctx, `UPDATE orders SET paid_cents = $2, updated_at = now() WHERE id = $1 AND status <> 'paid'`, id, paid)
	return err
}

// MonthsAsDays is the number of days that adds n calendar months to an
// expiry (from now when it is in the past or unset).
func MonthsAsDays(exp *time.Time, n int) int {
	base := time.Now()
	if exp != nil && exp.After(base) {
		base = *exp
	}
	return int(base.AddDate(0, n, 0).Sub(base).Hours()/24 + 0.5)
}

// ErrAlreadyPaid: the order was fulfilled before (webhook and check raced).
var ErrAlreadyPaid = errors.New("order already paid")

// FulfilOrder marks a paid order and delivers it in one transaction, so it
// happens exactly once: credits are booked, the line is extended or – for
// kind "line" – nu is created. It returns the order and the line (if any).
//
// paidCents is the money received when it differs from the order amount
// (nil = as ordered). It is only noted: the order is delivered as ordered
// (an overpayment may be just a change of the coin price – the team decides).
func (s *Store) FulfilOrder(ctx context.Context, id int64, nu *NewUser, paidCents *int, addon *NewUser) (*Order, *User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(ctx)
	o, err := scanOrder(tx.QueryRow(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = $1 FOR UPDATE OF o`, id))
	if err != nil {
		return nil, nil, err
	}
	if o.Status == "paid" {
		return o, nil, ErrAlreadyPaid
	}
	over := false
	if o.CouponID != nil {
		if over, err = useCouponTx(ctx, tx, *o.CouponID, o); err != nil {
			return nil, nil, err
		}
	}
	// Late settlement after expiry needs a fresh debit under this order lock.
	if o.RewardCents > 0 {
		if o.CustomerID == nil {
			return nil, nil, ErrRewardBalance
		}
		spent, err := rewardSpent(ctx, tx, id, *o.CustomerID)
		if err != nil {
			return nil, nil, err
		}
		if spent < o.RewardCents {
			if _, err = rewardTx(ctx, tx, *o.CustomerID, spent-o.RewardCents, "spent", &id, nil, "late settlement"); err != nil {
				return nil, nil, err
			}
		}
	}
	var u *User
	switch o.Kind {
	case "credits":
		if o.AccountID == nil {
			return nil, nil, ErrNotFound
		}
		value := int64(o.AmountCents)
		if paidCents != nil {
			value = int64(*paidCents)
		}
		if o.BySeller && o.SellerID == nil {
			return nil, nil, ErrNotFound // the selling account was deleted
		}
		if o.Credits > 0 {
			oid := o.ID
			// From the operator the credits are new; from a reseller account they
			// move from its balance to the buyer (it must have them).
			b := Booking{Account: *o.AccountID, Delta: o.Credits, Reason: "purchase", Note: "order " + o.Ref[:8],
				System: SysIssue, OrderID: &oid, ValueCents: &value, Currency: o.Currency}
			if o.SellerID != nil {
				b.Counter, b.CounterReason = o.SellerID, "sale"
			}
			if _, err := book(ctx, tx, b); err != nil {
				return nil, nil, err
			}
		}
	case "renew":
		if o.UserID == nil {
			return nil, nil, ErrNotFound
		}
		var pkg *Package
		if o.PackageID != nil {
			if pkg, err = scanPackage(tx.QueryRow(ctx, packageSelect+` WHERE p.id = $1`, *o.PackageID)); err != nil && !errors.Is(err, ErrNotFound) {
				return nil, nil, err
			}
		}
		// Extra connections chosen with the renewal (line packages).
		if pkg != nil {
			if _, err := tx.Exec(ctx, `UPDATE users SET extra_connections = $2 WHERE id = $1`, *o.UserID, o.ExtraConnections); err != nil {
				return nil, nil, err
			}
		}
		days := o.Days
		if o.Months > 0 {
			// Calendar months from the current expiry (or now).
			var exp *time.Time
			if err := tx.QueryRow(ctx, `SELECT exp_date FROM users WHERE id = $1 FOR UPDATE`, *o.UserID).Scan(&exp); err != nil {
				return nil, nil, mapErr(err)
			}
			days = MonthsAsDays(exp, o.Months)
		}
		// A reseller's line renewed in its storefront costs the reseller the
		// package's credits (it must have them, like in the panel).
		var charge *LineCharge
		if o.BySeller {
			if o.SellerID == nil {
				return nil, nil, ErrNotFound // the selling account was deleted
			}
			if o.Credits > 0 {
				charge = &LineCharge{AccountID: *o.SellerID, Credits: o.Credits, Reason: "line_extend"}
			}
		}
		if u, err = extendUserTx(ctx, tx, *o.UserID, days, pkg, charge); err != nil {
			return nil, nil, err
		}
		// A restream line takes the (perhaps other) restream package it was renewed with.
		if o.RestreamPackageID != nil {
			rp, err := scanRestreamPackage(tx.QueryRow(ctx, restreamPackageSelect+` WHERE p.id = $1`, *o.RestreamPackageID))
			if err == nil {
				if err := applyRestreamPackageTx(ctx, tx, *o.UserID, rp); err != nil {
					return nil, nil, err
				}
				if u, err = scanUser(tx.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, *o.UserID)); err != nil {
					return nil, nil, err
				}
			} else if !errors.Is(err, ErrNotFound) {
				return nil, nil, err
			}
		}
	case "line":
		if nu == nil {
			return nil, nil, errors.New("no line for the order")
		}
		// Sold in a reseller's storefront: the line is the reseller's and
		// costs it the package's credits.
		var charge *LineCharge
		if o.BySeller {
			if o.SellerID == nil {
				return nil, nil, ErrNotFound // the selling account was deleted
			}
			nu.OwnerID = o.SellerID
			if o.Credits > 0 {
				charge = &LineCharge{AccountID: *o.SellerID, Credits: o.Credits, Reason: "line_create"}
			}
		}
		if u, err = createUserTx(ctx, tx, *nu, charge); err != nil {
			return nil, nil, err
		}
		// The VOD restream line bought with a live one.
		if addon != nil {
			a, err := createUserTx(ctx, tx, *addon, nil)
			if err != nil {
				return nil, nil, err
			}
			if _, err := tx.Exec(ctx, `UPDATE orders SET addon_user_id = $2 WHERE id = $1`, id, a.ID); err != nil {
				return nil, nil, err
			}
		}
	}
	var uid *int64
	if u != nil {
		uid = &u.ID
	}
	paid := o.AmountCents
	if paidCents != nil {
		paid = *paidCents
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET status = 'paid', paid_at = now(), error = '', updated_at = now(),
		user_id = COALESCE($2, user_id), paid_cents = $3 WHERE id = $1`, id, uid, paid); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, nil, err
	}
	if u != nil {
		s.lists.invalidate()
	}
	o, err = s.OrderByID(ctx, id)
	if o != nil {
		o.CouponOverLimit = over
	}
	return o, u, err
}

// useCouponTx counts a paid order's coupon use. The limits were checked when
// the order was made; parallel orders can pass that check together, so they
// are checked again under the coupon's row lock. Over the limit the use is
// not counted (over = true): the buyer has paid, the order is delivered.
func useCouponTx(ctx context.Context, tx pgx.Tx, couponID int, o *Order) (over bool, err error) {
	var maxUses, used int
	var once bool
	err = tx.QueryRow(ctx, `SELECT max_uses, used, once_per_buyer FROM coupons WHERE id = $1 FOR UPDATE`, couponID).Scan(&maxUses, &used, &once)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // deleted meanwhile
	}
	if err != nil {
		return false, err
	}
	if maxUses > 0 && used >= maxUses {
		return true, nil
	}
	if once {
		var twice bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM orders WHERE coupon_id = $1 AND status = 'paid' AND id <> $5
			AND (($2::bigint IS NOT NULL AND account_id = $2) OR ($3::bigint IS NOT NULL AND customer_id = $3)
			  OR ($4::bigint IS NOT NULL AND user_id = $4)))`, couponID, o.AccountID, o.CustomerID, o.UserID, o.ID).Scan(&twice); err != nil {
			return false, err
		}
		if twice {
			return true, nil
		}
	}
	_, err = tx.Exec(ctx, `UPDATE coupons SET used = used + 1 WHERE id = $1`, couponID)
	return false, err
}

// WaitingOrders are the orders a seller still waits on (the menu's count beside Orders): manual payments to
// confirm and payments in progress (BTCPay invoices not settled yet). seller nil: the operator's own sales
// (the team); else that reseller's own sales (by_seller: sold by a reseller account, as the order lists read it).
func (s *Store) WaitingOrders(ctx context.Context, seller *int64) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM orders WHERE status = 'pending'
		AND seller_id IS NOT DISTINCT FROM $1 AND by_seller = ($1::bigint IS NOT NULL)`, seller).Scan(&n)
	return n, err
}

// ClaimTrial marks a customer's free trial as used; false when it was used before.
func (s *Store) ClaimTrial(ctx context.Context, customerID int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE customers SET trial_at = now() WHERE id = $1 AND trial_at IS NULL`, customerID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// TrialByEmail: another customer with the same address (normalised, see
// emailblock.NormEmail) had a free trial already.
func (s *Store) TrialByEmail(ctx context.Context, customerID int64, norm string) (bool, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM customers c WHERE c.id <> $1 AND c.trial_at IS NOT NULL AND `+emailblock.NormEmailSQL("c.email")+` = $2`,
		customerID, norm).Scan(&n)
	return n > 0, err
}

// ReleaseTrial undoes ClaimTrial (the line could not be created).
func (s *Store) ReleaseTrial(ctx context.Context, customerID int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE customers SET trial_at = NULL WHERE id = $1`, customerID)
	return err
}

var ErrCouponUnavailable = errors.New("coupon unavailable")

// The locked coupon serializes reservations before a payment can start.
// Pending orders reserve their slot until settlement or cancellation.
func reserveCoupon(ctx context.Context, tx pgx.Tx, o *Order) error {
	c, err := scanCoupon(tx.QueryRow(ctx, `SELECT `+couponCols+` FROM coupons WHERE id=$1 FOR UPDATE`, *o.CouponID))
	if errors.Is(err, ErrNotFound) {
		return ErrCouponUnavailable
	}
	if err != nil {
		return err
	}
	if !c.Enabled || (c.ValidUntil != nil && time.Now().After(*c.ValidUntil)) {
		return ErrCouponUnavailable
	}
	var pending int
	var same bool
	err = tx.QueryRow(ctx, `SELECT count(*) FILTER(WHERE status='pending'), COALESCE(bool_or(
 (account_id=$2 OR customer_id=$3 OR user_id=$4)),false) FROM orders
 WHERE coupon_id=$1 AND status IN ('paid','pending')`, c.ID, o.AccountID, o.CustomerID, o.UserID).Scan(&pending, &same)
	if err != nil {
		return err
	}
	if (c.MaxUses > 0 && c.Used+pending >= c.MaxUses) || (c.OncePerBuyer && same) {
		return ErrCouponUnavailable
	}
	return nil
}
