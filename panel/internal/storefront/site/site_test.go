package site

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// fakeSource is a panel with a few plans, logos, posts and reviews.
type fakeSource struct {
	pg    []store.StorefrontPage
	empty bool // a panel without anything
}

func (f *fakeSource) pages(context.Context, *store.Storefront) []store.StorefrontPage { return f.pg }

func (f *fakeSource) offer(_ context.Context, sf *store.Storefront) offer {
	return offer{Open: !f.empty, Currency: sf.Currency, BTCPay: true, Manual: true, Trial: !f.empty, TrialHours: 24, Signup: true,
		Refund: map[string]string{"en": "Refunds within 3 days on request."}}
}

func (f *fakeSource) plans(context.Context, *store.Storefront, string) []planGroup {
	if f.empty {
		return nil
	}
	return []planGroup{
		{Slug: "plans", Plans: []plan{
			{ID: 1, Name: "One month", Days: 30, Connections: 1, Cents: 1299, Channels: 4200, Features: []string{"Films and series library", "Web player"}},
			{ID: 2, Name: "Half a year", Tagline: "For the long evenings", Days: 180, Connections: 2, Cents: 5999, CompareCents: 7794, Featured: true, Features: []string{"Films and series library"}},
			{ID: 3, Name: "A year", Days: 365, Connections: 3, Cents: 9900, Badge: "Best value", FirstOnly: true},
		}},
		{ID: 7, Slug: "family", Name: "Family", Headline: "For the whole household", Description: "More devices at once.", Plans: []plan{
			{ID: 4, Name: "Family month", Days: 30, Connections: 4, Cents: 1900},
		}},
	}
}

func (f *fakeSource) counts(context.Context) store.CatalogStats {
	if f.empty {
		return store.CatalogStats{}
	}
	return store.CatalogStats{Channels: 4200, Movies: 12800, Series: 950}
}

func (f *fakeSource) logos(context.Context, string) []string {
	if f.empty {
		return nil
	}
	return []string{"https://img.example/a.png", "https://img.example/b.png", "http://img.example/plain.png", "/logos/x/c.png"}
}

func (f *fakeSource) posters(context.Context) []string {
	if f.empty {
		return nil
	}
	return []string{"https://img.example/p1.jpg", "https://img.example/p2.jpg", "https://img.example/p3.jpg"}
}

func (f *fakeSource) channelGroups(context.Context) []channelGroup {
	if f.empty {
		return nil
	}
	return []channelGroup{{Name: "News", Count: 120}, {Name: "Kids", Count: 64}}
}

var testDay = time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)

func (f *fakeSource) posts(_ context.Context, _ *store.Storefront, kind, lang string, _ int, _ bool) []store.StorefrontPost {
	if f.empty || lang != "en" {
		return nil
	}
	all := []store.StorefrontPost{
		{ID: 1, Kind: "blog", Slug: "set-up-in-five-minutes", Lang: "en", Title: "Set up in five minutes", Summary: "From order to the first channel.", Status: "published", PublishedAt: &testDay, UpdatedAt: testDay},
		{ID: 2, Kind: "offer", Slug: "autumn", Lang: "en", Title: "Autumn offer", Status: "published", PublishedAt: &testDay, UpdatedAt: testDay},
	}
	var out []store.StorefrontPost
	for _, p := range all {
		if kind == "" || p.Kind == kind {
			out = append(out, p)
		}
	}
	return out
}

func (f *fakeSource) post(_ context.Context, _ *store.Storefront, kind, slug, lang string, _ bool) *store.StorefrontPost {
	if kind == "blog" && slug == "set-up-in-five-minutes" && lang == "en" {
		return &store.StorefrontPost{ID: 1, Kind: "blog", Slug: slug, Lang: "en", Title: "Set up in five minutes", Summary: "From order to the first channel.",
			Body:   `<h1>Start</h1><p style="margin:0;color:#2563eb;text-align:center">Install the app.</p><p><a href="https://example.com" style="color:#2563eb" target="_blank">More</a></p>`,
			Status: "published", PublishedAt: &testDay, UpdatedAt: testDay}
	}
	return nil
}

func (f *fakeSource) reviews(context.Context, *store.Storefront, bool) []store.StorefrontReview {
	if f.empty {
		return nil
	}
	five, four := 5, 4
	return []store.StorefrontReview{
		{ID: 1, Stars: &five, Name: "Jo", Body: "Worked at once.", Status: "published", WrittenAt: &testDay, Reply: "Thank you!"},
		{ID: 2, Stars: &four, Body: "Good.", Status: "published", WrittenAt: &testDay},
	}
}

func testService(t *testing.T, src source) *Service {
	t.Helper()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := New(Deps{Bundle: b})
	s.src = src
	return s
}

var allLangs = []string{"en", "de", "tr", "es", "fr"}

func testFront(theme string) *store.Storefront {
	return &store.Storefront{ID: 3, Slug: "north", Name: "North TV", Status: "published", Landing: "ssr", ThemeID: theme, Tokens: map[string]string{},
		DefaultLang: "en", Langs: allLangs, Currency: "EUR", PrimaryHost: "north.example", Hosts: []string{"north.example", "www.north.example"},
		Support: store.SFSupport{Email: "help@north.example", Telegram: "northtv", WhatsApp: "+49 151 0000000", Hours: map[string]string{"en": "Every day 9–21"}},
		Legal:   store.SFLegal{TermsURL: "https://north.example/terms", PrivacyURL: "/privacy", ImprintURL: "javascript:alert(1)"},
		SEO:     store.SFSEO{Title: map[string]string{"en": "North TV – television for the north"}, Description: map[string]string{"en": "Live television and a film library for every screen at home."}}}
}

var (
	h1Re  = regexp.MustCompile(`<h1[ >]`)
	keyRe = regexp.MustCompile(`[>"]sf\.[a-z_]+`)
	ldRe  = regexp.MustCompile(`(?s)<script type="application/ld\+json">(.*?)</script>`)
)

// checkHTML holds what every rendered page has to keep.
func checkHTML(t *testing.T, name, html string) {
	t.Helper()
	if n := len(h1Re.FindAllString(html, -1)); n != 1 {
		t.Errorf("%s: %d h1, want exactly one", name, n)
	}
	if m := keyRe.FindString(html); m != "" {
		t.Errorf("%s: untranslated key %q", name, m)
	}
	for _, bad := range []string{"ZgotmplZ", "AggregateRating", `"Review"`, "<no value>", "%!", "fonts.googleapis", "http://img.example"} {
		if strings.Contains(html, bad) {
			t.Errorf("%s: contains %q", name, bad)
		}
	}
	for _, m := range ldRe.FindAllStringSubmatch(html, -1) {
		var v map[string]any
		if err := json.Unmarshal([]byte(m[1]), &v); err != nil {
			t.Errorf("%s: structured data is not JSON: %v\n%s", name, err, m[1])
		} else if v["@context"] != "https://schema.org" {
			t.Errorf("%s: structured data without context: %s", name, m[1])
		}
	}
	if !strings.HasPrefix(html, "<!doctype html>") || !strings.Contains(html, "</html>") {
		t.Errorf("%s: not a whole document", name)
	}
}

// Every theme draws its sample pages in every language.
func TestSamplePagesRender(t *testing.T) {
	dump := os.Getenv("SF_DUMP") // a directory to write the pages to, for a look in a browser
	for _, theme := range storefront.Themes() {
		pages := storefront.SamplePages(theme.ID, allLangs, store.SFAudience{})
		if len(pages) != 6 {
			t.Fatalf("%s: %d sample pages", theme.ID, len(pages))
		}
		for i := range pages {
			pages[i].UpdatedAt = testDay
			secs, err := storefront.Clean(pages[i].Sections)
			if err != nil {
				t.Fatalf("%s/%s: sample page does not pass Clean: %v", theme.ID, pages[i].Path, err)
			}
			pages[i].Sections = secs
		}
		s := testService(t, &fakeSource{pg: pages})
		f := testFront(theme.ID)
		for _, lang := range allLangs {
			for i := range pages {
				name := theme.ID + "/" + lang + "/" + pages[i].Path
				out, err := s.Render(context.Background(), f, &pages[i], lang, Options{Pages: pages})
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				html := string(out)
				checkHTML(t, name, html)
				if !strings.Contains(html, `<html lang="`+lang+`" data-theme="`+theme.ID+`"`) {
					t.Errorf("%s: wrong html tag", name)
				}
				want := "https://north.example/"
				if lang != "en" {
					want += lang
					if pages[i].Path != "" {
						want += "/"
					}
				}
				want += pages[i].Path
				if !strings.Contains(html, `<link rel="canonical" href="`+want+`">`) {
					t.Errorf("%s: canonical is not %s", name, want)
				}
				if n := strings.Count(html, `<link rel="alternate" hreflang="`); n != len(allLangs)+1 {
					t.Errorf("%s: %d hreflang links, want %d", name, n, len(allLangs)+1)
				}
				if !strings.Contains(html, `hreflang="x-default" href="https://north.example/`+pages[i].Path+`"`) {
					t.Errorf("%s: no x-default", name)
				}
				if strings.Contains(html, "noindex") {
					t.Errorf("%s: a published page is noindex", name)
				}
				if pages[i].Kind == "pricing" || pages[i].Kind == "home" {
					if !strings.Contains(html, `href="/shop/checkout?plan=line:1"`) {
						t.Errorf("%s: no link to the checkout", name)
					}
					if !strings.Contains(html, `"@type":"Product"`) || !strings.Contains(html, `"priceCurrency":"EUR"`) {
						t.Errorf("%s: no product data", name)
					}
				}
				if pages[i].Kind == "faq" && !strings.Contains(html, `"@type":"FAQPage"`) {
					t.Errorf("%s: no FAQPage data", name)
				}
				if pages[i].Path != "" && !strings.Contains(html, `"@type":"BreadcrumbList"`) {
					t.Errorf("%s: no breadcrumbs", name)
				}
				if !strings.Contains(html, `"@type":"Organization"`) {
					t.Errorf("%s: no organization", name)
				}
				if dump != "" {
					file := filepath.Join(dump, theme.ID+"-"+lang+"-"+pageFile(pages[i].Path)+".html")
					_ = os.WriteFile(file, out, 0o644)
				}
			}
		}
		if dump != "" {
			for name, a := range s.as.files {
				file := filepath.Join(dump, "sf", "assets", name)
				_ = os.MkdirAll(filepath.Dir(file), 0o755)
				_ = os.WriteFile(file, a.data, 0o644)
			}
		}
	}
}

func pageFile(path string) string {
	if path == "" {
		return "home"
	}
	return path
}

// allSections is a page with one section of every type.
func allSections(t *testing.T) store.StorefrontPage {
	t.Helper()
	L := func(s string) storefront.L { return storefront.L{"en": s} }
	raw := func(v any) json.RawMessage {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	hero := storefront.Hero{Headline: L("Television, the easy way"), Subline: L("Live channels and a library."), CTALabel: L("See plans"), CTATarget: "pricing",
		Badges: []storefront.L{L("No contract"), L("Ready in minutes")}, AB: true}
	hero.B = &struct {
		Headline storefront.L `json:"headline"`
		Subline  storefront.L `json:"subline"`
		CTALabel storefront.L `json:"cta_label"`
	}{Headline: L("Your evening starts here")}
	var feats storefront.Features
	_ = json.Unmarshal([]byte(`{"title":{"en":"Why"},"items":[{"icon":"tv","title":{"en":"Live"},"text":{"en":"Channels."}},{"icon":"nope","title":{"en":"Library"},"text":{"en":"Films."}}]}`), &feats)
	var devs storefront.Devices
	_ = json.Unmarshal([]byte(`{"title":{"en":"Devices"},"items":[{"kind":"smarttv","note":{"en":"App."}},{"kind":"mag","note":{"en":"Portal."}}]}`), &devs)
	var how storefront.How
	_ = json.Unmarshal([]byte(`{"title":{"en":"How"},"steps":[{"title":{"en":"Pick"},"text":{"en":"A plan."}},{"title":{"en":"Pay"},"text":{"en":"Done."}}]}`), &how)
	var faq storefront.FAQ
	_ = json.Unmarshal([]byte(`{"title":{"en":"FAQ"},"items":[{"q":{"en":"Does it renew?"},"a":{"en":"No, you renew it yourself. <b>Really</b>."}}]}`), &faq)
	var trouble storefront.Troubleshoot
	_ = json.Unmarshal([]byte(`{"title":{"en":"If it stops"},"items":[{"problem":{"en":"The picture stops"},"first":{"en":"Restart the router."}},{"problem":{"en":"No first step"}}],"checklist":[{"en":"The device you use"}]}`), &trouble)
	secs := []store.SFSection{
		{Type: "hero", ID: "hero-1", Data: raw(hero)},
		{Type: "features", ID: "features-1", Data: raw(feats)},
		{Type: "pricing", ID: "pricing-1", Data: raw(storefront.Pricing{Title: L("Plans"), Intro: L("Pick one."), ShowCompare: true})},
		{Type: "stats", ID: "stats-1", Data: raw(storefront.Stats{Title: L("At a glance"), Show: []string{"channels", "movies", "series"}})},
		{Type: "logos", ID: "logos-1", Data: raw(storefront.Logos{Title: L("Channels"), Source: "main"})},
		{Type: "devices", ID: "devices-1", Data: raw(devs)},
		{Type: "how", ID: "how-1", Data: raw(how)},
		{Type: "faq", ID: "faq-1", Data: raw(faq)},
		{Type: "reviews", ID: "reviews-1", Data: raw(storefront.Reviews{Title: L("Reviews")})},
		{Type: "payment", ID: "payment-1", Data: raw(storefront.Payment{Title: L("Payment"), Note: L("Pay as you like.")})},
		{Type: "richtext", ID: "richtext-1", Data: raw(storefront.RichText{Title: L("About"), HTML: L(`<p>Hello <script>alert(1)</script><a href="javascript:alert(2)">x</a><b>bold</b></p>`)})},
		{Type: "cta", ID: "cta-1", Data: raw(storefront.CTA{Headline: L("Ready?"), Text: L("Start today."), Button: L("Try"), Target: "trial"})},
		{Type: "contact", ID: "contact-1", Data: raw(storefront.Contact{Title: L("Contact"), Intro: L("Write us."), Form: true})},
		{Type: "channels", ID: "channels-1", Data: raw(storefront.Channels{Title: L("Line-up")})},
		{Type: "posts", ID: "posts-1", Data: raw(storefront.Posts{Title: L("From the blog"), Kind: "blog"})},
		{Type: "compare", ID: "compare-1", Data: raw(storefront.Compare{Title: L("Side by side")})},
		{Type: "troubleshoot", ID: "troubleshoot-1", Data: raw(trouble)},
		{Type: "cta", ID: "hidden-1", Hidden: true, Data: raw(storefront.CTA{Headline: L("Hidden headline")})},
	}
	clean, err := storefront.Clean(secs)
	if err != nil {
		t.Fatal(err)
	}
	return store.StorefrontPage{Path: "", Kind: "home", Enabled: true, Sections: clean, UpdatedAt: testDay}
}

// Every theme draws every type of section.
func TestAllSectionTypes(t *testing.T) {
	pg := allSections(t)
	if len(pg.Sections) != len(storefront.SectionTypes)+1 {
		t.Fatalf("the test page has %d sections, there are %d types", len(pg.Sections), len(storefront.SectionTypes))
	}
	for _, theme := range storefront.Themes() {
		s := testService(t, &fakeSource{pg: []store.StorefrontPage{pg}})
		s.d.Contact = func(context.Context, *store.Storefront, ContactMessage) error { return nil }
		f := testFront(theme.ID)
		out, err := s.Render(context.Background(), f, &pg, "en", Options{})
		if err != nil {
			t.Fatalf("%s: %v", theme.ID, err)
		}
		html := string(out)
		checkHTML(t, theme.ID, html)
		for _, typ := range storefront.SectionTypes {
			if !strings.Contains(html, `id="`+typ+`-1"`) {
				t.Errorf("%s: section %s is missing", theme.ID, typ)
			}
		}
		for _, want := range []string{
			"Television, the easy way",      // variant a
			`data-ab="hero-1:a"`,            // the click is counted
			`href="/shop?trial=1#trial"`,    // the trial
			`id="plans"`, `id="cat-family"`, // what buttons and old shop links jump to
			"€12.99", "€59.99", "€10 a month", "<s class=", // prices, the monthly figure, the old price
			"4,200", "12,800", // figures of the catalogue
			`<h2 class="sf-h2 sf-h2--small">At a glance</h2>`, // … under their own heading
			`src="https://img.example/a.png"`,                 // logos
			"4.5 of 5 stars from 2 reviews", "A customer",     // reviews as text
			"Bitcoin", "Refunds within 3 days", // payment, refund line
			`action="/api/storefront/contact"`, // the form
			`href="mailto:help@north.example"`, "wa.me/491510000000", "t.me/northtv",
			`href="/blog/set-up-in-five-minutes"`, `href="/blog"`,
			"News</span><span class=\"sf-count\">120",
			`href="https://north.example/terms"`, `href="/privacy"`,
			"No, you renew it yourself. &lt;b&gt;Really&lt;/b&gt;.", // answers are text

			// troubleshooting and the comparison
			"<dt>The picture stops</dt><dd>Restart the router.</dd>", "Before you write to support",
			`<th scope="col"><span class="sf-cmp-plan">One month</span>`,
		} {
			if !strings.Contains(html, want) {
				t.Errorf("%s: %q is missing", theme.ID, want)
			}
		}
		for _, bad := range []string{"alert(1)", "javascript:", "Hidden headline", "Your evening starts here", "No first step"} {
			if strings.Contains(html, bad) {
				t.Errorf("%s: %q got through", theme.ID, bad)
			}
		}
		// variant b
		out, err = s.Render(context.Background(), f, &pg, "en", Options{Variant: map[string]string{"hero-1": "b"}})
		if err != nil {
			t.Fatal(err)
		}
		if h := string(out); !strings.Contains(h, "Your evening starts here") || !strings.Contains(h, `data-ab="hero-1:b"`) || !strings.Contains(h, "Live channels and a library.") {
			t.Errorf("%s: variant b is not drawn (or does not fall back to a's subline)", theme.ID)
		}
	}
}

// A section with a picture draws it above its content in every theme, with
// its alt text; one without draws none.
func TestSectionPictures(t *testing.T) {
	L := func(s string) storefront.L { return storefront.L{"en": s} }
	const img = "/sf/media/north/0123456789abcdef.webp"
	raw := func(v any) json.RawMessage {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	pg := store.StorefrontPage{Kind: "home", Path: "", Sections: []store.SFSection{
		{Type: "how", ID: "how-1", Data: raw(storefront.How{Title: L("Three steps"), Picture: storefront.Picture{Image: img, ImageAlt: L("A remote control")},
			Steps: []struct {
				Title storefront.L `json:"title"`
				Text  storefront.L `json:"text"`
			}{{Title: L("Pick a plan")}}})},
		{Type: "cta", ID: "cta-1", Data: raw(storefront.CTA{Headline: L("Ready?"), Target: "trial", Picture: storefront.Picture{Image: img}})},
		{Type: "richtext", ID: "richtext-1", Data: raw(storefront.RichText{HTML: L("<p>About us</p>")})},
	}}
	for _, theme := range storefront.Themes() {
		s := testService(t, &fakeSource{pg: []store.StorefrontPage{pg}})
		out, err := s.Render(context.Background(), testFront(theme.ID), &pg, "en", Options{})
		if err != nil {
			t.Fatalf("%s: %v", theme.ID, err)
		}
		html := string(out)
		checkHTML(t, theme.ID, html)
		for _, want := range []string{
			`class="sf-sec sf-how sf-sec--pic" id="how-1"`, `<img src="` + img + `" alt="A remote control"`,
			`class="sf-sec sf-cta sf-sec--pic" id="cta-1"`, `<img src="` + img + `" alt=""`,
			`class="sf-sec sf-rich" id="richtext-1"`,
		} {
			if !strings.Contains(html, want) {
				t.Errorf("%s: %q is missing", theme.ID, want)
			}
		}
		if n := strings.Count(html, `class="sf-sec-pic"`); n != 2 {
			t.Errorf("%s: %d pictures, want 2", theme.ID, n)
		}
	}
}

// The themes are layouts of their own, not one in other colours.
func TestThemesDiffer(t *testing.T) {
	pg := allSections(t)
	marks := map[string][]string{
		"cinema":  {`class="sf-hero ci-hero`, `ci-plan-stub`, `ci-foot-mark`},
		"clean":   {`cl-hero-art`, `class="sf-plan cl-plan`, `cl-foot-top`},
		"bold":    {`bo-hero-price-num`, `bo-plan-head`, `bo-foot-call`, `bo-head-cta`},
		"minimal": {`class="mi-plans"`, `mi-plan-buy`, `mi-nav`},
		"sports":  {`sp-strip`, `sp-plan-band`, `sp-hero-score`, `sp-foot-stripes`},
		"clarity": {`cy-kicker`, `cy-plan-head`, `cy-foot-top`, `class="cy-toc"`, `data-cy-dock`},
	}
	for _, theme := range storefront.Themes() {
		s := testService(t, &fakeSource{pg: []store.StorefrontPage{pg}})
		out, err := s.Render(context.Background(), testFront(theme.ID), &pg, "en", Options{})
		if err != nil {
			t.Fatal(err)
		}
		html := string(out)
		for id, list := range marks {
			for _, m := range list {
				if has := strings.Contains(html, m); has != (id == theme.ID) {
					t.Errorf("theme %s: mark %q of %s present = %v", theme.ID, m, id, has)
				}
			}
		}
		if _, ok := s.as.files[theme.ID+".css"]; !ok {
			t.Errorf("no stylesheet for %s", theme.ID)
		}
	}
}

// Clarity lists the page's titled sections beside it and keeps the plans
// one tap away on a phone – except on the plans' own page.
func TestClarityContentsAndDock(t *testing.T) {
	pg := allSections(t)
	s := testService(t, &fakeSource{pg: []store.StorefrontPage{pg}})
	out, err := s.Render(context.Background(), testFront("clarity"), &pg, "en", Options{})
	if err != nil {
		t.Fatal(err)
	}
	html := string(out)
	toc := regexp.MustCompile(`(?s)<nav class="cy-toc".*?</nav>`).FindString(html)
	for _, want := range []string{`<a href="#features-1">Why</a>`, `">Plans</a>`, `<a href="#stats-1">At a glance</a>`, `">Contact</a>`} {
		if !strings.Contains(toc, want) {
			t.Errorf("%q is not in the contents: %s", want, toc)
		}
	}
	for _, bad := range []string{`#hero-`, `#cta-`} {
		if strings.Contains(toc, bad) {
			t.Errorf("%q is in the contents: %s", bad, toc)
		}
	}
	// figures without a heading of their own are not listed
	bare := pg
	bare.Sections = slices.Clone(pg.Sections)
	for i, sec := range bare.Sections {
		if sec.Type == "stats" {
			bare.Sections[i].Data, _ = json.Marshal(storefront.Stats{Show: []string{"channels"}})
		}
	}
	if out, err = s.Render(context.Background(), testFront("clarity"), &bare, "en", Options{}); err != nil {
		t.Fatal(err)
	}
	if toc := regexp.MustCompile(`(?s)<nav class="cy-toc".*?</nav>`).FindString(string(out)); strings.Contains(toc, `#stats-`) {
		t.Errorf("untitled figures are in the contents: %s", toc)
	}
	if !strings.Contains(html, `data-cy-dock><a class="sf-btn sf-btn--primary" href="/#plans">`) {
		t.Error("no bar to the plans")
	}
	pg.Kind, pg.Path = "pricing", "pricing"
	out, err = s.Render(context.Background(), testFront("clarity"), &pg, "en", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "data-cy-dock") {
		t.Error("the plans' page has the bar to the plans")
	}
}

// A panel without plans, logos or reviews still gives whole pages; the
// preview says what is missing, the live page leaves it out.
func TestEmptyPanelAndPreview(t *testing.T) {
	pg := allSections(t)
	s := testService(t, &fakeSource{pg: []store.StorefrontPage{pg}, empty: true})
	f := testFront("clean")
	f.Status = "draft"
	out, err := s.Render(context.Background(), f, &pg, "de", Options{})
	if err != nil {
		t.Fatal(err)
	}
	html := string(out)
	checkHTML(t, "empty", html)
	for _, gone := range []string{`id="logos-1"`, `id="reviews-1"`, `id="stats-1"`, `id="posts-1"`, `id="channels-1"`, "<form"} {
		if strings.Contains(html, gone) {
			t.Errorf("empty panel: %s is drawn", gone)
		}
	}
	if !strings.Contains(html, "Die Tarife werden gerade vorbereitet") {
		t.Error("empty panel: no note in place of the plans")
	}
	if !strings.Contains(html, `<meta name="robots" content="noindex, nofollow">`) {
		t.Error("a draft is not noindex")
	}
	if !strings.Contains(html, "Television, the easy way") {
		t.Error("no fallback to the default language's text")
	}

	out, err = s.Render(context.Background(), f, &pg, "en", Options{Preview: "tok_1234567890abcdef", ThemeID: "sports", Tokens: map[string]string{"primary": "#ff0000", "bg": "red; } body{display:none"}})
	if err != nil {
		t.Fatal(err)
	}
	html = string(out)
	checkHTML(t, "preview", html)
	for _, want := range []string{`data-theme="sports"`, "data-preview", "--sf-primary:#ff0000;", "--sf-bg:#07130d;", `href="/_sf/north/?preview=tok_1234567890abcdef"`,
		`id="logos-1"`, "nothing to show yet", "noindex"} {
		if !strings.Contains(html, want) {
			t.Errorf("preview: %q is missing", want)
		}
	}
	for _, bad := range []string{`rel="canonical"`, "application/ld+json", "display:none"} {
		if strings.Contains(html, bad) {
			t.Errorf("preview: contains %q", bad)
		}
	}
}

func TestPostsPages(t *testing.T) {
	s := testService(t, &fakeSource{})
	f := testFront("minimal")
	out, err := s.renderPosts(context.Background(), f, route{Kind: routePosts, Lang: "en", PostKind: "blog"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	html := string(out)
	checkHTML(t, "posts", html)
	if !strings.Contains(html, `href="/blog/set-up-in-five-minutes"`) || !strings.Contains(html, `<link rel="canonical" href="https://north.example/blog">`) {
		t.Error("posts list: link or canonical missing")
	}
	out, err = s.renderPosts(context.Background(), f, route{Kind: routePost, Lang: "en", PostKind: "blog", Slug: "set-up-in-five-minutes"}, Options{})
	if err != nil || out == nil {
		t.Fatalf("post: %v", err)
	}
	html = string(out)
	checkHTML(t, "post", html)
	for _, want := range []string{`<link rel="canonical" href="https://north.example/blog/set-up-in-five-minutes">`, `<h2>Start</h2>`, `style="text-align:center"`, `rel="noopener"`, `"@type":"BreadcrumbList"`, `content="article"`} {
		if !strings.Contains(html, want) {
			t.Errorf("post: %q is missing", want)
		}
	}
	if strings.Contains(html, "#2563eb") || strings.Contains(html, `rel="alternate"`) {
		t.Error("post: e-mail styles or hreflang links got through")
	}
	if out, _ := s.renderPosts(context.Background(), f, route{Kind: routePost, Lang: "en", PostKind: "blog", Slug: "nope"}, Options{}); out != nil {
		t.Error("an unknown post is drawn")
	}
}

func TestParse(t *testing.T) {
	langs := []string{"en", "de", "tr"}
	for path, want := range map[string]route{
		"/":                             {Kind: routePage, Lang: "en"},
		"/pricing":                      {Kind: routePage, Lang: "en", Path: "pricing"},
		"/de":                           {Kind: routePage, Lang: "de"},
		"/de/pricing":                   {Kind: routePage, Lang: "de", Path: "pricing"},
		"/tr/our-story":                 {Kind: routePage, Lang: "tr", Path: "our-story"},
		"/blog":                         {Kind: routePosts, Lang: "en", PostKind: "blog"},
		"/de/offers":                    {Kind: routePosts, Lang: "de", PostKind: "offer"},
		"/offers/black-week":            {Kind: routePost, Lang: "en", PostKind: "offer", Slug: "black-week"},
		"/de/help/mag-setup":            {Kind: routePost, Lang: "de", PostKind: "help", Slug: "mag-setup"},
		"/sitemap.xml":                  {Kind: routeSitemap},
		"/robots.txt":                   {Kind: routeRobots},
		"/review/AbCdEf0123456789_-xyz": {Kind: routeReview, Lang: "en", Token: "AbCdEf0123456789_-xyz"},
		"/en":                           {Kind: routeRedirect, To: "/"},
		"/en/pricing":                   {Kind: routeRedirect, To: "/pricing"},
		"/fr/pricing":                   {Kind: routeRedirect, To: "/pricing"}, // not a language of this storefront
		"/pricing/":                     {Kind: routeRedirect, To: "/pricing"},
		"/de/":                          {Kind: routeRedirect, To: "/de"},
		// the panel's own paths and everything unknown go on to its routes
		"/shop":                            {},
		"/shop/checkout":                   {},
		"/account":                         {},
		"/api/shop":                        {},
		"/get.php":                         {},
		"/playlist/u/p/m3u_plus":           {},
		"/player_api.php":                  {},
		"/live/u/p/1.ts":                   {},
		"/de/shop":                         {},
		"/Pricing":                         {},
		"/a/b/c":                           {},
		"/review/short":                    {},
		"/de/review/AbCdEf0123456789_-xyz": {},
		"//evil.example":                   {},
		"/blog/Bad_Slug":                   {},
		"":                                 {},
	} {
		if got := parse(path, langs, "en"); got != want {
			t.Errorf("parse(%q) = %+v, want %+v", path, got, want)
		}
	}
}

func TestLinks(t *testing.T) {
	l := links{def: "en"}
	for _, c := range [][3]string{{"en", "", "/"}, {"en", "pricing", "/pricing"}, {"de", "", "/de"}, {"de", "pricing", "/de/pricing"}, {"de", "blog/x", "/de/blog/x"}} {
		if got := l.rel(c[0], c[1]); got != c[2] {
			t.Errorf("rel(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
	p := links{def: "en", slug: "north", preview: "t&k"}
	if got := p.rel("de", "faq"); got != "/_sf/north/de/faq?preview=t%26k" {
		t.Errorf("preview link: %q", got)
	}
	if got := abs("north.example", "de", "en", "faq"); got != "https://north.example/de/faq" {
		t.Errorf("abs: %q", got)
	}
	if got := abs("", "de", "en", "faq"); got != "" {
		t.Errorf("abs without a host: %q", got)
	}
	if got := checkoutPath(12, 0); got != "/shop/checkout?plan=line:12" {
		t.Errorf("checkout: %q", got)
	}
	if got := checkoutPath(12, 3); got != "/shop/checkout?plan=line:12:3" {
		t.Errorf("checkout of a period: %q", got)
	}
}

func TestSitemapAndRobots(t *testing.T) {
	xml := string(sitemap("north.example", "en", []string{"en", "de"}, []sitemapEntry{
		{Path: "", LastMod: testDay}, {Path: "pricing", LastMod: testDay}, {Path: "blog/a&b", Lang: "de", LastMod: testDay}}))
	for _, want := range []string{
		`<loc>https://north.example/</loc>`, `<loc>https://north.example/de</loc>`, `<loc>https://north.example/de/pricing</loc>`,
		`<lastmod>2026-11-03</lastmod>`,
		`<xhtml:link rel="alternate" hreflang="de" href="https://north.example/de/pricing"/>`,
		`<xhtml:link rel="alternate" hreflang="x-default" href="https://north.example/pricing"/>`,
		`<loc>https://north.example/de/blog/a&amp;b</loc>`,
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("sitemap: %q is missing in\n%s", want, xml)
		}
	}
	if n := strings.Count(xml, "<url>"); n != 5 {
		t.Errorf("sitemap: %d urls, want 5", n)
	}
	one := string(sitemap("north.example", "en", []string{"en"}, []sitemapEntry{{Path: ""}}))
	if strings.Contains(one, "xhtml:link") || strings.Contains(one, "lastmod") {
		t.Errorf("sitemap of one language: %s", one)
	}
	r := string(robots("north.example", true))
	for _, want := range []string{"Allow: /\n", "Disallow: /shop/\n", "Disallow: /account\n", "Disallow: /api/\n", "Sitemap: https://north.example/sitemap.xml\n"} {
		if !strings.Contains(r, want) {
			t.Errorf("robots: %q is missing", want)
		}
	}
	if got := string(robots("north.example", false)); got != "User-agent: *\nDisallow: /\n" {
		t.Errorf("robots of a closed storefront: %q", got)
	}
}

func TestStructuredData(t *testing.T) {
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}
	org := enc(orgLD("North TV", "https://north.example/", "https://north.example/sf/media/north/a.png", "help@north.example", []string{"en", "de"}))
	for _, want := range []string{`"@type":"Organization"`, `"logo":"https://north.example/sf/media/north/a.png"`, `"contactType":"customer support"`, `"availableLanguage":["en","de"]`} {
		if !strings.Contains(org, want) {
			t.Errorf("organization: %q is missing in %s", want, org)
		}
	}
	if s := enc(orgLD("North TV", "", "", "", nil)); strings.Contains(s, "contactPoint") || strings.Contains(s, "logo") {
		t.Errorf("organization without contact: %s", s)
	}
	prod := enc(productLD("North TV", ldOffer{Name: "One month", Price: "12.99", Currency: "EUR", URL: "https://north.example/shop/checkout?plan=line:1"}))
	for _, want := range []string{`"@type":"Product"`, `"@type":"Offer"`, `"price":"12.99"`, `"priceCurrency":"EUR"`, `"availability":"https://schema.org/InStock"`, `"brand":{"@type":"Brand","name":"North TV"}`} {
		if !strings.Contains(prod, want) {
			t.Errorf("product: %q is missing in %s", want, prod)
		}
	}
	if strings.Contains(prod, "Rating") || strings.Contains(prod, "review") {
		t.Errorf("product carries ratings: %s", prod)
	}
	if faqLD(nil) != nil || faqLD([]qa{{Q: "x"}}) != nil {
		t.Error("an FAQ without answered questions")
	}
	faq := enc(faqLD([]qa{{Q: "Does it renew?", A: "No."}}))
	if !strings.Contains(faq, `"@type":"FAQPage"`) || !strings.Contains(faq, `"acceptedAnswer":{"@type":"Answer","text":"No."}`) {
		t.Errorf("faq: %s", faq)
	}
	if breadcrumbLD([]crumb{{Name: "Home", URL: "https://north.example/"}}) != nil {
		t.Error("breadcrumbs for the home page alone")
	}
	bc := enc(breadcrumbLD([]crumb{{Name: "North TV", URL: "https://north.example/"}, {Name: "Plans", URL: "https://north.example/pricing"}}))
	if !strings.Contains(bc, `"position":2`) || !strings.Contains(bc, `"item":"https://north.example/pricing"`) {
		t.Errorf("breadcrumbs: %s", bc)
	}
}

func TestAssignAB(t *testing.T) {
	heads, tails := func() bool { return true }, func() bool { return false }
	page, keep, changed := assignAB(map[string]string{}, []string{"hero-1"}, heads)
	if page["hero-1"] != "b" || keep["hero-1"] != "b" || !changed {
		t.Errorf("new visitor, heads: %v %v %v", page, keep, changed)
	}
	page, _, _ = assignAB(map[string]string{}, []string{"hero-1"}, tails)
	if page["hero-1"] != "a" {
		t.Errorf("new visitor, tails: %v", page)
	}
	// a visitor keeps the variant, whatever the coin says
	page, keep, changed = assignAB(map[string]string{"hero-1": "a", "old": "b"}, []string{"hero-1"}, heads)
	if page["hero-1"] != "a" || keep["old"] != "b" || changed {
		t.Errorf("returning visitor: %v %v %v", page, keep, changed)
	}
	// only a few tests are remembered: the page's first
	have := map[string]string{"t1": "a", "t2": "a", "t3": "a", "t4": "a"}
	_, keep, changed = assignAB(have, []string{"hero-9"}, heads)
	if len(keep) != abKeep || keep["hero-9"] != "b" || !changed {
		t.Errorf("full cookie: %v %v", keep, changed)
	}
	// both variants turn up
	seen := map[string]int{}
	for i := 0; i < 200; i++ {
		p, _, _ := assignAB(nil, []string{"x"}, coin)
		seen[p["x"]]++
	}
	if seen["a"] < 50 || seen["b"] < 50 {
		t.Errorf("the coin is not fair: %v", seen)
	}

	m := parseAB("hero-1:b.hero-2:a.bad:c.UPPER:a.:a.x")
	if len(m) != 2 || m["hero-1"] != "b" || m["hero-2"] != "a" {
		t.Errorf("parseAB: %v", m)
	}
	if got := formatAB(map[string]string{"z": "a", "b": "b"}); got != "b:b.z:a" {
		t.Errorf("formatAB: %q", got)
	}
	if got := formatAB(parseAB(formatAB(m))); got != "hero-1:b.hero-2:a" {
		t.Errorf("round trip: %q", got)
	}

	pg := allSections(t)
	if got := abTests(&pg); len(got) != 1 || got[0] != "hero-1" {
		t.Errorf("abTests: %v", got)
	}
}

func TestMoney(t *testing.T) {
	for _, c := range []struct {
		cents     int
		cur, lang string
		want      string
	}{
		{1299, "EUR", "en", "€12.99"}, {1299, "EUR", "de", "12,99 €"}, {1000, "EUR", "fr", "10 €"}, {1000, "USD", "en", "$10"},
		{905, "GBP", "en", "£9.05"}, {1500, "CHF", "en", "CHF 15"}, {1500, "CHF", "de", "15 CHF"}, {9900, "TRY", "tr", "₺99"}, {500, "XXX", "es", "5 XXX"},
	} {
		if got := money(c.cents, c.cur, c.lang).Text; got != c.want {
			t.Errorf("money(%d, %s, %s) = %q, want %q", c.cents, c.cur, c.lang, got, c.want)
		}
	}
	if p := money(1299, "EUR", "de"); p.Plain != "12.99" || p.Whole != "12" || p.Frac != "99" || p.Before {
		t.Errorf("parts: %+v", p)
	}
	for days, want := range map[int]int{30: 1, 31: 1, 90: 3, 180: 6, 365: 12, 360: 12, 730: 24, 7: 0, 45: 0, 1: 0} {
		if got := months(days); got != want {
			t.Errorf("months(%d) = %d, want %d", days, got, want)
		}
	}
	if number(1234567, "en") != "1,234,567" || number(1234, "de") != "1.234" || number(999, "en") != "999" {
		t.Error("number")
	}
}

func TestSafeTokens(t *testing.T) {
	tok := safeTokens("clean", map[string]string{"primary": "#123456", "bg": "url(x)", "font_heading": "comic", "radius": "xl", "evil": "x"})
	if tok["primary"] != "#123456" || tok["bg"] != "#f8fafc" || tok["font_heading"] != "inter" || tok["radius"] != "xl" {
		t.Errorf("tokens: %v", tok)
	}
	if _, ok := tok["evil"]; ok {
		t.Error("an unknown token got through")
	}
	a := loadAssets()
	css := string(themeStyle(safeTokens("sports", nil), a))
	for _, want := range []string{`font-family:"Barlow Condensed"`, `font-family:"Inter"`, "/sf/assets/fonts/barlow-condensed-latin-700-italic.woff2?v=" + a.ver, "--sf-primary:#b6f23a;", "--sf-primary-fg:#0a1a0f;", "color-scheme:dark", `"Inter Fallback"`} {
		if !strings.Contains(css, want) {
			t.Errorf("style: %q is missing", want)
		}
	}
	// every font of the token list is there, with its files
	for _, id := range storefront.Fonts {
		if id == "system" {
			continue
		}
		f, ok := fonts[id]
		if !ok {
			t.Errorf("font %s is not defined", id)
			continue
		}
		for _, fc := range f.faces {
			for _, sub := range []string{"latin", "latin-ext"} {
				if _, ok := a.files["fonts/"+strings.Replace(fc.file, "%s", sub, 1)]; !ok {
					t.Errorf("font file %s (%s) is not embedded", fc.file, sub)
				}
			}
		}
		if _, ok := a.files["fonts/"+f.preload]; !ok {
			t.Errorf("preload file %s is not embedded", f.preload)
		}
	}
}

func TestWrite(t *testing.T) {
	c := pack([]byte("<!doctype html><title>x</title>"), testDay)
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept-Encoding", "gzip, br")
	w := httptest.NewRecorder()
	write(w, r, c, http.StatusOK, cachePublic)
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("ETag") != c.etag || !strings.Contains(w.Header().Get("Cache-Control"), "max-age=300") {
		t.Errorf("first answer: %d %v", w.Code, w.Header())
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("policy: %q", csp)
	}
	r.Header.Set("If-None-Match", c.etag)
	w = httptest.NewRecorder()
	write(w, r, c, http.StatusOK, cachePublic)
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Errorf("revalidation: %d, %d bytes", w.Code, w.Body.Len())
	}
	r = httptest.NewRequest("GET", "/", nil)
	w = httptest.NewRecorder()
	write(w, r, c, http.StatusOK, cachePublic)
	if w.Header().Get("Content-Encoding") != "" || w.Body.String() != string(c.html) {
		t.Error("a browser without gzip gets the plain page")
	}
}

func TestCache(t *testing.T) {
	s := testService(t, &fakeSource{})
	now := testDay
	s.now = func() time.Time { return now }
	s.cachePut("k", pack([]byte("x"), now))
	if s.cacheGet("k") == nil {
		t.Fatal("a fresh page is not found")
	}
	now = now.Add(cacheTTL + time.Second)
	if s.cacheGet("k") != nil {
		t.Error("an old page is still served")
	}
	now = testDay
	s.InvalidateCache()
	if s.cacheGet("k") != nil {
		t.Error("InvalidateCache keeps pages")
	}
	if !s.allow("x", "1.1.1.1", 2, time.Minute) || !s.allow("x", "1.1.1.1", 2, time.Minute) || s.allow("x", "1.1.1.1", 2, time.Minute) {
		t.Error("rate limit")
	}
	if !s.allow("x", "2.2.2.2", 2, time.Minute) {
		t.Error("rate limit is not per address")
	}
}

func TestAnalyticsSite(t *testing.T) {
	if AnalyticsSite(nil) != "shop" || AnalyticsSite(&store.Storefront{IsDefault: true, Slug: "default"}) != "shop" || AnalyticsSite(&store.Storefront{Slug: "north"}) != "sf:north" {
		t.Error("analytics site")
	}
	r := httptest.NewRequest("POST", "/api/a", nil)
	if SiteOf(r) != "shop" {
		t.Error("a request without a storefront")
	}
	if SiteOf(r.WithContext(storefront.With(r.Context(), &store.Storefront{Slug: "north"}))) != "sf:north" {
		t.Error("a request of a storefront")
	}
}

// The mark a page's beacon sends for a hero under test names the test and
// its version; anything else is no mark of ours.
func TestABMark(t *testing.T) {
	if test, variant, click, ok := abMark("ab:hero-1:b"); !ok || click || test != "hero-1" || variant != "b" {
		t.Errorf("a view's mark: %q %q %v %v", test, variant, click, ok)
	}
	if test, variant, click, ok := abMark("abc:hero-1:a"); !ok || !click || test != "hero-1" || variant != "a" {
		t.Errorf("a click's mark: %q %q %v %v", test, variant, click, ok)
	}
	for _, m := range []string{"", "ab:hero-1", "ab:hero-1:c", "xy:hero-1:a", "ab::a", "ab:hero 1:a", "ab:hero-1:a:b"} {
		if _, _, _, ok := abMark(m); ok {
			t.Errorf("%q is taken for a mark", m)
		}
	}
	// without a store nothing is counted and nothing breaks
	(&Service{}).MarkSeen("shop", "ab:hero-1:a")
}

// The "no such page" page says so to its script: the beacon is a notfound,
// no page view.
func TestNotFoundPageIsMarked(t *testing.T) {
	s := testService(t, nil)
	f := &store.Storefront{ID: 1, Slug: "north", Name: "North", ThemeID: "clean", DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR", Status: "live"}
	w := httptest.NewRecorder()
	s.notFound(w, httptest.NewRequest("GET", "/nope", nil), f, "en", Options{})
	if w.Code != 404 || !strings.Contains(w.Body.String(), `data-site="sf:north" data-lang="en" data-notfound>`) {
		t.Errorf("the 404 page: %d %.300s", w.Code, w.Body.String())
	}
}

// Legal texts stay out of the menu: a legal link of the storefront names
// its page in the footer, a legal page without a link is added there.
func TestLegalPagesNotInMenu(t *testing.T) {
	pg := allSections(t)
	title := func(s string) map[string]string { return map[string]string{"en": s} }
	pages := []store.StorefrontPage{pg,
		{Path: "pricing", Kind: "pricing", Enabled: true},
		{Path: "terms", Kind: "custom", Title: title("Terms of service of North TV"), Enabled: true},
		{Path: "privacy", Kind: "custom", Title: title("How North TV handles your data"), Enabled: true},
		{Path: "about", Kind: "custom", Title: title("About us"), Enabled: true}}
	s := testService(t, &fakeSource{pg: pages})
	out, err := s.Render(context.Background(), testFront("clean"), &pg, "en", Options{Pages: pages})
	if err != nil {
		t.Fatal(err)
	}
	html := string(out)
	checkHTML(t, "legal", html)
	head, _, _ := strings.Cut(html, "<main")
	for _, want := range []string{`href="/pricing"`, "About us"} {
		if !strings.Contains(head, want) {
			t.Errorf("menu: %q is missing", want)
		}
	}
	for _, bad := range []string{"Terms of service of North TV", "How North TV handles your data"} {
		if strings.Contains(head, bad) {
			t.Errorf("menu: legal page %q is listed", bad)
		}
	}
	// terms has no local link (the storefront's link is external): the page is named in the footer
	if n := strings.Count(html, "Terms of service of North TV"); n != 1 {
		t.Errorf("the terms page is named %d times, want once (footer)", n)
	}
	// privacy is linked by the storefront's own legal link: not named again
	if strings.Contains(html, "How North TV handles your data") {
		t.Error("the privacy page is named beside its legal link")
	}
}
