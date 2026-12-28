package site

import (
	"context"
	"encoding/json"
	"html/template"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// Options change how a page is rendered.
type Options struct {
	// Preview is the preview token: the page's links stay inside the preview
	// (/_sf/<slug>/…?preview=…), search engines are kept out, sections
	// without content show a placeholder.
	Preview string
	// Tokens and ThemeID replace the storefront's (the editor's unsaved look).
	Tokens  map[string]string
	ThemeID string
	// Variant is the A/B variant per hero id (missing = a).
	Variant map[string]string
	// Pages are the storefront's pages for the menu (nil = read them).
	Pages []store.StorefrontPage
}

// view is everything a page's templates see.
type view struct {
	b *i18n.Bundle

	F       *store.Storefront
	Theme   string
	Mode    string // dark | light
	Lang    string
	Kind    string // page | posts | post | review | gone
	Page    string // the kind of the storefront page (home, pricing, …) when Kind is page
	Preview bool
	L       links

	// head
	Title       string
	Description string
	Canonical   string
	OGImage     string
	OGType      string
	Robots      string
	Alternates  []alternate
	LD          []any
	Style       template.CSS
	CSSHref     string
	JSHref      string
	Preload     []string
	Favicon     string
	Site        string // the analytics site of the page's beacons
	NotFound    bool   // the "no such page" page: its beacon is a notfound, no page view

	// chrome
	Name     string
	Logo     string
	HomeHref string
	Nav      []navItem
	More     []navItem // post lists (footer, and the menu when it is short)
	Legal    []navItem
	Langs    []langItem
	LangName string
	BuyHref  string // "see the plans"
	TryHref  string // "" = no trial
	Account  string
	Notice   *noticeView
	Support  supportView
	Tagline  string // the footer's line about the shop
	Year     int
	Ticker   []string // sports: the strip above the menu
	From     *price   // the lowest plan price ("from …")

	// content
	Heading  string // the page's h1 when no hero carries it
	Intro    string
	Sections []*section
	Posts    *postsView
	Post     *postView
	Review   *reviewView
	Crumbs   []crumb

	offer   offer
	faq     []qa
	offers  []ldOffer
	hasH1   bool
	pages   []store.StorefrontPage
	variant map[string]string
	tokens  map[string]string
	groups  []planGroup // the storefront's plans, read once per page
	read    bool
}

type alternate struct{ Lang, URL string }

type navItem struct {
	Label   string
	Href    string
	Current bool
	Ext     bool // leaves the site
}

type langItem struct {
	Code, Name, Href string
	Current          bool
}

type noticeView struct{ Text, Link, Tone string }

type supportView struct {
	Email, Telegram, WhatsApp, Hours string
}

// section is one section of a page for its template.
type section struct {
	V     *view
	Type  string
	ID    string
	Tpl   string // the template that draws it
	Empty bool   // nothing to show yet (drawn as a note in the preview only)
	// Anchor is a second id the section answers to: "plans" for the first
	// plans of a page, "contact" for its first contact section (what the
	// buttons of the page jump to).
	Anchor string
	// Head is the section's own title ("" without one): the entries of a
	// theme's list of the page's contents.
	Head string
	D    any
	// Pic is the section's picture beside its text (nil = none).
	Pic *picView
}

type picView struct{ Src, Alt string }

// T translates a text of the pages (keys sf.*).
func (v *view) T(key string, args ...string) string { return v.b.T(v.Lang, "sf."+key, args...) }

// tx picks a storefront text in the page's language.
func (v *view) tx(m map[string]string) string { return strings.TrimSpace(v.F.Text(m, v.Lang)) }

var langNames = map[string]string{"en": "English", "de": "Deutsch", "tr": "Türkçe", "es": "Español", "fr": "Français"}

// ogLocales are the languages as Open Graph names them.
var ogLocales = map[string]string{"en": "en_US", "de": "de_DE", "tr": "tr_TR", "es": "es_ES", "fr": "fr_FR"}

// OGLocale is the page's language for og:locale.
func (v *view) OGLocale() string { return ogLocales[v.Lang] }

// langsOf are the languages of a storefront, the default one first.
func langsOf(f *store.Storefront) (langs []string, def string) {
	def = f.DefaultLang
	if def == "" {
		def = "en"
	}
	langs = []string{def}
	for _, l := range f.Langs {
		if l != def && locales[l] {
			langs = append(langs, l)
		}
	}
	return langs, def
}

// newView prepares what every page of a storefront shares: look, menu,
// languages, footer.
func (s *Service) newView(ctx context.Context, f *store.Storefront, lang string, o Options) *view {
	langs, def := langsOf(f)
	if !has(langs, lang) {
		lang = def
	}
	theme := f.ThemeID
	if o.ThemeID != "" && storefront.ValidTheme(o.ThemeID) {
		theme = o.ThemeID
	}
	if !storefront.ValidTheme(theme) {
		theme = storefront.Themes()[0].ID
	}
	own := f.Tokens
	if o.Tokens != nil {
		own = o.Tokens
	}
	tokens := safeTokens(theme, own)
	v := &view{b: s.b, F: f, Theme: theme, Mode: tokens["mode"], Lang: lang, Preview: o.Preview != "",
		L: links{def: def, slug: f.Slug, preview: o.Preview}, Name: f.Name, Year: s.now().Year(), Account: "/account",
		variant: o.Variant, tokens: tokens, OGType: "website", LangName: langNames[lang]}
	v.Site = AnalyticsSite(f)
	v.Style = themeStyle(tokens, s.as)
	v.CSSHref, v.JSHref = s.as.url(theme+".css"), s.as.url("sf.js")
	v.Preload = preloads(tokens, s.as)
	v.HomeHref = v.L.rel(lang, "")
	v.Logo, v.Favicon, v.OGImage = f.Logo, f.Favicon, f.OGImage
	if tokens["mode"] == "dark" && f.LogoDark != "" {
		v.Logo = f.LogoDark
	}
	if !storefront.ValidAsset(v.Logo) {
		v.Logo = ""
	}
	if !storefront.ValidAsset(v.Favicon) {
		v.Favicon = ""
	}
	if !storefront.ValidAsset(v.OGImage) {
		v.OGImage = ""
	}
	if f.Status != "published" || v.Preview {
		v.Robots = "noindex, nofollow"
	}
	if s.src != nil {
		v.offer = s.src.offer(ctx, f)
	}
	v.pages = o.Pages
	if v.pages == nil && s.src != nil {
		v.pages = s.src.pages(ctx, f)
	}

	// menu: the pages in their order, without the home page; legal texts
	// (terms, privacy, imprint) belong to the footer, not to the menu
	var legalPages []navItem
	for _, p := range v.pages {
		if p.Path == "" || !p.Enabled {
			continue
		}
		it := navItem{Label: v.navLabel(&p), Href: v.L.rel(lang, p.Path)}
		if storefront.LegalPage(f, p.Path) {
			if !legalLinked(f, p.Path) {
				legalPages = append(legalPages, it)
			}
			continue
		}
		v.Nav = append(v.Nav, it)
	}
	// post lists that have something to read
	if s.src != nil {
		seen := map[string]bool{}
		for _, p := range s.src.posts(ctx, f, "", lang, 200, v.Preview) {
			seen[p.Kind] = true
		}
		for _, k := range []string{"blog", "news", "offer", "help"} {
			if seen[k] {
				v.More = append(v.More, navItem{Label: v.T("posts_" + k), Href: v.L.rel(lang, postSegment(k))})
			}
		}
	}
	for _, l := range langs {
		v.Langs = append(v.Langs, langItem{Code: l, Name: langNames[l], Href: v.L.rel(l, ""), Current: l == lang})
	}
	if len(v.Langs) < 2 {
		v.Langs = nil
	}
	legal := func(key, u string) {
		if u = safeURL(u); u != "" {
			v.Legal = append(v.Legal, navItem{Label: v.T(key), Href: u, Ext: strings.HasPrefix(u, "https://")})
		}
	}
	legal("terms", f.Legal.TermsURL)
	legal("privacy", f.Legal.PrivacyURL)
	legal("imprint", f.Legal.ImprintURL)
	v.Legal = append(v.Legal, legalPages...)
	v.Support = supportView{Email: cleanEmail(f.Support.Email), Telegram: handle(f.Support.Telegram), WhatsApp: digits(f.Support.WhatsApp), Hours: v.tx(f.Support.Hours)}
	v.Tagline = v.tx(f.SEO.Description)
	if n := v.offer.Notice; n != nil {
		if text := v.tx(n.Text); text != "" {
			v.Notice = &noticeView{Text: text, Link: safeURL(n.Link), Tone: n.Tone}
		}
	}
	v.BuyHref = v.target("pricing", "")
	switch {
	case v.offer.Trial:
		v.TryHref = trialPath
	case v.offer.TrialURL != "":
		v.TryHref = v.offer.TrialURL // asked for in the shop the storefront sells through
	}
	return v
}

// popView is the card offering the free trial (a storefront option).
type popView struct {
	Title, Text string
	Hours       string // "Runs for 24 hours" ("" = the trials differ)
	Delay       int    // seconds before it opens
	Href        string
}

// Pop is the free trial card of a page (nil = none): while the storefront
// offers a trial, not on its pricing page (the trial is offered there) nor
// on a page that is gone.
func (v *view) Pop() *popView {
	o := v.F.Options.TrialPopup
	if !o.On || v.TryHref == "" || v.Kind == "gone" || (v.Kind == "page" && v.Page == "pricing") {
		return nil
	}
	p := &popView{Title: or(v.tx(o.Title), v.T("trial_pop_title")), Text: or(v.tx(o.Text), v.T("try_text")), Delay: o.Delay, Href: v.TryHref}
	if p.Delay < 10 || p.Delay > 120 {
		p.Delay = 25
	}
	switch h := v.offer.TrialHours; {
	case h == 1:
		p.Hours = v.T("trial_pop_hour")
	case h > 48 && h%24 == 0:
		p.Hours = v.T("trial_pop_days", "n", strconv.Itoa(h/24))
	case h > 0:
		p.Hours = v.T("trial_pop_hours", "n", strconv.Itoa(h))
	}
	return p
}

// navLabel is the name of a page in the menu: one word for the kinds of
// page every shop has, the title for the owner's own pages.
func (v *view) navLabel(p *store.StorefrontPage) string {
	switch p.Kind {
	case "pricing", "faq", "devices", "channels", "contact":
		return v.T("nav_" + p.Kind)
	}
	return v.pageLabel(p)
}

// legalLinked reports whether one of the storefront's legal links already
// points to the page at a path, so the footer does not name it twice.
func legalLinked(f *store.Storefront, p string) bool {
	for _, u := range []string{f.Legal.TermsURL, f.Legal.PrivacyURL, f.Legal.ImprintURL} {
		if strings.HasPrefix(u, "/") && strings.Trim(u, "/") == p {
			return true
		}
	}
	return false
}

// pageLabel is the name of a page as its heading: its title, else what its
// kind is called.
func (v *view) pageLabel(p *store.StorefrontPage) string {
	if t := v.tx(p.Title); t != "" {
		return t
	}
	switch p.Kind {
	case "home", "pricing", "faq", "devices", "channels", "contact":
		return v.T("nav_" + p.Kind)
	}
	return strings.ReplaceAll(p.Path, "-", " ")
}

// hasPage reports whether the storefront has an enabled page of a kind and
// returns its path.
func (v *view) pageOfKind(kind string) (string, bool) {
	for _, p := range v.pages {
		if p.Kind == kind && p.Enabled {
			return p.Path, true
		}
	}
	return "", false
}

// target is where a call to action goes: the plans, the trial, the contact
// page or a link of the owner's.
func (v *view) target(kind, link string) string {
	switch kind {
	case "trial":
		if v.TryHref != "" {
			return v.TryHref
		}
		return v.target("pricing", "")
	case "contact":
		if p, ok := v.pageOfKind("contact"); ok {
			return v.L.rel(v.Lang, p)
		}
		return v.L.anchor(v.Lang, "", "contact")
	case "url":
		if u := safeURL(link); u != "" {
			return u
		}
	}
	if p, ok := v.pageOfKind("pricing"); ok {
		return v.L.rel(v.Lang, p)
	}
	return v.L.anchor(v.Lang, "", "plans")
}

// finish fills in the head of the page once its content is known.
func (v *view) finish(path string, lastCrumb string) {
	f := v.F
	langs, def := langsOf(f)
	host := f.PrimaryHost
	if !v.Preview && host != "" {
		v.Canonical = abs(host, v.Lang, def, path)
		if len(langs) > 1 && v.Kind != "post" {
			for _, l := range langs {
				v.Alternates = append(v.Alternates, alternate{Lang: l, URL: abs(host, l, def, path)})
			}
			v.Alternates = append(v.Alternates, alternate{Lang: "x-default", URL: abs(host, def, def, path)})
		}
		for i := range v.Langs {
			v.Langs[i].Href = v.L.rel(v.Langs[i].Code, path)
		}
	} else {
		for i := range v.Langs {
			v.Langs[i].Href = v.L.rel(v.Langs[i].Code, path)
		}
	}
	if v.Kind == "post" || v.Kind == "review" {
		// a post exists in its language only, a review link is personal: the
		// language menu leads to the home pages
		for i := range v.Langs {
			v.Langs[i].Href = v.L.rel(v.Langs[i].Code, "")
		}
	}
	for i := range v.Nav {
		v.Nav[i].Current = v.Nav[i].Href == v.L.rel(v.Lang, path) && path != ""
	}
	if v.OGImage != "" && host != "" {
		v.OGImage = "https://" + host + v.OGImage
	}
	if host == "" || v.Preview {
		return
	}
	// structured data: who runs the shop, the plans shown, the questions
	// answered and the way to this page
	logo := ""
	if v.Logo != "" {
		logo = "https://" + host + v.Logo
	}
	v.LD = append(v.LD, orgLD(f.Name, abs(host, def, def, ""), logo, v.Support.Email, langs))
	for _, o := range v.offers {
		o.URL = "https://" + host + o.URL
		o.Image = v.OGImage
		v.LD = append(v.LD, productLD(f.Name, o))
	}
	if d := faqLD(v.faq); d != nil {
		v.LD = append(v.LD, d)
	}
	crumbs := []crumb{{Name: f.Name, URL: abs(host, v.Lang, def, "")}}
	crumbs = append(crumbs, v.Crumbs...)
	if lastCrumb != "" {
		crumbs = append(crumbs, crumb{Name: lastCrumb, URL: v.Canonical})
	}
	if d := breadcrumbLD(crumbs); d != nil {
		v.LD = append(v.LD, d)
	}
}

// buildPage turns a page's sections into what the templates draw.
func (s *Service) buildPage(ctx context.Context, v *view, p *store.StorefrontPage) {
	v.Kind, v.Page = "page", p.Kind
	anchored := map[string]bool{}
	for _, sec := range p.Sections {
		if sec.Hidden {
			continue
		}
		data, err := storefront.Decode(sec)
		if err != nil {
			continue
		}
		out := &section{V: v, Type: sec.Type, ID: sec.ID, Tpl: "sec-" + sec.Type}
		if !abTestRe.MatchString(out.ID) {
			out.ID = sec.Type + "-" + strconv.Itoa(len(v.Sections)+1)
		}
		s.buildSection(ctx, v, out, data)
		if out.D == nil || (out.Empty && !v.Preview) {
			continue
		}
		if sec.Type != "hero" && !out.Empty {
			var head struct {
				Title storefront.L `json:"title"`
			}
			if json.Unmarshal(sec.Data, &head) == nil {
				out.Head = v.tx(head.Title)
			}
		}
		// the first plans and the first contact section are what the page's
		// buttons jump to
		if anchor := map[string]string{"pricing": "plans", "contact": "contact"}[sec.Type]; anchor != "" && !out.Empty && !anchored[anchor] {
			anchored[anchor] = true
			if out.ID != anchor {
				out.Anchor = anchor
			}
		}
		v.Sections = append(v.Sections, out)
	}
	// title and description: the page's own, else the storefront's
	title, name := v.tx(p.Title), v.F.Name
	switch {
	case p.Path == "" && title == "":
		title = v.tx(v.F.SEO.Title)
		if title == "" {
			title = name
		}
	case title == "":
		title = v.pageLabel(p) + " – " + name
	case !strings.Contains(title, name):
		title += " – " + name
	}
	v.Title = title
	v.Description = v.tx(p.Description)
	if v.Description == "" && p.Path == "" {
		v.Description = v.tx(v.F.SEO.Description)
	}
	if v.Description == "" {
		v.Description = clip(v.Intro, 160)
	}
	if !v.hasH1 {
		// no hero: the page's name is its heading
		v.Heading = v.pageLabel(p)
		if p.Path == "" {
			v.Heading = name
		}
	}
	last := ""
	if p.Path != "" {
		last = v.pageLabel(p)
	}
	v.finish(p.Path, last)
}

// Contents are the sections of the page with a title of their own, for a
// list of what is on the page.
func (v *view) Contents() []*section {
	var out []*section
	for _, sec := range v.Sections {
		if sec.Head != "" {
			out = append(out, sec)
		}
	}
	return out
}

// ---- sections ---------------------------------------------------------------------

type heroView struct {
	H1       bool
	Headline string
	Subline  string
	CTA      string
	Href     string
	Try      string // a second button to the trial ("" = none)
	Image    string
	Style    string // posters | gradient | image | plain
	Badges   []string
	Posters  []string
	Test     string // A/B: the test's id ("" = none)
	Variant  string
	From     *price
}

type featureView struct {
	Icon        string
	Title, Text string
}

type featuresView struct {
	Title string
	Items []featureView
}

type planView struct {
	ID        int
	Name      string
	Tagline   string
	Badge     string
	Featured  bool
	Price     price
	Compare   string // the crossed-out price ("" = none)
	Term      string // "1 month", "12 months", "45 days"
	Monthly   string // "€7.50 per month" for terms of several months
	Conns     string // "2 connections at once"
	Channels  string
	Features  []string
	First     bool // for a first order only
	FirstNote string
	Buy       string // the button's label
	Was       string // "instead of", read out before the crossed-out price
	Href      string
	Ext       bool
	Pass      bool // the visit's campaign and referral tags go along (another shop's cart)
}

type planGroupView struct {
	Slug        string
	Name        string
	Headline    string
	Description string
	Plans       []planView
	Terms       []termView // a tab per term (pricing.by_term, 2 terms or more)
}

type termView struct {
	ID      string // the tab's id
	Key     string // the term ("m1", "m12", "d45")
	Label   string // "12 months"
	Default bool   // the tab shown first
	Plans   []planView
}

type pricingView struct {
	Title    string
	Intro    string
	Groups   []planGroupView
	Count    int // plans shown
	Refund   string
	TryHref  string
	Via      []navItem // "order by WhatsApp / Telegram"
	Checkout bool      // the plans link to the checkout
}

type compareCell struct {
	Text    string
	Yes, No bool // a feature the plan has / has not
}

type compareRow struct {
	Label string
	Cells []compareCell
}

type compareTable struct {
	ID      string // the tab's id
	Key     string // the term ("m1", "m12", "d45")
	Label   string // "12 months"
	Default bool   // the tab shown first
	Plans   []planView
	Rows    []compareRow
	plans   []*plan
}

type compareGroup struct {
	Slug   string
	Name   string
	Tabs   bool // more than one term: a tab per term
	Tables []compareTable
}

type compareView struct {
	Title  string
	Intro  string
	Groups []compareGroup
	Count  int // plans shown
}

type statView struct{ Value, Label string }

type statsView struct {
	Title string
	Items []statView
}

type logosView struct {
	Title string
	Logos []string
}

type deviceView struct {
	Kind, Name, Note string
}

type devicesView struct {
	Title string
	Items []deviceView
}

type stepView struct {
	N           int
	Title, Text string
}

type howView struct {
	Title string
	Steps []stepView
}

type faqView struct {
	Title string
	Items []qa
}

type troubleItem struct{ Problem, First string }

type troubleView struct {
	Title     string
	Intro     string
	Items     []troubleItem
	Checklist []string
	Support   bool // the support's contacts go next to the checklist
}

type reviewItem struct {
	Name  string
	Stars int
	Text  string
	Reply string
	Date  string
	ISO   string
}

type reviewsView struct {
	Title   string
	Items   []reviewItem
	Summary string // "4.6 of 5 from 12 reviews"
}

type payMethod struct{ Icon, Label, Text string }

type paymentView struct {
	Title   string
	Note    string
	Methods []payMethod
}

type richView struct {
	Title string
	HTML  template.HTML
}

type ctaView struct {
	Headline, Text, Button, Href string
}

type contactView struct {
	Title string
	Intro string
	supportView
	Form bool
}

type channelsView struct {
	Title  string
	Intro  string
	Groups []channelGroup
}

type postCard struct {
	Title, Summary, Href, Cover, Kind, Date, ISO string
}

type postsSection struct {
	Title string
	Items []postCard
	More  string // the list of all of them
}

func (s *Service) buildSection(ctx context.Context, v *view, out *section, data any) {
	f := v.F
	if p := pictureOf(data); p != nil && storefront.ValidAsset(p.Image) && p.Image != "" {
		out.Pic = &picView{Src: p.Image, Alt: v.tx(p.ImageAlt)}
	}
	switch d := data.(type) {
	case *storefront.Hero:
		h := heroView{Headline: v.tx(d.Headline), Subline: v.tx(d.Subline), CTA: v.tx(d.CTALabel), Href: v.target(d.CTATarget, d.CTAURL), Style: d.Style}
		if d.AB && d.B != nil {
			h.Test, h.Variant = out.ID, "a"
			if v.variant[out.ID] == "b" {
				h.Variant = "b"
				// B's empty fields fall back to A
				if t := v.tx(d.B.Headline); t != "" {
					h.Headline = t
				}
				if t := v.tx(d.B.Subline); t != "" {
					h.Subline = t
				}
				if t := v.tx(d.B.CTALabel); t != "" {
					h.CTA = t
				}
			}
		}
		if h.Style == "" {
			h.Style = v.tokens["hero_style"]
		}
		if storefront.ValidAsset(d.Image) {
			h.Image = d.Image
		}
		if h.Style == "image" && h.Image == "" {
			h.Image = s.as.artURL(v.Theme, v.tokens, f.ID) // nothing uploaded yet: the brand art
		}
		if h.Style == "posters" && s.src != nil {
			h.Posters = limit(s.src.posters(ctx), 18)
		}
		if h.CTA == "" {
			h.CTA = v.T("see_plans")
		}
		if v.TryHref != "" && d.CTATarget != "trial" {
			h.Try = v.TryHref
		}
		for _, b := range d.Badges {
			if t := v.tx(b); t != "" {
				h.Badges = append(h.Badges, t)
			}
		}
		if !v.hasH1 {
			h.H1, v.hasH1 = true, true
			v.Ticker = h.Badges
			if v.Intro == "" {
				v.Intro = h.Subline
			}
		}
		h.From = v.from(ctx, s)
		out.Tpl = "hero-" + v.Theme
		out.D = h
	case *storefront.Features:
		fv := featuresView{Title: v.tx(d.Title)}
		for _, it := range d.Items {
			if t := v.tx(it.Title); t != "" {
				fv.Items = append(fv.Items, featureView{Icon: it.Icon, Title: t, Text: v.tx(it.Text)})
			}
		}
		out.D, out.Empty = fv, len(fv.Items) == 0
	case *storefront.Pricing:
		pv := s.pricing(ctx, v, d)
		// a shop without plans on sale says so instead of hiding the section
		out.D = pv
	case *storefront.Compare:
		cv := s.compare(ctx, v, d)
		out.D, out.Empty = cv, cv.Count == 0
	case *storefront.Stats:
		sv := statsView{Title: v.tx(d.Title)}
		if s.src != nil {
			c := s.src.counts(ctx)
			for _, k := range d.Show {
				n := map[string]int{"channels": c.Channels, "movies": c.Movies, "series": c.Series}[k]
				if n > 0 {
					sv.Items = append(sv.Items, statView{Value: number(n, v.Lang), Label: v.T("stat_" + k)})
				}
			}
		}
		out.D, out.Empty = sv, len(sv.Items) == 0
	case *storefront.Logos:
		lv := logosView{Title: v.tx(d.Title)}
		if s.src != nil {
			max := d.Max
			if max <= 0 {
				max = 18
			}
			for _, u := range limit(s.src.logos(ctx, d.Source), max) {
				if u = safeImage(u); u != "" {
					lv.Logos = append(lv.Logos, u)
				}
			}
		}
		out.D, out.Empty = lv, len(lv.Logos) == 0
	case *storefront.Devices:
		dv := devicesView{Title: v.tx(d.Title)}
		for _, it := range d.Items {
			if (it.Kind == "mag" && v.offer.NoMAG) || (it.Kind != "mag" && v.offer.NoApp) {
				continue // the shop does not sell lines for it
			}
			dv.Items = append(dv.Items, deviceView{Kind: it.Kind, Name: v.T("device_" + it.Kind), Note: v.tx(it.Note)})
		}
		out.D, out.Empty = dv, len(dv.Items) == 0
	case *storefront.How:
		hv := howView{Title: v.tx(d.Title)}
		for _, st := range d.Steps {
			if t := v.tx(st.Title); t != "" {
				hv.Steps = append(hv.Steps, stepView{N: len(hv.Steps) + 1, Title: t, Text: v.tx(st.Text)})
			}
		}
		out.D, out.Empty = hv, len(hv.Steps) == 0
	case *storefront.FAQ:
		fv := faqView{Title: v.tx(d.Title)}
		for _, it := range d.Items {
			if q, a := v.tx(it.Q), v.tx(it.A); q != "" && a != "" {
				fv.Items = append(fv.Items, qa{Q: q, A: a})
			}
		}
		v.faq = append(v.faq, fv.Items...)
		out.D, out.Empty = fv, len(fv.Items) == 0
	case *storefront.Troubleshoot:
		tv := troubleView{Title: v.tx(d.Title), Intro: v.tx(d.Intro)}
		for _, it := range d.Items {
			if p, first := v.tx(it.Problem), v.tx(it.First); p != "" && first != "" {
				tv.Items = append(tv.Items, troubleItem{Problem: p, First: first})
			}
		}
		for _, x := range d.Checklist {
			if t := v.tx(x); t != "" {
				tv.Checklist = append(tv.Checklist, t)
			}
		}
		su := v.Support
		tv.Support = su.Email != "" || su.Telegram != "" || su.WhatsApp != ""
		out.D, out.Empty = tv, len(tv.Items) == 0 && len(tv.Checklist) == 0
	case *storefront.Reviews:
		rv := reviewsView{Title: v.tx(d.Title)}
		if s.src != nil {
			all := s.src.reviews(ctx, f, v.Preview)
			max := d.Max
			if max <= 0 {
				max = 6
			}
			sum, n := 0, 0
			for _, r := range all {
				if r.Stars == nil || *r.Stars < 1 || *r.Stars > 5 {
					continue
				}
				sum, n = sum+*r.Stars, n+1
				if len(rv.Items) < max {
					it := reviewItem{Name: strings.TrimSpace(r.Name), Stars: *r.Stars, Text: strings.TrimSpace(r.Body), Reply: strings.TrimSpace(r.Reply)}
					if it.Name == "" {
						it.Name = v.T("review_anonymous")
					}
					if r.WrittenAt != nil {
						it.Date, it.ISO = date(*r.WrittenAt, v.Lang), r.WrittenAt.UTC().Format("2006-01-02")
					}
					rv.Items = append(rv.Items, it)
				}
			}
			if n > 0 {
				rv.Summary = v.T("reviews_summary", "avg", decimal(float64(sum)/float64(n), v.Lang), "n", strconv.Itoa(n))
			}
		}
		out.D, out.Empty = rv, len(rv.Items) == 0
	case *storefront.Payment:
		pv := paymentView{Title: v.tx(d.Title), Note: v.tx(d.Note)}
		if v.offer.Pay11 {
			pv.Methods = append(pv.Methods, payMethod{Icon: "coin", Label: "11Pay", Text: v.T("pay_crypto_text")})
		}
		if v.offer.BTCPay {
			pv.Methods = append(pv.Methods, payMethod{Icon: "coin", Label: v.T("pay_crypto"), Text: v.T("pay_crypto_text")})
		}
		if v.offer.Manual {
			pv.Methods = append(pv.Methods, payMethod{Icon: "bank", Label: v.T("pay_manual"), Text: v.T("pay_manual_text")})
		}
		out.D, out.Empty = pv, len(pv.Methods) == 0 && pv.Note == ""
	case *storefront.RichText:
		html := v.tx(d.HTML)
		out.D, out.Empty = richView{Title: v.tx(d.Title), HTML: richHTML(html)}, strings.TrimSpace(html) == ""
		if v.Intro == "" {
			v.Intro = stripTags(html)
		}
	case *storefront.CTA:
		cv := ctaView{Headline: v.tx(d.Headline), Text: v.tx(d.Text), Button: v.tx(d.Button), Href: v.target(d.Target, d.URL)}
		if cv.Button == "" {
			cv.Button = v.T("see_plans")
		}
		out.D, out.Empty = cv, cv.Headline == "" && cv.Text == ""
	case *storefront.Contact:
		cv := contactView{Title: v.tx(d.Title), Intro: v.tx(d.Intro), supportView: v.Support, Form: d.Form && s.canContact(f)}
		out.D = cv
		out.Empty = !cv.Form && cv.Email == "" && cv.Telegram == "" && cv.WhatsApp == ""
	case *storefront.Channels:
		cv := channelsView{Title: v.tx(d.Title), Intro: v.tx(d.Intro)}
		if s.src != nil {
			max := d.Max
			if max <= 0 {
				max = 24
			}
			cv.Groups = limit(s.src.channelGroups(ctx), max)
		}
		out.D, out.Empty = cv, len(cv.Groups) == 0
	case *storefront.Posts:
		pv := postsSection{Title: v.tx(d.Title)}
		if s.src != nil {
			max := d.Max
			if max <= 0 {
				max = 3
			}
			for _, p := range s.src.posts(ctx, f, d.Kind, v.Lang, max, v.Preview) {
				pv.Items = append(pv.Items, v.postCard(&p))
			}
			if d.Kind != "" && len(pv.Items) > 0 {
				pv.More = v.L.rel(v.Lang, postSegment(d.Kind))
			}
		}
		out.D, out.Empty = pv, len(pv.Items) == 0
	}
}

// from is the lowest price of the storefront's plans (nil without plans).
func (v *view) from(ctx context.Context, s *Service) *price {
	if v.From != nil || s.src == nil || (!v.offer.Open && !v.Preview) {
		return v.From
	}
	low := 0
	for _, g := range v.plans(ctx, s) {
		for _, p := range g.Plans {
			if p.Cents > 0 && (low == 0 || p.Cents < low) {
				low = p.Cents
			}
		}
	}
	if low > 0 {
		p := money(low, v.offer.Currency, v.Lang)
		v.From = &p
	}
	return v.From
}

// orderVia is how the plans are ordered: by message (WhatsApp / Telegram
// links) instead of or next to the checkout.
type orderVia struct {
	Via      []navItem
	wa, tg   string
	Checkout bool // the plans link to the checkout
}

func (v *view) orderVia() orderVia {
	o := orderVia{Checkout: true}
	via := v.F.Options.OrderVia
	if via.Mode == "extra" || via.Mode == "only" {
		if via.WhatsApp && v.Support.WhatsApp != "" {
			o.wa = "https://wa.me/" + v.Support.WhatsApp
			o.Via = append(o.Via, navItem{Label: v.T("order_whatsapp"), Href: o.wa, Ext: true})
		}
		if via.Telegram && v.Support.Telegram != "" {
			o.tg = "https://t.me/" + v.Support.Telegram
			o.Via = append(o.Via, navItem{Label: v.T("order_telegram"), Href: o.tg, Ext: true})
		}
	}
	o.Checkout = !(via.Mode == "only" && len(o.Via) > 0)
	return o
}

// plan turns a package into what a plan card (or a column of the
// comparison) shows. highlight is the plan the section puts forward (0 =
// the packages' own choice), old shows the crossed-out former price.
func (v *view) plan(p *plan, highlight int, old bool, o orderVia) planView {
	cur := v.offer.Currency
	pl := planView{ID: p.ID, Name: p.Name, Tagline: p.Tagline, Badge: p.Badge, Featured: p.Featured, Price: money(p.Cents, cur, v.Lang),
		Features: p.Features, First: p.FirstOnly, FirstNote: v.T("plan_first_only"), Buy: v.T("plan_choose"), Was: v.T("plan_was"), Href: checkoutPath(p.ID, p.Months)}
	if highlight != 0 {
		pl.Featured = p.ID == highlight
	}
	if pl.Featured && pl.Badge == "" {
		pl.Badge = v.T("plan_popular")
	}
	if old && p.CompareCents > p.Cents {
		pl.Compare = money(p.CompareCents, cur, v.Lang).Text
	}
	m := months(p.Days)
	if p.Months > 0 {
		m = p.Months
	}
	switch {
	case m == 1:
		pl.Term = v.T("term_month")
	case m > 1:
		pl.Term = v.T("term_months", "n", strconv.Itoa(m))
		pl.Monthly = v.T("per_month_eq", "price", money((p.Cents+m/2)/m, cur, v.Lang).Text)
	case p.Days == 1:
		pl.Term = v.T("term_day")
	default:
		pl.Term = v.T("term_days", "n", strconv.Itoa(p.Days))
	}
	switch {
	case p.Connections == 1:
		pl.Conns = v.T("conn_one")
	case p.Connections > 1:
		pl.Conns = v.T("conn_many", "n", strconv.Itoa(p.Connections))
	}
	if p.Channels > 0 {
		pl.Channels = v.T("plan_channels", "n", number(p.Channels, v.Lang))
	}
	if p.OrderURL != "" {
		// the plan is ordered in the shop the storefront sells through
		pl.Href, pl.Ext, pl.Pass = p.OrderURL, true, true
		return pl
	}
	if !o.Checkout {
		// the plan is asked for by message
		pl.Ext, pl.Buy = true, v.T("plan_ask")
		if o.wa != "" {
			ask := p.Name
			if p.Multi {
				ask += " · " + pl.Term
			}
			pl.Href = o.wa + "?text=" + url.QueryEscape(ask)
		} else {
			pl.Href = o.tg
		}
	}
	return pl
}

// pricing builds the plans of a pricing section.
func (s *Service) pricing(ctx context.Context, v *view, d *storefront.Pricing) pricingView {
	pv := pricingView{Title: v.tx(d.Title), Intro: v.tx(d.Intro), Refund: v.tx(v.offer.Refund), TryHref: v.TryHref, Checkout: true}
	if s.src == nil || (!v.offer.Open && !v.Preview) {
		return pv
	}
	o := v.orderVia()
	pv.Via, pv.Checkout = o.Via, o.Checkout
	cur := v.offer.Currency
	left := d.Max
	for _, g := range v.plans(ctx, s) {
		if len(d.CategoryIDs) > 0 && !hasInt(d.CategoryIDs, g.ID) {
			continue
		}
		gv := planGroupView{Slug: g.Slug, Name: g.Name, Headline: g.Headline, Description: g.Description}
		var shown []*plan
		for i := range g.Plans {
			if d.Max > 0 && left == 0 {
				break
			}
			left--
			p := &g.Plans[i]
			shown = append(shown, p)
			pl := v.plan(p, d.HighlightPackageID, d.ShowCompare, o)
			if o.Checkout {
				desc := pl.Tagline
				if desc == "" {
					desc = strings.Join(append([]string{pl.Term, pl.Conns}, p.Features...), " · ")
				}
				name := p.Name
				if p.Multi {
					name += " · " + pl.Term
				}
				v.offers = append(v.offers, ldOffer{Name: name, Description: clip(desc, 300), Price: pl.Price.Plain, Currency: cur, URL: pl.Href})
			}
			gv.Plans = append(gv.Plans, pl)
			pv.Count++
		}
		if ts, def := byTerm(shown, gv.Plans); d.ByTerm && len(ts) > 1 && len(ts) <= maxTabs {
			for i, idx := range ts {
				t := termView{Key: termKey(shown[idx[0]].Days), Label: gv.Plans[idx[0]].Term, Default: i == def}
				t.ID = gv.Slug + "-" + t.Key
				for _, j := range idx {
					t.Plans = append(t.Plans, gv.Plans[j])
				}
				gv.Terms = append(gv.Terms, t)
			}
		}
		if len(gv.Plans) > 0 {
			pv.Groups = append(pv.Groups, gv)
		}
	}
	return pv
}

// maxTabs is the most terms a group of plans shows as tabs (the stylesheet
// knows that many); with more, every table is shown.
const maxTabs = 8

// termKey is the term a plan is sold for, as a key: months where the days
// make whole months ("m12"), else days ("d45").
func termKey(days int) string {
	if m := months(days); m > 0 {
		return "m" + strconv.Itoa(m)
	}
	return "d" + strconv.Itoa(days)
}

// byTerm sorts plans by the term they are sold for, the shortest first: per
// term the indexes of its plans in their order. def is the term of the first
// plan put forward (views[i].Featured), else the shortest.
func byTerm(plans []*plan, views []planView) (terms [][]int, def int) {
	at := map[string]int{}
	for i, p := range plans {
		k := termKey(p.Days)
		j, ok := at[k]
		if !ok {
			j = len(terms)
			at[k] = j
			terms = append(terms, nil)
		}
		terms[j] = append(terms[j], i)
	}
	sort.SliceStable(terms, func(a, b int) bool { return plans[terms[a][0]].Days < plans[terms[b][0]].Days })
	for i, idx := range terms {
		for _, j := range idx {
			if views[j].Featured {
				return terms, i
			}
		}
	}
	return terms, 0
}

// compare builds the tables of a comparison section: per group of plans one
// table per term, so a plan is set beside the plans of its own term.
func (s *Service) compare(ctx context.Context, v *view, d *storefront.Compare) compareView {
	cv := compareView{Title: v.tx(d.Title), Intro: v.tx(d.Intro)}
	if s.src == nil || (!v.offer.Open && !v.Preview) {
		return cv
	}
	rows := d.Rows
	if len(rows) == 0 {
		rows = storefront.CompareRows
	}
	o := v.orderVia()
	cur := v.offer.Currency
	for _, g := range v.plans(ctx, s) {
		if len(d.CategoryIDs) > 0 && !hasInt(d.CategoryIDs, g.ID) {
			continue
		}
		cg := compareGroup{Slug: g.Slug, Name: or(g.Headline, g.Name)}
		ps := make([]*plan, len(g.Plans))
		pls := make([]planView, len(g.Plans))
		for i := range g.Plans {
			ps[i] = &g.Plans[i]
			pls[i] = v.plan(ps[i], 0, false, o)
		}
		ts, def := byTerm(ps, pls)
		for i, idx := range ts {
			t := compareTable{Key: termKey(ps[idx[0]].Days), Label: pls[idx[0]].Term, Default: i == def}
			t.ID = cg.Slug + "-" + t.Key
			for _, j := range idx {
				t.Plans = append(t.Plans, pls[j])
				t.plans = append(t.plans, ps[j])
			}
			t.Rows = v.compareRows(rows, t.plans, cur)
			cg.Tables = append(cg.Tables, t)
		}
		if len(cg.Tables) == 0 {
			continue
		}
		cg.Tabs = len(cg.Tables) > 1 && len(cg.Tables) <= maxTabs
		cv.Groups = append(cv.Groups, cg)
		cv.Count += len(g.Plans)
	}
	return cv
}

// compareRows are the rows of one comparison table, every cell from the
// packages.
func (v *view) compareRows(rows []string, plans []*plan, cur string) []compareRow {
	var out []compareRow
	add := func(label string, cell func(p *plan) compareCell) {
		r := compareRow{Label: label}
		filled := false
		for _, p := range plans {
			c := cell(p)
			filled = filled || c.Text != "" || c.Yes
			r.Cells = append(r.Cells, c)
		}
		if filled {
			out = append(out, r)
		}
	}
	yes := func(b bool) compareCell { return compareCell{Yes: b, No: !b} }
	for _, row := range rows {
		switch row {
		case "price":
			add(v.T("cmp_price"), func(p *plan) compareCell { return compareCell{Text: money(p.Cents, cur, v.Lang).Text} })
		case "monthly":
			add(v.T("cmp_monthly"), func(p *plan) compareCell {
				if m := months(p.Days); m > 1 {
					return compareCell{Text: money((p.Cents+m/2)/m, cur, v.Lang).Text}
				}
				return compareCell{}
			})
		case "connections":
			add(v.T("cmp_connections"), func(p *plan) compareCell {
				if p.Connections > 0 {
					return compareCell{Text: strconv.Itoa(p.Connections)}
				}
				return compareCell{}
			})
		case "channels":
			add(v.T("cmp_channels"), func(p *plan) compareCell {
				if p.Channels > 0 {
					return compareCell{Text: number(p.Channels, v.Lang)}
				}
				return compareCell{}
			})
		case "features":
			// every feature line of the plans, ticked where a plan has it
			// (the same words in each package make the same row)
			var lines []string
			for _, p := range plans {
				for _, f := range p.Features {
					if f = strings.TrimSpace(f); f != "" && !has(lines, f) {
						lines = append(lines, f)
					}
				}
			}
			for _, line := range lines {
				add(line, func(p *plan) compareCell { return yes(has(p.Features, line)) })
			}
		case "first_only":
			some := false
			for _, p := range plans {
				some = some || p.FirstOnly
			}
			if some {
				add(v.T("cmp_first_only"), func(p *plan) compareCell { return yes(p.FirstOnly) })
			}
		}
	}
	return out
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (v *view) postCard(p *store.StorefrontPost) postCard {
	c := postCard{Title: p.Title, Summary: p.Summary, Kind: v.T("posts_" + p.Kind), Href: v.L.rel(v.Lang, postSegment(p.Kind)+"/"+p.Slug)}
	if storefront.ValidAsset(p.Cover) {
		c.Cover = p.Cover
	}
	if p.PublishedAt != nil {
		c.Date, c.ISO = date(*p.PublishedAt, v.Lang), p.PublishedAt.UTC().Format("2006-01-02")
	}
	return c
}

// canContact reports whether the contact form of a storefront can deliver.
func (s *Service) canContact(f *store.Storefront) bool {
	if s.d.Contact != nil {
		return true
	}
	return s.d.Mail != nil && s.d.Mail.Enabled() && cleanEmail(f.Support.Email) != ""
}

// ---- small helpers ----------------------------------------------------------------

func limit[T any](list []T, n int) []T {
	if n > 0 && len(list) > n {
		return list[:n]
	}
	return list
}

func hasInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// number writes a count with the thousands separator of the language.
func number(n int, lang string) string {
	s := strconv.Itoa(n)
	sep := "."
	switch lang {
	case "en":
		sep = ","
	case "fr":
		sep = " "
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteString(sep)
		}
		b.WriteRune(c)
	}
	return b.String()
}

// decimal writes a figure with one decimal the way the language does.
func decimal(x float64, lang string) string {
	s := strconv.FormatFloat(x, 'f', 1, 64)
	if lang != "en" {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

// date writes a day the way the language does.
func date(t time.Time, lang string) string {
	t = t.UTC()
	if lang == "en" {
		return t.Format("2 January 2006")
	}
	return t.Format("02.01.2006")
}

// safeURL keeps links that lead to an https address or a path of the site.
func safeURL(u string) string {
	u = strings.TrimSpace(u)
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "mailto:") || (strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//")) {
		return u
	}
	return ""
}

// safeImage keeps pictures the page can show: https addresses and files of
// the panel.
// pictureOf returns the picture of a section of a type that has one.
func pictureOf(data any) *storefront.Picture {
	switch d := data.(type) {
	case *storefront.Features:
		return &d.Picture
	case *storefront.Devices:
		return &d.Picture
	case *storefront.How:
		return &d.Picture
	case *storefront.RichText:
		return &d.Picture
	case *storefront.CTA:
		return &d.Picture
	}
	return nil
}

func safeImage(u string) string {
	if strings.HasPrefix(u, "https://") || (strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//")) {
		return u
	}
	return ""
}

func cleanEmail(e string) string {
	e = strings.TrimSpace(e)
	if e == "" || strings.ContainsAny(e, " <>\"'\r\n") || strings.Count(e, "@") != 1 {
		return ""
	}
	return e
}

// handle is a Telegram name without @ (letters, digits, _).
func handle(h string) string {
	h = strings.TrimPrefix(strings.TrimSpace(h), "@")
	for _, c := range h {
		if !(c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return ""
		}
	}
	return h
}

func digits(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// plans are the storefront's plans (read once per page).
func (v *view) plans(ctx context.Context, s *Service) []planGroup {
	if !v.read {
		v.groups, v.read = s.src.plans(ctx, v.F, v.Lang), true
	}
	return v.groups
}
