// Package billing takes payments through BTCPay Server: resellers buy credit
// packs, customers of the operator's own lines renew them in the customer
// area, and new customers buy a line in the shop.
//
// Every payment is an order with a BTCPay invoice. An order is delivered
// exactly once, in one database transaction, when BTCPay reports the invoice
// as settled – through the webhook, or the check that runs every minute and
// whenever the buyer looks at the order (so payments also arrive without a
// public webhook URL). Amounts are always taken from the panel's prices,
// never from the request.
package billing

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/mailtpl"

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
// method ("btcpay" or "manual"; "" = btcpay when set up, else manual).
type Pay struct {
	UseRewards bool   // pay part of the order from the customer's reward balance
	Coupon     string `json:"coupon"`
	Method     string `json:"method"`
}

// WebhookPath is where BTCPay delivers invoice events.
const WebhookPath = "/api/billing/btcpay/webhook"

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

	publicURL string // https://panel.example.com (webhook, links in mails)
	hc        *http.Client
	sellerHC  *http.Client // resellers' BTCPay: no private addresses, no redirects

	checked sync.Map // order id -> last check (unix seconds), throttles checks on page polls

	fronts *storefront.Resolver // the storefronts (nil: the one shop of before)
	rates  RatesSource          // live exchange rates (nil: the public sources, fxrates)
	// emailCheck: is a customer's e-mail fit for a free trial (the panel's own
	// throwaway-address lists; nil: no check)
	emailCheck func(ctx context.Context, email string) error
}

// SetEmailCheck: free trials only for e-mail addresses this accepts.
func (s *Service) SetEmailCheck(f func(ctx context.Context, email string) error) { s.emailCheck = f }

func New(st *store.Store, c *cache.Cache, box *secure.Box, set *settings.Service, b *i18n.Bundle, log *i18n.Logger,
	mail *mailer.Mailer, publicURL string) *Service {
	return &Service{st: st, c: c, box: box, set: set, b: b, log: log, mail: mail,
		publicURL: strings.TrimRight(publicURL, "/"), hc: newHTTPClient(),
		sellerHC: webhooks.GuardedClient(20 * time.Second)}
}

// serverName is the panel's name (Settings › General).
func (s *Service) serverName() string {
	if s.set == nil {
		return "IPTVOS"
	}
	return s.set.Get().ServerName
}

func (s *Service) SetNotifier(n *notify.Service) { s.notify = n }

// SetWebhooks emits order events to the API webhooks.
func (s *Service) SetWebhooks(h *webhooks.Service) { s.hooks = h }

// OrderData is the payload of order events.
func OrderData(o *store.Order) map[string]any {
	return map[string]any{
		"id": o.ID, "ref": o.Ref, "kind": o.Kind, "status": o.Status, "method": o.Method, "description": o.Description,
		"amount_cents": o.AmountCents, "discount_cents": o.DiscountCents, "currency": o.Currency, "coupon": o.CouponCode,
		"account_id": o.AccountID, "customer_id": o.CustomerID, "user_id": o.UserID, "credits": o.Credits, "days": o.Days,
		"created_at": o.CreatedAt, "paid_at": o.PaidAt,
	}
}

// WebhookURL is the address BTCPay calls ("" without a public https URL).
func (s *Service) WebhookURL() string { return s.WebhookURLFor(nil) }

// WebhookURLFor is the webhook address of a seller's store (nil = the operator).
func (s *Service) WebhookURLFor(seller *int64) string {
	if !strings.HasPrefix(s.publicURL, "https://") {
		return ""
	}
	if seller != nil {
		return s.publicURL + WebhookPath + "/" + strconv.FormatInt(*seller, 10)
	}
	return s.publicURL + WebhookPath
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

// clientFor returns the payment server connection of a seller's setup.
func (s *Service) clientFor(ctx context.Context, seller *int64) (gateway, *store.BillingConfig, error) {
	cfg, err := s.configFor(ctx, seller)
	if err != nil {
		return nil, nil, err
	}
	if cfg.ServerURL == "" || cfg.StoreID == "" || cfg.APIKeyEnc == "" {
		return nil, cfg, ErrNotConfigured
	}
	if _, err := serverURL(cfg.ServerURL, seller != nil); err != nil {
		return nil, cfg, err
	}
	key, err := s.box.Open(cfg.APIKeyEnc)
	if err != nil {
		return nil, cfg, err
	}
	hc := s.hc
	if seller != nil {
		hc = s.sellerHC
	}
	return &btcpay{base: cfg.ServerURL, store: cfg.StoreID, key: key, hc: hc}, cfg, nil
}

// webLink reports whether raw is an absolute http(s) URL.
func webLink(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

// serverURL normalises a BTCPay address: http(s), no user info, query or
// fragment (the API path is appended to it). A reseller's store must be on
// a public host; the operator's may run next to the panel.
func serverURL(raw string, seller bool) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
		u.User != nil || strings.ContainsAny(raw, "?#") {
		return "", &InputError{"server_url must be an http(s) URL without query or fragment"}
	}
	if seller && !webhooks.ValidURL(raw) {
		return "", &InputError{"server_url must be a public address"}
	}
	return raw, nil
}

// Offer is what the buyer may pay for right now.
type Offer struct {
	Currency       string `json:"currency"`
	CreditsEnabled bool   `json:"credits_enabled"`
	RenewEnabled   bool   `json:"renew_enabled"`
	ShopEnabled    bool   `json:"shop_enabled"`
	ShopInfo       string `json:"shop_info"`
	SignupEnabled  bool   `json:"signup_enabled"`
	// Payment methods: BTCPay (crypto) and/or manual payment.
	Pay11         bool   `json:"pay11"`
	BTCPay        bool   `json:"btcpay"`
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
// BTCPay is set up nor manual payments are allowed.
func (s *Service) Offer(ctx context.Context) Offer { return s.OfferFor(ctx, nil) }

// OfferFor is the offer of a seller (nil = the operator). A reseller account
// only sells credits, without coupons.
func (s *Service) OfferFor(ctx context.Context, seller *int64) Offer {
	return s.offerCurrency(ctx, seller, "")
}

func (s *Service) offerCurrency(ctx context.Context, seller *int64, currency string) Offer {
	_, cfg, err := s.clientFor(ctx, seller)
	if cfg == nil {
		return Offer{Currency: "EUR"}
	}
	if currency == "" {
		currency = cfg.Currency
	}
	if seller != nil {
		o := Offer{Currency: currency, Pay11: len(currency) == 3 && s.pay11Available(ctx, seller), BTCPay: err == nil && !cfg.BTCPayPaused, Manual: cfg.ManualEnabled}
		if o.Pay11 || o.BTCPay || o.Manual {
			o.CreditsEnabled = cfg.CreditsEnabled
			if o.Manual {
				o.ManualInfo = cfg.ManualInfo
			}
		}
		return o
	}
	o := Offer{Currency: currency, SignupEnabled: cfg.SignupEnabled, Pay11: len(currency) == 3 && s.pay11Available(ctx, seller), BTCPay: err == nil && !cfg.BTCPayPaused, Manual: cfg.ManualEnabled}
	if !o.Pay11 && !o.BTCPay && !o.Manual {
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
	HasAPIKey  bool   `json:"has_api_key"`
	WebhookURL string `json:"webhook_url"` // "" = no public https URL: payments are checked every minute
}

func (s *Service) Setup(ctx context.Context) (*Setup, error) { return s.SetupFor(ctx, nil) }

// SetupFor is the setup of a seller (nil = the operator).
func (s *Service) SetupFor(ctx context.Context, seller *int64) (*Setup, error) {
	cfg, err := s.configFor(ctx, seller)
	if err != nil {
		return nil, err
	}
	return &Setup{Pay11: len(cfg.Currency) == 3 && s.pay11Available(ctx, seller), BillingConfig: *cfg, HasAPIKey: cfg.APIKeyEnc != "", WebhookURL: s.WebhookURLFor(seller)}, nil
}

type SetupInput struct {
	ServerURL      string  `json:"server_url"`
	StoreID        string  `json:"store_id"`
	APIKey         *string `json:"api_key"` // nil = keep
	Currency       string  `json:"currency"`
	CreditsEnabled bool    `json:"credits_enabled"`
	RenewEnabled   bool    `json:"renew_enabled"`
	ShopEnabled    bool    `json:"shop_enabled"`
	ShopInfo       string  `json:"shop_info"`
	SignupEnabled  bool    `json:"signup_enabled"`
	ManualEnabled  bool    `json:"manual_enabled"`
	ManualInfo     string  `json:"manual_info"`
	ReminderDays   int     `json:"reminder_days"`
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

// CheckResult tells whether the panel can talk to BTCPay.
type CheckResult struct {
	OK        bool   `json:"ok"`
	StoreName string `json:"store_name,omitempty"`
	Error     string `json:"error,omitempty"`
	Webhook   string `json:"webhook"` // ok | no_public_url | <error>
}

var currencyRe = regexp.MustCompile(`^[A-Z]{3,4}$`)

// InputError is a validation problem with the setup.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// SaveSetup stores the setup, checks the connection and (re)creates the webhook.
func (s *Service) SaveSetup(ctx context.Context, in SetupInput) (*Setup, *CheckResult, error) {
	return s.SaveSetupFor(ctx, nil, in)
}

// SaveSetupFor saves the setup of a seller (nil = the operator; a reseller
// account keeps only its store, currency, credits and manual payment).
func (s *Service) SaveSetupFor(ctx context.Context, seller *int64, in SetupInput) (*Setup, *CheckResult, error) {
	srv, err := serverURL(in.ServerURL, seller != nil)
	if err != nil {
		return nil, nil, err
	}
	in.ServerURL = srv
	in.StoreID = strings.TrimSpace(in.StoreID)
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	if in.Currency == "" {
		in.Currency = "EUR"
	}
	if !currencyRe.MatchString(in.Currency) {
		return nil, nil, &InputError{"currency must be a code like EUR"}
	}
	if len(in.ShopInfo) > 4000 || len(in.StoreID) > 100 || len(in.ManualInfo) > 4000 {
		return nil, nil, &InputError{"text too long"}
	}
	old, err := s.configFor(ctx, seller)
	if err != nil {
		return nil, nil, err
	}
	cfg := *old
	cfg.ServerURL, cfg.StoreID, cfg.Currency = in.ServerURL, in.StoreID, in.Currency
	cfg.CreditsEnabled, cfg.RenewEnabled, cfg.ShopEnabled, cfg.ShopInfo = in.CreditsEnabled, in.RenewEnabled, in.ShopEnabled, strings.TrimSpace(in.ShopInfo)
	cfg.SignupEnabled = in.SignupEnabled
	cfg.ManualEnabled, cfg.ManualInfo = in.ManualEnabled, strings.TrimSpace(in.ManualInfo)
	if in.ReminderDays < 0 || in.ReminderDays > 30 {
		return nil, nil, &InputError{"reminder_days must be 0-30"}
	}
	cfg.ReminderDays = in.ReminderDays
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
				return nil, nil, &InputError{"shop_color must be #rrggbb"}
			}
			cfg.ShopColor = c
		}
		if len(cfg.ShopHeadline) > 200 || len(cfg.ShopSubline) > 500 || len(cfg.ShopTrust) > 2000 {
			return nil, nil, &InputError{"shop texts too long"}
		}
		if in.ShopFAQ != nil {
			faq := []store.ShopFAQ{}
			for _, f := range in.ShopFAQ {
				f.Q, f.A = strings.TrimSpace(f.Q), strings.TrimSpace(f.A)
				if f.Q == "" || f.A == "" {
					continue
				}
				if len(f.Q) > 300 || len(f.A) > 3000 {
					return nil, nil, &InputError{"FAQ entry too long"}
				}
				faq = append(faq, f)
			}
			if len(faq) > 30 {
				return nil, nil, &InputError{"at most 30 FAQ entries"}
			}
			cfg.ShopFAQ = faq
		}
		cfg.RestreamEnabled = in.RestreamEnabled
		if in.ShopTranslations != nil {
			for lang, t := range in.ShopTranslations {
				if len(lang) > 8 || len(t.Headline) > 200 || len(t.Subline) > 500 || len(t.Trust) > 2000 || len(t.FAQ) > 30 {
					return nil, nil, &InputError{"shop_translations: too long"}
				}
			}
			cfg.ShopTranslations = in.ShopTranslations
		}
	}
	if in.APIKey != nil {
		cfg.APIKeyEnc = ""
		if k := strings.TrimSpace(*in.APIKey); k != "" {
			cfg.APIKeyEnc = s.box.Seal(k)
		}
	}
	moved := cfg.ServerURL != old.ServerURL || cfg.StoreID != old.StoreID || in.APIKey != nil
	if moved && old.WebhookID != "" {
		// Remove the webhook from the old store (best effort).
		if c, _, err := s.clientFor(ctx, seller); err == nil {
			_ = c.DeleteWebhook(ctx, old.WebhookID)
		}
		cfg.WebhookID, cfg.WebhookSecretEnc = "", ""
	}
	if err := s.saveConfig(ctx, seller, &cfg); err != nil {
		return nil, nil, err
	}
	res := s.CheckFor(ctx, seller)
	setup, err := s.SetupFor(ctx, seller)
	return setup, res, err
}

// Check tests the connection and creates the webhook when it is missing.
func (s *Service) Check(ctx context.Context) *CheckResult { return s.CheckFor(ctx, nil) }

// CheckFor checks the store of a seller (nil = the operator).
func (s *Service) CheckFor(ctx context.Context, seller *int64) *CheckResult {
	res := &CheckResult{Webhook: "no_public_url"}
	if seller != nil {
		if cfg, err := s.configFor(ctx, seller); err == nil && cfg.ServerURL == "" && cfg.APIKeyEnc == "" {
			res.Error = "not set up"
			return res
		}
	}
	c, cfg, err := s.clientFor(ctx, seller)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	name, err := c.StoreName(ctx)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.OK, res.StoreName = true, name
	hook := s.WebhookURLFor(seller)
	if hook == "" {
		return res
	}
	if cfg.WebhookID != "" {
		res.Webhook = "ok"
		return res
	}
	secret := randomToken(24)
	id, err := c.CreateWebhook(ctx, hook, secret)
	if err != nil {
		res.Webhook = err.Error()
		return res
	}
	cfg.WebhookID, cfg.WebhookSecretEnc = id, s.box.Seal(secret)
	if err := s.saveConfig(ctx, seller, cfg); err != nil {
		res.Webhook = err.Error()
		return res
	}
	res.Webhook = "ok"
	return res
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

// open applies the coupon, stores the order and – for BTCPay – creates its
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
	if err := s.applyCoupon(ctx, o, scope, pay.Coupon); err != nil {
		return nil, err
	}
	method := pay.Method
	if method == "" {
		method = "btcpay"
		if !off.BTCPay && off.Pay11 {
			method = "11pay"
		} else if !off.BTCPay {
			method = "manual"
		}
	}
	if (method == "11pay" && !off.Pay11) || (method == "btcpay" && !off.BTCPay) || (method == "manual" && !off.Manual) || (method != "btcpay" && method != "manual" && method != "11pay") {
		return nil, ErrMethod
	}
	cfg, err := s.configFor(ctx, o.SellerID)
	if err != nil {
		return nil, err
	}
	if o.Currency == "" {
		o.Currency = cfg.Currency
	}
	// The reward balance is the operator's, in the base currency.
	if pay.UseRewards && o.SellerID == nil && o.Currency == cfg.Currency {
		o.RewardCents = s.rewardSpend(ctx, o.CustomerID, o.AmountCents)
		o.AmountCents -= o.RewardCents
	}
	if o.AmountCents == 0 {
		method = "free"
	}
	// Check the connection first: a payment that cannot start leaves no order.
	var c gateway
	switch method {
	case "11pay":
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
	case "btcpay":
		if c, _, err = s.clientFor(ctx, o.SellerID); err != nil {
			return nil, err
		}
	}
	o.Ref, o.Method = randomToken(18), method
	o, err = s.st.CreateOrder(ctx, o)
	if errors.Is(err, store.ErrCouponUnavailable) {
		return nil, ErrCoupon
	}
	if errors.Is(err, store.ErrBTCPayPaused) {
		return nil, ErrMethod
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
		s.hooks.Publish(ctx, "order.pending", o.AccountID, OrderData(o))
		s.tell(ctx, o, notify.LevelInfo, "notify.manual_order", map[string]string{"order": o.Ref[:8], "what": o.Description,
			"amount": FormatAmount(o.AmountCents) + " " + o.Currency, "buyer": o.AccountName})
		return o, nil
	}
	inv, err := c.CreateInvoice(ctx, o.AmountCents, o.Currency, o.Ref, o.Description, o.Email, redirect(o.Ref))
	if err != nil && method == "11pay" {
		err = errPay11 // never store or show the server's own words
	}
	if err != nil {
		_ = s.closeOrder(ctx, o, "failed", err.Error())
		s.log.Warn("log.billing_invoice_failed", "order", o.Ref, "error", err.Error())
		return nil, err
	}
	// The buyer's browser is sent to the link: web addresses only.
	if !webLink(inv.CheckoutLink) || method == "11pay" && !strings.HasPrefix(inv.CheckoutLink, "https://") {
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

// CheckOrder asks BTCPay about a pending order (throttled to once per 5 s).
func (s *Service) CheckOrder(ctx context.Context, o *store.Order) *store.Order {
	if o.Status == "paid" || o.InvoiceID == "" || o.Status == "failed" {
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
		return ErrNotOffered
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
	nu := &store.NewUser{
		Username: randomString(10, userChars), PasswordHash: hash, PasswordEnc: s.box.Seal(pw), Status: "active",
		ExpDate: &exp, MaxConnections: pkg.MaxConnections + o.ExtraConnections, ExtraConnections: o.ExtraConnections, LangPreference: s.b.Default(), PackageID: &pkg.ID,
		Notes: note, AdultMode: s.set.Get().DefaultAdultMode, BouquetIDs: pkg.BouquetIDs, Kind: o.LineKind,
		CustomerID: o.CustomerID,
	}
	if o.LineKind == "mag" {
		nu.Kind, nu.MACs = "mag", []string{o.MAC}
	}
	return nu, nil
}

// partial handles an invoice that expired with only part of the money
// (BTCPay asks the buyer for the rest while the invoice is open). Nothing is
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
	s.hooks.Publish(ctx, "order.notice", o.SellerID, map[string]any{"notice": key, "order": OrderData(o)})
	if a, err := s.st.AdminByID(ctx, *o.SellerID); err == nil {
		go s.notify.MailAccount(context.WithoutCancel(ctx), a, "mail.seller_order_subject", key, args, "/billing/sell?tab=orders")
	}
}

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
		paid, u, err = s.st.FulfilOrder(ctx, o.ID, nu, paidCents, addon)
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
		_ = s.st.SetOrderStatus(ctx, o.ID, "failed", "paid, but not delivered: "+msg)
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
	if u != nil && o.Kind == "renew" {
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
	s.hooks.Publish(ctx, "order.paid", owner, OrderData(paid))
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
			s.sendReminders(ctx)
			s.recoverCheckouts(ctx)
			if cfg := s.Rewards(ctx); cfg.Enabled && cfg.ExpireDays > 0 {
				_, _ = s.st.ExpireRewards(ctx, cfg.ExpireDays)
			}
			// live exchange rates: once a day, only when a currency takes them
			if _, err := s.RefreshRates(ctx, false); err != nil && !errors.Is(err, errNoLive) && ctx.Err() == nil {
				s.log.Warn("log.fx_failed", "error", err.Error())
			}
		}
		if err := s.st.RecoverInvoiceStarts(ctx); err != nil {
			s.log.Warn("log.billing_invoice_failed", "order", "pending", "error", err.Error())
		}
		list, err := s.st.PendingOrders(ctx, time.Now().Add(-72*time.Hour))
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

// Webhook receives BTCPay events of the operator's store; SellerWebhook
// those of a reseller account's store. The signature is checked, and the
// invoice is read back from BTCPay before anything is delivered.
func (s *Service) Webhook(w http.ResponseWriter, r *http.Request) { s.webhook(w, r, nil) }

func (s *Service) SellerWebhook(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("seller"), 10, 64)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	s.webhook(w, r, &id)
}

func (s *Service) webhook(w http.ResponseWriter, r *http.Request, seller *int64) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	cfg, err := s.configFor(r.Context(), seller)
	if err != nil || cfg.WebhookSecretEnc == "" {
		http.Error(w, "not configured", http.StatusNotFound)
		return
	}
	secret, err := s.box.Open(cfg.WebhookSecretEnc)
	if err != nil || !validSignature(secret, body, r.Header.Get("BTCPay-Sig")) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	var ev struct {
		Type      string `json:"type"`
		InvoiceID string `json:"invoiceId"`
	}
	_ = json.Unmarshal(body, &ev)
	if ev.InvoiceID != "" {
		if o, err := s.st.OrderByInvoice(r.Context(), seller, ev.InvoiceID); err == nil {
			if err := s.check(r.Context(), o); err != nil {
				s.log.Warn("log.billing_check_failed", "order", o.Ref, "error", err.Error())
				http.Error(w, "retry", http.StatusServiceUnavailable) // BTCPay redelivers
				return
			}
		}
	}
	w.WriteHeader(http.StatusOK)
}

var shopColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// SetTemplates gives the shop the e-mail templates (internal/mailtpl).
func (s *Service) SetTemplates(t *mailtpl.Service) { s.tpl = t }

// sendTemplate: one of the panel's e-mail templates; false when there are none (the caller sends the plain text).
func (s *Service) sendTemplate(ctx context.Context, key, lang, to string, vals map[string]string) (bool, error) {
	if s.tpl == nil {
		return false, nil
	}
	if vals["account.url"] == "" {
		vals["account.url"] = s.publicURL + "/account"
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
