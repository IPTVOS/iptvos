package storefront

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/emailhtml"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A page of a storefront is a list of sections. Every section has a type
// the renderer knows and data of that type; the same section types exist in
// every theme, so a storefront changes its theme without losing content.
// The structs below are the data of each type: what the panel's editor
// sends, what the pages render, what the distinctness check reads.

// L is a text per language ({"en": "…", "de": "…"}).
type L = map[string]string

// Hero is the top of a page: headline, subline, a call to action. With AB on,
// half of the visitors see variant B (its empty fields fall back to A).
type Hero struct {
	Headline  L      `json:"headline"`
	Subline   L      `json:"subline"`
	CTALabel  L      `json:"cta_label"`
	CTATarget string `json:"cta_target"` // pricing | trial | contact | url
	CTAURL    string `json:"cta_url,omitempty"`
	Image     string `json:"image,omitempty"` // an asset path (/sf/media/…)
	Style     string `json:"style,omitempty"` // "" = the theme's | posters | gradient | image | plain
	Badges    []L    `json:"badges,omitempty"`
	AB        bool   `json:"ab,omitempty"`
	B         *struct {
		Headline L `json:"headline"`
		Subline  L `json:"subline"`
		CTALabel L `json:"cta_label"`
	} `json:"b,omitempty"`
}

// Picture is the optional image of a section without one of its own kind
// (features, devices, how, rich text, call to action), drawn beside its
// text in every theme. ImageAlt is what a screen reader says of it (none =
// a decorative image).
type Picture struct {
	Image    string `json:"image,omitempty"` // an asset path (/sf/media/…)
	ImageAlt L      `json:"image_alt,omitempty"`
}

// Features is a grid of points (icon, title, text).
type Features struct {
	Title L `json:"title"`
	Picture
	Items []struct {
		Icon  string `json:"icon"` // one of Icons
		Title L      `json:"title"`
		Text  L      `json:"text"`
	} `json:"items"`
}

// Pricing shows the storefront's plans (from its packages, never typed in).
type Pricing struct {
	Title              L     `json:"title"`
	Intro              L     `json:"intro"`
	CategoryIDs        []int `json:"category_ids,omitempty"` // empty = every category of the storefront
	ShowCompare        bool  `json:"show_compare,omitempty"`
	HighlightPackageID int   `json:"highlight_package_id,omitempty"`
	Max                int   `json:"max,omitempty"` // 0 = all
	// ByTerm: a group with plans of several terms gets a tab per term (in
	// the themes that draw them).
	ByTerm bool `json:"by_term,omitempty"`
}

// Stats shows figures of the catalogue, under a heading of its own (none =
// the theme's, for screen readers only).
type Stats struct {
	Title L        `json:"title,omitempty"`
	Show  []string `json:"show"` // channels | movies | series | countries
}

// Logos is a band of channel logos (the panel's picked or daily ones).
type Logos struct {
	Title  L      `json:"title"`
	Source string `json:"source"` // main | restream
	Max    int    `json:"max,omitempty"`
}

// Devices lists what the service runs on.
type Devices struct {
	Title L `json:"title"`
	Picture
	Items []struct {
		Kind string `json:"kind"` // smarttv | android | ios | mag | pc | firestick
		Note L      `json:"note"`
	} `json:"items"`
}

// How explains the way to a running line in a few steps.
type How struct {
	Title L `json:"title"`
	Picture
	Steps []struct {
		Title L `json:"title"`
		Text  L `json:"text"`
	} `json:"steps"`
}

// FAQ is a list of questions (also sent to search engines as FAQPage).
type FAQ struct {
	Title L `json:"title"`
	Items []struct {
		Q L `json:"q"`
		A L `json:"a"`
	} `json:"items"`
}

// Reviews shows the storefront's published reviews of buyers.
type Reviews struct {
	Title L   `json:"title"`
	Max   int `json:"max,omitempty"`
}

// Payment shows how the storefront can be paid.
type Payment struct {
	Title L `json:"title"`
	Note  L `json:"note"`
}

// RichText is a free text block (sanitised HTML per language).
type RichText struct {
	Title L `json:"title"`
	Picture
	HTML L `json:"html"`
}

// CTA is a closing call to action.
type CTA struct {
	Headline L      `json:"headline"`
	Text     L      `json:"text"`
	Button   L      `json:"button"`
	Target   string `json:"target"` // pricing | trial | contact | url
	URL      string `json:"url,omitempty"`
	Picture
}

// Contact shows the storefront's support contacts and (Form) a contact form.
type Contact struct {
	Title L    `json:"title"`
	Intro L    `json:"intro"`
	Form  bool `json:"form,omitempty"`
}

// Channels shows what is in the line-up (categories with their counts).
type Channels struct {
	Title     L        `json:"title"`
	Intro     L        `json:"intro"`
	Countries []string `json:"countries,omitempty"` // ISO codes the shop is about
	Max       int      `json:"max,omitempty"`
}

// Posts lists the storefront's latest posts.
type Posts struct {
	Title L      `json:"title"`
	Kind  string `json:"kind,omitempty"` // "" = all | blog | news | offer | help
	Max   int    `json:"max,omitempty"`
}

// Compare is a table of the storefront's plans side by side (from its
// packages, never typed in): a column per plan, a row per thing they have.
type Compare struct {
	Title       L        `json:"title"`
	Intro       L        `json:"intro"`
	CategoryIDs []int    `json:"category_ids,omitempty"` // empty = every category of the storefront
	Rows        []string `json:"rows,omitempty"`         // empty = all of CompareRows, in that order
}

// CompareRows are the rows a comparison table can have.
var CompareRows = []string{"price", "monthly", "connections", "channels", "features", "first_only"}

// Troubleshoot is a list of problems with the first thing to try, and what
// to have at hand before writing to support.
type Troubleshoot struct {
	Title L `json:"title"`
	Intro L `json:"intro"`
	Items []struct {
		Problem L `json:"problem"`
		First   L `json:"first"`
	} `json:"items"`
	Checklist []L `json:"checklist,omitempty"`
}

// SectionTypes are the section types in the order the editor offers them.
var SectionTypes = []string{"hero", "features", "pricing", "compare", "stats", "logos", "devices", "how", "faq", "troubleshoot", "reviews", "payment", "richtext", "cta", "contact", "channels", "posts"}

// Icons are the icons a feature point can carry (drawn by the themes).
var Icons = []string{"tv", "film", "bolt", "shield", "globe", "devices", "clock", "headset", "star", "wallet", "signal", "download", "calendar", "trophy", "heart", "lock"}

// PageKinds are the kinds of page, and PagePaths the path each has ("custom"
// pages pick their own).
var PageKinds = []string{"home", "pricing", "faq", "devices", "channels", "contact", "custom"}

// ReservedPaths cannot be page paths: they belong to the panel.
var ReservedPaths = map[string]bool{"shop": true, "account": true, "api": true, "static": true, "status": true, "sf": true, "_sf": true,
	"logos": true, "posters": true, "blog": true, "news": true, "offers": true, "help": true, "review": true, "sitemap": true, "robots": true,
	"player": true, "live": true, "movie": true, "series": true, "get": true, "xmltv": true, "c": true, "portal": true, "panel": true,
	"en": true, "de": true, "tr": true, "es": true, "fr": true}

var (
	pathRe  = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	idRe    = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	assetRe = regexp.MustCompile(`^/sf/media/[a-z0-9-]{1,40}/[a-f0-9]{16,64}\.(webp|png|jpg|svg)$`)
)

// ValidPath reports whether p can be the path of a custom page.
func ValidPath(p string) bool { return pathRe.MatchString(p) && !ReservedPaths[p] }

// ValidAsset reports whether p is an uploaded storefront asset ("" = none).
func ValidAsset(p string) bool { return p == "" || assetRe.MatchString(p) }

// decode reads a section's data into v (unknown fields are dropped).
func decode(sec store.SFSection, v any) error {
	if len(sec.Data) == 0 {
		return nil
	}
	return json.Unmarshal(sec.Data, v)
}

// Decode returns the data of a section as its type's struct (a pointer), or
// an error for an unknown type or data that does not fit.
func Decode(sec store.SFSection) (any, error) {
	var v any
	switch sec.Type {
	case "hero":
		v = &Hero{}
	case "features":
		v = &Features{}
	case "pricing":
		v = &Pricing{}
	case "compare":
		v = &Compare{}
	case "stats":
		v = &Stats{}
	case "logos":
		v = &Logos{}
	case "devices":
		v = &Devices{}
	case "how":
		v = &How{}
	case "faq":
		v = &FAQ{}
	case "troubleshoot":
		v = &Troubleshoot{}
	case "reviews":
		v = &Reviews{}
	case "payment":
		v = &Payment{}
	case "richtext":
		v = &RichText{}
	case "cta":
		v = &CTA{}
	case "contact":
		v = &Contact{}
	case "channels":
		v = &Channels{}
	case "posts":
		v = &Posts{}
	default:
		return nil, fmt.Errorf("unknown section type %q", sec.Type)
	}
	if err := decode(sec, v); err != nil {
		return nil, fmt.Errorf("section %s: %w", sec.ID, err)
	}
	return v, nil
}

const (
	maxSections = 30
	maxShort    = 200   // headlines, labels, titles
	maxText     = 2000  // paragraphs, answers
	maxHTML     = 40000 // a rich text block
)

func checkL(name string, m L, max int) error {
	if len(m) > 12 {
		return errors.New(name + ": too many languages")
	}
	for lang, v := range m {
		if len(lang) > 8 || utf8.RuneCountInString(v) > max { // characters, as the editor counts them
			return fmt.Errorf("%s: too long (%s)", name, lang)
		}
	}
	return nil
}

func trimL(m L) L {
	if len(m) == 0 {
		return nil
	}
	out := L{}
	for k, v := range m {
		if v = strings.TrimSpace(v); v != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func in(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func target(t, url string) error {
	switch t {
	case "", "pricing", "trial", "contact":
		return nil
	case "url":
		if strings.HasPrefix(url, "https://") || (strings.HasPrefix(url, "/") && !strings.HasPrefix(url, "//")) {
			return nil
		}
		return errors.New("links start with https:// or /")
	}
	return errors.New("target must be pricing, trial, contact or url")
}

// Clean validates the sections of a page and returns them tidied: ids
// unique, texts trimmed and within their limits, rich text sanitised, data
// re-encoded from its struct (so nothing unknown is stored).
func Clean(sections []store.SFSection) ([]store.SFSection, error) {
	if len(sections) > maxSections {
		return nil, fmt.Errorf("at most %d sections per page", maxSections)
	}
	seen := map[string]bool{}
	out := make([]store.SFSection, 0, len(sections))
	for i, sec := range sections {
		if sec.ID == "" {
			sec.ID = fmt.Sprintf("%s-%d", sec.Type, i+1)
		}
		if !idRe.MatchString(sec.ID) || seen[sec.ID] {
			return nil, fmt.Errorf("section id %q: letters, digits and - only, unique on the page", sec.ID)
		}
		seen[sec.ID] = true
		v, err := Decode(sec)
		if err != nil {
			return nil, err
		}
		if err := tidy(v); err != nil {
			return nil, fmt.Errorf("section %s: %w", sec.ID, err)
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		sec.Data = raw
		out = append(out, sec)
	}
	return out, nil
}

// tidy trims and checks the data of one section.
func tidy(v any) error {
	var errs []error
	short := func(name string, m *L) { *m = trimL(*m); errs = append(errs, checkL(name, *m, maxShort)) }
	text := func(name string, m *L) { *m = trimL(*m); errs = append(errs, checkL(name, *m, maxText)) }
	picture := func(p *Picture) {
		if !ValidAsset(p.Image) {
			errs = append(errs, errors.New("image: not an uploaded asset"))
		}
		short("image_alt", &p.ImageAlt)
		if p.Image == "" {
			p.ImageAlt = nil
		}
	}
	max := func(n *int, limit int) {
		if *n < 0 {
			*n = 0
		}
		if *n > limit {
			*n = limit
		}
	}
	switch d := v.(type) {
	case *Hero:
		short("headline", &d.Headline)
		text("subline", &d.Subline)
		short("cta_label", &d.CTALabel)
		errs = append(errs, target(d.CTATarget, d.CTAURL))
		if !ValidAsset(d.Image) {
			errs = append(errs, errors.New("image: not an uploaded asset"))
		}
		if !in([]string{"", "posters", "gradient", "image", "plain"}, d.Style) {
			errs = append(errs, errors.New("style must be posters, gradient, image or plain"))
		}
		if len(d.Badges) > 6 {
			errs = append(errs, errors.New("at most 6 badges"))
		}
		for i := range d.Badges {
			short("badge", &d.Badges[i])
		}
		if d.B != nil {
			short("b.headline", &d.B.Headline)
			text("b.subline", &d.B.Subline)
			short("b.cta_label", &d.B.CTALabel)
			if d.B.Headline == nil && d.B.Subline == nil && d.B.CTALabel == nil {
				d.B = nil
			}
		}
		if d.B == nil {
			d.AB = false
		}
	case *Features:
		short("title", &d.Title)
		picture(&d.Picture)
		if len(d.Items) > 12 {
			errs = append(errs, errors.New("at most 12 points"))
		}
		for i := range d.Items {
			if !in(Icons, d.Items[i].Icon) {
				d.Items[i].Icon = "star"
			}
			short("item title", &d.Items[i].Title)
			text("item text", &d.Items[i].Text)
		}
	case *Pricing:
		short("title", &d.Title)
		text("intro", &d.Intro)
		max(&d.Max, 24)
		if len(d.CategoryIDs) > 50 {
			errs = append(errs, errors.New("too many categories"))
		}
	case *Compare:
		short("title", &d.Title)
		text("intro", &d.Intro)
		if len(d.CategoryIDs) > 50 {
			errs = append(errs, errors.New("too many categories"))
		}
		keep := d.Rows[:0]
		for _, r := range d.Rows {
			if in(CompareRows, r) && !in(keep, r) {
				keep = append(keep, r)
			}
		}
		d.Rows = keep
	case *Stats:
		short("title", &d.Title)
		keep := d.Show[:0]
		for _, s := range d.Show {
			if in([]string{"channels", "movies", "series", "countries"}, s) && !in(keep, s) {
				keep = append(keep, s)
			}
		}
		d.Show = keep
	case *Logos:
		short("title", &d.Title)
		if d.Source != "restream" {
			d.Source = "main"
		}
		max(&d.Max, 60)
	case *Devices:
		short("title", &d.Title)
		picture(&d.Picture)
		if len(d.Items) > 8 {
			errs = append(errs, errors.New("at most 8 devices"))
		}
		for i := range d.Items {
			if !in([]string{"smarttv", "android", "ios", "mag", "pc", "firestick"}, d.Items[i].Kind) {
				errs = append(errs, errors.New("unknown device kind"))
			}
			text("note", &d.Items[i].Note)
		}
	case *How:
		short("title", &d.Title)
		picture(&d.Picture)
		if len(d.Steps) > 6 {
			errs = append(errs, errors.New("at most 6 steps"))
		}
		for i := range d.Steps {
			short("step title", &d.Steps[i].Title)
			text("step text", &d.Steps[i].Text)
		}
	case *FAQ:
		short("title", &d.Title)
		if len(d.Items) > 40 {
			errs = append(errs, errors.New("at most 40 questions"))
		}
		for i := range d.Items {
			q, a := &d.Items[i].Q, &d.Items[i].A
			*q, *a = trimL(*q), trimL(*a)
			errs = append(errs, checkL("question", *q, 300), checkL("answer", *a, 3000))
		}
	case *Troubleshoot:
		short("title", &d.Title)
		text("intro", &d.Intro)
		if len(d.Items) > 10 {
			errs = append(errs, errors.New("at most 10 problems"))
		}
		for i := range d.Items {
			short("problem", &d.Items[i].Problem)
			text("first step", &d.Items[i].First)
		}
		if len(d.Checklist) > 6 {
			errs = append(errs, errors.New("at most 6 points to send"))
		}
		for i := range d.Checklist {
			short("point to send", &d.Checklist[i])
		}
	case *Reviews:
		short("title", &d.Title)
		max(&d.Max, 24)
	case *Payment:
		short("title", &d.Title)
		text("note", &d.Note)
	case *RichText:
		short("title", &d.Title)
		picture(&d.Picture)
		for lang, h := range d.HTML {
			if len(h) > maxHTML {
				errs = append(errs, errors.New("text too long"))
				continue
			}
			clean, _ := emailhtml.Clean(h)
			d.HTML[lang] = strings.TrimSpace(clean)
		}
		d.HTML = trimL(d.HTML)
	case *CTA:
		short("headline", &d.Headline)
		text("text", &d.Text)
		short("button", &d.Button)
		errs = append(errs, target(d.Target, d.URL))
		picture(&d.Picture)
	case *Contact:
		short("title", &d.Title)
		text("intro", &d.Intro)
	case *Channels:
		short("title", &d.Title)
		text("intro", &d.Intro)
		max(&d.Max, 60)
		if len(d.Countries) > 30 {
			errs = append(errs, errors.New("too many countries"))
		}
		for i, c := range d.Countries {
			d.Countries[i] = strings.ToUpper(strings.TrimSpace(c))
			if len(d.Countries[i]) != 2 {
				errs = append(errs, errors.New("countries are two-letter codes"))
			}
		}
	case *Posts:
		short("title", &d.Title)
		if !in([]string{"", "blog", "news", "offer", "help"}, d.Kind) {
			errs = append(errs, errors.New("kind must be blog, news, offer or help"))
		}
		max(&d.Max, 12)
	}
	return errors.Join(errs...)
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

// Text returns the words of a section a visitor reads in lang (falling back
// to fallback): what the distinctness check compares and counts. Sections
// that show panel data (plans, logos, figures) have only their titles.
func Text(sec store.SFSection, lang, fallback string) string {
	v, err := Decode(sec)
	if err != nil {
		return ""
	}
	var b strings.Builder
	add := func(m L) {
		s := m[lang]
		if s == "" {
			s = m[fallback]
		}
		if s != "" {
			b.WriteString(s)
			b.WriteByte('\n')
		}
	}
	switch d := v.(type) {
	case *Hero:
		add(d.Headline)
		add(d.Subline)
		add(d.CTALabel)
		for _, x := range d.Badges {
			add(x)
		}
	case *Features:
		add(d.Title)
		for _, it := range d.Items {
			add(it.Title)
			add(it.Text)
		}
	case *Pricing:
		add(d.Title)
		add(d.Intro)
	case *Compare:
		add(d.Title)
		add(d.Intro)
	case *Stats:
		add(d.Title)
	case *Logos:
		add(d.Title)
	case *Devices:
		add(d.Title)
		for _, it := range d.Items {
			add(it.Note)
		}
	case *How:
		add(d.Title)
		for _, it := range d.Steps {
			add(it.Title)
			add(it.Text)
		}
	case *FAQ:
		add(d.Title)
		for _, it := range d.Items {
			add(it.Q)
			add(it.A)
		}
	case *Troubleshoot:
		add(d.Title)
		add(d.Intro)
		for _, it := range d.Items {
			add(it.Problem)
			add(it.First)
		}
		for _, x := range d.Checklist {
			add(x)
		}
	case *Reviews:
		add(d.Title)
	case *Payment:
		add(d.Title)
		add(d.Note)
	case *RichText:
		add(d.Title)
		h := L{}
		for k, x := range d.HTML {
			h[k] = tagRe.ReplaceAllString(x, " ")
		}
		add(h)
	case *CTA:
		add(d.Headline)
		add(d.Text)
		add(d.Button)
	case *Contact:
		add(d.Title)
		add(d.Intro)
	case *Channels:
		add(d.Title)
		add(d.Intro)
	case *Posts:
		add(d.Title)
	}
	return b.String()
}
