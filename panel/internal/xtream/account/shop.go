package account

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

// Shop (/shop): customers with an account pick a package, pay with 11Pay
// and get the line at once in their account – app login or a MAG line for
// their box. An account can buy any number of lines.
//
//	GET  /api/shop               offer: packages, currency, info text
//	POST /api/shop/quote         checkout request -> the priced summary (no account needed)
//	POST /api/shop/order         {kind: line|mag|restream, package_id, mac, months, extra_connections,
//	                             addon_package_id, coupon, method} -> {ref, checkout_url} (account)
//	GET  /api/shop/order/{ref}   status; after payment the access data
//
// The order reference is the buyer's secret link to the new line. Its access
// data is shown for shopAccessDays after the payment (then: customer area).

const shopAccessDays = 30

func (h *Handler) registerShop(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/shop", h.shopInfo)
	mux.HandleFunc("POST /api/shop/order", h.shopOrder)
	mux.HandleFunc("POST /api/shop/quote", h.shopQuote)
	mux.HandleFunc("GET /api/shop/ref/{code}", h.shopRef)
	mux.HandleFunc("GET /api/shop/order/{ref}", h.shopOrderStatus)
}

func (h *Handler) shopInfo(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) {
		return
	}
	out := map[string]any{"enabled": false, "server_name": h.serverName(), "packages": []shopPackageView{}}
	if h.bill != nil {
		f := storefront.From(r.Context())
		off := h.bill.OfferIn(r.Context(), f)
		out["enabled"], out["currency"], out["info"], out["signup"] = off.ShopEnabled, off.Currency, off.ShopInfo, off.SignupEnabled
		out["pay11"] = off.Pay11
		out["manual"], out["coupons_active"] = off.Manual, off.CouponsActive
		if off.Trial {
			trials := []map[string]any{}
			for _, p := range h.bill.TrialPackages(r.Context(), f) {
				trials = append(trials, map[string]any{"id": p.ID, "name": p.Name, "days": p.DurationDays, "hours": p.TrialHours, "max_connections": p.MaxConnections,
					"line_kinds": p.LineKinds}) // all | line | mag: the device choice it is offered with
			}
			if len(trials) > 0 {
				out["trial"], out["trials"] = trials[0], trials // "trial": the first one (older shop pages)
			} else if u := h.bill.TrialURLIn(r.Context(), f); u != "" {
				out["trial_url"] = u // asked for in the shop the storefront sells through
			}
		}
		if off.BilledExternally { // the other shop bills: no payment here, its client area
			out["billed_externally"], out["manage_url"] = true, off.ManageURL
			if url, closed := h.loginClosed(r.Context(), nil); closed {
				out["login_off"], out["manage_url"] = true, url
			}
		}
		if f != nil {
			out["storefront"] = storefrontView(f, i18n.LangFrom(r.Context()))
			out["server_name"] = f.Name // the default storefront's name too (it is edited under Storefronts)
		}
		if off.ShopEnabled {
			out["packages"] = h.shopPackages(r)
		}
		// Texts in the visitor's language (English is the main text).
		lang := i18n.LangFrom(r.Context())
		tr := off.ShopTranslations[lang]
		pick := func(t, main string) string {
			if t != "" {
				return t
			}
			return main
		}
		faq := off.ShopFAQ
		if len(tr.FAQ) > 0 {
			faq = tr.FAQ
		}
		out["headline"], out["subline"], out["trust"], out["faq"] = pick(tr.Headline, off.ShopHeadline), pick(tr.Subline, off.ShopSubline), lines(pick(tr.Trust, off.ShopTrust)), nonNilFAQ(faq)
		out["categories"] = h.shopCategories(r, off.ShopEnabled, off.Restream)
		out["color"] = off.ShopColor
		out["options"] = h.bill.ShopOptionsPublicIn(r.Context(), f, lang)
		if off.CreditsEnabled && (f == nil || f.OwnerID == nil) {
			out["reseller"] = h.resellerOffer(r)
		}
		if posters, logos, err := h.st.ShopShowcase(r.Context()); err == nil {
			// logos the operator picked win over the daily automatic choice
			main, rs := logos, logos
			if p := h.st.ShopPickedLogos(r.Context(), store.ShopLogosMain); len(p) > 0 {
				main = p
			}
			if p := h.st.ShopPickedLogos(r.Context(), store.ShopLogosRestream); len(p) > 0 {
				rs = p
			}
			out["showcase"] = map[string]any{"posters": posters, "logos": main, "restream_logos": rs}
		}
		if c, err := h.st.CatalogCounts(r.Context()); err == nil {
			out["stats"] = c
		}
		if off.Restream {
			out["restream"] = map[string]any{"packages": h.restreamPackages(r.Context(), f), "max_months": billing.MaxRestreamMonths}
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) shopOrder(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) {
		return
	}
	if !csrfOK(r) {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
		return
	}
	if h.bill == nil {
		http.NotFound(w, r)
		return
	}
	s, err := h.session(r)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if s == nil || s.Customer == nil {
		httpx.Error(w, r, h.b, http.StatusUnauthorized, "error.account_required")
		return
	}
	if s.By != "" { // opened from the panel: orders stay the customer's
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.view_only")
		return
	}
	// Buying does not wait for the e-mail confirmation (like VPN shops): the
	// access is on the order page and in the account; the free trial still needs it.
	in, ok := h.checkoutRequest(w, r)
	if !ok {
		return
	}
	o, err := h.bill.ShopOrder(r.Context(), s.Customer, in.CheckoutRequest, billing.Pay{Coupon: in.Coupon, Method: in.Method, UseRewards: in.UseRewards}, billing.Base(r), httpx.ClientIP(r))
	if err != nil {
		h.bill.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"ref": o.Ref, "checkout_url": o.CheckoutURL, "method": o.Method, "status": o.Status})
}

func (h *Handler) shopOrderStatus(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) {
		return
	}
	o, err := h.st.OrderByRef(r.Context(), r.PathValue("ref"))
	if err != nil || o.Kind != "line" {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	if h.bill != nil {
		o = h.bill.CheckOrder(r.Context(), o)
	}
	out := orderView(o)
	out["line_kind"], out["error"] = o.LineKind, o.Error
	if o.Method == "manual" && o.Status == "pending" && h.bill != nil {
		out["manual_info"] = h.bill.ManualInfoOf(r.Context(), o) // how to pay
	}
	out = h.payable(r.Context(), o, out)
	if o.Status == "paid" && o.UserID != nil && o.PaidAt != nil && time.Since(*o.PaidAt) < shopAccessDays*24*time.Hour {
		if u, err := h.st.UserByID(r.Context(), *o.UserID); err == nil && h.bill != nil {
			if a, err := h.bill.Access(r.Context(), u, h.customerBase(r, u)); err == nil {
				out["access"] = a
			}
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// oneKind is a package's line_kinds when it is for one kind of line only.
func oneKind(kinds string) string {
	if kinds == "line" || kinds == "mag" {
		return kinds
	}
	return ""
}

// shopPlan is a plan card of the shop: a line package or a restream package.
type shopPlan struct {
	ID             int      `json:"id"`
	Kind           string   `json:"kind"` // line | restream
	Name           string   `json:"name"`
	DurationDays   int      `json:"duration_days,omitempty"` // line packages
	MaxConnections int      `json:"max_connections"`
	PriceCents     int      `json:"price_cents"` // line: for the duration · restream: per month (trial: once)
	Featured       bool     `json:"featured"`
	Features       []string `json:"features"`
	Channels       int      `json:"channels"`
	// Presentation: a badge, a tagline, a crossed-out price, first order only.
	Badge        string `json:"badge,omitempty"`
	Tagline      string `json:"tagline,omitempty"`
	CompareCents int    `json:"compare_cents,omitempty"`
	FirstOnly    bool   `json:"first_only,omitempty"`
	// Line packages: extra connections in the checkout.
	ExtraConnCents int `json:"extra_conn_cents,omitempty"`
	ExtraConnMax   int `json:"extra_conn_max,omitempty"`
	// Line packages for one kind of line only (line | mag): the checkout
	// offers no choice of device then.
	LineKinds string `json:"line_kinds,omitempty"`
	// Restream: live or vod, and the days of a trial (0 = sold per month).
	RestreamKind string `json:"restream_kind,omitempty"`
	TrialDays    int    `json:"trial_days,omitempty"`
	VODDiscount  int    `json:"vod_discount,omitempty"` // live: % off the VOD add-on
	// Months: a line package's period (one plan per period the storefront
	// sells it for; 0 = its own term that is not whole months).
	Months int `json:"months,omitempty"`
	// Periods: restream, the periods it is sold for with their prices;
	// PeriodDiscounts: its discount per period (an add-on priced for a period
	// the storefront does not list).
	Periods         []store.Period `json:"periods,omitempty"`
	PeriodDiscounts map[string]int `json:"period_discounts,omitempty"`
	// OrderURL: a line package ordered in the shop the storefront sells through.
	OrderURL string `json:"order_url,omitempty"`
}

type shopCategoryView struct {
	ID          int        `json:"id"`
	Slug        string     `json:"slug"`
	Name        string     `json:"name"`
	Icon        string     `json:"icon"`
	Headline    string     `json:"headline"`
	Description string     `json:"description"`
	Plans       []shopPlan `json:"plans"`
}

// shopCategories are the shop's categories with their plans; plans without
// a category go to "plans" (line packages) or "restream".
func (h *Handler) shopCategories(r *http.Request, lineShop, restream bool) []shopCategoryView {
	ctx := r.Context()
	lang := i18n.LangFrom(ctx)
	out := []shopCategoryView{}
	cats, err := h.st.ListShopCategories(ctx, true)
	if err != nil {
		return out
	}
	byID := map[int]int{}
	for _, c := range cats {
		if f := storefront.From(ctx); f != nil && !f.ShowsCategory(c.ID) {
			continue
		}
		byID[c.ID] = len(out)
		out = append(out, shopCategoryView{ID: c.ID, Slug: c.Slug, Name: c.Translations.Text(lang, "name", c.Name), Icon: c.Icon,
			Headline: c.Translations.Text(lang, "headline", c.Headline), Description: c.Translations.Text(lang, "description", c.Description), Plans: []shopPlan{}})
	}
	channels := map[string]int{}
	count := func(ids []int) int {
		key := fmt.Sprint(ids)
		if n, ok := channels[key]; ok {
			return n
		}
		n, _ := h.st.ChannelCount(ctx, ids)
		channels[key] = n
		return n
	}
	var looseLines, looseRestream []shopPlan
	place := func(cat *int, p shopPlan, loose *[]shopPlan) {
		if cat != nil {
			if i, ok := byID[*cat]; ok {
				out[i].Plans = append(out[i].Plans, p)
				return
			}
		}
		*loose = append(*loose, p)
	}
	if lineShop {
		if list, err := h.packagesIn(r); err == nil {
			for _, p := range store.ExpandPeriods(list) {
				if p.RenewOnly {
					continue // sold to existing lines only
				}
				place(p.ShopCategoryID, shopPlan{ID: p.ID, Kind: "line", Months: p.Months, Name: p.Translations.Text(lang, "name", p.Name), DurationDays: p.DurationDays, MaxConnections: p.MaxConnections,
					PriceCents: p.PriceCents, Featured: p.Featured, Features: lines(p.Translations.Text(lang, "features", p.Features)), Channels: count(p.BouquetIDs),
					ExtraConnCents: p.ExtraConnCents, ExtraConnMax: p.ExtraConnMax, LineKinds: oneKind(p.LineKinds),
					Badge: p.Translations.Text(lang, "badge", p.Badge), Tagline: p.Translations.Text(lang, "tagline", p.Tagline), CompareCents: p.CompareCents, FirstOnly: p.FirstOnly, OrderURL: p.OrderURL}, &looseLines)
			}
		}
	}
	if restream {
		if list, err := h.restreamIn(r.Context(), storefront.From(r.Context())); err == nil {
			for _, p := range list {
				place(p.ShopCategoryID, shopPlan{ID: p.ID, Kind: "restream", Name: p.Translations.Text(lang, "name", p.Name), MaxConnections: p.MaxConnections,
					PriceCents: p.PriceCents, Featured: p.Featured, Features: lines(p.Translations.Text(lang, "features", p.Features)), Channels: count(p.BouquetIDs),
					RestreamKind: p.Kind, TrialDays: p.TrialDays, VODDiscount: p.VODDiscount, Periods: p.Periods, PeriodDiscounts: p.PeriodDiscounts}, &looseRestream)
			}
		}
	}
	if len(looseLines) > 0 {
		out = append([]shopCategoryView{{Slug: "plans", Icon: "tv", Plans: looseLines}}, out...)
	}
	if len(looseRestream) > 0 {
		out = append(out, shopCategoryView{Slug: "restream", Icon: "radio", Plans: looseRestream})
	}
	// Categories without plans are not shown.
	shown := out[:0]
	for _, c := range out {
		if len(c.Plans) > 0 {
			shown = append(shown, c)
		}
	}
	return shown
}

// lines splits a text into its non-empty lines.
func lines(s string) []string {
	out := []string{}
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func nonNilFAQ(f []store.ShopFAQ) []store.ShopFAQ {
	if f == nil {
		return []store.ShopFAQ{}
	}
	return f
}

type checkoutInput struct {
	billing.CheckoutRequest
	Method string `json:"method"`
}

// checkoutRequest reads a checkout request (MAC normalised).
func (h *Handler) checkoutRequest(w http.ResponseWriter, r *http.Request) (*checkoutInput, bool) {
	var in checkoutInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", err.Error())
		return nil, false
	}
	if in.Kind == "mag" {
		if in.MAC = xtream.NormalizeMAC(in.MAC); in.MAC == "" {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.stb_mac")
			return nil, false
		}
	}
	return &in, true
}

// couponMisses: so many codes that are not valid an address may ask the price
// for in an hour; after that every code counts as not valid.
const couponMisses = 60

func couponKey(r *http.Request) string {
	ip := httpx.ClientIP(r)
	return "coupon:miss:" + cmp.Or(secure.AddrKey(ip), ip)
}

// couponOf is the code to price, or "" when the address has asked for too
// many that are not valid.
func (h *Handler) couponOf(r *http.Request, code string) string {
	if strings.TrimSpace(code) == "" {
		return ""
	}
	if v, ok, err := h.c.KVGet(r.Context(), couponKey(r)); err == nil && ok {
		if n, _ := strconv.Atoi(v); n >= couponMisses {
			return ""
		}
	}
	return code
}

// couponAnswer counts a code that was not valid.
func (h *Handler) couponAnswer(r *http.Request, code string, valid bool) {
	if code != "" && !valid {
		_, _ = h.c.Hit(r.Context(), couponKey(r), time.Hour)
	}
}

// shopQuote prices a checkout for the summary (signed in: with the
// customer's trial and coupon rules).
func (h *Handler) shopQuote(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) || h.bill == nil {
		return
	}
	in, ok := h.checkoutRequest(w, r)
	if !ok {
		return
	}
	var c *store.Customer
	if s, err := h.session(r); err == nil && s != nil {
		c = s.Customer
	}
	if in.Kind == "mag" {
		in.MAC = "" // the MAC is checked when ordering
		in.Kind = "line"
	}
	in.Coupon = h.couponOf(r, in.Coupon)
	p, err := h.bill.Quote(r.Context(), c, nil, in.CheckoutRequest)
	if err != nil {
		h.bill.Fail(w, r, err)
		return
	}
	h.couponAnswer(r, in.Coupon, p.CouponValid)
	httpx.JSON(w, http.StatusOK, p)
}

// resellerOffer is what the shop's reseller page shows: the operator's credit
// packs and what the line packages cost in credits.
func (h *Handler) resellerOffer(r *http.Request) map[string]any {
	ctx := r.Context()
	lang := i18n.LangFrom(ctx)
	packs, credits := []map[string]any{}, []map[string]any{}
	if list, err := h.st.ListCreditPacks(ctx, nil, true); err == nil {
		for _, p := range list {
			packs = append(packs, map[string]any{"id": p.ID, "name": p.Name, "credits": p.Credits, "price_cents": p.PriceCents})
		}
	}
	if list, err := h.st.ShopPackages(ctx); err == nil {
		for _, p := range list {
			if p.Credits > 0 {
				credits = append(credits, map[string]any{"name": p.Translations.Text(lang, "name", p.Name), "credits": p.Credits, "duration_days": p.DurationDays})
			}
		}
	}
	// charged in the operator's base currency, whatever the storefront sells in
	return map[string]any{"packs": packs, "credits": credits, "currency": h.bill.Currencies(ctx).Base}
}

// shopRef tells a visitor with an invitation link what the invite brings.
func (h *Handler) shopRef(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) || h.bill == nil {
		return
	}
	cfg := h.bill.Rewards(r.Context())
	code := strings.ToUpper(strings.TrimSpace(r.PathValue("code")))
	out := map[string]any{"valid": false}
	if cfg.Enabled && code != "" {
		if c, err := h.st.CustomerByRefCode(r.Context(), code); err == nil {
			name := c.Name
			if name == "" {
				name, _, _ = strings.Cut(maskMail(c.Email), "@")
			}
			out = map[string]any{"valid": true, "name": name, "referred_cents": cfg.ReferredCents, "currency": h.bill.Currencies(r.Context()).Base}
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// packagesIn are the line packages of the request's storefront, priced in
// its currency.
func (h *Handler) packagesIn(r *http.Request) ([]store.Package, error) {
	if h.bill == nil {
		return h.st.ShopPackages(r.Context())
	}
	return h.bill.PackagesIn(r.Context(), storefront.From(r.Context()))
}

// restreamIn are the restream packages of a storefront.
func (h *Handler) restreamIn(ctx context.Context, f *store.Storefront) ([]store.RestreamPackage, error) {
	if h.bill == nil {
		return h.st.ListRestreamPackages(ctx, true)
	}
	return h.bill.RestreamPackagesIn(ctx, f)
}

// storefrontView is what the shop page knows of its storefront: the name
// and look, where its pages are, how to reach its support.
func storefrontView(f *store.Storefront, lang string) map[string]any {
	return map[string]any{
		"id": f.ID, "slug": f.Slug, "name": f.Name, "default": f.IsDefault, "landing": f.Landing, "theme": f.ThemeID, "tokens": f.Tokens,
		"logo": f.Logo, "logo_dark": f.LogoDark, "favicon": f.Favicon, "langs": f.Langs, "default_lang": f.DefaultLang,
		"reseller": f.OwnerID != nil,
		"support": map[string]any{"email": f.Support.Email, "telegram": f.Support.Telegram, "whatsapp": f.Support.WhatsApp,
			"hours": f.Text(f.Support.Hours, lang)},
		"legal": map[string]string{"terms_url": f.Legal.TermsURL, "privacy_url": f.Legal.PrivacyURL, "imprint_url": f.Legal.ImprintURL},
	}
}
