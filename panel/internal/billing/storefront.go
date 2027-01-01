package billing

import (
	"context"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// Storefronts and payments. Every storefront sells in its own currency
// through the payment setup of its owner: the operator's storefronts through
// the panel's 11Pay store, a reseller's through that reseller's own store –
// the customer pays the reseller, the line is created under the reseller and
// costs it the package's credits. The default storefront (the shop of
// before) keeps its texts and options under Shop & Payment.

// SetStorefronts gives the payments the storefront lookup (renewals find
// the storefront of a line's owner through it).
func (s *Service) SetStorefronts(r *storefront.Resolver) { s.fronts = r }

// Currencies is the operator's price setup (base currency, rates, rounding).
func (s *Service) Currencies(ctx context.Context) store.Currencies {
	cfg, err := s.st.BillingConfig(ctx)
	if err != nil {
		return store.Currencies{Base: "EUR"}
	}
	return cfg.Currencies()
}

// FrontOfLine is the storefront a line is renewed in (see frontOfLine).
func (s *Service) FrontOfLine(ctx context.Context, u *store.User) *store.Storefront {
	return s.frontOfLine(ctx, u)
}

// frontOfLine is the storefront a line is renewed in: the request's when
// it belongs to the line's owner, else the owner's first published one
// (nil: the owner has none – an operator line then renews as before).
func (s *Service) frontOfLine(ctx context.Context, u *store.User) *store.Storefront {
	if f := storefront.From(ctx); f != nil && sameID(f.OwnerID, u.OwnerID) {
		return f
	}
	if s.fronts == nil {
		return nil
	}
	if list := s.fronts.OfOwner(ctx, u.OwnerID); len(list) > 0 {
		return list[0]
	}
	return nil
}

// CanRenewLine: a line is renewed through payments when its owner sells
// through a storefront – the operator's own lines as before, a reseller's
// when that reseller runs a published storefront with payments set up.
// A line another shop bills (LineBilledExternally) renews nothing here, nor
// does one that is switched off or never expires.
func (s *Service) CanRenewLine(ctx context.Context, u *store.User) bool {
	if s.LineBilledExternally(ctx, u) || renewable(u) != nil {
		return false
	}
	if u.OwnerID == nil {
		return true
	}
	f := s.frontOfLine(ctx, u)
	return f != nil && s.OfferIn(ctx, f).RenewEnabled
}

// ExternalIn is how a storefront sells through another shop (nil = it does
// not: its mode is not external, or it is a reseller's and the operator has
// switched that off for resellers).
func (s *Service) ExternalIn(ctx context.Context, f *store.Storefront) *store.SFExternal {
	if f == nil || f.Options.OrderVia.Mode != "external" {
		return nil
	}
	if f.OwnerID != nil && !s.st.ExternalShopForResellers(ctx) {
		return nil
	}
	return &f.Options.OrderVia.External
}

// TrialURLIn is where a storefront's free trial is asked for when its
// trials leave the panel ("" = here, or no trial).
func (s *Service) TrialURLIn(ctx context.Context, f *store.Storefront) string {
	e := s.ExternalIn(ctx, f)
	if e == nil || e.TrialsHere() {
		return ""
	}
	return e.TrialURL(f.TrialPackageIDs)
}

// LineBilledExternally: the panel takes no money for the line – a billing
// system made it (external_ref, in any mode) or its storefront sells
// through another shop (every line there, restream too).
func (s *Service) LineBilledExternally(ctx context.Context, u *store.User) bool {
	return u.ExternalRef != "" || s.ExternalIn(ctx, s.frontOfLine(ctx, u)) != nil
}

// RenewURLFor is where a line another shop bills is renewed and managed:
// the client area of its storefront's other shop, else that shop ("" =
// here, or no address is set).
func (s *Service) RenewURLFor(ctx context.Context, u *store.User) string {
	f := s.frontOfLine(ctx, u)
	if e := s.ExternalIn(ctx, f); e != nil {
		return e.ManageURL()
	}
	if u.ExternalRef != "" && f != nil {
		return f.Options.OrderVia.External.ManageURL()
	}
	return ""
}

// OrderBilledExternally: an open order of a storefront that now sells
// through another shop is not paid here any more (its storefront, else
// the request's for orders of before).
func (s *Service) OrderBilledExternally(ctx context.Context, o *store.Order) bool {
	f := storefront.From(ctx)
	if o.StorefrontID != nil && s.fronts != nil {
		f = s.fronts.ByID(ctx, *o.StorefrontID)
	}
	return s.ExternalIn(ctx, f) != nil
}

// payMethods narrows an offer to the methods the storefront takes (none
// picked = every method its owner has set up).
func payMethods(o *Offer, f *store.Storefront) {
	if len(o.Currency) > 0 && len(o.Currency) != 3 {
		o.Pay11 = false
	}
	if len(f.PayMethods) == 0 {
		return
	}
	pay11, manual := false, false
	for _, m := range f.PayMethods {
		pay11 = pay11 || m == "11pay"
		manual = manual || m == "manual"
	}
	o.Pay11 = o.Pay11 && pay11
	o.Manual = o.Manual && manual
	if !o.Manual {
		o.ManualInfo = ""
	}
}

// OfferIn is what a storefront sells right now (nil = no storefronts: the
// operator's offer of before). One that sells through another shop takes
// no money: no renewals, no restream, no coupons.
func (s *Service) OfferIn(ctx context.Context, f *store.Storefront) Offer {
	o := s.offerIn(ctx, f)
	if e := s.ExternalIn(ctx, f); e != nil {
		o.RenewEnabled, o.Restream, o.CouponsActive = false, false, false
		o.BilledExternally, o.ManageURL = true, e.ManageURL()
	}
	return o
}

func (s *Service) offerIn(ctx context.Context, f *store.Storefront) Offer {
	if f == nil {
		return s.Offer(ctx)
	}
	// every plan ordered in another shop: no payment setup needed here
	allOut := s.ExternalIn(ctx, f) != nil
	if f.OwnerID == nil {
		currency := ""
		if f.Currency != "" && s.Currencies(ctx).Has(f.Currency) {
			currency = f.Currency
		}
		o := s.offerCurrency(ctx, nil, currency)
		payMethods(&o, f)
		paid := o.Pay11 || o.Manual
		if !paid {
			o.RenewEnabled = false
		}
		if !storefront.Open(f) || !paid {
			o.Restream = false // restream packages are always paid here
			if !storefront.Open(f) || !allOut {
				o.ShopEnabled = false
			}
		}
		o.Trial = len(f.TrialPackageIDs) > 0
		// its own texts and colour (the default storefront too: migration 0128)
		main := f.Translations[f.DefaultLang]
		o.ShopTranslations = f.Translations
		o.ShopHeadline, o.ShopSubline, o.ShopTrust, o.ShopFAQ = main.Headline, main.Subline, main.Trust, main.FAQ
		o.ShopColor = f.Tokens["primary"]
		if !f.IsDefault {
			o.ShopInfo = ""
		}
		return o
	}
	// A reseller's storefront: line packages only, paid to the reseller.
	cfg, err := s.configFor(ctx, f.OwnerID)
	o := Offer{Currency: f.Currency}
	if err != nil {
		return o
	}
	if o.Currency == "" {
		o.Currency = cfg.Currency
	}
	o.Pay11 = s.pay11Available(ctx, f.OwnerID)
	o.Manual = cfg.ManualEnabled
	if o.Manual {
		o.ManualInfo = cfg.ManualInfo
	}
	payMethods(&o, f)
	if op, err := s.st.BillingConfig(ctx); err == nil {
		o.SignupEnabled = op.SignupEnabled
	}
	main := f.Translations[f.DefaultLang]
	o.ShopTranslations = f.Translations
	o.ShopHeadline, o.ShopSubline, o.ShopTrust, o.ShopFAQ = main.Headline, main.Subline, main.Trust, main.FAQ
	o.ShopColor = f.Tokens["primary"]
	paid := o.Pay11 || o.Manual
	if !paid && !allOut {
		return o
	}
	if a, err := s.st.AdminByID(ctx, *f.OwnerID); err != nil || a.Disabled {
		return o
	}
	if storefront.Open(f) {
		o.ShopEnabled = allOut || cfg.SellerShop
		o.RenewEnabled = paid && cfg.SellerShop
	}
	if len(f.TrialPackageIDs) > 0 {
		rights, err := s.trialRights(ctx, *f.OwnerID)
		o.Trial = err == nil && rights.TrialsPerDay > 0 // it may make test lines at all
	}
	if list, err := s.st.ListCouponsOf(ctx, f.OwnerID); err == nil {
		for _, c := range list {
			if c.Enabled {
				o.CouponsActive = true
				break
			}
		}
	}
	return o
}

// TrialPackages are the free trials a storefront offers: the ones picked
// for it (Storefronts › Offer). None when the storefront's trials are asked
// for in another shop, none without a storefront, and none of a reseller
// that may make no test lines.
func (s *Service) TrialPackages(ctx context.Context, f *store.Storefront) []*store.Package {
	if e := s.ExternalIn(ctx, f); e != nil && !e.TrialsHere() {
		return nil
	}
	if f == nil {
		return nil
	}
	if f.OwnerID != nil {
		if rights, err := s.trialRights(ctx, *f.OwnerID); err != nil || rights.TrialsPerDay <= 0 {
			return nil // it may make no test lines
		}
	}
	var out []*store.Package
	for _, id := range f.TrialPackageIDs {
		if p, err := s.st.PackageByID(ctx, id); err == nil && p.Enabled && p.IsTrial {
			out = append(out, p)
		}
	}
	return out
}

// sellerPrice is what a line of pkg costs a reseller selling it in its
// storefront: its price (K-245), nothing on an unlimited plan. ok is false
// when it may not sell the package (its permissions), is disabled, or its plan
// is not paid or – with adding: the line would count anew – full, as in the
// panel. Whether it has the credits is the caller's to check: a period may
// cost less than the package's own term. The buyer learns no more than "not
// available".
func (s *Service) sellerPrice(ctx context.Context, seller int64, pkg *store.Package, adding bool) (credit.Amount, bool) {
	a, err := s.st.AdminByID(ctx, seller)
	if err != nil || a.Disabled {
		return 0, false
	}
	rights, err := s.st.EffectiveRights(ctx, a, store.TrialDefaults{})
	if err != nil || !rights.MayPackage(pkg.ID) {
		return 0, false
	}
	if plan, err := s.st.PlanAccess(ctx, seller, adding); err != nil || plan != nil {
		return 0, err == nil
	}
	credits, err := s.st.PriceFor(ctx, seller, pkg)
	return credits, err == nil
}

// ShopOptionsIn are the shop options of a storefront (the default one: Shop
// & Payment's).
func (s *Service) ShopOptionsIn(ctx context.Context, f *store.Storefront) store.ShopOptions {
	if f == nil {
		return s.ShopOptions(ctx)
	}
	o := f.Options.ShopOptions
	o.Legal.TermsURL, o.Legal.PrivacyURL, o.Legal.Refund = f.Legal.TermsURL, f.Legal.PrivacyURL, f.Legal.Refund
	if o.Announcement.Until != nil && time.Now().After(*o.Announcement.Until) {
		o.Announcement.Enabled = false
	}
	if f.OwnerID != nil {
		o.HideUpsell = true // no extra connections in a reseller's checkout
	}
	return o
}

// ShopOptionsPublicIn: what the shop page of a storefront gets, in the
// visitor's language (falling back to the storefront's main language).
func (s *Service) ShopOptionsPublicIn(ctx context.Context, f *store.Storefront, lang string) map[string]any {
	o := s.ShopOptionsIn(ctx, f)
	main := "en"
	if f != nil && f.DefaultLang != "" {
		main = f.DefaultLang
	}
	pick := func(m map[string]string) string {
		if v := m[lang]; v != "" {
			return v
		}
		if v := m[main]; v != "" {
			return v
		}
		return m["en"]
	}
	out := map[string]any{"hide_stats": o.HideStats, "hide_logos": o.HideLogos, "hide_how": o.HideHow, "hide_devices": o.HideDevices,
		"hide_payment": o.HidePayment, "hide_faq": o.HideFAQ, "hide_upsell": o.HideUpsell, "hide_coupon": o.HideCoupon,
		"no_mag": o.NoMAG, "no_app": o.NoApp && !o.NoMAG,
		"legal":        map[string]string{"terms_url": o.Legal.TermsURL, "privacy_url": o.Legal.PrivacyURL, "refund": pick(o.Legal.Refund)},
		"success_note": pick(o.SuccessNote)}
	if o.Announcement.Enabled && pick(o.Announcement.Text) != "" {
		out["announcement"] = map[string]string{"text": pick(o.Announcement.Text), "link": o.Announcement.Link, "tone": o.Announcement.Tone}
	}
	if f != nil {
		if v := f.Options.OrderVia; (v.Mode == "extra" || v.Mode == "only") && (v.WhatsApp && f.Support.WhatsApp != "" || v.Telegram && f.Support.Telegram != "") {
			via := map[string]any{"mode": v.Mode}
			if v.WhatsApp && f.Support.WhatsApp != "" {
				via["whatsapp"] = f.Support.WhatsApp
			}
			if v.Telegram && f.Support.Telegram != "" {
				via["telegram"] = f.Support.Telegram
			}
			out["order_via"] = via
		}
	}
	return out
}

// shopPackageIn returns a line package a storefront sells, with its prices
// in the storefront's currency for its own term (PriceCents, CompareCents,
// ExtraConnCents) and the periods it is sold for (Periods). The operator's
// storefronts sell the shop's packages; a reseller's any enabled package
// that costs credits and has a price there.
func (s *Service) shopPackageIn(ctx context.Context, f *store.Storefront, id int) (*store.Package, error) {
	if f == nil {
		pkg, err := s.shopPackage(ctx, id)
		if err != nil {
			return nil, err
		}
		pkg.Periods = []store.Period{{Months: store.PackageMonths(pkg.DurationDays), Days: pkg.DurationDays, PriceCents: pkg.PriceCents}}
		return pkg, nil
	}
	pkg, err := s.st.PackageByID(ctx, id)
	if err != nil {
		return nil, ErrNotOffered
	}
	if !s.priceIn(f, pkg, s.Currencies(ctx)) {
		return nil, ErrNotOffered
	}
	return pkg, nil
}

// priceIn turns a package into what the storefront sells: false when it
// does not sell it; else its prices are in the storefront's currency (for
// its own term) and Periods lists each period it is sold for with its price.
func (s *Service) priceIn(f *store.Storefront, pkg *store.Package, cur store.Currencies) bool {
	if !pkg.Enabled || pkg.IsTrial || !f.Sells(pkg.ID) {
		return false
	}
	if f.OwnerID == nil {
		if !pkg.InShop {
			return false
		}
	} else if pkg.Credits <= 0 || pkg.RenewOnly && pkg.FirstOnly {
		return false
	}
	own := store.PackageMonths(pkg.DurationDays)
	var periods []store.Period
	for _, m := range f.LinePeriods(pkg) {
		price, _, ok := store.PeriodPrice(f, pkg, m, cur)
		if !ok {
			continue
		}
		per := store.Period{Months: m, Days: pkg.DurationDays, PriceCents: price}
		if m > 0 && m != own {
			per.Days = store.PeriodDays(m)
		}
		periods = append(periods, per)
	}
	if len(periods) == 0 {
		return false
	}
	// what each period would cost at the dearest rate per month: the saving a longer one shows
	if own > 0 {
		top := 0.0
		for _, p := range periods {
			if r := float64(p.PriceCents) / float64(max(p.Months, 1)); r > top {
				top = r
			}
		}
		for i := range periods {
			if full := int(top*float64(periods[i].Months) + 0.5); full > periods[i].PriceCents {
				periods[i].FullCents = full
			}
		}
	}
	term, _, _ := store.PeriodPrice(f, pkg, own, cur)
	pkg.CompareCents = store.StorefrontAmount(f, pkg.CompareCents, cur)
	if pkg.CompareCents <= term {
		pkg.CompareCents = 0
	}
	pkg.ExtraConnCents = store.StorefrontAmount(f, pkg.ExtraConnCents, cur)
	if f.OwnerID != nil || pkg.MaxConnections == 0 { // unlimited: nothing to add
		pkg.ExtraConnCents, pkg.ExtraConnMax = 0, 0
	}
	pkg.PriceCents, pkg.Periods = term, periods
	return true
}

// PackagesIn lists the line packages a storefront sells, priced in its
// currency, each with its periods (nil = the shop's packages as before). In
// a storefront that sells through another shop each carries its OrderURL,
// and those without one are left out.
func (s *Service) PackagesIn(ctx context.Context, f *store.Storefront) ([]store.Package, error) {
	return s.packagesIn(ctx, f, s.ExternalIn(ctx, f))
}

func (s *Service) packagesIn(ctx context.Context, f *store.Storefront, ext *store.SFExternal) ([]store.Package, error) {
	if f == nil {
		list, err := s.st.ShopPackages(ctx)
		for i := range list {
			if list[i].MaxConnections == 0 {
				list[i].ExtraConnCents, list[i].ExtraConnMax = 0, 0
			}
			list[i].Periods = []store.Period{{Months: store.PackageMonths(list[i].DurationDays), Days: list[i].DurationDays, PriceCents: list[i].PriceCents}}
		}
		return list, err
	}
	all, err := s.st.ListPackages(ctx, true)
	if err != nil {
		return nil, err
	}
	// a reseller's storefront: only the packages it may sell, each with what
	// a line costs it (its price, K-245)
	var seller map[int]credit.Amount
	if f.OwnerID != nil {
		if seller, err = s.st.SellerPrices(ctx, *f.OwnerID); err != nil {
			return nil, err
		}
	}
	cur := s.Currencies(ctx)
	out := []store.Package{}
	for i := range all {
		p := all[i]
		credits, may := seller[p.ID]
		if seller != nil && !may {
			continue
		}
		if !s.priceIn(f, &p, cur) {
			continue
		}
		if seller != nil {
			p.Credits = credits
		}
		if ext != nil {
			if ext.Hides(p.ID) {
				continue
			}
			p.OrderURL = ext.OrderURL(p.ID)
		}
		out = append(out, p)
	}
	return out, nil
}

// RestreamPackagesIn lists the restream packages a storefront sells, priced
// in its currency (monthly; a paid trial: once), each with its periods
// (none in a reseller's).
func (s *Service) RestreamPackagesIn(ctx context.Context, f *store.Storefront) ([]store.RestreamPackage, error) {
	all, err := s.st.ListRestreamPackages(ctx, true)
	if err != nil {
		return all, err
	}
	cur := s.Currencies(ctx)
	out := []store.RestreamPackage{}
	for _, p := range all {
		if f != nil && !f.SellsRestream(p.ID) {
			continue
		}
		price, ok := store.StorefrontRestreamPrice(f, &p, cur)
		if !ok {
			continue
		}
		p.PriceCents = price
		p.Periods = restreamPeriods(f, &p, cur)
		if p.TrialDays == 0 && len(p.Periods) == 0 {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

// restreamPeriods are the periods a storefront sells a restream package for
// with their prices (p.PriceCents: the monthly price there).
func restreamPeriods(f *store.Storefront, p *store.RestreamPackage, cur store.Currencies) []store.Period {
	var out []store.Period
	for _, m := range f.RestreamPeriods(p) {
		price, _, ok := store.RestreamPeriodPrice(f, p, m, cur)
		if !ok {
			continue
		}
		per := store.Period{Months: m, Days: store.PeriodDays(m), PriceCents: price, Discount: store.PeriodDiscount(p.PeriodDiscounts, m)}
		if full := p.PriceCents * m; full > price {
			per.FullCents = full
		}
		out = append(out, per)
	}
	return out
}

// cleanAB keeps a checkout's A/B note small: a few tests, variant a or b.
func cleanAB(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, v := range in {
		if len(out) < 4 && len(k) <= 40 && (v == "a" || v == "b") {
			out[k] = v
		}
	}
	return out
}

// OfferForLine is the offer a line is renewed under: its owner's storefront.
func (s *Service) OfferForLine(ctx context.Context, u *store.User) Offer {
	return s.OfferIn(ctx, s.frontOfLine(ctx, u))
}

// PackagesForLine are the packages a line can be renewed with, at the
// prices of its owner's storefront – none for a line another shop bills
// (it renews there: RenewURLFor).
func (s *Service) PackagesForLine(ctx context.Context, u *store.User) ([]store.Package, error) {
	if s.LineBilledExternally(ctx, u) {
		return []store.Package{}, nil
	}
	return s.packagesIn(ctx, s.frontOfLine(ctx, u), nil)
}

// ManualInfoOf: how to pay a manual order – the payment details of its seller.
func (s *Service) ManualInfoOf(ctx context.Context, o *store.Order) string {
	cfg, err := s.configFor(ctx, o.SellerID)
	if err != nil || !cfg.ManualEnabled {
		return ""
	}
	return cfg.ManualInfo
}

// frontBrand is the name a storefront's e-mails are written under and the
// address of its site ("" = the panel's public address): the default
// storefront writes as the panel.
func (s *Service) frontBrand(ctx context.Context, id *int64) (name, site string) {
	name = s.serverName()
	if id == nil || s.fronts == nil {
		return name, ""
	}
	f := s.fronts.ByID(ctx, *id)
	if f == nil || f.IsDefault {
		return name, ""
	}
	if f.PrimaryHost != "" {
		site = "https://" + f.PrimaryHost
	}
	return f.Name, site
}

// withBrand adds the storefront's name, logo, colour and customer area to
// the values of an e-mail template.
func (s *Service) withBrand(ctx context.Context, id *int64, vals map[string]string) map[string]string {
	if id == nil || s.fronts == nil {
		return vals
	}
	f := s.fronts.ByID(ctx, *id)
	if f == nil || f.IsDefault {
		return vals
	}
	name, site := s.frontBrand(ctx, id)
	vals["panel.name"], vals["brand.name"] = name, name
	if c := f.Tokens["primary"]; c != "" {
		vals["brand.color"] = c
	}
	if site != "" {
		if f.Logo != "" {
			vals["brand.logo"] = site + f.Logo
		}
		if vals["account.url"] == "" {
			vals["account.url"] = site + "/account"
		}
	}
	return vals
}

// recoverCheckouts writes once to the buyer of a checkout left unpaid for
// some hours: the link to finish it, and a coupon when one is set. Each
// storefront has its own setting, name and address.
func (s *Service) recoverCheckouts(ctx context.Context) {
	if s.mail == nil || !s.mail.Enabled() {
		return
	}
	for after := int64(0); ; { // all of them: those of a shop that sends none stay in the list
		list, err := s.st.OrdersToRecover(ctx, time.Now().Add(-72*time.Hour), time.Now().Add(-time.Hour), after)
		if err != nil || len(list) == 0 {
			return
		}
		s.recoverOrders(ctx, list)
		after = list[len(list)-1].ID
	}
}

func (s *Service) recoverOrders(ctx context.Context, list []store.Order) {
	for _, ord := range list {
		var f *store.Storefront
		if ord.StorefrontID != nil && s.fronts != nil {
			f = s.fronts.ByID(ctx, *ord.StorefrontID)
		}
		if f == nil && ord.SellerID != nil {
			continue
		}
		o := s.ShopOptionsIn(ctx, f)
		hours := o.Recovery.Hours
		if hours < 1 {
			hours = 6
		}
		if !o.Recovery.Enabled || time.Since(ord.CreatedAt) < time.Duration(hours)*time.Hour {
			continue
		}
		lang, customer := s.b.Default(), ""
		if ord.CustomerID != nil {
			if c, err := s.st.CustomerByID(ctx, *ord.CustomerID); err == nil {
				lang, customer = s.b.Resolve(c.Lang, "", ""), c.Name
			}
		}
		to, scope := ord.Email, "shop"
		if to == "" {
			to = ord.CustomerEmail
		}
		if ord.Kind == "renew" {
			scope = "renew"
		}
		t := func(k string, args ...string) string { return s.b.T(lang, k, args...) }
		name, site := s.frontBrand(ctx, ord.StorefrontID)
		if site == "" {
			site = s.webURL()
		}
		link := site + "/shop/order/" + ord.Ref
		if ord.Kind == "renew" {
			link = site + "/account?order=" + ord.Ref
		}
		amount := FormatAmount(ord.AmountCents) + " " + ord.Currency
		vals := s.withBrand(ctx, ord.StorefrontID, map[string]string{"order.what": ord.Description, "order.amount": amount, "link": link, "customer.name": customer, "customer.email": to})
		coupon := ""
		if o.Recovery.Coupon != "" && ord.RestreamPackageID == nil { // coupons are for line packages
			if c, _, err := s.couponFor(ctx, o.Recovery.Coupon, scope, ord.AmountCents+ord.DiscountCents, &ord); err == nil && c != nil {
				coupon = o.Recovery.Coupon
				vals["coupon"] = coupon
			}
		}
		if done, err := s.sendTemplate(ctx, "recover", lang, to, vals); done {
			if err != nil {
				s.log.Warn("log.billing_mail_failed", "order", ord.Ref[:8], "error", err.Error())
				continue
			}
			_ = s.st.MarkRecovered(ctx, ord.ID)
			continue
		}
		var b strings.Builder
		b.WriteString(t("mail.recover_text", "name", name, "what", ord.Description, "amount", amount) + "\n\n" + link + "\n")
		if coupon != "" {
			b.WriteString("\n" + t("mail.recover_coupon", "code", coupon) + "\n")
		}
		if err := s.mail.Send(ctx, mailer.Message{Category: "recovery", To: to, Subject: t("mail.recover_subject", "name", name), Text: b.String(), FromName: name}); err != nil {
			s.log.Warn("log.billing_mail_failed", "order", ord.Ref[:8], "error", err.Error())
			continue
		}
		_ = s.st.MarkRecovered(ctx, ord.ID)
	}
}
