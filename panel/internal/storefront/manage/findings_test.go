package manage

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

type L = storefront.L

const seedSlug = "northwind"

var (
	seedLogo = "/sf/media/" + seedSlug + "/" + strings.Repeat("a", 32) + ".svg"
	seedArt  = "/sf/media/" + seedSlug + "/" + strings.Repeat("b", 32) + ".svg"
	seedGone = "/sf/media/" + seedSlug + "/" + strings.Repeat("c", 32) + ".webp"
)

// both is a text in English and German of a fitting length for search engines.
func both(en, de string) L { return L{"en": en, "de": de} }

// seeded is a storefront in English and German with nothing to find: every
// page it needs, its links working, every text in both languages.
func seeded(t *testing.T) contentState {
	t.Helper()
	f := &store.Storefront{ID: 7, Slug: seedSlug, Name: "Northwind Stream", ThemeID: "clean", Landing: "ssr", DefaultLang: "en", Langs: []string{"en", "de"},
		Logo: seedLogo, Legal: store.SFLegal{TermsURL: "/terms", PrivacyURL: "/privacy"}, Support: store.SFSupport{Email: "help@example.com"},
		SEO: store.SFSEO{
			Title:       both("Northwind Stream – live TV and films", "Northwind Stream – Live-TV und Filme"),
			Description: both("Live channels, films and series on every screen, set up in minutes and ready tonight.", "Live-Sender, Filme und Serien auf jedem Bildschirm, in Minuten eingerichtet und heute Abend bereit."),
		}}
	desc := func(en, de string) L {
		return both(en+" – everything about it in one place, short and clear for you.", de+" – alles dazu an einem Ort, kurz und klar für Sie erklärt.")
	}
	hero := storefront.Hero{Headline: both("Television without the wait", "Fernsehen ohne Warten"), Subline: both("Start tonight", "Heute Abend starten"),
		CTALabel: both("See the questions", "Zu den Fragen"), CTATarget: "url", CTAURL: "/faq", Style: "gradient"}
	cta := storefront.CTA{Headline: both("Ready?", "Bereit?"), Text: both("Pick a plan", "Wählen Sie einen Tarif"), Button: both("Plans", "Tarife"), Target: "pricing"}
	faq := storefront.FAQ{Title: both("Questions", "Fragen")}
	faq.Items = make([]struct {
		Q L `json:"q"`
		A L `json:"a"`
	}, 2)
	faq.Items[0].Q, faq.Items[0].A = both("Which devices?", "Welche Geräte?"), both("Most of them.", "Die meisten.")
	faq.Items[1].Q, faq.Items[1].A = both("How fast?", "Wie schnell?"), both("Minutes.", "Minuten.")
	legal := func(title string) store.SFSection {
		return section(t, "richtext", "richtext-1", storefront.RichText{Title: both(title, title+" (de)"),
			HTML: both(`<p>See <a href="/faq">the questions</a>.</p>`, `<p>Siehe <a href="/faq">die Fragen</a>.</p>`)})
	}
	pages := []store.StorefrontPage{
		{Path: "", Kind: "home", Enabled: true, Title: both("Northwind Stream home", "Northwind Stream Start"), Description: desc("The home page", "Die Startseite"),
			Sections: []store.SFSection{section(t, "hero", "hero-1", hero), section(t, "cta", "cta-1", cta)}},
		{Path: "pricing", Kind: "pricing", Enabled: true, Title: both("Plans and prices", "Tarife und Preise"), Description: desc("The plans", "Die Tarife"),
			Sections: []store.SFSection{section(t, "pricing", "pricing-1", storefront.Pricing{Title: both("Plans", "Tarife")})}},
		{Path: "faq", Kind: "faq", Enabled: true, Title: both("Questions and answers", "Fragen und Antworten"), Description: desc("The questions", "Die Fragen"),
			Sections: []store.SFSection{section(t, "faq", "faq-1", faq)}},
		{Path: "contact", Kind: "contact", Enabled: true, Title: both("Contact the team", "Kontakt zum Team"), Description: desc("Write to us", "Schreiben Sie uns"),
			Sections: []store.SFSection{section(t, "contact", "contact-1", storefront.Contact{Title: both("Write to us", "Schreiben Sie uns"), Intro: both("We answer", "Wir antworten")})}},
		{Path: "terms", Kind: "custom", Enabled: true, Title: both("Terms of service", "Nutzungsbedingungen"), Description: desc("The terms", "Die Bedingungen"),
			Sections: []store.SFSection{legal("Terms")}},
		{Path: "privacy", Kind: "custom", Enabled: true, Title: both("Privacy policy", "Datenschutz"), Description: desc("Your data", "Ihre Daten"),
			Sections: []store.SFSection{legal("Privacy")}},
	}
	return contentState{F: f, Pages: pages, Assets: map[string]bool{seedLogo: true}, Posts: map[string]int{}}
}

func pageOf(cs *contentState, path string) *store.StorefrontPage {
	for i := range cs.Pages {
		if cs.Pages[i].Path == path {
			return &cs.Pages[i]
		}
	}
	return nil
}

// setSection changes a section of a seeded page through its struct.
func setSection[T any](t *testing.T, cs *contentState, path, id string, fn func(*T)) {
	t.Helper()
	p := pageOf(cs, path)
	for i := range p.Sections {
		if p.Sections[i].ID == id {
			if !editAs(&p.Sections[i], fn) {
				t.Fatalf("/%s %s cannot be changed", path, id)
			}
			return
		}
	}
	t.Fatalf("no section /%s %s", path, id)
}

func problems(items []HealthItem, code string) []HealthItem {
	var out []HealthItem
	for _, it := range items {
		if it.Level != "ok" && (code == "" || it.Code == code) {
			out = append(out, it)
		}
	}
	return out
}

// fixable is problems plus the notes that offer a fix (the hero).
func fixable(items []HealthItem, code string) []HealthItem {
	var out []HealthItem
	for _, it := range items {
		if (it.Level != "ok" || len(it.Fixes) > 0) && it.Code == code {
			out = append(out, it)
		}
	}
	return out
}

// testFixer is the handler's fixer without a database: the copy bank's
// writer, its legal pages, and brand art that is "stored" at a fixed path.
func testFixer(t *testing.T, cs *contentState) *fixer {
	t.Helper()
	f := cs.F
	write := func(langs []string) (*storefront.Writer, error) {
		return storefront.NewWriter(f.Name, "help@example.com", f.ThemeID, f.Audience, langs)
	}
	w, err := write(f.Langs)
	if err != nil {
		t.Fatal(err)
	}
	return &fixer{st: cs, rw: &bankRewriter{f: f, write: write, avoid: cs.Pages}, pages: map[string]bool{},
		legal: func(path string) (store.StorefrontPage, bool) {
			for _, p := range w.LegalPages(0) {
				if p.Path == path {
					return p, true
				}
			}
			return store.StorefrontPage{}, false
		},
		art: func() (string, error) { return seedArt, nil },
	}
}

func snapshot(t *testing.T, cs *contentState) string {
	t.Helper()
	b, err := json.Marshal([]any{cs.F, cs.Pages, cs.Assets})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestContentChecksSeeded(t *testing.T) {
	cs := seeded(t)
	items := contentFindings(cs)
	if p := problems(items, ""); len(p) > 0 {
		t.Fatalf("the seeded storefront has findings: %+v", p)
	}
	ok := map[string]bool{}
	for _, it := range items {
		ok[it.Code] = true
	}
	for _, c := range contentChecks {
		if !ok[c] {
			t.Errorf("no ok line for %s", c)
		}
	}
}

// Every check finds what it is about (and only then: the seeded storefront
// has nothing), and every fix it offers turns it green and does nothing the
// second time.
func TestContentFixes(t *testing.T) {
	cases := []struct {
		name   string
		code   string
		level  string
		change func(t *testing.T, cs *contentState)
		action string   // "" = the finding offers no fix
		fixes  []string // what the finding offers (nil: not checked)
		after  func(t *testing.T, cs *contentState)
	}{
		{name: "link to a missing page", code: findLinks, level: "error", action: "relink",
			change: func(t *testing.T, cs *contentState) {
				setSection(t, cs, "", "hero-1", func(h *storefront.Hero) { h.CTAURL = "/old-offer" })
			},
			after: func(t *testing.T, cs *contentState) {
				v, _ := storefront.Decode(pageOf(cs, "").Sections[0])
				if h := v.(*storefront.Hero); h.CTATarget != "pricing" || h.CTAURL != "" {
					t.Errorf("hero goes to %q %q", h.CTATarget, h.CTAURL)
				}
			}},
		{name: "link to a switched-off page", code: findLinks, level: "error", action: "relink",
			change: func(t *testing.T, cs *contentState) { pageOf(cs, "faq").Enabled = false }},
		{name: "legal link to nothing", code: findLinks, level: "error", action: "relink",
			change: func(t *testing.T, cs *contentState) { cs.F.Legal.TermsURL = "/agb" },
			after: func(t *testing.T, cs *contentState) {
				if cs.F.Legal.TermsURL != "/terms" {
					t.Errorf("terms link %q", cs.F.Legal.TermsURL)
				}
			}},
		{name: "rich text link to nothing", code: findLinks, level: "error", action: "relink",
			change: func(t *testing.T, cs *contentState) {
				setSection(t, cs, "terms", "richtext-1", func(r *storefront.RichText) { r.HTML["en"] = `<a href="/gone#x">x</a>` })
			},
			after: func(t *testing.T, cs *contentState) {
				if s := string(pageOf(cs, "terms").Sections[0].Data); !strings.Contains(s, `href=\"/pricing\"`) {
					t.Errorf("rich text: %s", s)
				}
			}},
		{name: "logo deleted", code: findAssets, level: "error", action: "drop_asset",
			change: func(t *testing.T, cs *contentState) { delete(cs.Assets, seedLogo) },
			after: func(t *testing.T, cs *contentState) {
				if cs.F.Logo != "" {
					t.Error("the logo stays")
				}
			}},
		{name: "section image deleted", code: findAssets, level: "error", action: "drop_asset",
			change: func(t *testing.T, cs *contentState) {
				setSection(t, cs, "", "hero-1", func(h *storefront.Hero) { h.Image = seedGone })
				setSection(t, cs, "terms", "richtext-1", func(r *storefront.RichText) { r.HTML["en"] += `<img src="` + seedGone + `" alt="">` })
			},
			after: func(t *testing.T, cs *contentState) {
				if strings.Contains(string(pageOf(cs, "").Sections[0].Data), seedGone) {
					t.Error("the hero still shows it")
				}
			}},
		{name: "image hero without an image: gradient", code: findHero, level: "ok", action: "hero_gradient", fixes: []string{"hero_gradient", "hero_art"},
			change: func(t *testing.T, cs *contentState) {
				setSection(t, cs, "", "hero-1", func(h *storefront.Hero) { h.Style = "image" })
			}},
		{name: "image hero without an image: brand art", code: findHero, level: "ok", action: "hero_art",
			change: func(t *testing.T, cs *contentState) {
				setSection(t, cs, "", "hero-1", func(h *storefront.Hero) { h.Style = "image" })
			},
			after: func(t *testing.T, cs *contentState) {
				v, _ := storefront.Decode(pageOf(cs, "").Sections[0])
				if h := v.(*storefront.Hero); h.Image != seedArt || !cs.Assets[seedArt] {
					t.Errorf("hero image %q", h.Image)
				}
			}},
		{name: "empty section filled", code: findEmpty, level: "warn", action: "fill", fixes: []string{"fill", "hide_section"},
			change: func(t *testing.T, cs *contentState) {
				p := pageOf(cs, "")
				p.Sections = append(p.Sections, section(t, "cta", "cta-2", storefront.CTA{Target: "pricing"}))
			}},
		{name: "empty section hidden", code: findEmpty, level: "warn", action: "hide_section",
			change: func(t *testing.T, cs *contentState) {
				p := pageOf(cs, "")
				p.Sections = append(p.Sections, section(t, "richtext", "richtext-9", storefront.RichText{}))
			}},
		{name: "no FAQ page", code: findPages, level: "warn", action: "add_page",
			change: func(t *testing.T, cs *contentState) {
				cs.Pages = append(cs.Pages[:2], cs.Pages[3:]...)
			},
			after: func(t *testing.T, cs *contentState) {
				p := pageOf(cs, "faq")
				if p == nil || p.Kind != "faq" || !p.Enabled || len(p.Sections) == 0 {
					t.Fatalf("faq page %+v", p)
				}
				for _, sec := range p.Sections {
					if sec.Sample {
						t.Errorf("%s still sample text", sec.ID)
					}
				}
			}},
		{name: "contact page switched off", code: findPages, level: "warn", action: "add_page",
			change: func(t *testing.T, cs *contentState) { pageOf(cs, "contact").Enabled = false },
			after: func(t *testing.T, cs *contentState) {
				if !pageOf(cs, "contact").Enabled {
					t.Error("not switched on")
				}
			}},
		{name: "no terms page", code: findPages, level: "warn", action: "add_page",
			change: func(t *testing.T, cs *contentState) {
				cs.Pages = append(cs.Pages[:4:4], cs.Pages[5]) // terms gone, privacy stays
				cs.F.Legal.TermsURL = ""
			},
			after: func(t *testing.T, cs *contentState) {
				if pageOf(cs, "terms") == nil || cs.F.Legal.TermsURL != "/terms" {
					t.Errorf("terms page %v, link %q", pageOf(cs, "terms") != nil, cs.F.Legal.TermsURL)
				}
			}},
		{name: "two pages with one title", code: findTitles, level: "warn", action: "fill",
			change: func(t *testing.T, cs *contentState) { pageOf(cs, "pricing").Title = pageOf(cs, "").Title }},
		{name: "two custom pages with one title", code: findTitles, level: "warn", fixes: []string{},
			change: func(t *testing.T, cs *contentState) { pageOf(cs, "privacy").Title = pageOf(cs, "terms").Title }},
		{name: "site title too long", code: findSEOLength, level: "warn", action: "shorten",
			change: func(t *testing.T, cs *contentState) {
				cs.F.SEO.Title["en"] = "Northwind Stream – live television, films, series and sport on every screen you own"
			},
			after: func(t *testing.T, cs *contentState) {
				if s := cs.F.SEO.Title["en"]; len([]rune(s)) > seoTitleMax || !strings.HasSuffix(s, "…") {
					t.Errorf("shortened to %q", s)
				}
			}},
		{name: "page description too short", code: findSEOLength, level: "warn", fixes: []string{},
			change: func(t *testing.T, cs *contentState) { pageOf(cs, "pricing").Description["de"] = "Kurz." }},
		{name: "contact without e-mail", code: findContact, level: "warn", fixes: []string{},
			change: func(t *testing.T, cs *contentState) { cs.F.Support.Email = "" }},
		{name: "posts section without posts", code: findPosts, level: "warn", action: "hide_section",
			change: func(t *testing.T, cs *contentState) {
				p := pageOf(cs, "")
				p.Sections = append(p.Sections, section(t, "posts", "posts-1", storefront.Posts{Title: both("News", "Neues"), Kind: "news"}))
				cs.Posts = map[string]int{"": 2, "blog": 2} // none of the kind it shows
			}},
		{name: "reviews section without reviews", code: findReviews, level: "warn", action: "hide_section",
			change: func(t *testing.T, cs *contentState) {
				p := pageOf(cs, "")
				p.Sections = append(p.Sections, section(t, "reviews", "reviews-1", storefront.Reviews{Title: both("Reviews", "Bewertungen")}))
			}},
		{name: "section not translated", code: findLangs, level: "warn", action: "fill_lang",
			change: func(t *testing.T, cs *contentState) {
				setSection(t, cs, "faq", "faq-1", func(d *storefront.FAQ) { delete(d.Items[0].Q, "de") })
			},
			after: func(t *testing.T, cs *contentState) {
				v, _ := storefront.Decode(pageOf(cs, "faq").Sections[0])
				d := v.(*storefront.FAQ)
				if d.Items[0].Q["de"] == "" || d.Items[0].Q["en"] != "Which devices?" || d.Items[1].Q["de"] != "Wie schnell?" {
					t.Errorf("faq after: %+v", d.Items)
				}
			}},
		{name: "page title not translated", code: findLangs, level: "warn", action: "fill_lang",
			change: func(t *testing.T, cs *contentState) { delete(pageOf(cs, "faq").Title, "de") },
			after: func(t *testing.T, cs *contentState) {
				if p := pageOf(cs, "faq"); p.Title["de"] == "" || p.Title["en"] != "Questions and answers" {
					t.Errorf("title %v", p.Title)
				}
			}},
		{name: "sample text rewritten", code: findSample, level: "error", action: "fill", fixes: []string{"fill", "keep_text"},
			change: func(t *testing.T, cs *contentState) { pageOf(cs, "contact").Sections[0].Sample = true }},
		{name: "sample text kept", code: findSample, level: "error", action: "keep_text",
			change: func(t *testing.T, cs *contentState) { pageOf(cs, "contact").Sections[0].Copied = true },
			after: func(t *testing.T, cs *contentState) {
				if !strings.Contains(string(pageOf(cs, "contact").Sections[0].Data), "We answer") {
					t.Error("the text changed")
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cs := seeded(t)
			c.change(t, &cs)
			items := contentFindings(cs)
			found := fixable(items, c.code)
			if len(found) == 0 {
				t.Fatalf("not found: %+v", problems(items, ""))
			}
			it := found[0]
			if it.Level != c.level {
				t.Errorf("level %s, want %s", it.Level, c.level)
			}
			if c.fixes != nil && strings.Join(it.Fixes, ",") != strings.Join(c.fixes, ",") {
				t.Errorf("fixes %v, want %v", it.Fixes, c.fixes)
			}
			if c.action == "" {
				return
			}
			x := testFixer(t, &cs)
			req := fixRequest{Code: it.Code, Page: it.Page, Section: it.Section, Field: it.Field, Lang: it.Lang, Action: c.action}
			n, err := x.run(items, req)
			if err != nil || n != 1 {
				t.Fatalf("fix %s: %d applied, %v", c.action, n, err)
			}
			after := contentFindings(cs)
			for _, left := range fixable(after, c.code) {
				if itemKey(left) == itemKey(it) {
					t.Fatalf("still there: %+v", left)
				}
			}
			if c.after != nil {
				c.after(t, &cs)
			}
			// a second time: nothing to do, nothing changes
			before := snapshot(t, &cs)
			x = testFixer(t, &cs)
			if n, err := x.run(after, req); err != nil || n != 0 {
				t.Errorf("again: %d applied, %v", n, err)
			}
			if snapshot(t, &cs) != before {
				t.Error("the second run changed the storefront")
			}
		})
	}
}

// "Fix all safe items" applies the safe fix of every finding: what is left
// are the findings without one.
func TestFixAllSafe(t *testing.T) {
	cs := seeded(t)
	delete(cs.Assets, seedLogo)
	cs.F.Legal.TermsURL = "/agb"
	cs.F.SEO.Description["de"] = strings.Repeat("Live-Sender und Filme auf jedem Gerät. ", 6)
	setSection(t, &cs, "", "hero-1", func(h *storefront.Hero) { h.Style = "image"; h.CTAURL = "/nowhere" })
	pageOf(&cs, "").Sections = append(pageOf(&cs, "").Sections, section(t, "reviews", "reviews-1", storefront.Reviews{Title: both("Reviews", "Bewertungen")}))
	pageOf(&cs, "contact").Sections[0].Sample = true // not safe: stays
	items := contentFindings(cs)
	x := testFixer(t, &cs)
	n, err := x.run(items, fixRequest{All: true})
	if err != nil || n != 5 { // the hero is a note: left as it is
		t.Fatalf("%d applied, %v: %+v", n, err, problems(items, ""))
	}
	left := problems(contentFindings(cs), "")
	if len(left) != 1 || left[0].Code != findSample {
		t.Errorf("left: %+v", left)
	}
	if !x.front || !x.pages[""] || x.pages["faq"] {
		t.Errorf("changed: front %v, pages %v", x.front, x.pages)
	}
	if n, _ := testFixer(t, &cs).run(contentFindings(cs), fixRequest{All: true}); n != 0 {
		t.Errorf("again: %d applied", n)
	}
}

// What the checks leave alone.
func TestContentChecksQuiet(t *testing.T) {
	cs := seeded(t)
	// the panel's addresses, a language prefix and a hidden section's link
	setSection(t, &cs, "", "hero-1", func(h *storefront.Hero) { h.CTAURL = "/de/faq?x=1" })
	setSection(t, &cs, "terms", "richtext-1", func(r *storefront.RichText) {
		r.HTML["en"] = `<a href="/blog/news">n</a> <a href="https://example.com/x">x</a>`
	})
	p := pageOf(&cs, "")
	p.Sections = append(p.Sections, section(t, "cta", "cta-2", storefront.CTA{Target: "url", URL: "/gone"}))
	p.Sections[len(p.Sections)-1].Hidden = true
	// posts and reviews to show
	p.Sections = append(p.Sections, section(t, "posts", "posts-1", storefront.Posts{Title: both("News", "Neues")}),
		section(t, "reviews", "reviews-1", storefront.Reviews{Title: both("Reviews", "Bewertungen")}))
	cs.Posts, cs.Reviews = map[string]int{"": 1, "blog": 1}, 3
	// terms on another site; no contact page or section without an address but none shown
	cs.F.Legal.TermsURL = "https://example.com/terms"
	if got := problems(contentFindings(cs), ""); len(got) > 0 {
		t.Errorf("findings: %+v", got)
	}
	// uploads unknown: not checked
	cs.Assets = nil
	cs.F.Logo = seedGone
	if got := problems(contentFindings(cs), findAssets); len(got) > 0 {
		t.Errorf("assets checked without the list: %+v", got)
	}
	// the panel's shop has no pages of its own: only links and uploads are checked
	cs = seeded(t)
	cs.F.Landing = "spa"
	pageOf(&cs, "faq").Enabled = false
	for _, it := range contentFindings(cs) {
		if it.Code != findLinks && it.Code != findAssets {
			t.Errorf("spa: %+v", it)
		}
	}
}

func TestShorten(t *testing.T) {
	for _, c := range []struct {
		in  string
		max int
		out string
	}{
		{"short", 10, "short"},
		{"one two three four five", 12, "one two…"},
		{"abcdefghijklmnop", 8, "abcdefg…"},
		{"Fernsehen überall, jederzeit", 20, "Fernsehen überall…"},
	} {
		if got := shorten(c.in, c.max); got != c.out || len([]rune(got)) > c.max {
			t.Errorf("shorten(%q, %d) = %q, want %q", c.in, c.max, got, c.out)
		}
	}
}

// The external rewriter is a hook: nothing is plugged in.
func TestNoExternalRewriter(t *testing.T) {
	if externalRewriter != nil {
		t.Error("an external rewriter is set")
	}
}

// A storefront as "fill with demo content" writes it, in every theme, has
// no findings but its demo posts and reviews (shown in the preview only) and
// – where the theme draws an image hero – the hero without an upload.
func TestContentChecksDemo(t *testing.T) {
	for _, th := range storefront.Themes() {
		theme := th.ID
		f := &store.Storefront{ID: 9, Slug: "demo", Name: "Harbour Lights TV", ThemeID: theme, Landing: "ssr", DefaultLang: "en", Langs: []string{"en", "de", "tr", "fr", "es"},
			Support: store.SFSupport{Email: "help@example.com"}}
		w, err := storefront.NewWriter(f.Name, f.Support.Email, f.ThemeID, f.Audience, f.Langs)
		if err != nil {
			t.Fatal(err)
		}
		var pages []store.StorefrontPage
		for _, p := range storefront.SamplePages(theme, f.Langs, f.Audience) {
			w.Fill(&p)
			pages = append(pages, p)
		}
		pages = append(pages, w.LegalPages(len(pages))...)
		f.SEO, f.Legal = w.SEO(), store.SFLegal{TermsURL: "/terms", PrivacyURL: "/privacy"}
		for _, it := range problems(contentFindings(contentState{F: f, Pages: pages, Posts: map[string]int{}, Reviews: 0}), "") {
			if it.Code == findHero || it.Code == findPosts || it.Code == findReviews {
				continue
			}
			t.Errorf("%s: %+v", theme, it)
		}
	}
}
