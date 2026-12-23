package storefront

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The copy bank loads, and a storefront filled from it has its name in the
// texts, no sample marks, no placeholders left, only its own languages, and
// no FAQ question twice on the site.
func TestWriterFillsPages(t *testing.T) {
	if _, err := loadBank(); err != nil {
		t.Fatalf("copy bank: %v", err)
	}
	for _, theme := range []string{"cinema", "clean", "bold", "minimal", "sports", "clarity"} {
		w, err := NewWriter("Harbour TV", "help@example.com", theme, store.SFAudience{Focus: "sports"}, []string{"en", "tr"})
		if err != nil {
			t.Fatal(err)
		}
		pages := SamplePages(theme, []string{"en", "tr"}, store.SFAudience{Focus: "sports"})
		pages = append(pages, w.LegalPages(len(pages)+1)...)
		questions := map[string]bool{}
		named := false
		for i := range pages {
			w.Fill(&pages[i])
			clean, err := Clean(pages[i].Sections)
			if err != nil {
				t.Fatalf("%s/%s: %v", theme, pages[i].Path, err)
			}
			for _, sec := range clean {
				if sec.Sample || sec.Copied {
					t.Errorf("%s/%s: %s still marked", theme, pages[i].Path, sec.ID)
				}
				for _, lang := range []string{"en", "tr"} {
					txt := Text(sec, lang, "en")
					if strings.Contains(txt, "{name}") || strings.Contains(txt, "{email}") {
						t.Errorf("%s: placeholder left in %s", theme, sec.ID)
					}
					named = named || strings.Contains(txt, "Harbour TV")
				}
				if strings.Contains(string(sec.Data), `"de":`) {
					t.Errorf("%s: a language the storefront does not have in %s", theme, sec.ID)
				}
				if sec.Type == "faq" {
					v, _ := Decode(sec)
					for _, it := range v.(*FAQ).Items {
						if questions[it.Q["en"]] {
							t.Errorf("%s: question twice on the site: %s", theme, it.Q["en"])
						}
						questions[it.Q["en"]] = true
					}
				}
			}
			if pages[i].Title["en"] == "" {
				t.Errorf("%s/%s: no title", theme, pages[i].Path)
			}
		}
		if !named {
			t.Errorf("%s: the name appears nowhere", theme)
		}
		if seo := w.SEO(); seo.Title["en"] == "" || seo.Description["tr"] == "" {
			t.Errorf("%s: no site title or description", theme)
		}
	}
}

// Two storefronts of the same theme and audience get different words: the
// distinctness check passes them.
func TestWritersDiffer(t *testing.T) {
	mk := func(name string, others ...map[string]string) (*store.Storefront, []store.StorefrontPage) {
		w, err := NewWriter(name, "", "clean", store.SFAudience{}, []string{"en"})
		if err != nil {
			t.Fatal(err)
		}
		pages := SamplePages("clean", []string{"en"}, store.SFAudience{})
		for i := range pages {
			w.Fill(&pages[i])
			w.ShuffleHome(&pages[i])
		}
		pages = append(pages, w.LegalPages(len(pages)+1)...)
		return &store.Storefront{Name: name, ThemeID: "clean", Tokens: w.Look(nil, others), Legal: store.SFLegal{TermsURL: "/terms", PrivacyURL: "/privacy"}, DefaultLang: "en", Langs: []string{"en"}, Landing: "ssr", Status: "draft"}, pages
	}
	failed := 0
	for i := 0; i < 60; i++ {
		b, bp := mk("Harbour TV")
		a, ap := mk("North Stream", b.Tokens)
		d := Distinct(Site{F: a, Pages: ap}, []Site{{F: b, Pages: bp}})
		for _, r := range d.Reasons {
			if r.Block {
				failed++
				t.Logf("round %d: %s %s %s", i, r.Code, r.Page, r.Detail)
			}
		}
	}
	if failed > 0 {
		t.Errorf("%d of 60 pairs too similar", failed)
	}
}

func TestBrandMarks(t *testing.T) {
	for name, want := range map[string]string{"Harbour TV": "HT", "streamly": "St", "4K Box": "4B", "": "S"} {
		if got := Initials(name); got != want {
			t.Errorf("Initials(%q) = %q, want %q", name, got, want)
		}
	}
	svg := string(LogoSVG(`A<b>&"c`, "#123456", "#ffffff", "#000000"))
	if strings.Contains(svg, "<b>") || !strings.Contains(svg, "&lt;b&gt;") {
		t.Errorf("the name is not escaped: %s", svg)
	}
	if fav := string(FaviconSVG("Harbour TV", "#123456", "#ffffff")); !strings.Contains(fav, ">HT<") {
		t.Errorf("favicon: %s", fav)
	}
}

// A copy bank that does not parse, or that lost a list of variants, is an
// error – not a storefront with empty sections.
func TestCopyBankParse(t *testing.T) {
	if err := CheckCopyBank(); err != nil {
		t.Fatalf("the embedded copy bank: %v", err)
	}
	if _, err := parseBank([]byte(`{"hero":`)); err == nil {
		t.Error("a cut-off bank parses")
	}
	if _, err := parseBank([]byte(`{}`)); err == nil || !strings.Contains(err.Error(), "has no variants") {
		t.Errorf("an empty bank: %v", err)
	}
	b, _ := loadBank()
	raw, _ := json.Marshal(map[string]any{"hero": map[string]any{"headline": []any{}}})
	if _, err := parseBank(raw); err == nil {
		t.Error("a bank without headlines parses")
	}
	if len(b.Trouble.Items) == 0 {
		t.Error("no troubleshooting items")
	}
}

// Every variant of the section types added later (compare, troubleshoot,
// stats), of the channels page and of the demo reviews is there in all five
// languages (the demo posts: postbank_test.go).
func TestCopyBankNewTypes(t *testing.T) {
	b, err := loadBank()
	if err != nil {
		t.Fatal(err)
	}
	check := func(name string, v *cv) {
		for _, l := range sampleLangs {
			if strings.TrimSpace(v.Text[l]) == "" {
				t.Errorf("%s: no %s", name, l)
			}
		}
	}
	lists := map[string]cvList{"stats.title": b.Stats.Title, "compare.title": b.Compare.Title, "compare.intro": b.Compare.Intro,
		"troubleshoot.title": b.Trouble.Title, "troubleshoot.intro": b.Trouble.Intro, "troubleshoot.checklist": b.Trouble.Checklist,
		"pages.channels.title": b.Pages["channels"].Title, "pages.channels.description": b.Pages["channels"].Description}
	for name, list := range lists {
		if len(list) < 10 {
			t.Errorf("%s: %d variants", name, len(list))
		}
		for i := range list {
			check(name, &list[i])
		}
	}
	if len(b.Trouble.Items) < 12 {
		t.Errorf("troubleshoot.items: %d", len(b.Trouble.Items))
	}
	for i := range b.Trouble.Items {
		check("troubleshoot.problem", &b.Trouble.Items[i].Problem)
		check("troubleshoot.first", &b.Trouble.Items[i].First)
	}
	if len(b.SampleReviews) < 6 {
		t.Errorf("sample reviews: %d", len(b.SampleReviews))
	}
	for i := range b.SampleReviews {
		r := &b.SampleReviews[i]
		check("review", &r.Text)
		if r.Name == "" || r.Stars < 1 || r.Stars > 5 {
			t.Errorf("review %d: %q %d", i, r.Name, r.Stars)
		}
	}
}

// A section without points, steps or questions gets them; one with the
// owner's words keeps them when only the gaps are filled.
func TestWriterLists(t *testing.T) {
	langs := []string{"en", "de", "tr", "es", "fr"}
	w, err := NewWriter("Harbour TV", "", "sports", store.SFAudience{}, langs)
	if err != nil {
		t.Fatal(err)
	}
	empty := []store.SFSection{{Type: "features", ID: "features-1"}, {Type: "how", ID: "how-1"}, {Type: "faq", ID: "faq-1"},
		{Type: "troubleshoot", ID: "troubleshoot-1"}, {Type: "devices", ID: "devices-1"}, {Type: "stats", ID: "stats-1"}, {Type: "compare", ID: "compare-1"}}
	p := store.StorefrontPage{Path: "help", Kind: "custom", Sections: empty}
	w.Fill(&p)
	clean, err := Clean(p.Sections)
	if err != nil {
		t.Fatal(err)
	}
	for _, sec := range clean {
		v, _ := Decode(sec)
		n := map[string]int{}
		switch d := v.(type) {
		case *Features:
			n["points"] = len(d.Items)
		case *How:
			n["steps"] = len(d.Steps)
		case *FAQ:
			n["questions"] = len(d.Items)
		case *Troubleshoot:
			n["problems"], n["checklist"] = len(d.Items), len(d.Checklist)
		case *Devices:
			n["devices"] = len(d.Items)
		case *Stats:
			n["figures"] = len(d.Show)
		}
		for what, c := range n {
			if c < 3 {
				t.Errorf("%s: %d %s", sec.ID, c, what)
			}
		}
		for _, l := range langs {
			if strings.TrimSpace(Text(sec, l, "")) == "" {
				t.Errorf("%s: no text in %s", sec.ID, l)
			}
		}
	}

	own, _ := json.Marshal(&CTA{Headline: L{"en": "Our own words"}, Text: L{"en": "Written by us."}, Button: L{"en": "Go"}, Target: "pricing"})
	p = store.StorefrontPage{Path: "", Kind: "home", Title: L{"en": "Kept"}, Sections: []store.SFSection{
		{Type: "cta", ID: "cta-1", Data: own},
		{Type: "faq", ID: "faq-1", Sample: true},
	}}
	if !w.FillGaps(&p, false) {
		t.Fatal("nothing filled")
	}
	if p.Title["en"] != "Kept" || len(p.Description) == 0 {
		t.Errorf("page heads: %v %v", p.Title, p.Description)
	}
	if string(p.Sections[0].Data) != string(own) {
		t.Errorf("the owner's section was rewritten: %s", p.Sections[0].Data)
	}
	if p.Sections[1].Sample || Text(p.Sections[1], "tr", "") == "" {
		t.Errorf("the sample section was not written: %+v", p.Sections[1])
	}
	if w.FillGaps(&p, false) {
		t.Error("a filled page is filled again")
	}
}

// Demo posts come in every language of the storefront, demo reviews in its
// main language.
func TestWriterDemoContent(t *testing.T) {
	w, err := NewWriter("Harbour TV", "", "clean", store.SFAudience{}, []string{"en", "tr"})
	if err != nil {
		t.Fatal(err)
	}
	posts := w.SamplePosts(3)
	byLang := map[string]int{}
	for _, p := range posts {
		byLang[p.Lang]++
		if p.Title == "" || p.Body == "" || strings.Contains(p.Body, "{name}") {
			t.Errorf("post %+v", p)
		}
	}
	if byLang["en"] != 3 || byLang["tr"] != 3 || len(byLang) != 2 {
		t.Errorf("posts per language: %v", byLang)
	}
	reviews := w.SampleReviews(5, "tr")
	if len(reviews) != 5 {
		t.Fatalf("%d reviews", len(reviews))
	}
	names := map[string]bool{}
	for _, r := range reviews {
		if r.Lang != "tr" || r.Text == "" || names[r.Name] {
			t.Errorf("review %+v", r)
		}
		names[r.Name] = true
	}
}
