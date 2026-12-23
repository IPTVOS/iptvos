package storefront

import (
	"fmt"
	"math"
	"path"
	"strings"
	"unicode"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The distinctness check. Several domains that sell the same plans with the
// same words are what search engines call doorway pages, and the penalty
// can hit all of them. So a storefront is only published when it differs
// enough from every other storefront of the panel: in its texts, its head
// lines, its look, its name and logo, and the build of its home page. The
// check only reads – it never rewrites anything – and says for each finding
// where it is, so the editor can lead there.

// Thresholds of the check.
const (
	PagePairBlock = 0.50 // two pages of the same kind share this much of their text: blocks
	SiteBlock     = 0.35 // the whole sites share this much: blocks
	SiteWarn      = 0.25 // … a warning from here
	LookDelta     = 15.0 // main colours closer than this read as the same
	MinHomeWords  = 250  // own words the home page needs

	shingleLen  = 5  // words per shingle
	minShingles = 15 // shorter texts are not compared (two pages that only say "Plans" are not copies)
)

// Site is a storefront with its pages, as the check reads it.
type Site struct {
	F     *store.Storefront
	Pages []store.StorefrontPage
}

// Words splits a text into its lower-case words (letters and digits).
func Words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// Shingles returns the set of runs of five words of a text.
func Shingles(words []string) map[string]struct{} {
	out := map[string]struct{}{}
	for i := 0; i+shingleLen <= len(words); i++ {
		out[strings.Join(words[i:i+shingleLen], " ")] = struct{}{}
	}
	return out
}

// Jaccard is the share two sets have in common (0 = nothing, 1 = the same).
func Jaccard(a, b map[string]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	if len(b) < len(a) {
		a, b = b, a
	}
	both := 0
	for k := range a {
		if _, ok := b[k]; ok {
			both++
		}
	}
	return float64(both) / float64(len(a)+len(b)-both)
}

// TextIn returns the words of a section in each of langs (no fallback):
// two versions of a section say the same when this is equal.
func TextIn(sec store.SFSection, langs []string) string {
	var b strings.Builder
	for _, l := range langs {
		b.WriteString(Text(sec, l, ""))
		b.WriteByte(0)
	}
	return b.String()
}

// HasText reports whether a section has words of its own in any of langs
// (a figures strip has none: there is nothing to rewrite).
func HasText(sec store.SFSection, langs []string) bool {
	for _, l := range langs {
		if strings.TrimSpace(Text(sec, l, "")) != "" {
			return true
		}
	}
	return false
}

func pick(m map[string]string, lang, fallback string) string {
	if v := m[lang]; v != "" {
		return v
	}
	return m[fallback]
}

// pageText is what a visitor reads on a page in lang: its title, its
// description and the words of its visible sections.
func pageText(p *store.StorefrontPage, lang, fallback string) string {
	var b strings.Builder
	b.WriteString(pick(p.Title, lang, fallback))
	b.WriteByte('\n')
	b.WriteString(pick(p.Description, lang, fallback))
	b.WriteByte('\n')
	for _, sec := range p.Sections {
		if !sec.Hidden {
			b.WriteString(Text(sec, lang, fallback))
		}
	}
	return b.String()
}

func langsOf(f *store.Storefront) []string {
	if len(f.Langs) > 0 {
		return f.Langs
	}
	if f.DefaultLang != "" {
		return []string{f.DefaultLang}
	}
	return []string{"en"}
}

func hasLang(f *store.Storefront, lang string) bool {
	for _, l := range langsOf(f) {
		if l == lang {
			return true
		}
	}
	return false
}

func home(s Site) *store.StorefrontPage {
	for i := range s.Pages {
		if s.Pages[i].Path == "" {
			return &s.Pages[i]
		}
	}
	return nil
}

// heroStyle is the hero a site shows: the one its home page's hero picks,
// else the theme's (or the storefront's own token).
func heroStyle(s Site) string {
	if h := home(s); h != nil {
		for _, sec := range h.Sections {
			if sec.Type != "hero" || sec.Hidden {
				continue
			}
			var d Hero
			if decode(sec, &d) == nil && d.Style != "" {
				return d.Style
			}
			break
		}
	}
	return Tokens(s.F.ThemeID, s.F.Tokens)["hero_style"]
}

// structure is the ordered list of the visible section types of the home page.
func structure(s Site) string {
	h := home(s)
	if h == nil {
		return ""
	}
	var t []string
	for _, sec := range h.Sections {
		if !sec.Hidden {
			t = append(t, sec.Type)
		}
	}
	return strings.Join(t, ",")
}

func norm(s string) string { return strings.Join(Words(s), " ") }

// A head line counts when it says something: a title of three words, a
// description of five ("FAQ" on two sites is no copy).
func countsTitle(n string) bool { return strings.Count(n, " ") >= 2 }
func countsDesc(n string) bool  { return strings.Count(n, " ") >= 4 }

// heads collects the titles and descriptions of a site in lang.
func heads(s Site, lang string) (titles, descs map[string]bool) {
	titles, descs = map[string]bool{}, map[string]bool{}
	if n := norm(s.F.SEO.Title[lang]); countsTitle(n) {
		titles[n] = true
	}
	if n := norm(s.F.SEO.Description[lang]); countsDesc(n) {
		descs[n] = true
	}
	for i := range s.Pages {
		p := &s.Pages[i]
		if !p.Enabled {
			continue
		}
		if n := norm(p.Title[lang]); countsTitle(n) {
			titles[n] = true
		}
		if n := norm(p.Description[lang]); countsDesc(n) {
			descs[n] = true
		}
	}
	return titles, descs
}

// HomeWords counts the own words of the home page in the default language:
// sections still carrying sample or copied text do not count.
func HomeWords(s Site) int {
	h := home(s)
	if h == nil {
		return 0
	}
	n := 0
	for _, sec := range h.Sections {
		if sec.Hidden || sec.Sample || sec.Copied {
			continue
		}
		n += len(Words(Text(sec, s.F.DefaultLang, s.F.DefaultLang)))
	}
	return n
}

// rendered: the storefront shows pages of a theme (the shop of before on
// its old page has neither a look nor pages to compare).
func rendered(s Site) bool { return s.F.Landing != "spa" }

func pct(v float64) string { return fmt.Sprintf("%d%%", int(math.Round(v*100))) }

// Distinct compares a storefront with the others of the panel (the caller
// passes every other storefront that is not closed) and returns the score,
// whether it may be published and every finding.
func Distinct(self Site, others []Site) store.SFDistinct {
	// Terms, privacy and imprint read alike on every shop by nature: they are
	// not what makes a site a copy of another, and are left out.
	self = withoutLegal(self)
	for i := range others {
		others[i] = withoutLegal(others[i])
	}
	d := store.SFDistinct{Reasons: []store.SFReason{}}
	add := func(r store.SFReason) { d.Reasons = append(d.Reasons, r) }
	langs := langsOf(self.F)

	// Sample copy: sections that still carry a theme's starter text or the
	// text of the storefront they were copied from.
	for i := range self.Pages {
		p := &self.Pages[i]
		if !p.Enabled {
			continue
		}
		for _, sec := range p.Sections {
			if sec.Hidden || !(sec.Sample || sec.Copied) || !HasText(sec, langs) {
				continue
			}
			detail := "sample"
			if sec.Copied {
				detail = "copied"
			}
			add(store.SFReason{Code: "sample_text", Page: p.Path, Sect: sec.ID, Detail: detail, Block: true})
		}
	}

	// Substance: a home page needs words of its own.
	if rendered(self) {
		if n := HomeWords(self); n < MinHomeWords {
			add(store.SFReason{Code: "thin", Detail: fmt.Sprintf("%d of %d words", n, MinHomeWords), Block: true})
		}
	}

	// the own texts, per language
	type texts struct {
		pages map[int]map[string]struct{} // page index -> shingles
		site  map[string]struct{}
	}
	shingle := func(s Site, lang string) texts {
		t := texts{pages: map[int]map[string]struct{}{}, site: map[string]struct{}{}}
		for i := range s.Pages {
			if !s.Pages[i].Enabled {
				continue
			}
			sh := Shingles(Words(pageText(&s.Pages[i], lang, s.F.DefaultLang)))
			t.pages[i] = sh
			for k := range sh {
				t.site[k] = struct{}{}
			}
		}
		return t
	}
	own := map[string]texts{}
	ownTitles, ownDescs := map[string]map[string]bool{}, map[string]map[string]bool{}
	for _, l := range langs {
		own[l] = shingle(self, l)
		ownTitles[l], ownDescs[l] = heads(self, l)
	}

	worst := 0.0
	name := strings.ToLower(strings.TrimSpace(self.F.Name))
	for _, o := range others {
		if o.F == nil || o.F.ID == self.F.ID {
			continue
		}
		// Identity: the name and the logo.
		if name != "" && name == strings.ToLower(strings.TrimSpace(o.F.Name)) {
			add(store.SFReason{Code: "same_identity", Other: o.F.Name, Detail: "name", Block: true})
		}
		if sameFile(self.F.Logo, o.F.Logo) || sameFile(self.F.LogoDark, o.F.LogoDark) || sameFile(self.F.Logo, o.F.LogoDark) || sameFile(self.F.LogoDark, o.F.Logo) {
			add(store.SFReason{Code: "same_identity", Other: o.F.Name, Detail: "logo", Block: true})
		}
		if sameFile(self.F.Favicon, o.F.Favicon) {
			add(store.SFReason{Code: "same_identity", Other: o.F.Name, Detail: "favicon"})
		}
		if !rendered(self) || !rendered(o) {
			continue
		}
		// Look: the same theme in (nearly) the same colour with the same hero.
		sameTheme := self.F.ThemeID == o.F.ThemeID
		if sameTheme && heroStyle(self) == heroStyle(o) &&
			ColorDistance(Tokens(self.F.ThemeID, self.F.Tokens)["primary"], Tokens(o.F.ThemeID, o.F.Tokens)["primary"]) < LookDelta {
			add(store.SFReason{Code: "same_look", Other: o.F.Name, Detail: self.F.ThemeID, Block: true})
		}
		// Structure: the same sections in the same order in the same theme.
		if st := structure(self); sameTheme && st != "" && st == structure(o) {
			add(store.SFReason{Code: "same_structure", Other: o.F.Name, Detail: st, Block: true})
		}
		// Texts and head lines, in every language both are offered in.
		pair := map[int]float64{} // own page -> its closest page of the other
		pairLang := map[int]string{}
		headHit := map[string]bool{} // page + kind, reported once
		site, siteLang := 0.0, ""
		for _, l := range langs {
			if !hasLang(o.F, l) {
				continue
			}
			theirs := shingle(o, l)
			for i, sh := range own[l].pages {
				if len(sh) < minShingles {
					continue
				}
				for j, osh := range theirs.pages {
					if self.Pages[i].Kind != o.Pages[j].Kind || len(osh) < minShingles {
						continue
					}
					if v := Jaccard(sh, osh); v > pair[i] {
						pair[i], pairLang[i] = v, l
					}
				}
			}
			if len(own[l].site) >= minShingles && len(theirs.site) >= minShingles {
				if v := Jaccard(own[l].site, theirs.site); v > site {
					site, siteLang = v, l
				}
			}
			titles, descs := heads(o, l)
			hit := func(page, kind string) {
				if k := page + "\x00" + kind; !headHit[k] {
					headHit[k] = true
					add(store.SFReason{Code: "same_title", Page: page, Other: o.F.Name, Detail: kind + " (" + l + ")", Block: true})
				}
			}
			if n := norm(self.F.SEO.Title[l]); countsTitle(n) && titles[n] {
				hit("", "site title")
			}
			if n := norm(self.F.SEO.Description[l]); countsDesc(n) && descs[n] {
				hit("", "site description")
			}
			for i := range self.Pages {
				p := &self.Pages[i]
				if !p.Enabled {
					continue
				}
				if n := norm(p.Title[l]); countsTitle(n) && titles[n] {
					hit(p.Path, "title")
				}
				if n := norm(p.Description[l]); countsDesc(n) && descs[n] {
					hit(p.Path, "description")
				}
			}
		}
		for i := range self.Pages { // in page order: the findings come out the same every time
			if v := pair[i]; v >= PagePairBlock {
				add(store.SFReason{Code: "text_overlap", Page: self.Pages[i].Path, Other: o.F.Name, Detail: pct(v) + " (" + pairLang[i] + ")", Block: true})
			}
		}
		if site >= SiteWarn {
			add(store.SFReason{Code: "text_overlap", Other: o.F.Name, Detail: "site " + pct(site) + " (" + siteLang + ")", Block: site >= SiteBlock})
		}
		if site > worst {
			worst = site
		}
	}

	// Score: what the sites have in common, less for every finding.
	score := 100 - int(math.Round(worst*100))
	d.Passed = true
	for _, r := range d.Reasons {
		if r.Block {
			d.Passed = false
			score -= 10
		} else {
			score -= 3
		}
	}
	if score < 0 {
		score = 0
	}
	d.Score = score
	return d
}

// sameFile: two uploads are the same image when their file names are – a
// file is named after the hash of its content, whatever storefront it is in.
func sameFile(a, b string) bool {
	return a != "" && b != "" && path.Base(a) == path.Base(b)
}

// legalPaths are the page paths that hold legal texts.
var legalPaths = map[string]bool{"terms": true, "privacy": true, "imprint": true, "legal": true, "agb": true, "impressum": true}

// LegalPage reports whether a page of a storefront holds a legal text: one
// of the usual paths, or a page its legal links point to.
func LegalPage(f *store.Storefront, p string) bool {
	if p == "" {
		return false
	}
	if legalPaths[p] {
		return true
	}
	for _, u := range []string{f.Legal.TermsURL, f.Legal.PrivacyURL, f.Legal.ImprintURL} {
		if strings.HasPrefix(u, "/") && strings.Trim(u, "/") == p {
			return true
		}
	}
	return false
}

// withoutLegal is a site without its legal pages (LegalPage).
func withoutLegal(s Site) Site {
	if s.F == nil {
		return s
	}
	out := Site{F: s.F, Pages: make([]store.StorefrontPage, 0, len(s.Pages))}
	for _, p := range s.Pages {
		if LegalPage(s.F, p.Path) {
			continue
		}
		out.Pages = append(out.Pages, p)
	}
	return out
}
