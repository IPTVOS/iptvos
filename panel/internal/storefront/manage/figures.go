package manage

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/analytics"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// What the panel shows about a running storefront: its health (is
// everything in place to sell), its figures, and its offer – the packages
// with what they cost here.

// Health is the state of a storefront: ok while nothing is an error.
type Health struct {
	OK    bool         `json:"ok"`
	Items []HealthItem `json:"items"`
}

// HealthItem is one check: domain | tls | payment | plans | prices |
// credits | legal | distinct | mail | seo | content | copy_bank, and the
// content checks (findings.go), which may each have several findings. A
// finding about a part of the storefront says which: the page, the section,
// the field, the languages. Fixes are the actions POST /fix takes for it
// (fixes.go); Safe is the one "fix all safe items" applies ("" = none).
type HealthItem struct {
	Code    string   `json:"code"`
	Level   string   `json:"level"` // ok | warn | error
	Detail  string   `json:"detail"`
	Page    *string  `json:"page,omitempty"` // "" = the home page; none = the whole storefront
	Section string   `json:"section,omitempty"`
	Field   string   `json:"field,omitempty"`
	Lang    string   `json:"lang,omitempty"` // languages, comma-separated
	Fixes   []string `json:"fixes,omitempty"`
	Safe    string   `json:"safe,omitempty"`
}

func (s *Service) healthNow(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, view)
	if !ok {
		return
	}
	ctx := r.Context()
	pages, err := s.st.StorefrontPages(ctx, f.ID, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	doms, err := s.st.StorefrontDomains(ctx, f.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, s.health(ctx, f, pages, doms))
}

func (s *Service) health(ctx context.Context, f *store.Storefront, pages []store.StorefrontPage, doms []store.StorefrontDomain) Health {
	h := Health{Items: []HealthItem{}}
	add := func(code, level, detail string) {
		h.Items = append(h.Items, HealthItem{Code: code, Level: level, Detail: detail})
	}
	cur := s.bill.Currencies(ctx)

	// domain and certificate
	var main *store.StorefrontDomain
	working := 0
	for i := range doms {
		if doms[i].Enabled && doms[i].Status == "ok" {
			working++
		}
		if main == nil || doms[i].Primary {
			main = &doms[i]
		}
	}
	switch {
	case f.IsDefault && len(doms) == 0:
		add("domain", "ok", "answers on the panel's address")
		add("tls", "ok", "")
	case main == nil:
		add("domain", "error", "no domain yet")
		add("tls", "warn", "no domain yet")
	default:
		switch {
		case !main.Enabled:
			add("domain", "error", main.Host+" waits for the operator")
		case main.Status == "":
			add("domain", "warn", main.Host+" is not checked yet")
		case main.Status == "ok" || main.Status == "tls":
			add("domain", "ok", main.Host)
		case working > 0:
			add("domain", "warn", main.Host+": "+main.Status+" "+main.Detail)
		default:
			add("domain", "error", main.Host+": "+main.Status+" "+main.Detail)
		}
		switch {
		case main.Status == "tls":
			add("tls", "error", main.Host+": "+main.Detail)
		case main.Status != "ok":
			add("tls", "warn", "no certificate seen yet")
		case main.CertExpires != nil && time.Until(*main.CertExpires) < 14*24*time.Hour:
			add("tls", "warn", "the certificate ends on "+main.CertExpires.UTC().Format("2006-01-02"))
		default:
			add("tls", "ok", "")
		}
	}

	// payment
	if ok, note := s.payment(ctx, f); ok {
		add("payment", "ok", "")
	} else {
		add("payment", "error", note)
	}

	// plans, prices, credits
	sold, _ := s.bill.PackagesIn(ctx, f)
	if n := s.plans(ctx, f); n == 0 {
		add("plans", "error", "nothing is on sale here")
	} else {
		add("plans", "ok", strconv.Itoa(n)+" on sale")
	}
	onSale := map[int]bool{}
	for _, p := range sold {
		onSale[p.ID] = true
	}
	switch {
	case f.OwnerID == nil && !cur.Has(f.Currency):
		add("prices", "error", "no exchange rate for "+f.Currency+": prices are shown in "+cur.Base)
	case f.OwnerID == nil:
		missing := 0
		for _, id := range f.PackageIDs {
			if !onSale[id] {
				missing++
			}
		}
		if missing > 0 {
			add("prices", "warn", strconv.Itoa(missing)+" picked package(s) are not on sale (disabled, not in the shop or without a price)")
		} else {
			add("prices", "ok", "")
		}
	default:
		own, low := 0, 0
		all, _ := s.st.ListPackages(ctx, true)
		for i := range all {
			p := &all[i]
			if !onSale[p.ID] {
				continue
			}
			mine, under := false, false
			term := store.PackageMonths(p.DurationDays)
			for m, byCur := range f.Periods.Line[strconv.Itoa(p.ID)] {
				months, _ := strconv.Atoi(m)
				if price := byCur[f.Currency]; price > 0 {
					mine = true
					under = under || price < store.Scale(store.MinPrice(p, cur, f.Currency), term, months)
				}
			}
			switch {
			case !mine:
				own++
			case under:
				low++
			}
		}
		switch {
		case low > 0:
			add("prices", "warn", strconv.Itoa(low)+" price(s) are below the operator's minimum and are raised to it")
		case own > 0:
			add("prices", "warn", strconv.Itoa(own)+" package(s) without your own price: the panel's price applies")
		default:
			add("prices", "ok", "")
		}
	}
	if f.OwnerID == nil {
		add("credits", "ok", "")
	} else {
		var cheapest credit.Amount
		for _, p := range sold {
			if cheapest == 0 || p.Credits < cheapest {
				cheapest = p.Credits
			}
		}
		acc, err := s.st.AdminByID(ctx, *f.OwnerID)
		switch {
		case err != nil:
			add("credits", "error", "the owner's account is gone")
		case acc.Disabled:
			add("credits", "error", "the owner's account is disabled")
		case cheapest > 0 && acc.Credits < cheapest:
			add("credits", "error", fmt.Sprintf("%s credits left, the cheapest package costs %s: orders cannot be delivered", acc.Credits, cheapest))
		default:
			add("credits", "ok", acc.Credits.String()+" credits")
		}
	}

	// legal links
	switch {
	case f.Legal.TermsURL == "" || f.Legal.PrivacyURL == "":
		add("legal", "error", "terms and privacy links are needed")
	case f.Legal.ImprintURL == "":
		add("legal", "warn", "no imprint link")
	default:
		add("legal", "ok", "")
	}

	// distinctness (the last check)
	blocks, warns := 0, 0
	for _, r := range f.Distinct.Reasons {
		if r.Block {
			blocks++
		} else {
			warns++
		}
	}
	switch {
	case f.Distinct.CheckedAt == nil:
		add("distinct", "warn", "not checked yet")
	case blocks > 0:
		add("distinct", "error", strconv.Itoa(blocks)+" finding(s) keep it from being published")
	case warns > 0:
		add("distinct", "warn", strconv.Itoa(warns)+" warning(s)")
	default:
		add("distinct", "ok", "score "+strconv.Itoa(f.Distinct.Score))
	}

	// e-mail
	if s.mail == nil || !s.mail.Enabled() {
		add("mail", "warn", "the panel's e-mail is not set up: buyers get no access data or receipts by mail")
	} else {
		add("mail", "ok", "")
	}

	// search engine texts
	var seo []string
	if f.SEO.Title[f.DefaultLang] == "" {
		seo = append(seo, "no site title")
	}
	if f.SEO.Description[f.DefaultLang] == "" {
		seo = append(seo, "no site description")
	}
	bare := 0
	for _, p := range pages {
		if p.Enabled && p.Description[f.DefaultLang] == "" {
			bare++
		}
	}
	if bare > 0 {
		seo = append(seo, strconv.Itoa(bare)+" page(s) without a description")
	}
	if len(seo) > 0 {
		add("seo", "warn", strings.Join(seo, ", "))
	} else {
		add("seo", "ok", "")
	}

	// demo posts and reviews: in the preview only
	switch posts, reviews, err := s.st.SampleContent(ctx, f.ID); {
	case err != nil:
		add("content", "warn", "posts and reviews could not be read")
	case posts > 0 || reviews > 0:
		add("content", "warn", fmt.Sprintf("%d demo post(s) and %d demo review(s) are shown in the preview only: rewrite or delete them", posts, reviews))
	default:
		add("content", "ok", "")
	}

	// what the pages say and show
	if cs, err := s.contentState(ctx, f, pages); err != nil {
		add("content", "warn", "the pages could not be checked: "+err.Error())
	} else {
		h.Items = append(h.Items, contentFindings(cs)...)
	}

	// the copy bank new storefronts and "fill with demo content" are written from
	if _, err := s.writer(f.Name, "", f.ThemeID, f.Audience, f.Langs); err != nil {
		add("copy_bank", "error", "the texts of new storefronts cannot be read: "+err.Error())
	}

	h.OK = true
	for _, it := range h.Items {
		if it.Level == "error" {
			h.OK = false
		}
	}
	return h
}

// contentState reads what the content checks need besides the pages: the
// uploads and the posts and reviews the live site shows.
func (s *Service) contentState(ctx context.Context, f *store.Storefront, pages []store.StorefrontPage) (contentState, error) {
	cs := contentState{F: f, Pages: pages, Assets: map[string]bool{}, Posts: map[string]int{}}
	assets, err := s.st.StorefrontAssets(ctx, f.ID)
	if err != nil {
		return cs, err
	}
	for _, a := range assets {
		cs.Assets[a.Path] = true
	}
	posts, err := s.st.StorefrontPosts(ctx, f.ID, store.PostFilter{Published: true})
	if err != nil {
		return cs, err
	}
	for _, p := range posts {
		cs.Posts[p.Kind]++
		cs.Posts[""]++
	}
	reviews, err := s.st.StorefrontReviews(ctx, f.ID, true, false, 1)
	if err != nil {
		return cs, err
	}
	cs.Reviews = len(reviews)
	return cs, nil
}

// FunnelStep is a step of the way to a sale. Unit says what is counted:
// visitors (daily unique visitors, added up) or orders.
type FunnelStep struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
	Unit  string `json:"unit"`
}

// statsQuery: the request's period for a storefront's figures – the same
// ranges and time zone as its traffic report, so the funnel,
// the sales and the chart cover the same days.
func (s *Service) statsQuery(r *http.Request, f *store.Storefront) analytics.Query {
	return s.an.RequestQuery(r, []string{f.AnalyticsSite()}, s.zone())
}

func (s *Service) analyticsFail(w http.ResponseWriter, r *http.Request, err error) {
	switch analytics.HTTPStatus(err) {
	case http.StatusBadRequest:
		s.bad(w, r, err.Error())
	default:
		s.fail(w, r, err)
	}
}

// stats: the way to a sale and the sales per currency of a period (range |
// from, to as in the traffic report), and the hero tests since they began.
// These are the storefront's own records, not the traffic report.
func (s *Service) stats(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, view)
	if !ok {
		return
	}
	if s.an == nil {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	q := s.statsQuery(r, f)
	from, to, err := s.an.Bounds(ctx, q)
	if err != nil {
		s.analyticsFail(w, r, err)
		return
	}
	fu, err := s.st.StorefrontFunnel(ctx, f.ID, f.AnalyticsSite(), from, to, q.IncludeDC)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sales, err := s.st.StorefrontSalesBetween(ctx, from, to, []int64{f.ID})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ab, err := s.st.ABResults(ctx, f.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "sales": sales, "ab": ab, "funnel": []FunnelStep{
		{"visitors", fu.Visitors, "visitors"}, {"package", fu.Package, "visitors"}, {"checkout", fu.Checkout, "visitors"},
		{"orders", fu.Orders, "orders"}, {"paid", fu.Paid, "orders"}}})
}

// analytics: the traffic report of the storefront's site with its paid
// orders and revenue ({part}: list, export – as the shop's report).
func (s *Service) analytics(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, view)
	if !ok {
		return
	}
	if s.an == nil {
		http.NotFound(w, r)
		return
	}
	q := s.statsQuery(r, f)
	switch r.PathValue("part") {
	case "":
		rep, err := s.an.Report(r.Context(), q)
		if err != nil {
			s.analyticsFail(w, r, err)
			return
		}
		rep.Site = f.AnalyticsSite()
		httpx.JSON(w, http.StatusOK, rep)
	case "list":
		v := r.URL.Query()
		offset, _ := strconv.Atoi(v.Get("offset"))
		limit, _ := strconv.Atoi(v.Get("limit"))
		list, err := s.an.List(r.Context(), q, v.Get("dim"), offset, limit)
		if err != nil {
			s.analyticsFail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, list)
	case "export":
		if err := s.an.ServeCSV(w, r, q, "storefront-"+f.Slug); err != nil {
			s.analyticsFail(w, r, err)
		}
	default:
		http.NotFound(w, r)
	}
}

type offerPackage struct {
	ID             int           `json:"id"`
	Name           string        `json:"name"`
	DurationDays   int           `json:"duration_days"`
	MaxConnections int           `json:"max_connections"`
	Credits        credit.Amount `json:"credits"`
	InShop         bool          `json:"in_shop"`
	OperatorCents  int           `json:"operator_cents"` // the panel's price in the storefront's currency (0 = none)
	MinCents       int           `json:"min_cents"`      // the lowest price a reseller may ask (0 = none)
	PriceCents     int           `json:"price_cents"`    // what a customer pays here for its own term (0 = cannot be sold here)
	Sold           bool          `json:"sold"`           // on sale in this storefront right now
	// OwnMonths: the package's own term in months (0 = not whole months:
	// it is sold for its days only); Periods: every period it can be sold
	// for here; Custom: the storefront picked its periods (else the default).
	OwnMonths int           `json:"own_months"`
	Periods   []offerPeriod `json:"periods"`
	Custom    bool          `json:"custom"`
}

type offerRestream struct {
	ID             int            `json:"id"`
	Name           string         `json:"name"`
	Kind           string         `json:"kind"`
	MaxConnections int            `json:"max_connections"`
	InShop         bool           `json:"in_shop"`
	OperatorCents  int            `json:"operator_cents"`
	PriceCents     int            `json:"price_cents"`
	Sold           bool           `json:"sold"`
	TrialDays      int            `json:"trial_days"`
	Discounts      map[string]int `json:"discounts"` // the package's discount per period
	Periods        []offerPeriod  `json:"periods"`
	Custom         bool           `json:"custom"`
}

// offerAddon is an add-on (store/addonshop.go) as the storefront prices it:
// a month in the storefront's currency.
type offerAddon struct {
	ID            int           `json:"id"`
	Name          string        `json:"name"`
	Credits       credit.Amount `json:"credits"`        // a reseller's storefront: what a month costs it
	OperatorCents int           `json:"operator_cents"` // the panel's price (0 = none)
	MinCents      int           `json:"min_cents"`      // the lowest price a reseller may ask (0 = none)
	OwnCents      int           `json:"own_cents"`      // the storefront's own price (0 = none)
	AutoCents     int           `json:"auto_cents"`     // what it costs here without one (0 = not sold then)
	PriceCents    int           `json:"price_cents"`    // what a customer pays here for a month (0 = not sold here)
}

// offerPeriod is a period a package can be sold for in the storefront.
type offerPeriod struct {
	Months    int           `json:"months"`
	Picked    bool          `json:"picked"`     // sold here
	AutoCents int           `json:"auto_cents"` // the automatic price (0 = none)
	OwnCents  int           `json:"own_cents"`  // the storefront's own price in its currency (0 = none)
	MinCents  int           `json:"min_cents"`  // a reseller's floor for the period (0 = none)
	Credits   credit.Amount `json:"credits,omitempty"`
}

// linePeriodRows are the periods a line package can be sold for in f, with
// their prices (f with every package open: a package not picked is priced too).
func linePeriodRows(f, open *store.Storefront, p *store.Package, cur store.Currencies, credits credit.Amount) ([]offerPeriod, bool) {
	own := store.PackageMonths(p.DurationDays)
	cand := []int{0}
	if own > 0 {
		cand = append([]int{}, store.ShopPeriods...)
		if !store.ValidPeriod(own) {
			cand = append(cand, own)
		}
	}
	picked := f.LinePeriods(p)
	currency := cur.Of(f)
	out := []offerPeriod{}
	for _, m := range cand {
		_, auto, _ := store.PeriodPrice(open, p, m, cur)
		row := offerPeriod{Months: m, AutoCents: auto, Picked: inInts(picked, m),
			OwnCents: f.Periods.Line[strconv.Itoa(p.ID)][strconv.Itoa(m)][currency]}
		if m == own && row.OwnCents > 0 {
			// the term's own price is the base of the other periods: its automatic one is the panel's
			row.AutoCents, _ = store.StorefrontPrice(open, p, cur)
		}
		if f.OwnerID != nil {
			row.MinCents = store.Scale(store.MinPrice(p, cur, currency), own, m)
			row.Credits = store.ScaleUpCredits(credits, own, m)
		}
		out = append(out, row)
	}
	return out, len(f.Periods.Line[strconv.Itoa(p.ID)]) > 0
}

func inInts(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

type named struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// offer lists what the storefront can sell with its prices: for the Offer
// tab, where packages are picked and (a reseller) priced.
func (s *Service) offer(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, view)
	if !ok {
		return
	}
	ctx := r.Context()
	cur := s.bill.Currencies(ctx)
	currency := cur.Of(f)
	all, err := s.st.ListPackages(ctx, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sold, err := s.bill.PackagesIn(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// the price each package would have here, picked or not
	open := *f
	open.PackageIDs, open.RestreamPackageIDs = nil, nil
	could, err := s.bill.PackagesIn(ctx, &open)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// a reseller's storefront: only the packages it may sell, at what a line
	// costs it (its price, K-245)
	var seller map[int]credit.Amount
	if f.OwnerID != nil {
		if seller, err = s.st.SellerPrices(ctx, *f.OwnerID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	onSale, price := map[int]bool{}, map[int]int{}
	for _, p := range sold {
		onSale[p.ID] = true
	}
	for _, p := range could {
		price[p.ID] = p.PriceCents
	}
	packages, trials := []offerPackage{}, []named{}
	for i := range all {
		p := &all[i]
		if p.IsTrial {
			trials = append(trials, named{p.ID, p.Name})
			continue
		}
		if f.OwnerID != nil && p.Credits <= 0 {
			continue // a reseller's storefront sells what costs credits
		}
		credits := p.Credits
		if seller != nil {
			c, ok := seller[p.ID]
			if !ok {
				continue
			}
			credits = c
		}
		op, ok := cur.Price(p.PriceCents, p.Prices, currency)
		if !ok || op < 0 {
			op = 0
		}
		row := offerPackage{ID: p.ID, Name: p.Name, DurationDays: p.DurationDays, MaxConnections: p.MaxConnections, Credits: credits,
			InShop: p.InShop, OperatorCents: op, PriceCents: price[p.ID], Sold: onSale[p.ID], OwnMonths: store.PackageMonths(p.DurationDays)}
		if f.OwnerID != nil {
			row.MinCents = store.MinPrice(p, cur, currency)
		}
		row.Periods, row.Custom = linePeriodRows(f, &open, p, cur, credits)
		packages = append(packages, row)
	}
	restream := []offerRestream{}
	if f.OwnerID == nil {
		list, err := s.st.ListRestreamPackages(ctx, false)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		on, err := s.bill.RestreamPackagesIn(ctx, f)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		selling := map[int]bool{}
		for _, p := range on {
			selling[p.ID] = true
		}
		for i := range list {
			p := &list[i]
			if !p.Enabled {
				continue
			}
			op, ok := cur.Price(p.PriceCents, p.Prices, currency)
			if !ok || op < 0 {
				op = 0
			}
			here, _ := store.StorefrontRestreamPrice(&open, p, cur)
			row := offerRestream{ID: p.ID, Name: p.Name, Kind: p.Kind, MaxConnections: p.MaxConnections, InShop: p.InShop,
				OperatorCents: op, PriceCents: here, Sold: selling[p.ID], TrialDays: p.TrialDays, Discounts: p.PeriodDiscounts, Periods: []offerPeriod{}}
			if p.TrialDays == 0 {
				picked := f.RestreamPeriods(p)
				for _, m := range store.ShopPeriods {
					_, auto, _ := store.RestreamPeriodPrice(&open, p, m, cur)
					row.Periods = append(row.Periods, offerPeriod{Months: m, AutoCents: auto, Picked: inInts(picked, m),
						OwnCents: f.Periods.Restream[strconv.Itoa(p.ID)][strconv.Itoa(m)][currency]})
				}
				row.Custom = len(f.Periods.Restream[strconv.Itoa(p.ID)]) > 0
			}
			restream = append(restream, row)
		}
	}
	// the add-ons of lines: every enabled one, a reseller's those it may sell and that cost it credits
	cat, err := s.catalog(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	base, err := s.st.ListAddons(ctx, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	addons := []offerAddon{}
	onPlan := false // an unlimited plan: its sales cost it nothing
	if f.OwnerID != nil {
		plan, err := s.st.PlanFor(ctx, *f.OwnerID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		onPlan = plan != nil
	}
	for i := range base {
		p := cat.addons[base[i].ID] // at what a month costs the reseller
		if p == nil || f.OwnerID != nil && base[i].Credits <= 0 {
			continue
		}
		op, ok := cur.Price(p.PriceCents, p.Prices, currency)
		if !ok || op < 0 {
			op = 0
		}
		row := offerAddon{ID: p.ID, Name: p.Name, OperatorCents: op, OwnCents: f.Periods.LineAddons[strconv.Itoa(p.ID)][currency]}
		row.PriceCents, _ = store.StorefrontAddonPrice(f, p, cur)
		plain := *f
		plain.Periods.LineAddons = nil
		row.AutoCents, _ = store.StorefrontAddonPrice(&plain, p, cur)
		if f.OwnerID != nil {
			if row.MinCents = store.MinPrice(p, cur, currency); !onPlan {
				row.Credits = p.Credits
			}
		}
		addons = append(addons, row)
	}
	cats, err := s.st.ListShopCategories(ctx, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	categories := []named{}
	for _, c := range cats {
		categories = append(categories, named{c.ID, c.Name})
	}
	// unpaid orders of the checkout: they stay open when the storefront
	// starts selling through another shop (the editor warns about them)
	openOrders, err := s.st.OpenStorefrontOrders(ctx, f.ID, f.IsDefault)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"currency": currency, "packages": packages, "restream": restream, "categories": categories, "trials": trials,
		"line_addons": addons, "open_orders": openOrders})
}
