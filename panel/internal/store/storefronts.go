package store

import (
	"context"
	"encoding/json"
	"strconv"
	"time"
)

// A storefront is one branded shop of the panel: its own domains, theme,
// languages, currency, pages and prices (migration 0126). The operator's
// have no owner; a reseller's sells that reseller's lines through its own
// payment setup. Exactly one – the shop of before – is the default: requests
// on a host that belongs to no storefront get it.

// StorefrontCurrencies are the currencies a storefront can sell in (besides
// the panel's base currency, whatever that is).
var StorefrontCurrencies = []string{"EUR", "USD", "GBP", "CAD", "AUD", "CHF", "TRY"}

// StorefrontThemes are the theme presets (internal/storefront/themes).
var StorefrontThemes = []string{"cinema", "clean", "bold", "minimal", "sports", "clarity"}

// SFLegal: the legal links of a storefront and the refund line of the checkout.
type SFLegal struct {
	TermsURL   string            `json:"terms_url,omitempty"`
	PrivacyURL string            `json:"privacy_url,omitempty"`
	ImprintURL string            `json:"imprint_url,omitempty"`
	Refund     map[string]string `json:"refund,omitempty"` // per language
}

// SFSupport: how its customers reach the shop.
type SFSupport struct {
	Email    string            `json:"email,omitempty"`
	Telegram string            `json:"telegram,omitempty"` // user or channel name, without @
	WhatsApp string            `json:"whatsapp,omitempty"` // number in international form, digits only
	Hours    map[string]string `json:"hours,omitempty"`    // per language
	Text     string            `json:"text,omitempty"`     // the support line of the reseller brand of before
}

// SFSEO: site-wide search engine texts (pages may set their own).
type SFSEO struct {
	Title       map[string]string `json:"title,omitempty"`
	Description map[string]string `json:"description,omitempty"`
}

// SFOptions: the shop options of before (sections, checkout, announcement,
// recovery) per storefront, and how orders may be placed by message.
type SFOptions struct {
	ShopOptions
	// OrderVia: "Order by WhatsApp / Telegram" next to (extra) or instead of
	// (only) the checkout, or the checkout of another shop (external).
	OrderVia struct {
		Mode     string     `json:"mode,omitempty"` // "" = off | extra | only | external
		WhatsApp bool       `json:"whatsapp,omitempty"`
		Telegram bool       `json:"telegram,omitempty"`
		External SFExternal `json:"external"`
	} `json:"order_via"`
	Reviews bool `json:"reviews,omitempty"` // ask buyers for a review by e-mail
	// TrialPopup: a card offering the free trial on the storefront's pages,
	// once per visit (only while the storefront offers a trial).
	TrialPopup struct {
		On    bool              `json:"on,omitempty"`
		Delay int               `json:"delay,omitempty"` // seconds before it opens, 10-120
		Title map[string]string `json:"title,omitempty"` // per language ("" = the pages' own)
		Text  map[string]string `json:"text,omitempty"`
	} `json:"trial_popup"`
	// Trial: the rules of the storefront's free trial (its packages:
	// TrialPackageIDs). One per customer account always; IPDays: one per IP
	// address within this many days (0 = DefaultTrialIPDays).
	Trial struct {
		IPDays int `json:"ip_days,omitempty"`
	} `json:"trial"`
}

// DefaultTrialIPDays: one free trial per IP address within this many days.
const DefaultTrialIPDays = 30

// TrialIPDays is how long an IP address waits for another free trial here.
func (f *Storefront) TrialIPDays() int {
	if f == nil || f.Options.Trial.IPDays <= 0 {
		return DefaultTrialIPDays
	}
	return f.Options.Trial.IPDays
}

// SFExternal: the storefront sells through another shop (e.g. WHMCS): its
// plans link to that shop's cart instead of the checkout. A package without
// an address of its own takes the storefront's; without either it is not
// shown. That shop bills every line of the storefront: the panel takes no
// money there (renewals, package changes, extras, restream), only its free
// trials can stay here.
type SFExternal struct {
	URL      string            `json:"url,omitempty"`      // for every package without its own
	Packages map[string]string `json:"packages,omitempty"` // package id -> its order address
	// RenewURL: where customers renew and manage their lines (the other
	// shop's client area).
	RenewURL string `json:"renew_url,omitempty"`
	// PanelTrials: the free trials stay on the panel; off, the trial links
	// to the trial package's own address (without one there is no trial).
	PanelTrials bool `json:"panel_trials,omitempty"`
	// PanelLogin: whether customers may still sign in to the panel's
	// customer area: readonly (also "") or off.
	PanelLogin string `json:"panel_login,omitempty"`
}

// Values of SFExternal.PanelLogin.
const (
	PanelLoginReadonly = "readonly" // lines, access data and devices; no payments
	PanelLoginOff      = "off"      // no sign-in: customers use the other shop's client area
)

// OrderURL is where a package is ordered ("" = not sold).
func (e *SFExternal) OrderURL(packageID int) string {
	if u := e.Packages[strconv.Itoa(packageID)]; u != "" {
		return u
	}
	return e.URL
}

// Hides reports whether a package is left out of the storefront: it has no
// order address in the other shop.
func (e *SFExternal) Hides(packageID int) bool { return e.OrderURL(packageID) == "" }

// ManageURL is where customers manage their lines in the other shop: the
// client area, else the shop itself ("" = neither is set).
func (e *SFExternal) ManageURL() string {
	if e.RenewURL != "" {
		return e.RenewURL
	}
	return e.URL
}

// LoginOff reports whether the customer area is closed to the storefront's customers.
func (e *SFExternal) LoginOff() bool { return e.PanelLogin == PanelLoginOff }

// TrialsHere reports whether the free trials are asked for on the panel: a
// trial needs a customer account, so not where the customer area is closed.
func (e *SFExternal) TrialsHere() bool { return e.PanelTrials && !e.LoginOff() }

// TrialURL is where the trial is asked for when trials leave the panel: the
// address of the first trial package that has one ("" = no trial).
func (e *SFExternal) TrialURL(trialIDs []int) string {
	for _, id := range trialIDs {
		if u := e.Packages[strconv.Itoa(id)]; u != "" {
			return u
		}
	}
	return ""
}

// ExternalShopSetting: whether resellers' storefronts may sell through
// another shop ("1", the default, or "0"; the operator's own always may).
const ExternalShopSetting = "storefront_external_resellers"

// ExternalShopForResellers reads ExternalShopSetting.
func (s *Store) ExternalShopForResellers(ctx context.Context) bool {
	v, err := s.Setting(ctx, ExternalShopSetting, "1")
	return err == nil && v != "0"
}

// SFAudience: who the shop is for (asked by the wizard; orders the sample sections).
type SFAudience struct {
	Country string `json:"country,omitempty"` // ISO code
	Focus   string `json:"focus,omitempty"`   // "" | sports | movies | family | expats
	// Tone: the voice its texts are written in ("" = friendly | formal | short).
	Tone string `json:"tone,omitempty"`
}

// SFReason is one finding of the distinctness check.
type SFReason struct {
	Code   string `json:"code"`              // text_overlap | same_title | sample_text | same_look | same_identity | thin | same_structure
	Page   string `json:"page,omitempty"`    // page path ("" = home)
	Sect   string `json:"section,omitempty"` // section id
	Other  string `json:"other,omitempty"`   // the other storefront's name
	Detail string `json:"detail,omitempty"`
	Block  bool   `json:"block"` // true = stops publishing; false = a warning
}

// SFDistinct: the last distinctness check of a storefront.
type SFDistinct struct {
	Score     int        `json:"score"` // 0-100, 100 = nothing in common
	Passed    bool       `json:"passed"`
	Reasons   []SFReason `json:"reasons"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
}

type Storefront struct {
	ID          int64             `json:"id"`
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	OwnerID     *int64            `json:"owner_id"`
	Status      string            `json:"status"` // draft | published | disabled
	IsDefault   bool              `json:"is_default"`
	IsTemplate  bool              `json:"is_template"`
	Landing     string            `json:"landing"` // spa | ssr
	ThemeID     string            `json:"theme_id"`
	Tokens      map[string]string `json:"tokens"`
	Logo        string            `json:"logo"`
	LogoDark    string            `json:"logo_dark"`
	Favicon     string            `json:"favicon"`
	OGImage     string            `json:"og_image"`
	DefaultLang string            `json:"default_lang"`
	Langs       []string          `json:"langs"`
	Currency    string            `json:"currency"`
	// What it sells (empty = everything in the shop).
	PackageIDs         []int `json:"package_ids"`
	RestreamPackageIDs []int `json:"restream_package_ids"`
	CategoryIDs        []int `json:"category_ids"`
	TrialPackageIDs    []int `json:"trial_package_ids"`
	// Prices: the operator's storefronts adjust the panel's prices by a
	// percentage; Periods are the periods each package is sold for, each
	// with its own price or the automatic one (periods.go).
	PriceAdjustPct int                 `json:"price_adjust_pct"`
	Periods        SFOfferPeriods      `json:"periods"`
	PayMethods     []string            `json:"pay_methods"`
	Legal          SFLegal             `json:"legal"`
	Support        SFSupport           `json:"support"`
	SEO            SFSEO               `json:"seo"`
	Options        SFOptions           `json:"options"`
	Translations   map[string]ShopText `json:"translations"`
	Audience       SFAudience          `json:"audience"`
	Distinct       SFDistinct          `json:"distinct"`
	CopiedFrom     *int64              `json:"copied_from"`
	DisabledAt     *time.Time          `json:"disabled_at"`
	DisabledBy     *int64              `json:"disabled_by"`
	CreatedAt      time.Time           `json:"created_at"`
	UpdatedAt      time.Time           `json:"updated_at"`
	PublishedAt    *time.Time          `json:"published_at"`
	// For lists:
	OwnerName   string   `json:"owner_name"`
	Hosts       []string `json:"hosts"`        // its enabled domains
	PrimaryHost string   `json:"primary_host"` // the main address ("" = none yet)
}

// Text returns a storefront text in lang, falling back to its default language.
func (f *Storefront) Text(m map[string]string, lang string) string {
	if v := m[lang]; v != "" {
		return v
	}
	if v := m[f.DefaultLang]; v != "" {
		return v
	}
	return m["en"]
}

// HasLang reports whether the storefront is offered in lang.
func (f *Storefront) HasLang(lang string) bool {
	for _, l := range f.Langs {
		if l == lang {
			return true
		}
	}
	return false
}

const storefrontCols = `f.id, f.slug, f.name, f.owner_id, f.status, f.is_default, f.is_template, f.landing, f.theme_id, f.tokens,
	f.logo, f.logo_dark, f.favicon, f.og_image, f.default_lang, f.langs, f.currency,
	f.package_ids, f.restream_package_ids, f.category_ids, f.trial_package_ids, f.price_adjust_pct, f.periods, f.pay_methods,
	f.legal, f.support, f.seo, f.options, f.translations, f.audience, f.distinct_check, f.copied_from, f.disabled_at, f.disabled_by,
	f.created_at, f.updated_at, f.published_at, COALESCE(a.username, ''),
	COALESCE((SELECT array_agg(d.host ORDER BY d.primary_host DESC, d.id) FROM domains d WHERE d.storefront_id = f.id AND d.enabled), '{}'),
	COALESCE((SELECT d.host FROM domains d WHERE d.storefront_id = f.id AND d.enabled ORDER BY d.primary_host DESC, d.id LIMIT 1), '')`

const storefrontFrom = ` FROM storefronts f LEFT JOIN admins a ON a.id = f.owner_id`

func ints(v []int32) []int {
	out := make([]int, len(v))
	for i, x := range v {
		out[i] = int(x)
	}
	return out
}

func scanStorefront(row interface{ Scan(...any) error }) (*Storefront, error) {
	var f Storefront
	var pk, rp, cat, trial []int32
	if err := row.Scan(&f.ID, &f.Slug, &f.Name, &f.OwnerID, &f.Status, &f.IsDefault, &f.IsTemplate, &f.Landing, &f.ThemeID, &f.Tokens,
		&f.Logo, &f.LogoDark, &f.Favicon, &f.OGImage, &f.DefaultLang, &f.Langs, &f.Currency,
		&pk, &rp, &cat, &trial, &f.PriceAdjustPct, &f.Periods, &f.PayMethods,
		&f.Legal, &f.Support, &f.SEO, &f.Options, &f.Translations, &f.Audience, &f.Distinct, &f.CopiedFrom, &f.DisabledAt, &f.DisabledBy,
		&f.CreatedAt, &f.UpdatedAt, &f.PublishedAt, &f.OwnerName, &f.Hosts, &f.PrimaryHost); err != nil {
		return nil, mapErr(err)
	}
	f.PackageIDs, f.RestreamPackageIDs, f.CategoryIDs, f.TrialPackageIDs = ints(pk), ints(rp), ints(cat), ints(trial)
	if f.Tokens == nil {
		f.Tokens = map[string]string{}
	}
	if f.Translations == nil {
		f.Translations = map[string]ShopText{}
	}
	if f.Distinct.Reasons == nil {
		f.Distinct.Reasons = []SFReason{}
	}
	return &f, nil
}

// StorefrontFilter selects storefronts for lists.
// AnalyticsSite is the name the visitor statistics file a storefront's
// hits under (hits.site): "shop" for the default storefront (the shop of
// before), "sf:<slug>" for every other one.
func (f *Storefront) AnalyticsSite() string {
	if f == nil || f.IsDefault {
		return "shop"
	}
	return "sf:" + f.Slug
}

type StorefrontFilter struct {
	OwnerID    *int64  // with Owned: the storefronts of this account (nil = the operator's)
	Owned      bool    // false = every storefront of the panel
	OwnerIDs   []int64 // the storefronts of these accounts (a reseller's subtree)
	NotClosed  bool    // without disabled ones
	Templates  bool    // only templates
	ExcludeIDs []int64
}

func (s *Store) ListStorefronts(ctx context.Context, f StorefrontFilter) ([]Storefront, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+storefrontCols+storefrontFrom+`
		WHERE (NOT $1 OR f.owner_id IS NOT DISTINCT FROM $2)
		  AND ($3::bigint[] IS NULL OR f.owner_id = ANY($3))
		  AND (NOT $4 OR f.status <> 'disabled')
		  AND (NOT $5 OR f.is_template)
		  AND ($6::bigint[] IS NULL OR NOT f.id = ANY($6))
		ORDER BY f.is_default DESC, f.owner_id NULLS FIRST, f.id`, f.Owned, f.OwnerID, f.OwnerIDs, f.NotClosed, f.Templates, f.ExcludeIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Storefront{}
	for rows.Next() {
		x, err := scanStorefront(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, rows.Err()
}

func (s *Store) StorefrontByID(ctx context.Context, id int64) (*Storefront, error) {
	return scanStorefront(s.pool.QueryRow(ctx, `SELECT `+storefrontCols+storefrontFrom+` WHERE f.id = $1`, id))
}

func (s *Store) StorefrontBySlug(ctx context.Context, slug string) (*Storefront, error) {
	return scanStorefront(s.pool.QueryRow(ctx, `SELECT `+storefrontCols+storefrontFrom+` WHERE f.slug = $1`, slug))
}

// DefaultStorefront is the shop of before (ErrNotFound on a panel that had no
// shop before storefronts came: a new panel starts without one, migration 0127).
func (s *Store) DefaultStorefront(ctx context.Context) (*Storefront, error) {
	return scanStorefront(s.pool.QueryRow(ctx, `SELECT `+storefrontCols+storefrontFrom+` WHERE f.is_default`))
}

// EnsureDefaultStorefront creates the default storefront when the panel has
// none, as migration 0127 does on a panel that had a shop. Only the tests call
// it: a new panel gets no storefront of its own, its owner creates the first.
func (s *Store) EnsureDefaultStorefront(ctx context.Context, name, lang string) error {
	if name == "" {
		name = "IPTVOS"
	}
	if lang == "" {
		lang = "en"
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO storefronts (slug, name, status, is_default, landing, default_lang, langs, currency, published_at)
		SELECT 'default', left($1, 60), 'published', true, 'spa', $2, ARRAY['en','de','tr','es','fr'],
		       COALESCE((SELECT NULLIF(currency, '') FROM billing_config WHERE id = 1), 'EUR'), now()
		WHERE NOT EXISTS (SELECT 1 FROM storefronts WHERE is_default)`, name, lang)
	return err
}

// StorefrontHost is a domain of a storefront, for the host lookup.
type StorefrontHost struct {
	Host         string
	StorefrontID int64
	Primary      bool
}

// StorefrontHosts lists the enabled domains that belong to a storefront.
func (s *Store) StorefrontHosts(ctx context.Context) ([]StorefrontHost, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.host, d.storefront_id, d.primary_host FROM domains d
		WHERE d.storefront_id IS NOT NULL AND d.enabled`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StorefrontHost{}
	for rows.Next() {
		var h StorefrontHost
		if err := rows.Scan(&h.Host, &h.StorefrontID, &h.Primary); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// CreateStorefront inserts a storefront (a draft unless f.Status says else).
func (s *Store) CreateStorefront(ctx context.Context, f *Storefront) (*Storefront, error) {
	if f.Status == "" {
		f.Status = "draft"
	}
	if f.Landing == "" {
		f.Landing = "ssr"
	}
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO storefronts (slug, name, owner_id, status, is_template, landing, theme_id, tokens,
			logo, logo_dark, favicon, og_image, default_lang, langs, currency, package_ids, restream_package_ids, category_ids,
			trial_package_ids, price_adjust_pct, periods, pay_methods, legal, support, seo, options, translations, audience, copied_from)
		VALUES ($1, $2, $3, $4, $5, $6, $7, COALESCE($8::jsonb, '{}'), $9, $10, $11, $12, $13, $14, $15,
		        COALESCE($16::int[], '{}'), COALESCE($17::int[], '{}'), COALESCE($18::int[], '{}'), COALESCE($19::int[], '{}'), $20,
		        COALESCE($21::jsonb, '{}'), COALESCE($22::text[], '{}'), $23, $24, $25, $26, COALESCE($27::jsonb, '{}'), $28, $29)
		RETURNING id`,
		f.Slug, f.Name, f.OwnerID, f.Status, f.IsTemplate, f.Landing, f.ThemeID, f.Tokens,
		f.Logo, f.LogoDark, f.Favicon, f.OGImage, f.DefaultLang, f.Langs, f.Currency, f.PackageIDs, f.RestreamPackageIDs, f.CategoryIDs,
		f.TrialPackageIDs, f.PriceAdjustPct, f.Periods, f.PayMethods, f.Legal, f.Support, f.SEO, f.Options, f.Translations, f.Audience, f.CopiedFrom).Scan(&id)
	if err != nil {
		return nil, mapErr(err)
	}
	return s.StorefrontByID(ctx, id)
}

// SaveStorefront replaces the editable fields of a storefront (not its
// status, owner or default flag).
func (s *Store) SaveStorefront(ctx context.Context, f *Storefront) (*Storefront, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE storefronts SET slug = $2, name = $3, is_template = $4, landing = $5, theme_id = $6,
			tokens = COALESCE($7::jsonb, '{}'), logo = $8, logo_dark = $9, favicon = $10, og_image = $11, default_lang = $12, langs = $13,
			currency = $14, package_ids = COALESCE($15::int[], '{}'), restream_package_ids = COALESCE($16::int[], '{}'),
			category_ids = COALESCE($17::int[], '{}'), trial_package_ids = COALESCE($18::int[], '{}'), price_adjust_pct = $19,
			periods = COALESCE($20::jsonb, '{}'), pay_methods = COALESCE($21::text[], '{}'), legal = $22, support = $23, seo = $24,
			options = $25, translations = COALESCE($26::jsonb, '{}'), audience = $27, updated_at = now()
		WHERE id = $1`,
		f.ID, f.Slug, f.Name, f.IsTemplate, f.Landing, f.ThemeID, f.Tokens, f.Logo, f.LogoDark, f.Favicon, f.OGImage, f.DefaultLang, f.Langs,
		f.Currency, f.PackageIDs, f.RestreamPackageIDs, f.CategoryIDs, f.TrialPackageIDs, f.PriceAdjustPct,
		f.Periods, f.PayMethods, f.Legal, f.Support, f.SEO, f.Options, f.Translations, f.Audience)
	if err != nil {
		return nil, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return s.StorefrontByID(ctx, f.ID)
}

// SetStorefrontStatus publishes, unpublishes or closes a storefront. Closing
// (disabled) notes when and by whom, so it can be restored for 30 days.
func (s *Store) SetStorefrontStatus(ctx context.Context, id int64, status string, by *int64) error {
	return s.exec1(ctx, `UPDATE storefronts SET status = $2, updated_at = now(),
			published_at = CASE WHEN $2 = 'published' THEN COALESCE(published_at, now()) ELSE published_at END,
			disabled_at = CASE WHEN $2 = 'disabled' THEN now() END,
			disabled_by = CASE WHEN $2 = 'disabled' THEN $3::bigint END
		WHERE id = $1 AND NOT (is_default AND $2 <> 'published')`, id, status, by)
}

// SetStorefrontDistinct stores the result of the distinctness check.
func (s *Store) SetStorefrontDistinct(ctx context.Context, id int64, d SFDistinct) error {
	_, err := s.pool.Exec(ctx, `UPDATE storefronts SET distinct_check = $2 WHERE id = $1`, id, d)
	return err
}

// DeleteStorefront removes a storefront with its pages, posts and reviews
// (never the default one). Its domains stay, without a storefront.
func (s *Store) DeleteStorefront(ctx context.Context, id int64) error {
	return s.exec1(ctx, `DELETE FROM storefronts WHERE id = $1 AND NOT is_default`, id)
}

// ClearStorefrontContent removes what a reset writes again: every page,
// post and upload of a storefront and its demo reviews. The reviews of
// buyers, its orders, domains and counts stay.
func (s *Store) ClearStorefrontContent(ctx context.Context, id int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, q := range []string{
		`DELETE FROM storefront_pages WHERE storefront_id = $1`,
		`DELETE FROM storefront_posts WHERE storefront_id = $1`,
		`DELETE FROM storefront_reviews WHERE storefront_id = $1 AND sample`,
		`DELETE FROM storefront_assets WHERE storefront_id = $1`,
	} {
		if _, err := tx.Exec(ctx, q, id); err != nil {
			return mapErr(err)
		}
	}
	return tx.Commit(ctx)
}

// PurgeClosedStorefronts deletes storefronts closed more than 30 days ago.
func (s *Store) PurgeClosedStorefronts(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM storefronts WHERE status = 'disabled' AND NOT is_default
		AND disabled_at IS NOT NULL AND disabled_at < now() - interval '30 days'`)
	return tag.RowsAffected(), err
}

// BindStorefrontDomain gives a domain to a storefront (0 = to none) and makes
// it the main address when it is the storefront's first.
func (s *Store) BindStorefrontDomain(ctx context.Context, domainID, storefrontID int64, primary bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if storefrontID == 0 {
		if _, err := tx.Exec(ctx, `UPDATE domains SET storefront_id = NULL, primary_host = false WHERE id = $1`, domainID); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	var has bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM domains WHERE storefront_id = $1 AND primary_host AND id <> $2)`, storefrontID, domainID).Scan(&has); err != nil {
		return err
	}
	if primary && has {
		if _, err := tx.Exec(ctx, `UPDATE domains SET primary_host = false WHERE storefront_id = $1`, storefrontID); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE domains SET storefront_id = $2, primary_host = $3 WHERE id = $1`, domainID, storefrontID, primary || !has)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

// ---- pages -----------------------------------------------------------------------

// SFSection is a section of a page: a type the renderer knows, and its data.
type SFSection struct {
	Type   string          `json:"type"`
	ID     string          `json:"id"`
	Hidden bool            `json:"hidden,omitempty"`
	Sample bool            `json:"sample,omitempty"` // still the theme's sample text: rewrite before publishing
	Copied bool            `json:"copied,omitempty"` // copied from another storefront: rewrite before publishing
	Data   json.RawMessage `json:"data,omitempty"`
}

// StorefrontPage is a rendered page of a storefront.
type StorefrontPage struct {
	ID           int64             `json:"id"`
	StorefrontID int64             `json:"storefront_id"`
	Path         string            `json:"path"` // "" = home
	Kind         string            `json:"kind"` // home | pricing | faq | devices | channels | contact | custom
	Title        map[string]string `json:"title"`
	Description  map[string]string `json:"description"`
	Sections     []SFSection       `json:"sections"`
	Enabled      bool              `json:"enabled"`
	SortOrder    int               `json:"sort_order"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

const pageCols = `id, storefront_id, path, kind, title, description, sections, enabled, sort_order, updated_at`

func scanPage(row interface{ Scan(...any) error }) (*StorefrontPage, error) {
	var p StorefrontPage
	if err := row.Scan(&p.ID, &p.StorefrontID, &p.Path, &p.Kind, &p.Title, &p.Description, &p.Sections, &p.Enabled, &p.SortOrder, &p.UpdatedAt); err != nil {
		return nil, mapErr(err)
	}
	if p.Sections == nil {
		p.Sections = []SFSection{}
	}
	if p.Title == nil {
		p.Title = map[string]string{}
	}
	if p.Description == nil {
		p.Description = map[string]string{}
	}
	return &p, nil
}

// StorefrontPages lists the pages of a storefront in menu order.
func (s *Store) StorefrontPages(ctx context.Context, storefrontID int64, onlyEnabled bool) ([]StorefrontPage, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+pageCols+` FROM storefront_pages WHERE storefront_id = $1 AND (NOT $2 OR enabled)
		ORDER BY (path <> ''), sort_order, id`, storefrontID, onlyEnabled)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StorefrontPage{}
	for rows.Next() {
		p, err := scanPage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// SaveStorefrontPage creates or replaces the page at p.Path.
func (s *Store) SaveStorefrontPage(ctx context.Context, p *StorefrontPage) (*StorefrontPage, error) {
	if p.Sections == nil {
		p.Sections = []SFSection{}
	}
	out, err := scanPage(s.pool.QueryRow(ctx, `INSERT INTO storefront_pages (storefront_id, path, kind, title, description, sections, enabled, sort_order)
		VALUES ($1, $2, $3, COALESCE($4::jsonb, '{}'), COALESCE($5::jsonb, '{}'), $6, $7,
		        CASE WHEN $8 > 0 THEN $8 ELSE (SELECT COALESCE(max(sort_order), 0) + 10 FROM storefront_pages WHERE storefront_id = $1) END)
		ON CONFLICT (storefront_id, path) DO UPDATE SET kind = EXCLUDED.kind, title = EXCLUDED.title, description = EXCLUDED.description,
			sections = EXCLUDED.sections, enabled = EXCLUDED.enabled, updated_at = now()
		RETURNING `+pageCols, p.StorefrontID, p.Path, p.Kind, p.Title, p.Description, p.Sections, p.Enabled, p.SortOrder))
	if err != nil {
		return nil, err
	}
	_, _ = s.pool.Exec(ctx, `UPDATE storefronts SET updated_at = now() WHERE id = $1`, p.StorefrontID)
	return out, nil
}

func (s *Store) DeleteStorefrontPage(ctx context.Context, storefrontID int64, path string) error {
	if path == "" {
		return ErrConflict // the home page stays
	}
	return s.exec1(ctx, `DELETE FROM storefront_pages WHERE storefront_id = $1 AND path = $2`, storefrontID, path)
}

// OrderStorefrontPages sets the menu order (paths in their new order).
func (s *Store) OrderStorefrontPages(ctx context.Context, storefrontID int64, paths []string) error {
	_, err := s.pool.Exec(ctx, `UPDATE storefront_pages p SET sort_order = o.n * 10
		FROM unnest($2::text[]) WITH ORDINALITY AS o(path, n) WHERE p.storefront_id = $1 AND p.path = o.path`, storefrontID, paths)
	return err
}

// CopyStorefrontPages copies the pages of a storefront into another, marking
// every section as copied (the distinctness check wants them rewritten).
func (s *Store) CopyStorefrontPages(ctx context.Context, from, to int64) error {
	pages, err := s.StorefrontPages(ctx, from, false)
	if err != nil {
		return err
	}
	for _, p := range pages {
		for i := range p.Sections {
			p.Sections[i].Copied = true
		}
		p.StorefrontID = to
		if _, err := s.SaveStorefrontPage(ctx, &p); err != nil {
			return err
		}
	}
	return nil
}

// SetCustomerStorefront notes the storefront a customer signed up in.
func (s *Store) SetCustomerStorefront(ctx context.Context, customerID, storefrontID int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE customers SET storefront_id = $2 WHERE id = $1 AND storefront_id IS NULL`, customerID, storefrontID)
	return err
}
