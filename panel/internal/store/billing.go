package store

import (
	"context"
	"errors"
	"strconv"
	"strings"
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

// ---- payment setup ------------------------------------------------------------

// BillingConfig is the payment setup (one row).
type BillingConfig struct {
	Currency       string `json:"currency"`
	CreditsEnabled bool   `json:"credits_enabled"`
	RenewEnabled   bool   `json:"renew_enabled"`
	ShopEnabled    bool   `json:"shop_enabled"`
	ShopInfo       string `json:"shop_info"`
	SignupEnabled  bool   `json:"signup_enabled"` // customers may create an account
	ManualEnabled  bool   `json:"manual_enabled"` // bank transfer etc., confirmed by the team
	ManualInfo     string `json:"manual_info"`    // payment details shown to the buyer
	ReminderDays   int    `json:"reminder_days"`  // renewal reminder e-mail N days before expiry (0 = off)
	// ReminderAgain: again so many days before, each less than ReminderDays.
	ReminderAgain []int `json:"reminder_again"`
	// ReminderTrialHours: test lines get that e-mail when they run at least
	// this long (0 = all of them, -1 = none).
	ReminderTrialHours int `json:"reminder_trial_hours"`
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
	// Live rates: which currencies take theirs from Frankfurter, and what
	// the last fetch brought.
	FXLive FXLive `json:"fx_live"`
	// A reseller account's setup: its storefronts may sell lines.
	SellerShop bool `json:"seller_shop,omitempty"`
}

func (s *Store) BillingConfig(ctx context.Context) (*BillingConfig, error) {
	var c BillingConfig
	err := s.pool.QueryRow(ctx, `SELECT currency,
		credits_enabled, renew_enabled, shop_enabled, shop_info, signup_enabled, manual_enabled, manual_info, reminder_days, updated_at,
		restream_enabled, shop_headline, shop_subline, shop_trust, shop_faq, shop_translations, shop_color, fx, price_round, fx_live, reminder_trial_hours, reminder_again
		FROM billing_config WHERE id = 1`).Scan(
		&c.Currency,
		&c.CreditsEnabled, &c.RenewEnabled, &c.ShopEnabled, &c.ShopInfo, &c.SignupEnabled, &c.ManualEnabled, &c.ManualInfo, &c.ReminderDays, &c.UpdatedAt,
		&c.RestreamEnabled, &c.ShopHeadline, &c.ShopSubline, &c.ShopTrust, &c.ShopFAQ, &c.ShopTranslations, &c.ShopColor, &c.FX, &c.PriceRound, &c.FXLive, &c.ReminderTrialHours, &c.ReminderAgain)
	if err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

// FXLive is the live-rate setup of the shop's currencies and the state of
// the last fetch.
type FXLive struct {
	// EveryHours: how often the rates are read, 12 or 24 (0 = 24).
	EveryHours int `json:"every_hours,omitempty"`
	// MaxMovePct: a rate that moved more than this since the last fetch is held until
	// the operator confirms it (0 = the default, DefaultFXMaxMove).
	MaxMovePct float64              `json:"max_move_pct"`
	Currencies map[string]FXLiveCur `json:"currencies"`
	CheckedAt  *time.Time           `json:"checked_at,omitempty"` // the last fetch
	Error      string               `json:"error,omitempty"`      // what failed in it ("" = fine)
}

// DefaultFXMaxMove is the daily move (percent) a live rate may make without
// the operator's confirmation.
const DefaultFXMaxMove = 5.0

// FXHours are the choices for how often rates are read.
var FXHours = []int{12, 24}

// Every is the time between two fetches.
func (l FXLive) Every() time.Duration {
	if l.EveryHours <= 0 {
		return 24 * time.Hour
	}
	return time.Duration(l.EveryHours) * time.Hour
}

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

// ErrCurrencyChanged: the main currency is another one than the exchange
// table to be saved was counted from.
var ErrCurrencyChanged = errors.New("the main currency has changed")

const mainCurrency = `COALESCE(NULLIF(currency, ''), 'EUR')`

// SaveFXLive stores the live-rate state together with the rates in use,
// both counted from base.
func (s *Store) SaveFXLive(ctx context.Context, base string, live FXLive, fx map[string]float64) error {
	return s.saveRates(ctx, base, live, fx, nil)
}

// SaveCurrencies stores the operator's exchange table, counted from base,
// and price rounding.
func (s *Store) SaveCurrencies(ctx context.Context, base string, live FXLive, fx map[string]float64, round string) error {
	return s.saveRates(ctx, base, live, fx, &round)
}

func (s *Store) saveRates(ctx context.Context, base string, live FXLive, fx map[string]float64, round *string) error {
	if fx == nil {
		fx = map[string]float64{}
	}
	if live.Currencies == nil {
		live.Currencies = map[string]FXLiveCur{}
	}
	tag, err := s.pool.Exec(ctx, `UPDATE billing_config SET fx_live = $1, fx = $2, price_round = COALESCE($3, price_round), updated_at = now()
		WHERE id = 1 AND `+mainCurrency+` = $4`, live, fx, round, base)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrCurrencyChanged
	}
	return err
}

// SaveMainCurrency makes to the currency the operator's prices are in
// (from: the one until now), with the exchange table and live setup counted
// from it. Amounts keep their numbers, everywhere: the operator's
// storefronts that sold in the main currency sell in the new one, with
// their own prices, and so do the minimums for resellers. A package with an
// exact price in the new currency takes that one.
func (s *Store) SaveMainCurrency(ctx context.Context, from, to string, live FXLive, fx map[string]float64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	var old map[string]float64
	err = tx.QueryRow(ctx, `SELECT fx FROM billing_config WHERE id = 1 AND `+mainCurrency+` = $1 FOR UPDATE`, from).Scan(&old)
	if errors.Is(mapErr(err), ErrNotFound) {
		return ErrCurrencyChanged
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE billing_config SET currency = $1, fx_live = $2, fx = $3, updated_at = now() WHERE id = 1`, to, live, fx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE packages SET min_prices = min_prices || jsonb_build_object($2::text, min_prices->$1::text)
		WHERE min_prices ? $1::text AND NOT min_prices ? $2::text`, from, to); err != nil {
		return err
	}
	for _, table := range []string{"packages", "restream_packages"} {
		if _, err := tx.Exec(ctx, `UPDATE `+table+` SET price_cents = (prices->>$1::text)::int, prices = prices - $1::text
			WHERE COALESCE((prices->>$1::text)::int, 0) > 0`, to); err != nil {
			return err
		}
	}
	// the storefronts that sold in the main currency: set to it, or to one without a rate (Currencies.Of)
	rows, err := tx.Query(ctx, `SELECT id, currency, periods FROM storefronts WHERE owner_id IS NULL FOR UPDATE`)
	if err != nil {
		return err
	}
	type front struct {
		id      int64
		cur     string
		periods SFOfferPeriods
	}
	var fronts []front
	for rows.Next() {
		var f front
		if err := rows.Scan(&f.id, &f.cur, &f.periods); err != nil {
			rows.Close()
			return err
		}
		if f.cur == "" || f.cur == from || old[f.cur] <= 0 {
			fronts = append(fronts, f)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, f := range fronts {
		for _, packages := range []SFPeriods{f.periods.Line, f.periods.Restream} {
			for _, months := range packages {
				for _, prices := range months {
					if v, ok := prices[from]; ok && prices[to] == 0 {
						prices[to] = v
					}
				}
			}
		}
		for _, prices := range f.periods.LineAddons {
			if v, ok := prices[from]; ok && prices[to] == 0 {
				prices[to] = v
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE storefronts SET currency = $2, periods = $3, updated_at = now() WHERE id = $1`, f.id, to, f.periods); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// SaveBillingConfig saves the operator's setup without its currencies (SaveCurrencies,
// SaveFXLive, SaveMainCurrency).
func (s *Store) SaveBillingConfig(ctx context.Context, c *BillingConfig) error {
	_, err := s.pool.Exec(ctx, `UPDATE billing_config SET credits_enabled = $1, renew_enabled = $2, shop_enabled = $3, shop_info = $4,
		signup_enabled = $5, manual_enabled = $6, manual_info = $7, reminder_days = $8, restream_enabled = $9,
		shop_headline = $10, shop_subline = $11, shop_trust = $12, shop_faq = COALESCE($13, shop_faq),
		shop_translations = COALESCE($14, shop_translations), shop_color = $15, reminder_trial_hours = $16, reminder_again = COALESCE($17, reminder_again), updated_at = now() WHERE id = 1`,
		c.CreditsEnabled, c.RenewEnabled, c.ShopEnabled, c.ShopInfo, c.SignupEnabled, c.ManualEnabled, c.ManualInfo, c.ReminderDays,
		c.RestreamEnabled, c.ShopHeadline, c.ShopSubline, c.ShopTrust, c.ShopFAQ, c.ShopTranslations, c.ShopColor, c.ReminderTrialHours, c.ReminderAgain)
	return err
}

// SellerBillingConfig is the payment setup of a reseller account that sells
// credits to the accounts below it (an empty setup when there is none yet).
// Only the fields a seller uses are set.
func (s *Store) SellerBillingConfig(ctx context.Context, accountID int64) (*BillingConfig, error) {
	c := BillingConfig{Currency: "EUR"}
	err := s.pool.QueryRow(ctx, `SELECT currency,
		credits_enabled, manual_enabled, manual_info, updated_at, shop_enabled FROM seller_billing WHERE account_id = $1`, accountID).Scan(
		&c.Currency,
		&c.CreditsEnabled, &c.ManualEnabled, &c.ManualInfo, &c.UpdatedAt, &c.SellerShop)
	if errors.Is(mapErr(err), ErrNotFound) {
		return &c, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// MoneyCurrency is the currency a seller takes money in: its payment setup's;
// the operator's for the operator (nil) and for one that has set up nothing.
func (s *Store) MoneyCurrency(ctx context.Context, seller *int64) (string, error) {
	var cur string
	err := s.pool.QueryRow(ctx, `SELECT COALESCE((SELECT NULLIF(currency, '') FROM seller_billing WHERE account_id = $1), currency)
		FROM billing_config WHERE id = 1`, seller).Scan(&cur)
	return cur, mapErr(err)
}

func (s *Store) SaveSellerBillingConfig(ctx context.Context, accountID int64, c *BillingConfig) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO seller_billing (account_id, currency, credits_enabled, manual_enabled, manual_info, shop_enabled)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (account_id) DO UPDATE SET currency = $2, credits_enabled = $3, manual_enabled = $4, manual_info = $5, shop_enabled = $6, updated_at = now()`,
		accountID, c.Currency, c.CreditsEnabled, c.ManualEnabled, c.ManualInfo, c.SellerShop)
	return err
}

// ---- orders -------------------------------------------------------------------------

// Order is a payment: credits for a reseller, a renewal or a new line.
type Order struct {
	Pay11Connection string        `json:"-"`
	ID              int64         `json:"id"`
	Ref             string        `json:"ref"`
	Kind            string        `json:"kind"`   // credits | renew | line | line_addons (add-ons for a line: addonshop.go)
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
	InvoiceStatus    string     `json:"invoice_status"` // last status of the invoice
	CheckoutURL      string     `json:"checkout_url"`
	Error            string     `json:"error"`
	CreatedAt        time.Time  `json:"created_at"`
	PaidAt           *time.Time `json:"paid_at"`
	CouponID         *int       `json:"coupon_id"`
	DiscountCents    int        `json:"discount_cents"`
	Method           string     `json:"method"` // 11pay | manual | free (btcpay: before 2.0.2)
	CouponCode       string     `json:"coupon_code"`
	SellerID         *int64     `json:"seller_id"` // the selling reseller account (nil = the operator)
	BySeller         bool       `json:"by_seller"` // sold by a reseller account (also after it was deleted)
	SellerName       string     `json:"seller_name"`
	PaidCents        *int       `json:"paid_cents"`   // money received (set when paid; 11Pay: over- or partial payment)
	RewardCents      int        `json:"reward_cents"` // paid from the reward balance
	// The storefront the order was made in (nil = before storefronts, or
	// credits) and the A/B variants the buyer saw there ({"<test>": "a"}).
	StorefrontID   *int64            `json:"storefront_id"`
	StorefrontName string            `json:"storefront_name"`
	AB             map[string]string `json:"ab,omitempty"`
	// CouponOverLimit: set by FulfilOrder when the coupon was already used up
	// (parallel orders); the paid order is delivered, the use not counted.
	CouponOverLimit bool `json:"-"`
	// UpgradeCents: the part of the price that pays a bigger package for the
	// time the line still had; UpgradeCredits: the part of Credits. PricedAt,
	// PricedLine: when that was worked out, and for what line (RenewalDue.State;
	// renewals; unset on orders of before 2.0.4).
	UpgradeCents   int           `json:"upgrade_cents"`
	UpgradeCredits credit.Amount `json:"-"`
	PricedAt       *time.Time    `json:"-"`
	PricedLine     string        `json:"-"`
	PricedTerms    PricedTerms   `json:"-"` // the prices it was worked out with
	CouponPercent  bool          `json:"-"` // the coupon was a percentage
	// LineAddons: the add-ons of the line a renewal renews with it, or (kind
	// line_addons) puts on it, as agreed when the order was made. Credits
	// holds the selling reseller's credits for them too.
	LineAddons []OrderLineAddon `json:"line_addons"`
	// DeliveryNote: what the seller should know about a delivered order, the
	// Note… codes, comma separated ("" = nothing); too_much:<cents> with an amount.
	DeliveryNote string `json:"delivery_note"`
	// For lists:
	AccountName   string `json:"account_name"`
	Username      string `json:"username"`
	CustomerEmail string `json:"customer_email"`
}

const orderCols = `o.id, o.ref, o.kind, o.status, o.account_id, o.customer_id, o.user_id, o.package_id, o.pack_id, o.description,
	o.credits, o.days, o.amount_cents, o.currency, o.email, o.line_kind, o.mac, o.ip, o.invoice_id, o.invoice_status, o.checkout_url,
	o.error, o.created_at, o.paid_at, COALESCE(a.username, ''), COALESCE(u.username, ''), COALESCE(c.email, ''),
	o.coupon_id, o.discount_cents, o.method, COALESCE(cp.code, ''), o.paid_cents, o.seller_id, o.by_seller, COALESCE(sl.username, ''), o.months, o.restream_package_id, o.extra_connections, o.addon_package_id, o.addon_user_id, o.reward_cents,
	o.storefront_id, COALESCE(sf.name, ''), o.ab,COALESCE(o.pay11_connection,''), o.upgrade_cents, o.upgrade_credits, o.priced_at, o.priced_line, o.priced_terms, o.coupon_percent, o.delivery_note, o.line_addons`

const orderFrom = ` FROM orders o LEFT JOIN admins a ON a.id = o.account_id LEFT JOIN users u ON u.id = o.user_id
	LEFT JOIN customers c ON c.id = o.customer_id LEFT JOIN coupons cp ON cp.id = o.coupon_id LEFT JOIN admins sl ON sl.id = o.seller_id
	LEFT JOIN storefronts sf ON sf.id = o.storefront_id`

func scanOrder(row interface{ Scan(...any) error }) (*Order, error) {
	var o Order
	if err := row.Scan(&o.ID, &o.Ref, &o.Kind, &o.Status, &o.AccountID, &o.CustomerID, &o.UserID, &o.PackageID, &o.PackID, &o.Description,
		&o.Credits, &o.Days, &o.AmountCents, &o.Currency, &o.Email, &o.LineKind, &o.MAC, &o.IP, &o.InvoiceID, &o.InvoiceStatus, &o.CheckoutURL,
		&o.Error, &o.CreatedAt, &o.PaidAt, &o.AccountName, &o.Username, &o.CustomerEmail,
		&o.CouponID, &o.DiscountCents, &o.Method, &o.CouponCode, &o.PaidCents, &o.SellerID, &o.BySeller, &o.SellerName, &o.Months, &o.RestreamPackageID, &o.ExtraConnections, &o.AddonPackageID, &o.AddonUserID, &o.RewardCents,
		&o.StorefrontID, &o.StorefrontName, &o.AB, &o.Pay11Connection, &o.UpgradeCents, &o.UpgradeCredits, &o.PricedAt, &o.PricedLine, &o.PricedTerms, &o.CouponPercent, &o.DeliveryNote, &o.LineAddons); err != nil {
		return nil, mapErr(err)
	}
	return &o, nil
}

// CreateOrder stores a new pending order (the invoice is attached afterwards).
func (s *Store) CreateOrder(ctx context.Context, o *Order) (*Order, error) {
	var id int64
	if o.Method == "" {
		o.Method = "manual"
	}
	if o.LineAddons == nil {
		o.LineAddons = []OrderLineAddon{}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if o.Method == "11pay" {
		var conn string
		if err := tx.QueryRow(ctx, `SELECT id FROM pay11_connections WHERE id=$1 AND seller_id IS NOT DISTINCT FROM $2 AND selected AND enabled FOR SHARE`, o.Pay11Connection, o.SellerID).Scan(&conn); err != nil {
			return nil, mapErr(err)
		}
	}
	if o.CouponID != nil {
		if err = reserveCoupon(ctx, tx, o); err != nil {
			return nil, err
		}
	}
	err = tx.QueryRow(ctx, `INSERT INTO orders (ref, kind, account_id, user_id, package_id, pack_id, description,
		credits, days, amount_cents, currency, email, line_kind, mac, ip, customer_id, coupon_id, discount_cents, method, seller_id, by_seller, months, restream_package_id, extra_connections, addon_package_id, reward_cents, storefront_id, ab, pay11_connection, upgrade_cents, upgrade_credits, priced_at, priced_line, priced_terms, coupon_percent, line_addons)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $20::bigint IS NOT NULL, $21, $22, $23, $24, $25, $26, COALESCE($27::jsonb, '{}'), NULLIF($28, ''), $29, $30, $31, $32, $33, $34, COALESCE($35::jsonb, '[]')) RETURNING id`,
		o.Ref, o.Kind, o.AccountID, o.UserID, o.PackageID, o.PackID, o.Description, o.Credits, o.Days,
		o.AmountCents, o.Currency, o.Email, o.LineKind, o.MAC, o.IP, o.CustomerID, o.CouponID, o.DiscountCents, o.Method, o.SellerID, o.Months, o.RestreamPackageID, o.ExtraConnections, o.AddonPackageID, o.RewardCents, o.StorefrontID, o.AB, o.Pay11Connection, o.UpgradeCents, o.UpgradeCredits, o.PricedAt, o.PricedLine, o.PricedTerms, o.CouponPercent, o.LineAddons).Scan(&id)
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

// SetInvoiceStatus remembers the last status 11Pay reported.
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

// OrderRefShown is how much of an order's reference is its number for
// people (payment references, notifications).
const OrderRefShown = 8

// WithoutAccess is the order for somebody who may not read line passwords:
// the order page of a new line shows the line's login to whoever has the
// whole reference, so such an order keeps only its number, and nothing that
// leads to that page. Other orders are as they are.
func (o Order) WithoutAccess() Order {
	if o.Kind != "line" {
		return o
	}
	o.Ref = o.Ref[:min(OrderRefShown, len(o.Ref))]
	o.CheckoutURL, o.InvoiceID = "", ""
	return o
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
	Limit      int   // default 200, at most 1000
	BeforeID   int64 // older than this order (the next page)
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
		  AND ($9::bigint = 0 OR o.id < $9)
		  AND ($8 OR (o.seller_id IS NOT DISTINCT FROM $7 AND o.by_seller = ($7::bigint IS NOT NULL)))
		ORDER BY o.id DESC LIMIT $5`, f.AccountIDs, f.AccountID, f.UserID, f.Status, f.Limit, f.CustomerID, f.SellerID, f.AllSellers, f.BeforeID)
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
	return s.ordersWhere(ctx, `o.method = '11pay' AND o.status IN ('pending', 'expired') AND o.invoice_id <> '' AND o.created_at > $1`, since)
}

// OldPendingOrders are the 11Pay orders still open that were made before t.
func (s *Store) OldPendingOrders(ctx context.Context, t time.Time) ([]Order, error) {
	return s.ordersWhere(ctx, `o.method = '11pay' AND o.status = 'pending' AND o.invoice_id <> '' AND o.created_at <= $1`, t)
}

func (s *Store) ordersWhere(ctx context.Context, where string, args ...any) ([]Order, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+orderCols+orderFrom+` WHERE `+where+` ORDER BY o.id`, args...)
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
//
// in is where the order was sold, to compare what a renewal paid for a bigger
// package with what is due when the line changed since.
//
// A line deleted at the same moment can make Postgres stop one of the two
// transactions; it is tried again, so a paid order does not stay undelivered.
func (s *Store) FulfilOrder(ctx context.Context, id int64, nu *NewUser, paidCents *int, addon *NewUser, in RenewalPricing) (o *Order, u *User, err error) {
	err = retryDeadlock(func() error {
		o, u, err = s.fulfilOrder(ctx, id, nu, paidCents, addon, in)
		return err
	})
	return o, u, err
}

func (s *Store) fulfilOrder(ctx context.Context, id int64, nu *NewUser, paidCents *int, addon *NewUser, in RenewalPricing) (*Order, *User, error) {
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
	var notes []string // for the seller: the buyer has paid, so the order is delivered in any case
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
		var exp *time.Time
		var status string
		var waits bool // a code nobody has played yet: its time does not run
		if err := tx.QueryRow(ctx, `SELECT exp_date, status, start_hours IS NOT NULL FROM users WHERE id = $1 FOR UPDATE`, *o.UserID).Scan(&exp, &status, &waits); err != nil {
			return nil, nil, mapErr(err)
		}
		if status != "active" {
			notes = append(notes, NoteLineOff)
		}
		if exp == nil {
			// Nothing to extend: the line stays as it is, the seller is told and
			// (a reseller) pays no credits.
			if _, err := tx.Exec(ctx, `UPDATE orders SET credits = 0, upgrade_credits = 0 WHERE id = $1`, id); err != nil {
				return nil, nil, err
			}
			notes = append([]string{NoteNeverExpires}, notes...)
			if u, err = scanUser(tx.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, *o.UserID)); err != nil {
				return nil, nil, err
			}
			break
		}
		upgrade, err := settleUpgrade(ctx, tx, o, in)
		if err != nil {
			return nil, nil, err
		}
		if upgrade.note != "" {
			notes = append([]string{upgrade.note}, notes...)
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
			if waits {
				exp = nil // the last day to use it is no end
			}
			days = MonthsAsDays(exp, o.Months) // calendar months from the current expiry (or now)
		}
		// A reseller's line renewed in its storefront costs the reseller the
		// package's credits (it must have them, like in the panel).
		var charge *LineCharge
		var lineCredits credit.Amount
		if o.BySeller {
			if o.SellerID == nil {
				return nil, nil, ErrNotFound // the selling account was deleted
			}
			credits := o.Credits - o.lineAddonCredits() - o.UpgradeCredits + upgrade.credits // the line's part
			lineCredits = credits
			charge = &LineCharge{AccountID: *o.SellerID, Credits: credits, Upgrade: upgrade.credits, Reason: "line_extend", Free: credits <= 0}
			if credits += o.lineAddonCredits(); credits != o.Credits {
				if _, err := tx.Exec(ctx, `UPDATE orders SET credits = $2, upgrade_credits = $3 WHERE id = $1`, id, credits, upgrade.credits); err != nil {
					return nil, nil, err
				}
			}
		}
		// The add-ons agreed in the order are renewed with the line; the
		// line's others end with the old term.
		addons := o.addonRenewal()
		if u, err = extendUserTx(ctx, tx, *o.UserID, days, pkg, charge, addons); err != nil {
			return nil, nil, err
		}
		if addons != nil {
			renewed := map[int]bool{}
			for _, a := range addons.Renewed {
				renewed[a.ID] = true
			}
			more, err := settleLineAddons(ctx, tx, o, renewed, nil, 0, lineCredits+addons.Charged)
			if err != nil {
				return nil, nil, err
			}
			notes = append(notes, more...)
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
	case "line_addons":
		var more []string
		if u, more, err = deliverLineAddons(ctx, tx, o); err != nil {
			return nil, nil, err
		}
		notes = append(notes, more...)
	case "line":
		if nu == nil {
			return nil, nil, errors.New("no line for the order")
		}
		if o.PackageID != nil && o.CustomerID != nil {
			// "First order only" was checked when the order was made; two orders
			// at once pass that check together. The lock is a statement of its
			// own: the next one then sees what a delivery it waited for wrote.
			if _, err := tx.Exec(ctx, `SELECT 1 FROM customers WHERE id = $1 FOR NO KEY UPDATE`, *o.CustomerID); err != nil {
				return nil, nil, err
			}
			var again bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM packages WHERE id = $2 AND first_only) AND EXISTS (SELECT 1 FROM orders
					WHERE customer_id = $1 AND status = 'paid' AND method <> 'free' AND id <> $3)`, *o.CustomerID, *o.PackageID, id).Scan(&again); err != nil {
				return nil, nil, err
			}
			if again {
				notes = append(notes, NoteFirstOnly)
			}
		}
		// Sold in a reseller's storefront: the line is the reseller's and
		// costs it the package's credits.
		var charge *LineCharge
		if o.BySeller {
			if o.SellerID == nil {
				return nil, nil, ErrNotFound // the selling account was deleted
			}
			nu.OwnerID = o.SellerID
			charge = &LineCharge{AccountID: *o.SellerID, Credits: o.Credits, Reason: "line_create", Free: o.Credits <= 0}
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
		user_id = COALESCE($2, user_id), paid_cents = $3, delivery_note = $4 WHERE id = $1`, id, uid, paid, strings.Join(notes, ",")); err != nil {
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

// What a delivered order can leave the seller to look at (Order.DeliveryNote).
const (
	NoteFirstOnly    = "first_only"    // a first-order package, but the customer had paid another order meanwhile
	NoteMoreTime     = "more_time"     // a bigger package: its difference would be higher for the line as it is now
	NoteTooMuch      = "too_much"      // too_much:<cents>: that much of the paid difference was not due any more
	NoteNeverExpires = "never_expires" // the line has no end date (any more): it was not extended
	NoteLineOff      = "line_off"      // the line is switched off or banned: extended, but it does not play
)

// settledUpgrade is what became of the difference a renewal paid.
type settledUpgrade struct {
	credits credit.Amount // what the selling reseller is charged of it
	note    string
}

// settleUpgrade compares the difference a paid renewal was ordered with and
// the one its line (locked) would pay now, for the moment it was priced: the
// time until the money came makes no difference. Another order or the team may
// have moved the line to the bigger package or added time meanwhile. What the
// buyer paid stays as it is – the seller is told –, a reseller is charged the
// credits of the difference there is now, less or more. Both are worked
// out with the prices of the order (PricedTerms).
func settleUpgrade(ctx context.Context, tx pgx.Tx, o *Order, in RenewalPricing) (settledUpgrade, error) {
	as := settledUpgrade{credits: o.UpgradeCredits}
	if o.PricedAt == nil {
		return as, nil // an order of before 2.0.4
	}
	due, err := renewalDue(ctx, tx, *o.UserID, RenewalWith{o.PackageID, o.RestreamPackageID, o.ExtraConnections}, in, *o.PricedAt, o.PricedTerms)
	if err != nil || due.State == o.PricedLine && (o.PackageID != nil || o.RestreamPackageID != nil) {
		return as, err
	}
	if as.credits = due.Credits; o.BySeller && o.Credits == 0 {
		as.credits = 0 // sold on an unlimited plan: the order keeps costing nothing
	}
	switch {
	case !due.Known:
	case max(due.Cents-o.UpgradeCents, o.UpgradeCents-due.Cents) <= due.Day: // the line ends a few hours sooner or later
	case due.Cents > o.UpgradeCents:
		as.note = NoteMoreTime
	case due.Cents < o.UpgradeCents:
		over := o.UpgradeCents - due.Cents
		if full := o.AmountCents + o.RewardCents + o.DiscountCents; o.CouponPercent && full > 0 { // it lowered that part too
			over -= (over*o.DiscountCents + full/2) / full
		}
		if over = min(over, o.AmountCents+o.RewardCents); over > 0 {
			as.note = NoteTooMuch + ":" + strconv.Itoa(over)
		}
	}
	return as, nil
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
// confirm and payments in progress (11Pay invoices not settled yet). seller nil: the operator's own sales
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
	err = tx.QueryRow(ctx, couponUses, c.ID, o.AccountID, o.CustomerID, o.UserID).Scan(&pending, &same)
	if err != nil {
		return err
	}
	if (c.MaxUses > 0 && c.Used+pending >= c.MaxUses) || (c.OncePerBuyer && same) {
		return ErrCouponUnavailable
	}
	return nil
}
