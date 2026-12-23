package storefront

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A new storefront starts filled in: its pages, site title and description,
// support hours, refund line and legal pages are written for it, with its
// name, from the copy bank (copy.json) – many variants of every text in every
// language, picked at random per storefront. Hundreds of storefronts of one
// panel do not end up with the same words, and the distinctness check sees
// them as different shops. The owner edits what they like; nothing is marked
// as sample text. Prices, plans, logos and counts still come from the panel.

//go:embed copy.json
var copyJSON []byte

// cv is one variant of a text: the same meaning in every language, and
// optionally the themes, audiences or tones of voice it is meant for.
type cv struct {
	Text   map[string]string
	Themes []string
	Focus  []string
	Tone   []string
}

func (v *cv) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	v.Text = map[string]string{}
	for k, r := range raw {
		switch k {
		case "themes":
			if err := json.Unmarshal(r, &v.Themes); err != nil {
				return err
			}
		case "focus":
			if err := json.Unmarshal(r, &v.Focus); err != nil {
				return err
			}
		case "tone":
			if err := json.Unmarshal(r, &v.Tone); err != nil {
				return err
			}
		default:
			var s string
			if err := json.Unmarshal(r, &s); err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
			v.Text[k] = s
		}
	}
	return nil
}

type cvList []cv

type copyBank struct {
	Hero struct {
		Headline, Subline, CTA, Badges cvList
	} `json:"hero"`
	Features struct {
		Title cvList `json:"title"`
		Items []struct {
			Icon   string   `json:"icon"`
			Title  cv       `json:"title"`
			Text   cv       `json:"text"`
			Themes []string `json:"themes"`
		} `json:"items"`
	} `json:"features"`
	How struct {
		Title cvList `json:"title"`
		Steps []struct {
			Pos   int `json:"pos"`
			Title cv  `json:"title"`
			Text  cv  `json:"text"`
		} `json:"steps"`
	} `json:"how"`
	FAQ struct {
		Title cvList `json:"title"`
		Items []struct {
			Q     cv       `json:"q"`
			A     cv       `json:"a"`
			Topic string   `json:"topic"`
			Tone  []string `json:"tone"`
		} `json:"items"`
	} `json:"faq"`
	Devices struct {
		Title cvList            `json:"title"`
		Notes map[string]cvList `json:"notes"`
	} `json:"devices"`
	Pricing  struct{ Title, Intro cvList }                  `json:"pricing"`
	Logos    struct{ Title cvList }                         `json:"logos"`
	Payment  struct{ Title, Note cvList }                   `json:"payment"`
	CTA      struct{ Headline, Text, Button cvList }        `json:"cta"`
	Contact  struct{ Title, Intro cvList }                  `json:"contact"`
	Channels struct{ Title, Intro cvList }                  `json:"channels"`
	Reviews  struct{ Title cvList }                         `json:"reviews"`
	Posts    struct{ Title cvList }                         `json:"posts"`
	RichText struct{ Title, HTML cvList }                   `json:"richtext"`
	Pages    map[string]struct{ Title, Description cvList } `json:"pages"`
	SEO      struct{ Title, Description cvList }            `json:"seo"`
	Hours    cvList                                         `json:"support_hours"`
	Refund   cvList                                         `json:"refund"`
	Legal    struct{ Terms, Privacy cvList }                `json:"legal"`
	Stats    struct{ Title cvList }                         `json:"stats"`
	Compare  struct{ Title, Intro cvList }                  `json:"compare"`
	Trouble  struct {
		Title, Intro cvList
		Items        []struct {
			Topic   string `json:"topic"`
			Problem cv     `json:"problem"`
			First   cv     `json:"first"`
		} `json:"items"`
		Checklist cvList `json:"checklist"`
	} `json:"troubleshoot"`
	// demo reviews of a new storefront (stored marked as sample; the demo
	// posts are the post bank's: postbank.go)
	SampleReviews []struct {
		Name  string `json:"name"`
		Stars int    `json:"stars"`
		Text  cv     `json:"text"`
	} `json:"sample_reviews"`
}

var (
	bankOnce sync.Once
	bank     *copyBank
	bankErr  error
)

func loadBank() (*copyBank, error) {
	bankOnce.Do(func() { bank, bankErr = parseBank(copyJSON) })
	return bank, bankErr
}

// parseBank reads a copy bank and checks that every text a new storefront
// is written from has variants: a bank that parses but lost a list would
// leave sections empty without a word.
func parseBank(data []byte) (*copyBank, error) {
	var b copyBank
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("copy bank: %w", err)
	}
	for name, n := range map[string]int{
		"hero.headline": len(b.Hero.Headline), "features.items": len(b.Features.Items), "how.steps": len(b.How.Steps), "faq.items": len(b.FAQ.Items),
		"pricing.title": len(b.Pricing.Title), "cta.headline": len(b.CTA.Headline), "contact.title": len(b.Contact.Title), "channels.title": len(b.Channels.Title),
		"stats.title": len(b.Stats.Title), "compare.title": len(b.Compare.Title), "troubleshoot.items": len(b.Trouble.Items),
		"troubleshoot.checklist": len(b.Trouble.Checklist), "seo.title": len(b.SEO.Title), "legal.terms": len(b.Legal.Terms), "legal.privacy": len(b.Legal.Privacy),
		"sample_reviews": len(b.SampleReviews),
	} {
		if n == 0 {
			return nil, fmt.Errorf("copy bank: %s has no variants", name)
		}
	}
	return &b, nil
}

// CheckCopyBank reports whether the copy bank can be read (the panel checks
// it when it starts: new storefronts are written from it).
func CheckCopyBank() error {
	if _, err := loadBank(); err != nil {
		return err
	}
	_, err := loadPosts()
	return err
}

// Tones are the tones of voice a storefront can be written in. The bank's
// untagged variants are its own voice, the friendly one; a list with
// variants written for another tone gives a storefront of that tone only
// those (and the friendly ones where the list has none for it).
var Tones = []string{"friendly", "formal", "short"}

// DefaultTone is the tone of a storefront that did not pick one.
const DefaultTone = "friendly"

// Writer fills one storefront: its name, support address, theme, audience,
// tone and languages, and the random choices so far (no FAQ question or
// feature twice on one site).
type Writer struct {
	b      *copyBank
	posts  []bankPost
	rnd    *rand.Rand
	name   string
	email  string
	theme  string
	focus  string
	tone   string
	langs  map[string]bool
	usedQ  map[int]bool
	usedF  map[int]bool
	usedT  map[int]bool
	usedCV map[*cv]bool
}

// NewWriter returns a writer for a storefront (an error when the bank cannot
// be read).
func NewWriter(name, email, theme string, aud store.SFAudience, langs []string) (*Writer, error) {
	b, err := loadBank()
	if err != nil {
		return nil, err
	}
	posts, err := loadPosts()
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	for _, l := range langs {
		keep[l] = true
	}
	if len(keep) == 0 {
		keep["en"] = true
	}
	tone := aud.Tone
	if !slices.Contains(Tones, tone) {
		tone = DefaultTone
	}
	return &Writer{b: b, posts: posts, rnd: rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())), name: name, email: email, theme: theme, focus: aud.Focus, tone: tone,
		langs: keep, usedQ: map[int]bool{}, usedF: map[int]bool{}, usedT: map[int]bool{}, usedCV: map[*cv]bool{}}, nil
}

// fits: the variant is meant for this storefront (untagged ones fit all).
func (w *Writer) fits(v *cv) bool {
	return (len(v.Themes) == 0 || slices.Contains(v.Themes, w.theme)) && (len(v.Focus) == 0 || slices.Contains(v.Focus, w.focus))
}

// text is a variant in the storefront's languages with the name filled in.
func (w *Writer) text(v *cv) L {
	if v == nil {
		return nil
	}
	out := L{}
	for lang, s := range v.Text {
		if w.langs[lang] && s != "" {
			out[lang] = strings.NewReplacer("{name}", w.name, "{email}", w.email).Replace(s)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// voiced returns a test "is a variant with these tone tags in the
// storefront's tone" for a list whose variants carry the tags tags(i): the
// ones written for the tone when the list has such, else the untagged ones.
func (w *Writer) voiced(n int, tags func(int) []string) func([]string) bool {
	own := false
	for i := 0; i < n && !own; i++ {
		own = slices.Contains(tags(i), w.tone)
	}
	return func(t []string) bool {
		if own {
			return slices.Contains(t, w.tone)
		}
		return len(t) == 0
	}
}

// pick is a random variant of a list that fits the storefront and its tone
// – one that was not used yet on this site when there is such – with themed
// ones preferred a little.
func (w *Writer) pick(list cvList) L {
	inTone := w.voiced(len(list), func(i int) []string {
		if !w.fits(&list[i]) {
			return nil
		}
		return list[i].Tone
	})
	var fresh, used []*cv
	for i := range list {
		v := &list[i]
		if !w.fits(v) || !inTone(v.Tone) {
			continue
		}
		if w.usedCV[v] {
			used = append(used, v)
		} else {
			fresh = append(fresh, v)
			if len(v.Themes) > 0 || len(v.Focus) > 0 {
				fresh = append(fresh, v) // a second ticket in the draw
			}
		}
	}
	if len(fresh) == 0 {
		fresh = used
	}
	if len(fresh) == 0 {
		return nil
	}
	v := fresh[w.rnd.IntN(len(fresh))]
	w.usedCV[v] = true
	return w.text(v)
}

// pickN returns n distinct random indexes of the n candidates that pass
// ok and were not used (used ones fill up when there are too few).
func (w *Writer) pickN(total, n int, ok func(int) bool, seen map[int]bool) []int {
	var fresh, stale []int
	for i := 0; i < total; i++ {
		if !ok(i) {
			continue
		}
		if seen[i] {
			stale = append(stale, i)
		} else {
			fresh = append(fresh, i)
		}
	}
	w.rnd.Shuffle(len(fresh), func(a, b int) { fresh[a], fresh[b] = fresh[b], fresh[a] })
	w.rnd.Shuffle(len(stale), func(a, b int) { stale[a], stale[b] = stale[b], stale[a] })
	out := append(fresh, stale...)
	if len(out) > n {
		out = out[:n]
	}
	for _, i := range out {
		seen[i] = true
	}
	return out
}

// pickTiered is pickN over several candidate tests in order: the unused
// candidates of the first test, then those of the next …, then the used ones
// in the same order.
func (w *Writer) pickTiered(total, n int, seen map[int]bool, tiers ...func(int) bool) []int {
	var fresh, stale []int
	taken := map[int]bool{}
	for _, ok := range tiers {
		var f, s []int
		for i := 0; i < total; i++ {
			if taken[i] || !ok(i) {
				continue
			}
			taken[i] = true
			if seen[i] {
				s = append(s, i)
			} else {
				f = append(f, i)
			}
		}
		w.rnd.Shuffle(len(f), func(a, b int) { f[a], f[b] = f[b], f[a] })
		w.rnd.Shuffle(len(s), func(a, b int) { s[a], s[b] = s[b], s[a] })
		fresh, stale = append(fresh, f...), append(stale, s...)
	}
	out := append(fresh, stale...)
	if len(out) > n {
		out = out[:n]
	}
	for _, i := range out {
		seen[i] = true
	}
	return out
}

func orKeep(n L, old L) L {
	if len(n) == 0 {
		return old
	}
	return n
}

// Fill writes a page's title, description and every section's texts, and
// takes the sample marks off.
func (w *Writer) Fill(p *store.StorefrontPage) {
	if pt, ok := w.b.Pages[p.Kind]; ok {
		p.Title, p.Description = orKeep(w.pickNamed(pt.Title), p.Title), orKeep(w.pickNamed(pt.Description), p.Description)
	}
	for i := range p.Sections {
		w.FillSection(&p.Sections[i])
	}
}

// FillGaps writes what a page still lacks: the sections that carry sample or
// copied text or no words at all, and an empty title or description (heads:
// the title and description in any case – they are another storefront's).
// What the owner wrote stays. It reports whether anything changed.
func (w *Writer) FillGaps(p *store.StorefrontPage, heads bool) bool {
	langs := w.langList()
	changed := false
	if pt, ok := w.b.Pages[p.Kind]; ok {
		if heads || len(p.Title) == 0 {
			p.Title, changed = orKeep(w.pickNamed(pt.Title), p.Title), true
		}
		if heads || len(p.Description) == 0 {
			p.Description, changed = orKeep(w.pickNamed(pt.Description), p.Description), true
		}
	}
	for i := range p.Sections {
		sec := &p.Sections[i]
		if sec.Sample || sec.Copied || !HasText(*sec, langs) {
			changed = w.FillSection(sec) || changed
		}
	}
	return changed
}

// FillSection writes the texts of one section from the bank – the lists of
// points, steps and questions too when it has none – and takes its sample
// and copied marks off (false: a section the bank cannot read).
func (w *Writer) FillSection(sec *store.SFSection) bool {
	v, err := Decode(*sec)
	if err != nil {
		return false
	}
	w.section(v)
	raw, err := json.Marshal(v)
	if err != nil {
		return false
	}
	sec.Data, sec.Sample, sec.Copied = raw, false, false
	return true
}

// langList is the storefront's languages as a list.
func (w *Writer) langList() []string {
	out := make([]string, 0, len(w.langs))
	for l := range w.langs {
		out = append(out, l)
	}
	slices.Sort(out)
	return out
}

// How many points, steps and questions a section gets when it has none.
const (
	newFeatures = 4
	newSteps    = 3
	newFAQ      = 5
	newTrouble  = 5
	newChecks   = 4
)

func (w *Writer) section(v any) {
	b := w.b
	switch d := v.(type) {
	case *Hero:
		d.Headline, d.Subline, d.CTALabel = orKeep(w.pick(b.Hero.Headline), d.Headline), orKeep(w.pick(b.Hero.Subline), d.Subline), orKeep(w.pick(b.Hero.CTA), d.CTALabel)
		for i := range d.Badges {
			d.Badges[i] = orKeep(w.pick(b.Hero.Badges), d.Badges[i])
		}
		if d.B != nil { // an A/B variant of a sample: a second headline to test
			d.B.Headline, d.B.Subline, d.B.CTALabel = w.pick(b.Hero.Headline), w.pick(b.Hero.Subline), w.pick(b.Hero.CTA)
		}
	case *Features:
		d.Title = orKeep(w.pick(b.Features.Title), d.Title)
		if len(d.Items) == 0 {
			d.Items = sItems(d.Items, newFeatures)
		}
		idx := w.pickN(len(b.Features.Items), len(d.Items), func(i int) bool {
			t := b.Features.Items[i].Themes
			return len(t) == 0 || slices.Contains(t, w.theme)
		}, w.usedF)
		for j := range d.Items {
			if j >= len(idx) {
				break
			}
			it := &b.Features.Items[idx[j]]
			d.Items[j].Icon = it.Icon
			d.Items[j].Title, d.Items[j].Text = orKeep(w.text(&it.Title), d.Items[j].Title), orKeep(w.text(&it.Text), d.Items[j].Text)
		}
	case *How:
		d.Title = orKeep(w.pick(b.How.Title), d.Title)
		if len(d.Steps) == 0 {
			d.Steps = sItems(d.Steps, newSteps)
		}
		for j := range d.Steps {
			pos := min(j+1, 3)
			var cands []int
			for i, s := range b.How.Steps {
				if s.Pos == pos {
					cands = append(cands, i)
				}
			}
			if len(cands) == 0 {
				continue
			}
			s := &b.How.Steps[cands[w.rnd.IntN(len(cands))]]
			d.Steps[j].Title, d.Steps[j].Text = orKeep(w.text(&s.Title), d.Steps[j].Title), orKeep(w.text(&s.Text), d.Steps[j].Text)
		}
	case *FAQ:
		d.Title = orKeep(w.pick(b.FAQ.Title), d.Title)
		if len(d.Items) == 0 {
			d.Items = sItems(d.Items, newFAQ)
		}
		// the questions in the storefront's tone first, the bank's own voice
		// when those run out
		items := b.FAQ.Items
		inTone := w.voiced(len(items), func(i int) []string { return items[i].Tone })
		idx := w.pickTiered(len(items), len(d.Items), w.usedQ, func(i int) bool { return inTone(items[i].Tone) }, func(i int) bool { return len(items[i].Tone) == 0 })
		for j := range d.Items {
			if j >= len(idx) {
				break
			}
			it := &b.FAQ.Items[idx[j]]
			d.Items[j].Q, d.Items[j].A = orKeep(w.text(&it.Q), d.Items[j].Q), orKeep(w.text(&it.A), d.Items[j].A)
		}
	case *Troubleshoot:
		d.Title, d.Intro = orKeep(w.pick(b.Trouble.Title), d.Title), orKeep(w.pick(b.Trouble.Intro), d.Intro)
		if len(d.Items) == 0 {
			d.Items = sItems(d.Items, newTrouble)
		}
		idx := w.pickN(len(b.Trouble.Items), len(d.Items), func(int) bool { return true }, w.usedT)
		for j := range d.Items {
			if j >= len(idx) {
				break
			}
			it := &b.Trouble.Items[idx[j]]
			d.Items[j].Problem, d.Items[j].First = orKeep(w.text(&it.Problem), d.Items[j].Problem), orKeep(w.text(&it.First), d.Items[j].First)
		}
		if len(d.Checklist) == 0 {
			d.Checklist = make([]L, newChecks)
		}
		for j := range d.Checklist {
			d.Checklist[j] = orKeep(w.pick(b.Trouble.Checklist), d.Checklist[j])
		}
	case *Devices:
		d.Title = orKeep(w.pick(b.Devices.Title), d.Title)
		if len(d.Items) == 0 {
			kinds := []string{"smarttv", "android", "ios", "firestick", "pc", "mag"}
			d.Items = sItems(d.Items, len(kinds))
			for j, k := range kinds {
				d.Items[j].Kind = k
			}
		}
		for j := range d.Items {
			d.Items[j].Note = orKeep(w.pick(b.Devices.Notes[d.Items[j].Kind]), d.Items[j].Note)
		}
	case *Pricing:
		d.Title, d.Intro = orKeep(w.pick(b.Pricing.Title), d.Title), orKeep(w.pick(b.Pricing.Intro), d.Intro)
	case *Compare:
		d.Title, d.Intro = orKeep(w.pick(b.Compare.Title), d.Title), orKeep(w.pick(b.Compare.Intro), d.Intro)
	case *Stats:
		d.Title = orKeep(w.pick(b.Stats.Title), d.Title)
		if len(d.Show) == 0 {
			d.Show = []string{"channels", "movies", "series"}
		}
	case *Logos:
		d.Title = orKeep(w.pick(b.Logos.Title), d.Title)
	case *Payment:
		d.Title, d.Note = orKeep(w.pick(b.Payment.Title), d.Title), orKeep(w.pick(b.Payment.Note), d.Note)
	case *CTA:
		d.Headline, d.Text, d.Button = orKeep(w.pick(b.CTA.Headline), d.Headline), orKeep(w.pick(b.CTA.Text), d.Text), orKeep(w.pick(b.CTA.Button), d.Button)
	case *Contact:
		d.Title, d.Intro = orKeep(w.pick(b.Contact.Title), d.Title), orKeep(w.pick(b.Contact.Intro), d.Intro)
	case *Channels:
		d.Title, d.Intro = orKeep(w.pick(b.Channels.Title), d.Title), orKeep(w.pick(b.Channels.Intro), d.Intro)
	case *Reviews:
		d.Title = orKeep(w.pick(b.Reviews.Title), d.Title)
	case *Posts:
		d.Title = orKeep(w.pick(b.Posts.Title), d.Title)
	case *RichText:
		d.Title, d.HTML = orKeep(w.pick(b.RichText.Title), d.Title), orKeep(w.pick(b.RichText.HTML), d.HTML)
	}
}

// SEO is the site's title and description.
func (w *Writer) SEO() store.SFSEO {
	return store.SFSEO{Title: w.pickNamed(w.b.SEO.Title), Description: w.pickNamed(w.b.SEO.Description)}
}

// SupportHours and Refund are the support line and the checkout's refund line.
func (w *Writer) SupportHours() L { return w.pick(w.b.Hours) }
func (w *Writer) Refund() L       { return w.pick(w.b.Refund) }

// LegalPages are the terms and the privacy page (custom pages "terms" and
// "privacy" with one text block each) – a plain starting point the owner
// reads and adapts.
func (w *Writer) LegalPages(sortFrom int) []store.StorefrontPage {
	var out []store.StorefrontPage
	for i, lp := range []struct {
		path string
		body cvList
	}{{"terms", w.b.Legal.Terms}, {"privacy", w.b.Legal.Privacy}} {
		html := w.pick(lp.body)
		if len(html) == 0 {
			continue
		}
		pt := w.b.Pages[lp.path]
		data, err := json.Marshal(&RichText{HTML: html})
		if err != nil {
			continue
		}
		out = append(out, store.StorefrontPage{Path: lp.path, Kind: "custom", Title: w.pickNamed(pt.Title), Description: w.pickNamed(pt.Description), Enabled: true,
			SortOrder: sortFrom + i, Sections: []store.SFSection{{Type: "richtext", ID: "richtext-1", Data: data}}})
	}
	return out
}

// ShuffleHome puts the home page's middle sections into a random order (the
// first – the hero – and the last stay): two storefronts of one theme do not
// share their page structure.
func (w *Writer) ShuffleHome(p *store.StorefrontPage) {
	if p.Kind != "home" || len(p.Sections) < 4 {
		return
	}
	mid := p.Sections[1 : len(p.Sections)-1]
	w.rnd.Shuffle(len(mid), func(a, b int) { mid[a], mid[b] = mid[b], mid[a] })
}

// palette are main colours a new storefront may get when its owner did not
// pick one: clear, saturated hues that read on light and dark pages (made-up
// ones follow when every one is too close to a storefront of the theme:
// PickPrimary).
var palette = []string{"#2563eb", "#0ea5e9", "#0891b2", "#0d9488", "#059669", "#16a34a", "#65a30d", "#ca8a04",
	"#d97706", "#ea580c", "#dc2626", "#e11d48", "#db2777", "#c026d3", "#9333ea", "#7c3aed", "#4f46e5", "#1d4ed8",
	"#0f766e", "#b45309", "#be123c", "#6d28d9", "#15803d", "#0369a1"}

// pickNamed picks among the variants that carry the storefront's name (any
// variant when none does): page titles and descriptions are unique per site
// that way, as the names of a panel's storefronts are.
func (w *Writer) pickNamed(list cvList) L {
	var named cvList
	for _, v := range list {
		if strings.Contains(v.Text["en"], "{name}") {
			named = append(named, v)
		}
	}
	if len(named) == 0 {
		return w.pick(list)
	}
	return w.pick(named)
}

// SampleReview is a demo review of a new storefront.
type SampleReview struct {
	Name, Text, Lang string
	Stars            int
}

// SampleReviews are n demo reviews in lang (English when the bank has no
// text in it). They show what the reviews section looks like: stored marked
// as sample, they appear in the preview only, never on the live site.
func (w *Writer) SampleReviews(n int, lang string) []SampleReview {
	list := w.b.SampleReviews
	idx := w.pickN(len(list), n, func(int) bool { return true }, map[int]bool{})
	var out []SampleReview
	for _, i := range idx {
		r := &list[i]
		l := lang
		if r.Text.Text[l] == "" {
			l = "en"
		}
		if r.Text.Text[l] == "" {
			continue
		}
		out = append(out, SampleReview{Name: r.Name, Text: strings.ReplaceAll(r.Text.Text[l], "{name}", w.name), Lang: l, Stars: min(max(r.Stars, 1), 5)})
	}
	return out
}

// N is a random number from lo to hi.
func (w *Writer) N(lo, hi int) int { return lo + w.rnd.IntN(hi-lo+1) }
