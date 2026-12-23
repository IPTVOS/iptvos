package storefront

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

var allLangs = []string{"en", "tr", "de", "fr", "es"}

func newTestWriter(t *testing.T, name, theme string, aud store.SFAudience, langs []string) *Writer {
	t.Helper()
	w, err := NewWriter(name, "help@example.com", theme, aud, langs)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// A section added in the editor comes written: every type, in every
// language of the storefront and every tone, has words and passes the checks
// of a saved page.
func TestSectionSample(t *testing.T) {
	for _, tone := range Tones {
		w := newTestWriter(t, "Harbour TV", "cinema", store.SFAudience{Tone: tone}, allLangs)
		for _, typ := range SectionTypes {
			sec, err := w.Section(typ)
			if err != nil {
				t.Fatalf("%s/%s: %v", tone, typ, err)
			}
			sec.ID = typ + "-1"
			clean, err := Clean([]store.SFSection{sec})
			if err != nil {
				t.Fatalf("%s/%s: %v", tone, typ, err)
			}
			for _, l := range allLangs {
				txt := strings.TrimSpace(Text(clean[0], l, ""))
				if txt == "" {
					t.Errorf("%s/%s: no text in %s", tone, typ, l)
				}
				if strings.Contains(txt, "{name}") || strings.Contains(txt, "{email}") {
					t.Errorf("%s/%s: placeholder left in %s", tone, typ, l)
				}
			}
		}
	}
	w := newTestWriter(t, "Harbour TV", "cinema", store.SFAudience{}, []string{"de"})
	sec, err := w.Section("faq")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sec.Data), `"en":`) {
		t.Errorf("a language the storefront does not have: %s", sec.Data)
	}
	if _, err := w.Section("nope"); err == nil {
		t.Error("an unknown type is written")
	}
}

// A new page of each kind comes with the sections of its layout, written.
func TestPageSample(t *testing.T) {
	w := newTestWriter(t, "Harbour TV", "clean", store.SFAudience{}, []string{"en", "tr"})
	for _, kind := range PageKinds {
		p, err := w.Page(kind)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		var types []string
		for _, sec := range p.Sections {
			types = append(types, sec.Type)
			if !HasText(sec, []string{"en"}) || !HasText(sec, []string{"tr"}) {
				t.Errorf("%s: %s has no text", kind, sec.ID)
			}
		}
		if !slices.Equal(types, PageLayouts[kind]) {
			t.Errorf("%s: sections %v, want %v", kind, types, PageLayouts[kind])
		}
		if _, err := Clean(p.Sections); err != nil {
			t.Errorf("%s: %v", kind, err)
		}
		if kind != "custom" && (p.Title["en"] == "" || p.Description["tr"] == "") {
			t.Errorf("%s: no title or description", kind)
		}
	}
	if _, err := w.Page("nope"); err == nil {
		t.Error("an unknown kind is written")
	}
}

// toneTexts are the English texts of the variants of a list written for a tone.
func toneTexts(list cvList, tone string) map[string]bool {
	out := map[string]bool{}
	for _, v := range list {
		if slices.Contains(v.Tone, tone) {
			out[strings.ReplaceAll(v.Text["en"], "{name}", "Harbour TV")] = true
		}
	}
	return out
}

// A storefront of a tone gets the variants written for it in the main
// sections; the friendly one (the default) never gets another tone's.
func TestToneHonoured(t *testing.T) {
	b, err := loadBank()
	if err != nil {
		t.Fatal(err)
	}
	type field struct {
		typ  string
		list cvList
		get  func(v any) L
	}
	fields := []field{
		{"hero", b.Hero.Headline, func(v any) L { return v.(*Hero).Headline }},
		{"hero", b.Hero.Subline, func(v any) L { return v.(*Hero).Subline }},
		{"hero", b.Hero.CTA, func(v any) L { return v.(*Hero).CTALabel }},
		{"pricing", b.Pricing.Title, func(v any) L { return v.(*Pricing).Title }},
		{"pricing", b.Pricing.Intro, func(v any) L { return v.(*Pricing).Intro }},
		{"faq", b.FAQ.Title, func(v any) L { return v.(*FAQ).Title }},
		{"cta", b.CTA.Headline, func(v any) L { return v.(*CTA).Headline }},
		{"cta", b.CTA.Text, func(v any) L { return v.(*CTA).Text }},
		{"cta", b.CTA.Button, func(v any) L { return v.(*CTA).Button }},
	}
	for _, tone := range []string{"formal", "short"} {
		for i, f := range fields {
			want := toneTexts(f.list, tone)
			if len(want) < 3 {
				t.Fatalf("field %d of %s: %d variants in tone %s", i, f.typ, len(want), tone)
			}
			for _, l := range allLangs {
				for _, v := range f.list {
					if slices.Contains(v.Tone, tone) && v.Text[l] == "" {
						t.Errorf("%s variant %q has no %s", tone, v.Text["en"], l)
					}
				}
			}
			for round := 0; round < 10; round++ {
				w := newTestWriter(t, "Harbour TV", "sports", store.SFAudience{Tone: tone, Focus: "family"}, allLangs)
				sec, _ := w.Section(f.typ)
				v, _ := Decode(sec)
				if got := f.get(v)["en"]; !want[got] {
					t.Errorf("tone %s, field %d of %s: %q is not one of the tone's", tone, i, f.typ, got)
				}
			}
			w := newTestWriter(t, "Harbour TV", "sports", store.SFAudience{}, allLangs)
			for round := 0; round < 10; round++ {
				sec, _ := w.Section(f.typ)
				v, _ := Decode(sec)
				if got := f.get(v)["en"]; want[got] {
					t.Errorf("friendly storefront got the %s variant %q", tone, got)
				}
			}
		}
		// the questions: the tone's first, the bank's own voice when they run out
		qs := map[string]bool{}
		for _, it := range b.FAQ.Items {
			if slices.Contains(it.Tone, tone) {
				qs[strings.ReplaceAll(it.Q.Text["en"], "{name}", "Harbour TV")] = true
			}
		}
		w := newTestWriter(t, "Harbour TV", "clean", store.SFAudience{Tone: tone}, []string{"en"})
		sec, _ := w.Section("faq")
		v, _ := Decode(sec)
		items := v.(*FAQ).Items
		if len(items) == 0 {
			t.Fatal("no questions")
		}
		for j, it := range items {
			if j < len(qs) && !qs[it.Q["en"]] {
				t.Errorf("%s: question %q is not one of the tone's", tone, it.Q["en"])
			}
		}
		sec2, _ := w.Section("faq") // a second FAQ on the site: no question twice while the bank has others
		v2, _ := Decode(sec2)
		for _, it := range v2.(*FAQ).Items {
			for _, o := range items {
				if it.Q["en"] == o.Q["en"] {
					t.Errorf("%s: question twice on the site: %q", tone, it.Q["en"])
				}
			}
		}
	}
}

// Shuffle gives a section other words and keeps the rest: the image, the
// link, the number of points.
func TestShuffleKeepsTheRest(t *testing.T) {
	w := newTestWriter(t, "Harbour TV", "cinema", store.SFAudience{}, []string{"en", "fr"})
	hero, _ := w.Section("hero")
	var h Hero
	_ = json.Unmarshal(hero.Data, &h)
	h.Image, h.CTATarget, h.CTAURL, h.Style = "/sf/media/harbour/0123456789abcdef.webp", "url", "https://example.com/go", "image"
	hero.Data, _ = json.Marshal(&h)
	hero.ID, hero.Sample = "hero-1", true
	for round := 0; round < 20; round++ {
		before := TextIn(hero, []string{"en"})
		if !w.Shuffle(&hero) {
			t.Fatal("shuffle failed")
		}
		var after Hero
		_ = json.Unmarshal(hero.Data, &after)
		if after.Image != h.Image || after.CTATarget != "url" || after.CTAURL != h.CTAURL || after.Style != "image" || len(after.Badges) != len(h.Badges) {
			t.Fatalf("round %d: more than the words changed: %+v", round, after)
		}
		if TextIn(hero, []string{"en"}) == before {
			t.Errorf("round %d: the same words again", round)
		}
		if after.Headline["fr"] == "" || hero.Sample {
			t.Errorf("round %d: no French headline, or still marked as sample", round)
		}
	}
	faq := store.SFSection{Type: "faq", ID: "faq-1", Data: json.RawMessage(`{"title":{"en":"Mine"},"items":[{"q":{"en":"a"},"a":{"en":"b"}},{"q":{"en":"c"},"a":{"en":"d"}}]}`)}
	w.Shuffle(&faq)
	v, _ := Decode(faq)
	if n := len(v.(*FAQ).Items); n != 2 {
		t.Errorf("shuffled FAQ has %d questions, want 2", n)
	}
}

// A storefront whose pages are a copy of another's fails the check; the
// rewrite of its findings makes its words its own, and the score rises.
func TestRewriteReducesOverlap(t *testing.T) {
	langs := []string{"en", "de"}
	wa := newTestWriter(t, "North Stream", "clean", store.SFAudience{}, langs)
	ap := SamplePages("clean", langs, store.SFAudience{})
	for i := range ap {
		wa.Fill(&ap[i])
	}
	a := &store.Storefront{ID: 1, Name: "North Stream", ThemeID: "clean", Tokens: map[string]string{"primary": "#2563eb"}, DefaultLang: "en", Langs: langs, Landing: "ssr"}
	// the copy: the same pages, word for word, under another name and colour
	raw, _ := json.Marshal(ap)
	var bp []store.StorefrontPage
	_ = json.Unmarshal(raw, &bp)
	b := &store.Storefront{ID: 2, Name: "Harbour TV", ThemeID: "clean", Tokens: map[string]string{"primary": "#dc2626"}, DefaultLang: "en", Langs: langs, Landing: "ssr"}

	before := Distinct(Site{F: b, Pages: bp}, []Site{{F: a, Pages: ap}})
	overlap := func(d store.SFDistinct) []store.SFReason {
		var out []store.SFReason
		for _, r := range d.Reasons {
			if Rewritable(r.Code) {
				out = append(out, r)
			}
		}
		return out
	}
	found := overlap(before)
	if len(found) == 0 || before.Passed {
		t.Fatalf("the copy is not found: %+v", before)
	}
	wb := newTestWriter(t, "Harbour TV", "clean", store.SFAudience{}, langs)
	wb.AvoidPages(bp, b.Name)
	wb.AvoidPages(ap, a.Name)
	for _, r := range found {
		for i := range bp {
			p := &bp[i]
			switch {
			case r.Code == "same_title":
				if p.Path == r.Page {
					wb.Heads(p)
				}
			case r.Page == "" && r.Sect == "" && strings.HasPrefix(r.Detail, "site "):
				wb.Rewrite(p, "", true)
			case p.Path == r.Page:
				wb.Rewrite(p, r.Sect, r.Sect == "")
			}
		}
	}
	after := Distinct(Site{F: b, Pages: bp}, []Site{{F: a, Pages: ap}})
	if after.Score <= before.Score {
		t.Errorf("score %d after the rewrite, %d before", after.Score, before.Score)
	}
	if n := len(overlap(after)); n >= len(found) {
		t.Errorf("%d text findings after the rewrite, %d before: %+v", n, len(found), after.Reasons)
	}
	t.Logf("score %d -> %d, text findings %d -> %d", before.Score, after.Score, len(found), len(overlap(after)))
}
