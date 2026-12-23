package manage

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// The checks of what a storefront's pages say and show: links to pages that
// are not there, images that were deleted, empty sections, missing pages and
// translations, search engine texts of the wrong length … Each finding says
// what it is about (a page, a section, a field, a language) and which fixes
// (fixes.go) it offers; a check without a finding is one "ok" line. They are
// pure: what they need comes in as a contentState.

// contentState is what the content checks read.
type contentState struct {
	F     *store.Storefront
	Pages []store.StorefrontPage
	// Assets are the paths of the storefront's uploads (nil = not known:
	// the images are not checked).
	Assets map[string]bool
	// Posts counts the published posts the live site shows, by kind ("" = all).
	Posts map[string]int
	// Reviews counts the published reviews the live site shows.
	Reviews int
}

// The codes of the content checks, in the order of the health list.
const (
	findLinks     = "broken_link"     // a link to a page that is missing or switched off
	findAssets    = "missing_asset"   // a field shows an upload that was deleted
	findHero      = "hero"            // a hero shows an image but none is uploaded (a note)
	findEmpty     = "empty_section"   // a section without words
	findPages     = "missing_page"    // FAQ, contact, terms or privacy is missing
	findTitles    = "duplicate_title" // two pages with the same title
	findSEOLength = "seo_length"      // a title or description too short or too long
	findContact   = "contact_email"   // contact shown but no support e-mail
	findPosts     = "empty_posts"     // a posts section with nothing to show
	findReviews   = "empty_reviews"   // a reviews section with nothing to show
	findLangs     = "languages"       // texts missing in a language of the storefront
	findSample    = "sample_text"     // a section still carries sample or copied text
)

var contentChecks = []string{findLinks, findAssets, findHero, findEmpty, findPages, findTitles, findSEOLength, findContact, findPosts, findReviews, findLangs, findSample}

// The lengths search engines show in full: a title of 10-70 characters and a
// description of 50-170 (the copy bank's texts fit both).
const (
	seoTitleMin = 10
	seoTitleMax = 70
	seoDescMin  = 50
	seoDescMax  = 170
)

// neededPages are the pages every shop should have: the kind (faq, contact)
// or the path of a legal page (terms, privacy).
var neededPages = []string{"faq", "contact", "terms", "privacy"}

// wordTypes are the section types that are nothing without their words (the
// others show the panel's data under a title the theme has).
var wordTypes = []string{"hero", "features", "how", "faq", "troubleshoot", "richtext", "cta"}

var (
	assetPathRe = regexp.MustCompile(`/sf/media/[a-z0-9-]{1,40}/[a-f0-9]{16,64}\.(?:webp|png|jpg|svg)`)
	hrefRe      = regexp.MustCompile(`href="([^"]*)"`)
)

func ptr(s string) *string { return &s }

// contentFindings runs the content checks.
func contentFindings(st contentState) []HealthItem {
	f := st.F
	var out []HealthItem
	add := func(it HealthItem) { out = append(out, it) }
	langs := storefront.LangsOf(f)
	def := f.DefaultLang
	site := f.Landing != "spa" // the panel's shop (spa) shows no pages of its own
	pages := st.Pages
	if !site {
		pages = nil
	}
	byPath := map[string]*store.StorefrontPage{}
	for i := range pages {
		byPath[pages[i].Path] = &pages[i]
	}
	visible := func(fn func(p *store.StorefrontPage, sec store.SFSection)) {
		for i := range pages {
			p := &pages[i]
			if !p.Enabled {
				continue
			}
			for _, sec := range p.Sections {
				if !sec.Hidden {
					fn(p, sec)
				}
			}
		}
	}

	// links inside the site
	for _, l := range siteLinks(f, pages) {
		why := brokenLink(l.url, f, byPath)
		if why == "" {
			continue
		}
		it := HealthItem{Code: findLinks, Level: "error", Detail: l.url + ": " + why, Page: l.page, Section: l.section, Field: l.field}
		if relinkTo(f, pages, it) != "" {
			it.Fixes, it.Safe = []string{"relink"}, "relink"
		}
		add(it)
	}

	// uploads that are gone
	if st.Assets != nil {
		for _, fl := range []struct{ name, path string }{{"logo", f.Logo}, {"logo_dark", f.LogoDark}, {"favicon", f.Favicon}, {"og_image", f.OGImage}} {
			if fl.path != "" && !st.Assets[fl.path] {
				add(HealthItem{Code: findAssets, Level: "error", Detail: fl.name + ": " + fl.path, Field: fl.name, Fixes: []string{"drop_asset"}, Safe: "drop_asset"})
			}
		}
		for i := range pages {
			p := &pages[i]
			for _, sec := range p.Sections {
				seen := map[string]bool{}
				for _, m := range assetPathRe.FindAllString(string(sec.Data), -1) {
					if st.Assets[m] || seen[m] || !strings.HasPrefix(m, "/sf/media/"+f.Slug+"/") {
						continue
					}
					seen[m] = true
					add(HealthItem{Code: findAssets, Level: "error", Detail: m, Page: ptr(p.Path), Section: sec.ID, Field: m, Fixes: []string{"drop_asset"}, Safe: "drop_asset"})
				}
			}
		}
	}

	// heroes that show an image without one
	visible(func(p *store.StorefrontPage, sec store.SFSection) {
		if sec.Type != "hero" || !imageWithout(f, sec) {
			return
		}
		// not a problem: the brand art stands in (fill gives new storefronts
		// the theme's demo picture); the fixes stay for the API
		add(HealthItem{Code: findHero, Level: "ok", Detail: "no picture is uploaded: the hero shows the brand art", Page: ptr(p.Path), Section: sec.ID,
			Fixes: []string{"hero_gradient", "hero_art"}})
	})

	// sections without words
	visible(func(p *store.StorefrontPage, sec store.SFSection) {
		if in(wordTypes, sec.Type) && strings.TrimSpace(storefront.Text(sec, def, "")) == "" {
			add(HealthItem{Code: findEmpty, Level: "warn", Detail: sec.Type + " section without text", Page: ptr(p.Path), Section: sec.ID, Fixes: []string{"fill", "hide_section"}})
		}
	})

	// the pages every shop has
	if site {
		for _, need := range neededPages {
			if hasPage(f, pages, need) {
				continue
			}
			add(HealthItem{Code: findPages, Level: "warn", Detail: "no " + need + " page", Page: ptr(need), Fixes: []string{"add_page"}, Safe: "add_page"})
		}
	}

	// two pages with the same title
	for _, l := range langs {
		first := map[string]string{}
		for i := range pages {
			p := &pages[i]
			key := strings.Join(storefront.Words(p.Title[l]), " ")
			if !p.Enabled || key == "" {
				continue
			}
			if other, ok := first[key]; ok {
				it := HealthItem{Code: findTitles, Level: "warn", Detail: fmt.Sprintf("%q is also the title of /%s", p.Title[l], other), Page: ptr(p.Path), Lang: l}
				if p.Kind != "custom" {
					it.Fixes = []string{"fill"}
				}
				add(it)
				continue
			}
			first[key] = p.Path
		}
	}

	// search engine texts: their length (a missing one is the "seo" check's)
	seoLen := func(page *string, field, l, text string, lo, hi int) {
		n := utf8.RuneCountInString(text)
		switch {
		case n == 0:
		case n > hi:
			add(HealthItem{Code: findSEOLength, Level: "warn", Detail: fmt.Sprintf("%s (%s): %d characters, at most %d are shown", field, l, n, hi), Page: page, Field: field, Lang: l,
				Fixes: []string{"shorten"}, Safe: "shorten"})
		case n < lo:
			add(HealthItem{Code: findSEOLength, Level: "warn", Detail: fmt.Sprintf("%s (%s): %d characters, at least %d say more", field, l, n, lo), Page: page, Field: field, Lang: l})
		}
	}
	for _, l := range langs {
		seoLen(nil, "seo.title", l, f.SEO.Title[l], seoTitleMin, seoTitleMax)
		seoLen(nil, "seo.description", l, f.SEO.Description[l], seoDescMin, seoDescMax)
		for i := range pages {
			p := &pages[i]
			if !p.Enabled || storefront.LegalPage(f, p.Path) {
				continue
			}
			seoLen(ptr(p.Path), "title", l, p.Title[l], seoTitleMin, seoTitleMax)
			seoLen(ptr(p.Path), "description", l, p.Description[l], seoDescMin, seoDescMax)
		}
	}

	// contact shown without an address to write to
	if f.Support.Email == "" {
		where := ""
		for i := range pages {
			if pages[i].Enabled && pages[i].Kind == "contact" {
				where = pages[i].Path
			}
		}
		visible(func(p *store.StorefrontPage, sec store.SFSection) {
			if sec.Type == "contact" && where == "" {
				where = p.Path
			}
		})
		if where != "" {
			add(HealthItem{Code: findContact, Level: "warn", Detail: "the contact page is shown but no support e-mail is set", Page: ptr(where)})
		}
	}

	// posts and reviews sections with nothing to show
	visible(func(p *store.StorefrontPage, sec store.SFSection) {
		switch sec.Type {
		case "posts":
			var d storefront.Posts
			v, _ := storefront.Decode(sec)
			if x, ok := v.(*storefront.Posts); ok {
				d = *x
			}
			if st.Posts[d.Kind] == 0 {
				kind := "post"
				if d.Kind != "" {
					kind = d.Kind + " post"
				}
				add(HealthItem{Code: findPosts, Level: "warn", Detail: "no published " + kind + " yet: the section stays empty", Page: ptr(p.Path), Section: sec.ID,
					Fixes: []string{"hide_section"}, Safe: "hide_section"})
			}
		case "reviews":
			if st.Reviews == 0 {
				add(HealthItem{Code: findReviews, Level: "warn", Detail: "no published review yet: the section stays empty", Page: ptr(p.Path), Section: sec.ID,
					Fixes: []string{"hide_section"}, Safe: "hide_section"})
			}
		}
	})

	// texts missing in a language of the storefront
	for i := range pages {
		p := &pages[i]
		if !p.Enabled {
			continue
		}
		var miss []string
		for _, l := range langs[1:] {
			if (p.Title[def] != "" && p.Title[l] == "") || (p.Description[def] != "" && p.Description[l] == "") {
				miss = append(miss, l)
			}
		}
		if len(miss) > 0 {
			it := HealthItem{Code: findLangs, Level: "warn", Detail: "page title or description not in " + strings.Join(miss, ", "), Page: ptr(p.Path), Lang: strings.Join(miss, ",")}
			if p.Kind != "custom" {
				it.Fixes = []string{"fill_lang"}
			}
			add(it)
		}
		for _, sec := range p.Sections {
			if sec.Hidden {
				continue
			}
			if miss := storefront.MissingLangs(sec, def, langs); len(miss) > 0 {
				add(HealthItem{Code: findLangs, Level: "warn", Detail: sec.Type + " section not in " + strings.Join(miss, ", "), Page: ptr(p.Path), Section: sec.ID,
					Lang: strings.Join(miss, ","), Fixes: []string{"fill_lang"}})
			}
		}
	}

	// sample and copied text (the distinctness check stops publishing on it)
	for i := range pages {
		p := &pages[i]
		if !p.Enabled || storefront.LegalPage(f, p.Path) {
			continue
		}
		for _, sec := range p.Sections {
			if sec.Hidden || !(sec.Sample || sec.Copied) || !storefront.HasText(sec, langs) {
				continue
			}
			what := "sample"
			if sec.Copied {
				what = "copied"
			}
			add(HealthItem{Code: findSample, Level: "error", Detail: sec.Type + " section with " + what + " text", Page: ptr(p.Path), Section: sec.ID, Fixes: []string{"fill", "keep_text"}})
		}
	}

	// a check without findings is one "ok" line
	found := map[string]bool{}
	for _, it := range out {
		found[it.Code] = true
	}
	var oks []HealthItem
	for _, c := range contentChecks {
		if !found[c] && (site || c == findLinks || c == findAssets) {
			oks = append(oks, HealthItem{Code: c, Level: "ok"})
		}
	}
	return append(out, oks...)
}

// hasPage reports whether a storefront has a needed page switched on: of
// the kind (faq, contact), or the legal page at its path or behind its link
// (terms, privacy; a link to another site counts).
func hasPage(f *store.Storefront, pages []store.StorefrontPage, need string) bool {
	if need == "terms" || need == "privacy" {
		u := f.Legal.TermsURL
		if need == "privacy" {
			u = f.Legal.PrivacyURL
		}
		if strings.HasPrefix(u, "https://") {
			return true
		}
		path := need
		if strings.HasPrefix(u, "/") && strings.Trim(u, "/") != "" {
			path = strings.Trim(u, "/")
		}
		for _, p := range pages {
			if p.Enabled && (p.Path == path || p.Path == need) {
				return true
			}
		}
		return false
	}
	for _, p := range pages {
		if p.Enabled && p.Kind == need {
			return true
		}
	}
	return false
}

// imageWithout reports whether a hero shows an image (its own style or the
// theme's) but has none.
func imageWithout(f *store.Storefront, sec store.SFSection) bool {
	v, err := storefront.Decode(sec)
	if err != nil {
		return false
	}
	h := v.(*storefront.Hero)
	style := h.Style
	if style == "" {
		style = storefront.Tokens(f.ThemeID, f.Tokens)["hero_style"]
	}
	return style == "image" && h.Image == ""
}

// siteLink is a link a storefront shows, and where it is set.
type siteLink struct {
	url     string
	field   string // legal.terms_url | legal.privacy_url | legal.imprint_url | announcement | cta_url | url | the address (rich text)
	page    *string
	section string
}

// siteLinks lists the links to pages of the site: the legal links, the
// announcement's, the calls to action and the links in rich texts.
func siteLinks(f *store.Storefront, pages []store.StorefrontPage) []siteLink {
	var out []siteLink
	local := func(u string) bool { return strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//") }
	for _, l := range []struct{ field, url string }{{"legal.terms_url", f.Legal.TermsURL}, {"legal.privacy_url", f.Legal.PrivacyURL}, {"legal.imprint_url", f.Legal.ImprintURL}} {
		if local(l.url) {
			out = append(out, siteLink{url: l.url, field: l.field})
		}
	}
	if a := f.Options.Announcement; a.Enabled && local(a.Link) {
		out = append(out, siteLink{url: a.Link, field: "announcement"})
	}
	for i := range pages {
		p := &pages[i]
		if !p.Enabled {
			continue
		}
		for _, sec := range p.Sections {
			if sec.Hidden {
				continue
			}
			v, err := storefront.Decode(sec)
			if err != nil {
				continue
			}
			at := func(field, u string) {
				if local(u) {
					out = append(out, siteLink{url: u, field: field, page: ptr(p.Path), section: sec.ID})
				}
			}
			switch d := v.(type) {
			case *storefront.Hero:
				if d.CTATarget == "url" {
					at("cta_url", d.CTAURL)
				}
			case *storefront.CTA:
				if d.Target == "url" {
					at("url", d.URL)
				}
			case *storefront.RichText:
				seen := map[string]bool{}
				for _, l := range storefront.LangsOf(f) {
					for _, m := range hrefRe.FindAllStringSubmatch(d.HTML[l], -1) {
						if !seen[m[1]] {
							seen[m[1]] = true
							at(m[1], m[1])
						}
					}
				}
			}
		}
	}
	return out
}

// brokenLink says why a link of the site leads nowhere ("" = it works): a
// page that does not exist or is switched off. The panel's own addresses
// (/shop, /blog, /account …) and the home page always work.
func brokenLink(u string, f *store.Storefront, byPath map[string]*store.StorefrontPage) string {
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	segs := strings.Split(strings.Trim(u, "/"), "/")
	if len(segs) > 0 && in(f.Langs, segs[0]) {
		segs = segs[1:]
	}
	if len(segs) == 0 || segs[0] == "" || storefront.ReservedPaths[segs[0]] {
		return ""
	}
	p := byPath[segs[0]]
	switch {
	case p == nil:
		return "there is no page /" + segs[0]
	case !p.Enabled:
		return "the page /" + segs[0] + " is switched off"
	case len(segs) > 1:
		return "there is no page /" + strings.Join(segs, "/")
	}
	return ""
}

// relinkTo is where the relink fix points a broken link ("" = it has no
// fitting page): a legal link to the legal page of its kind, a call to
// action to the plans, any other link to the pricing page or the home page.
func relinkTo(f *store.Storefront, pages []store.StorefrontPage, it HealthItem) string {
	on := func(path string) bool {
		for _, p := range pages {
			if p.Path == path {
				return p.Enabled
			}
		}
		return false
	}
	switch it.Field {
	case "legal.terms_url", "legal.privacy_url", "legal.imprint_url":
		for _, path := range map[string][]string{"legal.terms_url": {"terms"}, "legal.privacy_url": {"privacy"}, "legal.imprint_url": {"imprint", "impressum", "legal"}}[it.Field] {
			if on(path) {
				return "/" + path
			}
		}
		return ""
	case "cta_url", "url":
		return "pricing" // the target, not an address
	}
	for _, p := range pages {
		if p.Enabled && p.Kind == "pricing" {
			return "/" + p.Path
		}
	}
	return "/"
}

// shorten cuts a text to at most max characters at a word, with "…".
func shorten(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	cut := r[:max-1]
	if i := strings.LastIndexAny(string(cut), "  "); i > 0 && utf8.RuneCountInString(string(cut)[:i]) > max/2 {
		cut = []rune(string(cut)[:i])
	}
	return strings.TrimRight(string(cut), "  ,;:.-–|") + "…"
}

// itemKey identifies a finding: what a fix request names.
func itemKey(it HealthItem) string {
	page := "\x01"
	if it.Page != nil {
		page = *it.Page
	}
	return it.Code + "\x00" + page + "\x00" + it.Section + "\x00" + it.Field + "\x00" + it.Lang
}
