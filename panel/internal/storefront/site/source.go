package site

import (
	"context"
	"fmt"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// source is where the pages get the panel's data from: the plans and
// prices of a storefront, the catalogue's figures and artwork, posts and
// reviews. The store answers in production; the tests bring their own.
type source interface {
	// pages are the enabled pages of a storefront in menu order.
	pages(ctx context.Context, f *store.Storefront) []store.StorefrontPage
	// offer is what the storefront sells right now.
	offer(ctx context.Context, f *store.Storefront) offer
	// plans are the storefront's line plans by shop category, in lang.
	plans(ctx context.Context, f *store.Storefront, lang string) []planGroup
	counts(ctx context.Context) store.CatalogStats
	logos(ctx context.Context, from string) []string
	posters(ctx context.Context) []string
	channelGroups(ctx context.Context) []channelGroup
	// samples: the demo posts and reviews of a new storefront too (the preview)
	posts(ctx context.Context, f *store.Storefront, kind, lang string, limit int, samples bool) []store.StorefrontPost
	post(ctx context.Context, f *store.Storefront, kind, slug, lang string, samples bool) *store.StorefrontPost
	reviews(ctx context.Context, f *store.Storefront, samples bool) []store.StorefrontReview
}

// offer is what a storefront sells and how.
type offer struct {
	Open     bool // the shop takes orders
	Currency string
	Pay11    bool
	Manual   bool
	Trial    bool // a free trial can be asked for
	// TrialURL: the trial is asked for in another shop (the storefront sells
	// through it; Trial is then false).
	TrialURL string
	// TrialHours is how long a trial runs when every trial of the storefront
	// runs as long (0 = they differ).
	TrialHours int
	Signup     bool
	NoMAG      bool // no MAG boxes
	NoApp      bool // MAG boxes only
	Refund     map[string]string
	Notice     *notice
}

// notice is the announcement bar of a storefront.
type notice struct {
	Text map[string]string
	Link string
	Tone string
}

// planGroup is a shop category with its plans ("" = plans without one).
type planGroup struct {
	ID          int
	Slug        string
	Name        string
	Headline    string
	Description string
	Plans       []plan
}

// plan is a line package as the storefront sells it.
type plan struct {
	ID           int
	Name         string
	Tagline      string
	Badge        string
	Featured     bool
	Features     []string
	Days         int
	Connections  int
	Cents        int
	CompareCents int
	FirstOnly    bool
	Channels     int
	OrderURL     string // ordered in another shop ("" = the checkout)
	// Months: the period the plan is (a package sold for several periods
	// is a plan per period; 0 = its own term); Multi: it is one of several.
	Months int
	Multi  bool
}

// channelGroup is a live category with the number of its channels.
type channelGroup struct {
	Name  string
	Count int
}

// storeSource reads from the database and the payments.
type storeSource struct {
	st   *store.Store
	bill Billing
}

func (s *storeSource) pages(ctx context.Context, f *store.Storefront) []store.StorefrontPage {
	list, _ := s.st.StorefrontPages(ctx, f.ID, true)
	return list
}

func (s *storeSource) offer(ctx context.Context, f *store.Storefront) offer {
	if s.bill == nil {
		return offer{Currency: f.Currency}
	}
	o := s.bill.OfferIn(ctx, f)
	opt := s.bill.ShopOptionsIn(ctx, f)
	out := offer{Open: o.ShopEnabled, Currency: o.Currency, Pay11: o.Pay11, Manual: o.Manual, Signup: o.SignupEnabled,
		NoMAG: opt.NoMAG, NoApp: opt.NoApp && !opt.NoMAG, Refund: opt.Legal.Refund}
	if out.Currency == "" {
		out.Currency = f.Currency
	}
	// What the packages on sale are for: without one for MAG lines the shop
	// shows no MAG boxes, without one for lines with a login no apps.
	if list, err := s.bill.PackagesIn(ctx, f); err == nil && len(list) > 0 {
		mag, app := false, false
		for i := range list {
			mag, app = mag || list[i].AllowsKind("mag"), app || list[i].AllowsKind("line")
		}
		out.NoMAG, out.NoApp = out.NoMAG || !mag, out.NoApp || !app
	}
	trials := s.bill.TrialPackages(ctx, f)
	out.Trial = o.Trial && len(trials) > 0
	if o.Trial {
		out.TrialURL = s.bill.TrialURLIn(ctx, f)
	}
	for i, p := range trials {
		h := p.DurationDays * 24
		if p.TrialHours != nil && *p.TrialHours > 0 {
			h = *p.TrialHours
		}
		if i > 0 && h != out.TrialHours {
			out.TrialHours = 0
			break
		}
		out.TrialHours = h
	}
	if a := opt.Announcement; a.Enabled && len(a.Text) > 0 {
		out.Notice = &notice{Text: a.Text, Link: a.Link, Tone: a.Tone}
	}
	return out
}

func (s *storeSource) plans(ctx context.Context, f *store.Storefront, lang string) []planGroup {
	if s.bill == nil {
		return nil
	}
	list, err := s.bill.PackagesIn(ctx, f)
	if err != nil || len(list) == 0 {
		return nil
	}
	var out []planGroup
	byID := map[int]int{}
	if cats, err := s.st.ListShopCategories(ctx, true); err == nil {
		for _, c := range cats {
			if !f.ShowsCategory(c.ID) {
				continue
			}
			byID[c.ID] = len(out)
			out = append(out, planGroup{ID: c.ID, Slug: c.Slug, Name: c.Translations.Text(lang, "name", c.Name),
				Headline: c.Translations.Text(lang, "headline", c.Headline), Description: c.Translations.Text(lang, "description", c.Description)})
		}
	}
	// the channels of a plan: counted once per set of bouquets
	channels := map[string]int{}
	count := func(ids []int) int {
		key := fmt.Sprint(ids)
		if n, ok := channels[key]; ok {
			return n
		}
		n, _ := s.st.ChannelCount(ctx, ids)
		channels[key] = n
		return n
	}
	var loose []plan
	periods := map[int]int{}
	for _, p := range list {
		periods[p.ID] = len(p.Periods)
	}
	for _, p := range store.ExpandPeriods(list) {
		if p.RenewOnly {
			continue // sold to existing lines only
		}
		pl := plan{ID: p.ID, Months: p.Months, Multi: periods[p.ID] > 1, Name: p.Translations.Text(lang, "name", p.Name), Tagline: p.Translations.Text(lang, "tagline", p.Tagline),
			Badge: p.Translations.Text(lang, "badge", p.Badge), Featured: p.Featured, Features: lines(p.Translations.Text(lang, "features", p.Features)),
			Days: p.DurationDays, Connections: p.MaxConnections, Cents: p.PriceCents, CompareCents: p.CompareCents, FirstOnly: p.FirstOnly,
			Channels: count(p.BouquetIDs), OrderURL: p.OrderURL}
		if p.ShopCategoryID != nil {
			if i, ok := byID[*p.ShopCategoryID]; ok {
				out[i].Plans = append(out[i].Plans, pl)
				continue
			}
		}
		loose = append(loose, pl)
	}
	if len(loose) > 0 {
		out = append([]planGroup{{Slug: "plans", Plans: loose}}, out...)
	}
	shown := out[:0]
	for _, g := range out {
		if len(g.Plans) > 0 {
			shown = append(shown, g)
		}
	}
	return shown
}

func (s *storeSource) counts(ctx context.Context) store.CatalogStats {
	c, _ := s.st.CatalogCounts(ctx)
	return c
}

// logos are the channel logos of the shop: the ones the operator picked for
// the place, else the daily automatic choice.
func (s *storeSource) logos(ctx context.Context, from string) []string {
	key := store.ShopLogosMain
	if from == "restream" {
		key = store.ShopLogosRestream
	}
	if picked := s.st.ShopPickedLogos(ctx, key); len(picked) > 0 {
		return picked
	}
	_, logos, _ := s.st.ShopShowcase(ctx)
	return logos
}

func (s *storeSource) posters(ctx context.Context) []string {
	posters, _, _ := s.st.ShopShowcase(ctx)
	return posters
}

func (s *storeSource) channelGroups(ctx context.Context) []channelGroup {
	cats, err := s.st.CachedCategories(ctx)
	if err != nil {
		return nil
	}
	var out []channelGroup
	for _, c := range cats {
		if c.Type == "live" && !c.IsAdult && c.StreamCount > 0 {
			out = append(out, channelGroup{Name: c.Name, Count: c.StreamCount})
		}
	}
	return out
}

func (s *storeSource) posts(ctx context.Context, f *store.Storefront, kind, lang string, limit int, samples bool) []store.StorefrontPost {
	list, _ := s.st.StorefrontPosts(ctx, f.ID, store.PostFilter{Kind: kind, Lang: lang, Published: true, Samples: samples, Limit: limit})
	return list
}

func (s *storeSource) post(ctx context.Context, f *store.Storefront, kind, slug, lang string, samples bool) *store.StorefrontPost {
	p, err := s.st.StorefrontPostBySlug(ctx, f.ID, kind, slug, lang, samples)
	if err != nil {
		return nil
	}
	return p
}

func (s *storeSource) reviews(ctx context.Context, f *store.Storefront, samples bool) []store.StorefrontReview {
	list, _ := s.st.StorefrontReviews(ctx, f.ID, true, samples, 200)
	return list
}

// lines splits a text into its non-empty lines.
func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
