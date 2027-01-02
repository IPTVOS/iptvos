// Package billing takes payments through 11Pay or by hand: resellers buy credit
// packs, customers of the operator's own lines renew them in the customer
// area, and new customers buy a line in the shop.
//
// Every payment is an order; one paid through 11Pay has an invoice there. An
// order is delivered exactly once, in one database transaction, when 11Pay reports the invoice
// as settled – through the webhook, or the check that runs every minute and
// whenever the buyer looks at the order (so payments also arrive without a
// public webhook URL). Amounts are always taken from the panel's prices,
// never from the request.
package billing

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/mailtpl"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

var (
	ErrNotConfigured = errors.New("payments are not set up")
	ErrNotOffered    = errors.New("not offered")
	ErrTooMany       = errors.New("too many orders")
	ErrCoupon        = errors.New("coupon not valid")
	ErrMethod        = errors.New("payment method not offered")
	// ErrBilledExternally: another shop bills the line or the storefront
	// (WHMCS): the panel takes no money there.
	ErrBilledExternally = errors.New("billed in another shop")
)

// Pay is how the buyer wants to pay: a coupon code (optional) and the
// method ("11pay" or "manual"; "" = 11pay when set up, else manual).
type Pay struct {
	UseRewards bool   // pay part of the order from the customer's reward balance
	Coupon     string `json:"coupon"`
	Method     string `json:"method"`
}

type Service struct {
	tpl    *mailtpl.Service // the customer e-mails as templates (nil: the plain texts)
	st     *store.Store
	c      *cache.Cache
	box    *secure.Box
	set    *settings.Service
	b      *i18n.Bundle
	log    *i18n.Logger
	mail   *mailer.Mailer
	notify *notify.Service
	hooks  *webhooks.Service
	// rights: the caller's effective rights (Register; nil before).
	rights func(ctx context.Context, p *adminauth.Principal) (store.Effective, error)

	publicURL string        // https://panel.example.com (webhook, links in mails)
	loginURL  func() string // see SetLoginURL
	hc        *http.Client  // payment servers: no private addresses, no redirects

	checked sync.Map // order id -> last check (unix seconds), throttles checks on page polls

	fronts *storefront.Resolver // the storefronts (nil: the one shop of before)
	rates  RatesSource          // live exchange rates (nil: the public sources, fxrates)
	// emailCheck: is a customer's e-mail fit for a free trial (the panel's own
	// throwaway-address lists; nil: no check)
	emailCheck func(ctx context.Context, email string) error
	trialMu    sync.Mutex  // a reseller's trial limits: counted and used by one at a time
	oldCheck   atomic.Bool // checkOld runs
}

// SetEmailCheck: free trials only for e-mail addresses this accepts.
func (s *Service) SetEmailCheck(f func(ctx context.Context, email string) error) { s.emailCheck = f }

func New(st *store.Store, c *cache.Cache, box *secure.Box, set *settings.Service, b *i18n.Bundle, log *i18n.Logger,
	mail *mailer.Mailer, publicURL string) *Service {
	return &Service{st: st, c: c, box: box, set: set, b: b, log: log, mail: mail,
		publicURL: strings.TrimRight(publicURL, "/"), hc: webhooks.GuardedClient(20 * time.Second)}
}

// serverName is the panel's name (Settings › General).
func (s *Service) serverName() string {
	if s.set == nil {
		return "IPTVOS"
	}
	return s.set.Get().ServerName
}

// SetLoginURL gives the access data in e-mails the operator's login domain
// (domains.LoginURL; "" = none).
func (s *Service) SetLoginURL(f func() string) { s.loginURL = f }

// webURL is the panel's address for links in e-mails: PUBLIC_URL, else the
// address the team opens the panel under (settings, PanelURL).
func (s *Service) webURL() string {
	if s.publicURL == "" && s.set != nil {
		return strings.TrimRight(s.set.Get().PanelURL, "/")
	}
	return s.publicURL
}

func (s *Service) SetNotifier(n *notify.Service) { s.notify = n }

// SetWebhooks emits order events to the API webhooks.
func (s *Service) SetWebhooks(h *webhooks.Service) { s.hooks = h }

// orderEvent is OrderData per receiver (webhooks.PublishFor): a receiver
// that may not read line passwords gets the order without what opens a
// line's login.
func orderEvent(o *store.Order) func(full bool) any {
	return func(full bool) any {
		if full {
			return OrderData(o)
		}
		short := o.WithoutAccess()
		return OrderData(&short)
	}
}

// OrderData is the payload of order events.
func OrderData(o *store.Order) map[string]any {
	return map[string]any{
		"id": o.ID, "ref": o.Ref, "kind": o.Kind, "status": o.Status, "method": o.Method, "description": o.Description,
		"amount_cents": o.AmountCents, "discount_cents": o.DiscountCents, "currency": o.Currency, "coupon": o.CouponCode,
		"account_id": o.AccountID, "customer_id": o.CustomerID, "user_id": o.UserID, "credits": o.Credits, "days": o.Days,
		"created_at": o.CreatedAt, "paid_at": o.PaidAt,
	}
}

// configFor is the payment setup of a seller: nil = the operator, else a
// reseller account that sells credits to the accounts below it.
func (s *Service) configFor(ctx context.Context, seller *int64) (*store.BillingConfig, error) {
	if seller == nil {
		return s.st.BillingConfig(ctx)
	}
	return s.st.SellerBillingConfig(ctx, *seller)
}

func (s *Service) saveConfig(ctx context.Context, seller *int64, cfg *store.BillingConfig) error {
	if seller == nil {
		return s.st.SaveBillingConfig(ctx, cfg)
	}
	return s.st.SaveSellerBillingConfig(ctx, *seller, cfg)
}

// webLink reports whether raw is an absolute http(s) URL.
func webLink(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

// Offer is what the buyer may pay for right now.
type Offer struct {
	Currency       string `json:"currency"`
	CreditsEnabled bool   `json:"credits_enabled"`
	RenewEnabled   bool   `json:"renew_enabled"`
	ShopEnabled    bool   `json:"shop_enabled"`
	ShopInfo       string `json:"shop_info"`
	SignupEnabled  bool   `json:"signup_enabled"`
	// Payment methods: 11Pay (crypto) and/or manual payment.
	Pay11         bool   `json:"pay11"`
	Manual        bool   `json:"manual"`
	ManualInfo    string `json:"manual_info,omitempty"`
	CouponsActive bool   `json:"coupons_active"`
	Trial         bool   `json:"trial"` // a free trial can be requested in the shop (the storefront's trial packages)
	// Restream packages are on sale (their periods and prices: each storefront's offer).
	Restream         bool                      `json:"restream"`
	ShopTranslations map[string]store.ShopText `json:"-"`
	// Shop page texts.
	ShopHeadline string          `json:"shop_headline,omitempty"`
	ShopSubline  string          `json:"shop_subline,omitempty"`
	ShopTrust    string          `json:"shop_trust,omitempty"`
	ShopFAQ      []store.ShopFAQ `json:"shop_faq,omitempty"`
	ShopColor    string          `json:"shop_color,omitempty"`
	// BilledExternally: the storefront sells through another shop, which
	// bills its lines – nothing is paid here; ManageURL is that shop's
	// client area (or the shop).
	BilledExternally bool   `json:"billed_externally,omitempty"`
	ManageURL        string `json:"manage_url,omitempty"`
}

// Offer reports which payments are open: nothing is on sale while neither
// 11Pay is set up nor manual payments are allowed.
func (s *Service) Offer(ctx context.Context) Offer { return s.OfferFor(ctx, nil) }

// OfferFor is the offer of a seller (nil = the operator). A reseller account
// only sells credits, without coupons.
func (s *Service) OfferFor(ctx context.Context, seller *int64) Offer {
	return s.offerCurrency(ctx, seller, "")
}

func (s *Service) offerCurrency(ctx context.Context, seller *int64, currency string) Offer {
	cfg, err := s.configFor(ctx, seller)
	if err != nil {
		return Offer{Currency: "EUR"}
	}
	if currency == "" {
		currency = cfg.Currency
	}
	if seller != nil {
		o := Offer{Currency: currency, Pay11: len(currency) == 3 && s.pay11Available(ctx, seller), Manual: cfg.ManualEnabled}
		if o.Pay11 || o.Manual {
			o.CreditsEnabled = cfg.CreditsEnabled
			if o.Manual {
				o.ManualInfo = cfg.ManualInfo
			}
		}
		return o
	}
	o := Offer{Currency: currency, SignupEnabled: cfg.SignupEnabled, Pay11: len(currency) == 3 && s.pay11Available(ctx, seller), Manual: cfg.ManualEnabled}
	if !o.Pay11 && !o.Manual {
		return o
	}
	o.CreditsEnabled, o.RenewEnabled, o.ShopEnabled, o.ShopInfo = cfg.CreditsEnabled, cfg.RenewEnabled, cfg.ShopEnabled, cfg.ShopInfo
	o.Restream = cfg.RestreamEnabled
	o.ShopTranslations = cfg.ShopTranslations
	o.ShopHeadline, o.ShopSubline, o.ShopTrust, o.ShopFAQ, o.ShopColor = cfg.ShopHeadline, cfg.ShopSubline, cfg.ShopTrust, cfg.ShopFAQ, cfg.ShopColor
	if o.Manual {
		o.ManualInfo = cfg.ManualInfo
	}
	if list, err := s.st.ListCoupons(ctx); err == nil {
		for _, c := range list {
			if c.Enabled {
				o.CouponsActive = true
				break
			}
		}
	}
	return o
}

// ---- setup -----------------------------------------------------------------------

// Setup is the payment setup as the panel shows it (without secrets).
type Setup struct {
	Pay11 bool `json:"pay11"`
	store.BillingConfig
}

func (s *Service) Setup(ctx context.Context) (*Setup, error) { return s.SetupFor(ctx, nil) }

// SetupFor is the setup of a seller (nil = the operator).
func (s *Service) SetupFor(ctx context.Context, seller *int64) (*Setup, error) {
	cfg, err := s.configFor(ctx, seller)
	if err != nil {
		return nil, err
	}
	return &Setup{Pay11: len(cfg.Currency) == 3 && s.pay11Available(ctx, seller), BillingConfig: *cfg}, nil
}

type SetupInput struct {
	// Currency is a reseller's own ("" = keep); the operator's main currency
	// changes with its exchange table (SetMainCurrency).
	Currency       string `json:"currency"`
	CreditsEnabled bool   `json:"credits_enabled"`
	RenewEnabled   bool   `json:"renew_enabled"`
	ShopEnabled    bool   `json:"shop_enabled"`
	ShopInfo       string `json:"shop_info"`
	SignupEnabled  bool   `json:"signup_enabled"`
	ManualEnabled  bool   `json:"manual_enabled"`
	ManualInfo     string `json:"manual_info"`
	ReminderDays   int    `json:"reminder_days"`
	// Again so many days before the expiry, each 1 to 29 and less than reminder_days (nil = unchanged).
	ReminderAgain []int `json:"reminder_again"`
	// Test lines that run at least this long are reminded too (0 = all, -1 = none; nil = unchanged).
	ReminderTrialHours *int `json:"reminder_trial_hours"`
	// Restream packages (operator only): on sale (the discount per period is each package's).
	RestreamEnabled bool `json:"restream_enabled"`
	// Shop page texts (operator only): headline, subline, trust points (one per line), FAQ.
	// nil = unchanged (the setup form does not send them).
	ShopHeadline *string         `json:"shop_headline"`
	ShopSubline  *string         `json:"shop_subline"`
	ShopTrust    *string         `json:"shop_trust"`
	ShopFAQ      []store.ShopFAQ `json:"shop_faq"`
	// Shop texts in other languages (nil = unchanged) and the VOD add-on discount (nil = unchanged).
	ShopTranslations map[string]store.ShopText `json:"shop_translations"`
	// Brand colour of the shop (#rrggbb, "" = default; nil = unchanged).
	ShopColor *string `json:"shop_color"`
	// A reseller account: its storefronts sell lines through this setup (nil = unchanged).
	SellerShop *bool `json:"seller_shop"`
}

var currencyRe = regexp.MustCompile(`^[A-Z]{3,4}$`)

// InputError is a validation problem with the setup.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// SaveSetup stores the operator's setup.
func (s *Service) SaveSetup(ctx context.Context, in SetupInput) (*Setup, error) {
	return s.SaveSetupFor(ctx, nil, in)
}

// SaveSetupFor saves the setup of a seller (nil = the operator; a reseller
// account keeps only its currency, credits and manual payment).
func (s *Service) SaveSetupFor(ctx context.Context, seller *int64, in SetupInput) (*Setup, error) {
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	if in.Currency != "" && !currencyRe.MatchString(in.Currency) {
		return nil, &InputError{"currency must be a code like EUR"}
	}
	if utf8.RuneCountInString(in.ShopInfo) > 4000 || utf8.RuneCountInString(in.ManualInfo) > 4000 {
		return nil, &InputError{"text too long"}
	}
	old, err := s.configFor(ctx, seller)
	if err != nil {
		return nil, err
	}
	cfg := *old
	if seller != nil && in.Currency != "" {
		cfg.Currency = in.Currency
	}
	cfg.CreditsEnabled, cfg.RenewEnabled, cfg.ShopEnabled, cfg.ShopInfo = in.CreditsEnabled, in.RenewEnabled, in.ShopEnabled, strings.TrimSpace(in.ShopInfo)
	cfg.SignupEnabled = in.SignupEnabled
	cfg.ManualEnabled, cfg.ManualInfo = in.ManualEnabled, strings.TrimSpace(in.ManualInfo)
	if in.ReminderDays < 0 || in.ReminderDays > 30 {
		return nil, &InputError{"reminder_days must be 0-30"}
	}
	cfg.ReminderDays = in.ReminderDays
	if in.ReminderAgain != nil {
		cfg.ReminderAgain = in.ReminderAgain
	}
	// what is left of it with the first reminder's days
	again := []int{}
	for _, d := range cfg.ReminderAgain {
		if d < 1 || d > 29 {
			return nil, &InputError{"reminder_again must be days from 1 to 29"}
		}
		if d < cfg.ReminderDays && !slices.Contains(again, d) {
			again = append(again, d)
		}
	}
	slices.SortFunc(again, func(a, b int) int { return b - a })
	cfg.ReminderAgain = again
	if h := in.ReminderTrialHours; h != nil {
		if *h < -1 || *h > 8760 {
			return nil, &InputError{"reminder_trial_hours must be -1 to 8760"}
		}
		cfg.ReminderTrialHours = *h
	}
	if seller != nil && in.SellerShop != nil {
		cfg.SellerShop = *in.SellerShop
	}
	if seller == nil {
		for _, f := range []struct {
			in  *string
			out *string
		}{{in.ShopHeadline, &cfg.ShopHeadline}, {in.ShopSubline, &cfg.ShopSubline}, {in.ShopTrust, &cfg.ShopTrust}} {
			if f.in != nil {
				*f.out = strings.TrimSpace(*f.in)
			}
		}
		if in.ShopColor != nil {
			c := strings.TrimSpace(*in.ShopColor)
			if c != "" && !shopColorRe.MatchString(c) {
				return nil, &InputError{"shop_color must be #rrggbb"}
			}
			cfg.ShopColor = c
		}
		if utf8.RuneCountInString(cfg.ShopHeadline) > 200 || utf8.RuneCountInString(cfg.ShopSubline) > 500 || utf8.RuneCountInString(cfg.ShopTrust) > 2000 {
			return nil, &InputError{"shop texts too long"}
		}
		if in.ShopFAQ != nil {
			faq := []store.ShopFAQ{}
			for _, f := range in.ShopFAQ {
				f.Q, f.A = strings.TrimSpace(f.Q), strings.TrimSpace(f.A)
				if f.Q == "" || f.A == "" {
					continue
				}
				if utf8.RuneCountInString(f.Q) > 300 || utf8.RuneCountInString(f.A) > 3000 {
					return nil, &InputError{"FAQ entry too long"}
				}
				faq = append(faq, f)
			}
			if len(faq) > 30 {
				return nil, &InputError{"at most 30 FAQ entries"}
			}
			cfg.ShopFAQ = faq
		}
		cfg.RestreamEnabled = in.RestreamEnabled
		if in.ShopTranslations != nil {
			for lang, t := range in.ShopTranslations {
				if len(lang) > 8 || utf8.RuneCountInString(t.Headline) > 200 || utf8.RuneCountInString(t.Subline) > 500 || utf8.RuneCountInString(t.Trust) > 2000 || len(t.FAQ) > 30 {
					return nil, &InputError{"shop_translations: too long"}
				}
			}
			cfg.ShopTranslations = in.ShopTranslations
		}
	}
	if err := s.saveConfig(ctx, seller, &cfg); err != nil {
		return nil, err
	}
	return s.SetupFor(ctx, seller)
}

// ---- orders -----------------------------------------------------------------------

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func randomString(n int, chars string) string {
	out := make([]byte, n)
	for i := range out {
		k, err := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		if err != nil {
			panic(err)
		}
		out[i] = chars[k.Int64()]
	}
	return string(out)
}

// limit counts an order attempt (per buyer and hour).
func (s *Service) limit(ctx context.Context, key string, max int64) error {
	if n, err := s.c.Hit(ctx, "rl:order:"+key, time.Hour); err == nil && n > max {
		return ErrTooMany
	}
	return nil
}

// open applies the coupon, stores the order and – for 11Pay – creates its
// invoice. A manual order waits for the team; a free one (100 % coupon) is
// delivered at once.
func (s *Service) open(ctx context.Context, o *store.Order, scope string, pay Pay, redirect func(ref string) string) (*store.Order, error) {
	off := s.OfferFor(ctx, o.SellerID)
	if o.StorefrontID != nil && s.fronts != nil {
		// sold in a storefront: its methods (and its owner's setup)
		if f := s.fronts.ByID(ctx, *o.StorefrontID); f != nil {
			off = s.OfferIn(ctx, f)
		}
	}
	if o.Kind == "credits" && o.SellerID != nil && strings.TrimSpace(pay.Coupon) != "" {
		return nil, ErrCoupon // no coupons on a reseller's credit packs
	}
	cfg, err := s.configFor(ctx, o.SellerID)
	if err != nil {
		return nil, err
	}
	if o.Currency == "" { // before the coupon: a fixed amount has a currency
		o.Currency = cfg.Currency
	}
	if err := s.applyCoupon(ctx, o, scope, pay.Coupon); err != nil {
		return nil, err
	}
	method := pay.Method
	if method == "" {
		method = "manual"
		if off.Pay11 {
			method = "11pay"
		}
	}
	if method != "manual" && method != "11pay" {
		return nil, ErrMethod
	}
	// The reward balance is the operator's, in the base currency.
	if pay.UseRewards && o.SellerID == nil && o.Currency == cfg.Currency {
		o.RewardCents = s.rewardSpend(ctx, o.CustomerID, o.AmountCents)
		o.AmountCents -= o.RewardCents
	}
	if o.AmountCents == 0 {
		method = "free" // nothing to pay: no method needed
	}
	if (method == "11pay" && !off.Pay11) || (method == "manual" && !off.Manual) {
		return nil, ErrMethod
	}
	// Check the connection first: a payment that cannot start leaves no order.
	var c gateway
	if method == "11pay" {
		if len(o.Currency) != 3 {
			return nil, ErrMethod
		}
		conn, err := s.st.SelectedPay11(ctx, o.SellerID)
		if err != nil || !conn.Enabled {
			return nil, ErrNotConfigured
		}
		if c, err = s.pay11Client(conn); err != nil {
			return nil, err
		}
		o.Pay11Connection = conn.ID
	}
	o.Ref, o.Method = randomToken(18), method
	o, err = s.st.CreateOrder(ctx, o)
	if errors.Is(err, store.ErrCouponUnavailable) {
		return nil, ErrCoupon
	}
	if err != nil {
		return nil, err
	}
	switch method {
	case "free":
		if err := s.fulfil(ctx, o); err != nil {
			return nil, err
		}
		return s.st.OrderByID(ctx, o.ID)
	case "manual":
		s.hooks.PublishFor(ctx, "order.pending", o.AccountID, orderEvent(o))
		s.tell(ctx, o, notify.LevelInfo, "notify.manual_order", map[string]string{"order": o.Ref[:8], "what": o.Description,
			"amount": FormatAmount(o.AmountCents) + " " + o.Currency, "buyer": o.AccountName})
		return o, nil
	}
	inv, err := c.CreateInvoice(ctx, o.AmountCents, o.Currency, o.Ref, o.Description, o.Email, redirect(o.Ref))
	if err != nil {
		err = errPay11 // never store or show the server's own words
		_ = s.closeOrder(ctx, o, "failed", err.Error())
		s.log.Warn("log.billing_invoice_failed", "order", o.Ref, "error", err.Error())
		return nil, err
	}
	// The buyer's browser is sent to the link: web addresses only.
	if !webLink(inv.CheckoutLink) || !strings.HasPrefix(inv.CheckoutLink, "https://") {
		err := errors.New("the payment server returned an invalid checkout link")
		_ = s.closeOrder(ctx, o, "failed", err.Error())
		s.log.Warn("log.billing_invoice_failed", "order", o.Ref, "error", err.Error())
		return nil, err
	}
	if err := s.st.SetOrderInvoice(ctx, o.ID, inv.ID, inv.CheckoutLink); err != nil {
		_ = s.closeOrder(ctx, o, "failed", "invoice storage failed")
		return nil, err
	}
	return s.st.OrderByID(ctx, o.ID)
}

// ErrSellerCredits: the selling account has not enough credits for the pack.
var ErrSellerCredits = errors.New("the seller has not enough credits")

// BuyCredits opens an order for a credit pack of the seller (the account
// above the buyer; nil = the operator).
func (s *Service) BuyCredits(ctx context.Context, accountID int64, seller *int64, packID int, pay Pay, base, ip string) (*store.Order, error) {
	if !s.OfferFor(ctx, seller).CreditsEnabled {
		return nil, ErrNotOffered
	}
	pack, err := s.st.CreditPackByID(ctx, packID)
	if err != nil || !pack.Enabled || !sameID(pack.OwnerID, seller) {
		return nil, ErrNotOffered
	}
	if seller != nil {
		// The credits come from the seller's balance: it must have them now
		// (and still when the payment arrives).
		if a, err := s.st.AdminByID(ctx, *seller); err != nil || a.Disabled || a.Credits < pack.Credits {
			return nil, ErrSellerCredits
		}
	}
	if err := s.limit(ctx, "a"+strconv.FormatInt(accountID, 10), 20); err != nil {
		return nil, err
	}
	o := &store.Order{Kind: "credits", AccountID: &accountID, SellerID: seller, PackID: &pack.ID, Credits: pack.Credits,
		Description: pack.Name + " – " + pack.Credits.String() + " credits", AmountCents: pack.PriceCents, IP: ip}
	return s.open(ctx, o, "credits", pay, func(ref string) string { return base + "/" + s.set.Get().ResellerPath + "/billing?order=" + ref })
}

// shopPackage returns a package customers may buy.
func (s *Service) shopPackage(ctx context.Context, id int) (*store.Package, error) {
	pkg, err := s.st.PackageByID(ctx, id)
	if err != nil || !pkg.Enabled || !pkg.InShop || pkg.PriceCents <= 0 || pkg.IsTrial {
		return nil, ErrNotOffered
	}
	return pkg, nil
}

func sameID(a, b *int64) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

// CanRenew: the operator's own lines are renewed through payments (a
// reseller's line: see CanRenewLine – when that reseller runs a storefront).
func CanRenew(u *store.User) bool { return u.OwnerID == nil }

var emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// ValidEmail reports whether s looks like an e-mail address.
func ValidEmail(s string) bool { return len(s) <= 200 && emailRe.MatchString(s) }

// CheckOrder asks 11Pay about a pending order (throttled to once per 5 s).
func (s *Service) CheckOrder(ctx context.Context, o *store.Order) *store.Order {
	if o.Method != "11pay" || o.Status == "paid" || o.InvoiceID == "" || o.Status == "failed" {
		return o
	}
	now := time.Now().Unix()
	if last, ok := s.checked.Load(o.ID); ok && now-last.(int64) < 5 {
		return o
	}
	s.checked.Store(o.ID, now)
	if err := s.check(ctx, o); err != nil {
		s.log.Warn("log.billing_check_failed", "order", o.Ref, "error", err.Error())
	}
	if fresh, err := s.st.OrderByID(ctx, o.ID); err == nil {
		return fresh
	}
	return o
}

// ErrNotPaid: 11Pay does not report the order as paid.
var ErrNotPaid = errors.New("not paid at 11Pay")

const reviewNote = "payment needs review at 11Pay"

// check reads the invoice and acts on its status.
func (s *Service) check(ctx context.Context, o *store.Order) error {
	if o.InvoiceID == "" || o.BySeller && o.SellerID == nil {
		return ErrNotConfigured
	}
	c, err := s.orderGateway(ctx, o)
	if err != nil {
		return err
	}
	inv, err := c.Invoice(ctx, o.InvoiceID)
	if err != nil {
		return err
	}
	_ = s.st.SetInvoiceStatus(ctx, o.ID, inv.Status)
	if o.Status == "failed" && inv.Status != "Settled" {
		return ErrNotPaid
	}
	switch inv.Status {
	case "Settled":
		// Paid more than ordered: delivered as ordered, the amount is noted and
		// the team gets a notice (it may be only a change of the coin price).
		if inv.AdditionalStatus == "PaidOver" {
			if paid, err := c.PaidCents(ctx, o.InvoiceID); err == nil && paid > o.AmountCents {
				if err := s.fulfilPaid(ctx, o, &paid); err != nil {
					return err
				}
				return nil
			}
		}
		return s.fulfil(ctx, o)
	case "Expired":
		if o.Status != "pending" {
			return nil
		}
		if inv.AdditionalStatus == "PaidPartial" {
			return s.partial(ctx, c, o)
		}
		return s.closeOrder(ctx, o, "expired", "")
	case "Invalid":
		// Money arrived that 11Pay could not match to this order, or too late.
		// The order may have expired already. The seller is told once.
		if inv.AdditionalStatus == "Review" && o.Error != reviewNote {
			if err := s.closeOrder(ctx, o, "invalid", reviewNote); err != nil {
				return err
			}
			s.payNotice(o, "notify.order_review", 0)
			return nil
		}
		// A note about received money stays readable.
		return s.closeOrder(ctx, o, "invalid", o.Error)
	}
	return nil
}

const (
	userChars = "abcdefghjkmnpqrstuvwxyz23456789"
	passChars = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

// lineLang is the language of an order's new line: the customer's, else the
// panel's default.
func (s *Service) lineLang(ctx context.Context, o *store.Order) string {
	if o.CustomerID != nil {
		if c, err := s.st.CustomerByID(ctx, *o.CustomerID); err == nil {
			return s.b.Resolve(c.Lang)
		}
	}
	return s.b.Default()
}

// newLine builds the line of a shop order.
func (s *Service) newLine(ctx context.Context, o *store.Order) (*store.NewUser, error) {
	if o.LineKind == "restream" {
		if o.RestreamPackageID == nil {
			return nil, errors.New("the restream package of the order was deleted")
		}
		return s.restreamLine(ctx, o, *o.RestreamPackageID)
	}
	if o.PackageID == nil {
		return nil, errors.New("the package of the order was deleted")
	}
	pkg, err := s.st.PackageByID(ctx, *o.PackageID)
	if err != nil {
		return nil, errors.New("the package of the order was deleted")
	}
	pw := randomString(12, passChars)
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return nil, err
	}
	exp := time.Now().Add(time.Duration(o.Days) * 24 * time.Hour)
	if o.Months > 0 {
		exp = time.Now().AddDate(0, o.Months, 0)
	}
	note := "Shop " + o.Ref[:8]
	if o.Email != "" {
		note += " · " + o.Email
	}
	conns := pkg.MaxConnections
	if conns > 0 { // 0 = unlimited, whatever is added
		conns += o.ExtraConnections
	}
	nu := &store.NewUser{
		Username: randomString(10, userChars), PasswordHash: hash, PasswordEnc: s.box.Seal(pw), Status: "active",
		ExpDate: &exp, MaxConnections: conns, ExtraConnections: o.ExtraConnections, LangPreference: s.lineLang(ctx, o), PackageID: &pkg.ID,
		Notes: note, AdultMode: s.set.Get().DefaultAdultMode, BouquetIDs: pkg.BouquetIDs, Kind: o.LineKind,
		CustomerID: o.CustomerID,
	}
	if o.LineKind == "mag" {
		nu.Kind, nu.MACs = "mag", []string{o.MAC}
	}
	return nu, nil
}

// partial handles an invoice that expired with only part of the money
// (11Pay asks the buyer for the rest while the invoice is open). Nothing is
// delivered or booked: the amount is noted on the order and the team gets a
// notice to settle it with the buyer (grant credits by hand, or pay back).
func (s *Service) partial(ctx context.Context, c gateway, o *store.Order) error {
	paid, err := c.PaidCents(ctx, o.InvoiceID)
	if err != nil {
		return err
	}
	_ = s.st.SetOrderPaidCents(ctx, o.ID, paid)
	_ = s.closeOrder(ctx, o, "expired", "partially paid: "+FormatAmount(paid)+" / "+FormatAmount(o.AmountCents)+" "+o.Currency)
	s.payNotice(o, "notify.order_partial", paid)
	return nil
}

// payNotice tells the seller about an order paid with a different amount.
func (s *Service) payNotice(o *store.Order, key string, paid int) {
	s.tell(context.Background(), o, notify.LevelWarning, key, map[string]string{"order": o.Ref[:8], "what": o.Description,
		"paid": FormatAmount(paid) + " " + o.Currency, "amount": FormatAmount(o.AmountCents) + " " + o.Currency})
}

// tell informs the seller of an order: the team (notification channels) for
// the operator's orders, the selling account by e-mail for its own.
func (s *Service) tell(ctx context.Context, o *store.Order, level, key string, args map[string]string) {
	if o.SellerID == nil {
		s.notify.Notify(notify.Event{Type: notify.TypeBilling, Level: level, Key: key, Link: "/billing?tab=orders", Args: args,
			Dedupe: key + ":" + o.Ref})
		return
	}
	s.hooks.PublishFor(ctx, "order.notice", o.SellerID, func(full bool) any {
		return map[string]any{"notice": key, "order": orderEvent(o)(full)}
	})
	if a, err := s.st.AdminByID(ctx, *o.SellerID); err == nil {
		go s.notify.MailAccount(context.WithoutCancel(ctx), a, "mail.seller_order_subject", key, args, "/billing/sell?tab=orders")
	}
}

// notDelivered starts the note on an order that was paid but not delivered.
const notDelivered = "paid, but not delivered: "

// fulfil delivers a settled order (exactly once).
func (s *Service) fulfil(ctx context.Context, o *store.Order) error { return s.fulfilPaid(ctx, o, nil) }

// fulfilPaid delivers an order; paid is the money received when it differs
// from the order amount.
func (s *Service) fulfilPaid(ctx context.Context, o *store.Order, paidCents *int) error {
	var (
		paid *store.Order
		u    *store.User
		err  error
	)
	for try := 0; try < 3; try++ {
		var nu, addon *store.NewUser
		if o.Kind == "line" {
			if nu, err = s.newLine(ctx, o); err != nil {
				break
			}
			if o.AddonPackageID != nil {
				if addon, err = s.restreamLine(ctx, o, *o.AddonPackageID); err != nil {
					break
				}
			}
		}
		paid, u, err = s.st.FulfilOrder(ctx, o.ID, nu, paidCents, addon, s.pricingOf(ctx, o))
		// A taken username (unlikely) gets another try; a taken MAC does not.
		if !(errors.Is(err, store.ErrConflict) && o.Kind == "line" && o.LineKind != "mag") {
			break
		}
	}
	if errors.Is(err, store.ErrAlreadyPaid) {
		return nil
	}
	if err != nil {
		msg := err.Error()
		if errors.Is(err, store.ErrConflict) {
			msg = "MAC address already in use"
		}
		if errors.Is(err, store.ErrInsufficientCredits) {
			msg = "the seller has not enough credits – top up and confirm the order again"
		}
		if now, e := s.st.OrderByID(ctx, o.ID); e == nil && (o.Kind == "renew" || o.Kind == "line_addons") && now.UserID == nil {
			msg = "the line was deleted"
		}
		_ = s.st.SetOrderStatus(ctx, o.ID, "failed", notDelivered+msg)
		s.log.Error("log.billing_fulfil_failed", "order", o.Ref, "error", msg)
		s.tell(ctx, o, notify.LevelCritical, "notify.order_failed", map[string]string{"order": o.Ref[:8], "what": o.Description, "error": msg})
		return err
	}
	if paidCents != nil && *paidCents > o.AmountCents {
		s.payNotice(o, "notify.order_overpaid", *paidCents)
	}
	if paid.CouponOverLimit {
		s.log.Warn("log.billing_coupon_over_limit", "order", paid.Ref[:8], "coupon", paid.CouponCode)
	}
	for _, note := range strings.Split(paid.DeliveryNote, ",") {
		if code, cents, _ := strings.Cut(note, ":"); code != "" { // delivered; the seller may want to settle something with the buyer
			n, _ := strconv.Atoi(cents)
			s.tell(ctx, paid, notify.LevelWarning, "notify.order_note_"+code, map[string]string{"order": paid.Ref[:8], "what": paid.Description, "line": paid.Username,
				"amount": FormatAmount(n) + " " + paid.Currency})
		}
	}
	if u != nil && (o.Kind == "renew" || o.Kind == "line_addons") {
		_ = s.c.DropUser(ctx, u)
		s.c.FlushAccessCache(ctx)
	}
	who := paid.AccountName
	if who == "" {
		who = paid.Username
	}
	received := paid.AmountCents
	if paid.PaidCents != nil {
		received = *paid.PaidCents
	}
	s.log.Info("log.billing_paid", "order", paid.Ref[:8], "what", paid.Description, "amount", FormatAmount(received)+" "+paid.Currency, "who", who)
	s.tell(ctx, paid, notify.LevelInfo, "notify.payment", map[string]string{"amount": FormatAmount(received) + " " + paid.Currency,
		"what": paid.Description, "who": who})
	owner := paid.AccountID
	if u != nil {
		owner = u.OwnerID
	}
	s.hooks.PublishFor(ctx, "order.paid", owner, orderEvent(paid))
	s.publishLines(ctx, paid, u)
	s.rewardPaid(ctx, paid)
	if paid.StorefrontID != nil {
		// the A/B tests the buyer saw: one more order for each variant
		for test, variant := range paid.AB {
			_ = s.st.CountAB(ctx, *paid.StorefrontID, test, variant, 0, 0, 1)
		}
	}
	if paid.Kind == "line" && paid.Email != "" && u != nil {
		go s.mailLine(context.WithoutCancel(ctx), paid, u)
	}
	return nil
}

// publishLines emits the line events of a delivered order, as they come when
// the team creates or extends a line.
func (s *Service) publishLines(ctx context.Context, o *store.Order, u *store.User) {
	if s.hooks == nil {
		return
	}
	event := map[string]string{"line": "line.created", "renew": "line.extended", "line_addons": "line.updated"}[o.Kind]
	if strings.Contains(o.DeliveryNote, store.NoteNeverExpires) { // paid, but there was nothing to extend
		event = ""
	}
	// the order of the line: its reference, for a receiver that may not read
	// line passwords its number
	with := func(u *store.User) func(full bool) any {
		return func(full bool) any {
			data := webhooks.LineData(u)
			if o.Kind == "renew" || o.Kind == "line_addons" { // the line's add-ons, as the panel's own events of a line carry them
				ids := []int{}
				if m, err := s.st.AddonIDs(ctx, []int64{u.ID}); err == nil && m[u.ID] != nil {
					ids = m[u.ID]
				}
				data["addon_ids"] = ids
			}
			if data["order"] = o.Ref; !full {
				data["order"] = o.WithoutAccess().Ref
			}
			return data
		}
	}
	if u != nil && event != "" {
		s.hooks.PublishFor(ctx, event, u.OwnerID, with(u))
	}
	if o.AddonUserID == nil {
		return
	}
	if add, err := s.st.UserByID(ctx, *o.AddonUserID); err == nil { // the restream line bought with it
		s.hooks.PublishFor(ctx, "line.created", add.OwnerID, with(add))
	}
}

// 11Pay orders are checked every minute while they are new, every hour while
// they stay open after that, and closed in the end: what they hold (a coupon,
// reward balance) is free again. A payment that arrives later still counts:
// 11Pay reports it.
const (
	freshOrders = 72 * time.Hour
	openOrders  = 30 * 24 * time.Hour
	giveUp      = openOrders + 7*24*time.Hour // also when 11Pay does not answer
)

func (s *Service) checkOld(ctx context.Context, check func(context.Context, *store.Order) error) {
	now := time.Now()
	list, err := s.st.OldPendingOrders(ctx, now.Add(-freshOrders))
	if err != nil {
		return
	}
	for i := range list {
		o := &list[i]
		err := check(ctx, o)
		if ctx.Err() != nil {
			return
		}
		gone := errors.Is(err, ErrNotConfigured) // its connection is not there any more
		if err != nil && !gone {
			s.log.Warn("log.billing_check_failed", "order", o.Ref, "error", err.Error())
		}
		age := now.Sub(o.CreatedAt)
		if age < openOrders || err != nil && !gone && age < giveUp {
			continue
		}
		if cur, err := s.st.OrderByID(ctx, o.ID); err == nil && cur.Status == "pending" {
			_ = s.closeOrder(ctx, cur, "expired", "not paid within 30 days")
		}
	}
}

// Run checks pending orders every minute (payments arrive also when a
// webhook was missed or there is none).
func (s *Service) Run(ctx context.Context) {
	var lastReminders time.Time
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if time.Since(lastReminders) > time.Hour {
			lastReminders = time.Now()
			if err := s.closeUnpaidManual(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("log.request_failed", "method", "", "path", "unpaid manual orders", "error", err.Error())
			}
			if s.oldCheck.CompareAndSwap(false, true) { // beside the loop: many old orders do not hold up new ones
				go func() {
					defer s.oldCheck.Store(false)
					s.checkOld(ctx, s.check)
				}()
			}
			s.sendReminders(ctx)
			s.recoverCheckouts(ctx)
			if cfg := s.Rewards(ctx); cfg.Enabled && cfg.ExpireDays > 0 {
				_, _ = s.st.ExpireRewards(ctx, cfg.ExpireDays)
			}
			// exchange rates: when they are due (12 or 24 h), only when a currency takes them
			if _, err := s.RefreshRates(ctx, false); err != nil && !errors.Is(err, errNoLive) && ctx.Err() == nil {
				s.log.Warn("log.fx_failed", "error", err.Error())
			}
		}
		if err := s.st.RecoverInvoiceStarts(ctx); err != nil {
			s.log.Warn("log.billing_invoice_failed", "order", "pending", "error", err.Error())
		}
		list, err := s.st.PendingOrders(ctx, time.Now().Add(-freshOrders))
		if err != nil {
			continue
		}
		for i := range list {
			if err := s.check(ctx, &list[i]); err != nil && ctx.Err() == nil && !errors.Is(err, ErrNotConfigured) {
				s.log.Warn("log.billing_check_failed", "order", list[i].Ref, "error", err.Error())
			}
		}
	}
}

// FormatAmount turns cents into "12.34".
func FormatAmount(cents int) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

var shopColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// SetTemplates gives the shop the e-mail templates (internal/mailtpl).
func (s *Service) SetTemplates(t *mailtpl.Service) { s.tpl = t }

// sendTemplate: one of the panel's e-mail templates; false when there are none (the caller sends the plain text).
func (s *Service) sendTemplate(ctx context.Context, key, lang, to string, vals map[string]string) (bool, error) {
	if s.tpl == nil {
		return false, nil
	}
	if vals["account.url"] == "" {
		vals["account.url"] = s.webURL() + "/account"
	}
	msg, err := s.tpl.Message(ctx, key, lang, to, vals)
	if err != nil {
		return true, err
	}
	if vals["brand.name"] != "" {
		msg.FromName = vals["brand.name"] // a storefront writes under its own name
	}
	return true, s.mail.Send(ctx, msg)
}
