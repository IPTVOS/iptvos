package site

import (
	"bytes"
	"encoding/xml"
	"strings"
	"time"
)

// What search engines get besides the page: structured data (JSON-LD), the
// sitemap and robots.txt. Ratings are never part of the structured data –
// reviews are shown as text only.

// ld is one JSON-LD object.
type ld = map[string]any

const schemaOrg = "https://schema.org"

// orgLD describes who runs the storefront.
func orgLD(name, url, logo, email string, langs []string) ld {
	out := ld{"@context": schemaOrg, "@type": "Organization", "name": name}
	if url != "" {
		out["url"] = url
	}
	if logo != "" {
		out["logo"] = logo
	}
	if email != "" {
		out["email"] = email
		out["contactPoint"] = ld{"@type": "ContactPoint", "contactType": "customer support", "email": email, "availableLanguage": langs}
	}
	return out
}

// ldOffer is a plan as search engines read it.
type ldOffer struct {
	Name, Description string
	Price             string // "9.99"
	Currency          string
	URL               string // where it is bought
	Image             string
}

// productLD describes a plan and its price.
func productLD(brand string, o ldOffer) ld {
	out := ld{"@context": schemaOrg, "@type": "Product", "name": o.Name, "brand": ld{"@type": "Brand", "name": brand},
		"offers": ld{"@type": "Offer", "price": o.Price, "priceCurrency": o.Currency, "availability": schemaOrg + "/InStock", "url": o.URL}}
	if o.Description != "" {
		out["description"] = o.Description
	}
	if o.Image != "" {
		out["image"] = o.Image
	}
	return out
}

// qa is a question with its answer.
type qa struct{ Q, A string }

// faqLD is the questions of a page (nil without any).
func faqLD(items []qa) ld {
	var list []ld
	for _, it := range items {
		if it.Q == "" || it.A == "" {
			continue
		}
		list = append(list, ld{"@type": "Question", "name": it.Q, "acceptedAnswer": ld{"@type": "Answer", "text": it.A}})
	}
	if len(list) == 0 {
		return nil
	}
	return ld{"@context": schemaOrg, "@type": "FAQPage", "mainEntity": list}
}

// crumb is a step of the way from the home page to a page.
type crumb struct{ Name, URL string }

// breadcrumbLD is the way to a page (nil for the home page alone).
func breadcrumbLD(crumbs []crumb) ld {
	if len(crumbs) < 2 {
		return nil
	}
	list := make([]ld, 0, len(crumbs))
	for i, c := range crumbs {
		list = append(list, ld{"@type": "ListItem", "position": i + 1, "name": c.Name, "item": c.URL})
	}
	return ld{"@context": schemaOrg, "@type": "BreadcrumbList", "itemListElement": list}
}

// sitemapEntry is an address of the sitemap: a page in every language
// (Langs nil) or a post, which exists in one language only.
type sitemapEntry struct {
	Path    string // "" = home; "blog/my-post"
	Lang    string // posts: their language
	LastMod time.Time
}

// sitemap lists every page in every language, each with its translations.
func sitemap(host, def string, langs []string, entries []sitemapEntry) []byte {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml">` + "\n")
	esc := func(s string) string {
		var e bytes.Buffer
		_ = xml.EscapeText(&e, []byte(s))
		return e.String()
	}
	write := func(loc string, mod time.Time, alts []string) {
		b.WriteString("  <url>\n    <loc>" + esc(loc) + "</loc>\n")
		if !mod.IsZero() {
			b.WriteString("    <lastmod>" + mod.UTC().Format("2006-01-02") + "</lastmod>\n")
		}
		for _, a := range alts {
			b.WriteString("    " + a + "\n")
		}
		b.WriteString("  </url>\n")
	}
	for _, e := range entries {
		if e.Lang != "" {
			write(abs(host, e.Lang, def, e.Path), e.LastMod, nil)
			continue
		}
		var alts []string
		if len(langs) > 1 {
			for _, l := range langs {
				alts = append(alts, `<xhtml:link rel="alternate" hreflang="`+esc(l)+`" href="`+esc(abs(host, l, def, e.Path))+`"/>`)
			}
			alts = append(alts, `<xhtml:link rel="alternate" hreflang="x-default" href="`+esc(abs(host, def, def, e.Path))+`"/>`)
		}
		for _, l := range langs {
			write(abs(host, l, def, e.Path), e.LastMod, alts)
		}
	}
	b.WriteString("</urlset>\n")
	return b.Bytes()
}

// robots is the robots.txt of a storefront host: its pages are open, the
// customer area and the checkout are not; a storefront that is not
// published keeps search engines out altogether.
func robots(host string, open bool) []byte {
	if !open || host == "" {
		return []byte("User-agent: *\nDisallow: /\n")
	}
	return []byte(strings.Join([]string{
		"User-agent: *",
		"Allow: /",
		"Disallow: /shop/",
		"Disallow: /account",
		"Disallow: /review/",
		"Disallow: /api/",
		"Disallow: /static/",
		"Disallow: /_sf/",
		"Sitemap: https://" + host + "/sitemap.xml",
		"",
	}, "\n"))
}

// clip shortens a text for a description (whole words, at most n runes).
func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := string(r[:n])
	if i := strings.LastIndexByte(cut, ' '); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:.–-") + "…"
}
