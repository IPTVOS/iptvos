package storefront

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// What the editor builds from the copy bank: a section added to a page comes
// written (never an empty block), a new page comes with the sections of its
// kind, "Shuffle text" gives a section other words, and a finding of the
// distinctness check can be rewritten in one go. The words are the bank's,
// in the storefront's languages and tone; images, links, prices and the
// panel's figures stay as they are.

// blank is an unwritten section of a type with the build a new one has (its
// points, steps and questions are added when it is written); nil for a type
// the editor does not know.
func blank(typ string) any {
	switch typ {
	case "hero":
		return &Hero{CTATarget: "pricing", Badges: make([]L, 3)}
	case "features":
		return &Features{}
	case "pricing":
		return &Pricing{}
	case "compare":
		return &Compare{}
	case "stats":
		return &Stats{}
	case "logos":
		return &Logos{Source: "main", Max: 18}
	case "devices":
		return &Devices{}
	case "how":
		return &How{}
	case "faq":
		return &FAQ{}
	case "troubleshoot":
		return &Troubleshoot{}
	case "reviews":
		return &Reviews{}
	case "payment":
		return &Payment{}
	case "richtext":
		return &RichText{}
	case "cta":
		return &CTA{Target: "pricing"}
	case "contact":
		return &Contact{Form: true}
	case "channels":
		return &Channels{}
	case "posts":
		return &Posts{}
	}
	return nil
}

// Section returns a new section of a type, written (an error for a type the
// editor does not know). Its id is left to the page it goes on.
func (w *Writer) Section(typ string) (store.SFSection, error) {
	v := blank(typ)
	if v == nil {
		return store.SFSection{}, fmt.Errorf("unknown section type %q", typ)
	}
	w.section(v)
	raw, err := json.Marshal(v)
	if err != nil {
		return store.SFSection{}, err
	}
	return store.SFSection{Type: typ, Data: raw}, nil
}

// PageLayouts are the sections a new page of each kind starts with.
var PageLayouts = map[string][]string{
	"home":     {"hero", "features", "pricing", "how", "faq", "cta"},
	"pricing":  {"hero", "pricing", "compare", "faq"},
	"faq":      {"hero", "faq", "cta"},
	"channels": {"hero", "channels", "cta"},
	"contact":  {"hero", "contact", "faq"},
	"devices":  {"hero", "devices", "how", "faq"},
	"custom":   {"hero", "richtext", "cta"},
}

// Page returns a new page of a kind with the sections of its layout, all
// written, and the title and description of the kind ("custom" pages bring
// their own). The path is left to the caller.
func (w *Writer) Page(kind string) (store.StorefrontPage, error) {
	layout, ok := PageLayouts[kind]
	if !ok {
		return store.StorefrontPage{}, fmt.Errorf("unknown page kind %q", kind)
	}
	p := store.StorefrontPage{Kind: kind, Title: L{}, Description: L{}, Enabled: true, Sections: make([]store.SFSection, 0, len(layout))}
	if pt, ok := w.b.Pages[kind]; ok {
		p.Title, p.Description = orKeep(w.pickNamed(pt.Title), L{}), orKeep(w.pickNamed(pt.Description), L{})
	}
	count := map[string]int{}
	for _, typ := range layout {
		sec, err := w.Section(typ)
		if err != nil {
			return store.StorefrontPage{}, err
		}
		count[typ]++
		sec.ID = fmt.Sprintf("%s-%d", typ, count[typ])
		p.Sections = append(p.Sections, sec)
	}
	return p, nil
}

// Shuffle gives a section other words from the bank: its texts are written
// again, what is not text (images, links, targets, the figures it shows, how
// many points it has) stays. The words it had are avoided as long as the
// bank has others. false: a section the bank cannot read.
func (w *Writer) Shuffle(sec *store.SFSection) bool {
	w.Avoid([]store.SFSection{*sec}, w.name)
	return w.FillSection(sec)
}

// Rewrite writes the texts of a page anew: one section (sect, by id) or,
// with sect "", every section with words and – heads – the page's title and
// description. It reports whether anything was rewritten.
func (w *Writer) Rewrite(p *store.StorefrontPage, sect string, heads bool) bool {
	langs := w.langList()
	changed := heads && sect == "" && w.Heads(p)
	for i := range p.Sections {
		s := &p.Sections[i]
		if sect != "" && s.ID != sect {
			continue
		}
		if sect == "" && !HasText(*s, langs) {
			continue // a figures strip: nothing to rewrite
		}
		changed = w.FillSection(s) || changed
	}
	return changed
}

// Heads writes a new title and description for a page of a kind the bank
// has them for (false: a custom page, whose title is its owner's).
func (w *Writer) Heads(p *store.StorefrontPage) bool {
	pt, ok := w.b.Pages[p.Kind]
	if !ok {
		return false
	}
	p.Title, p.Description = orKeep(w.pickNamed(pt.Title), p.Title), orKeep(w.pickNamed(pt.Description), p.Description)
	return true
}

// Rewritable reports whether a finding of the distinctness check is about
// words, which Rewrite can fix (a look, a name or a structure is not).
func Rewritable(code string) bool {
	return code == "sample_text" || code == "text_overlap" || code == "same_title"
}

// Avoid tells the writer the texts a site already shows (its sections,
// written for the storefront called name): the variants that say them are
// picked last, so new words do not repeat the site – or another site they
// are meant to differ from.
func (w *Writer) Avoid(sections []store.SFSection, name string) {
	w.avoid(textsOf(nil, sections), name)
}

// AvoidPages is Avoid with whole pages: their sections, titles and
// descriptions.
func (w *Writer) AvoidPages(pages []store.StorefrontPage, name string) {
	seen := map[string]bool{}
	for _, p := range pages {
		for _, m := range []L{p.Title, p.Description} {
			for _, s := range m {
				seen[norm(s)] = true
			}
		}
		textsOf(seen, p.Sections)
	}
	w.avoid(seen, name)
}

// textsOf adds the texts of sections, normalised (norm), to seen.
func textsOf(seen map[string]bool, sections []store.SFSection) map[string]bool {
	if seen == nil {
		seen = map[string]bool{}
	}
	for _, sec := range sections {
		var v any
		if json.Unmarshal(sec.Data, &v) == nil {
			strs(v, func(s string) { seen[norm(s)] = true })
		}
	}
	delete(seen, "")
	return seen
}

func (w *Writer) avoid(seen map[string]bool, name string) {
	if len(seen) == 0 {
		return
	}
	fill := strings.NewReplacer("{name}", name, "{email}", w.email)
	says := func(v *cv) bool {
		for _, s := range v.Text {
			if seen[norm(fill.Replace(s))] {
				return true
			}
		}
		return false
	}
	b := w.b
	for i := range b.FAQ.Items {
		if says(&b.FAQ.Items[i].Q) {
			w.usedQ[i] = true
		}
	}
	for i := range b.Features.Items {
		if says(&b.Features.Items[i].Title) {
			w.usedF[i] = true
		}
	}
	for i := range b.Trouble.Items {
		if says(&b.Trouble.Items[i].Problem) {
			w.usedT[i] = true
		}
	}
	lists(reflect.ValueOf(b).Elem(), func(list cvList) {
		for i := range list {
			if says(&list[i]) {
				w.usedCV[&list[i]] = true
			}
		}
	})
}

// strs calls fn with every string in a decoded JSON value.
func strs(v any, fn func(string)) {
	switch x := v.(type) {
	case string:
		fn(x)
	case []any:
		for _, e := range x {
			strs(e, fn)
		}
	case map[string]any:
		for _, e := range x {
			strs(e, fn)
		}
	}
}

var cvListType = reflect.TypeOf(cvList(nil))

// lists calls fn with every list of variants in the bank (the lists are
// shared: fn gets them, not copies of their variants).
func lists(v reflect.Value, fn func(cvList)) {
	switch v.Kind() {
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			lists(v.Field(i), fn)
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			e := it.Value()
			if e.Type() == cvListType {
				fn(e.Interface().(cvList))
			} else if e.Kind() == reflect.Struct {
				c := reflect.New(e.Type()).Elem() // map values are not addressable; their lists share the backing arrays
				c.Set(e)
				lists(c, fn)
			}
		}
	case reflect.Slice:
		if v.Type() == cvListType {
			fn(v.Interface().(cvList))
		}
	}
}
