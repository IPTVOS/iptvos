package storefront

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func homeOrder(p store.StorefrontPage) string {
	var types []string
	for _, s := range p.Sections {
		types = append(types, s.Type)
	}
	return strings.Join(types, ",")
}

func TestSamplePages(t *testing.T) {
	want := []struct{ path, kind string }{{"", "home"}, {"pricing", "pricing"}, {"faq", "faq"}, {"devices", "devices"}, {"contact", "contact"}, {"channels", "channels"}}
	for _, th := range Themes() {
		pages := SamplePages(th.ID, sampleLangs, store.SFAudience{})
		if len(pages) != len(want) {
			t.Fatalf("%s: %d pages, want %d", th.ID, len(pages), len(want))
		}
		for i, p := range pages {
			if p.Path != want[i].path || p.Kind != want[i].kind || !p.Enabled || p.SortOrder != i {
				t.Errorf("%s page %d: path %q kind %q enabled %v order %d", th.ID, i, p.Path, p.Kind, p.Enabled, p.SortOrder)
			}
			for _, lang := range sampleLangs {
				if p.Description[lang] == "" || (p.Title[lang] == "") != (p.Kind == "home") {
					t.Errorf("%s/%s: title or description wrong in %s", th.ID, p.Path, lang)
				}
				if n := len(p.Description[lang]); n > 200 {
					t.Errorf("%s/%s: description in %s has %d bytes", th.ID, p.Path, lang, n)
				}
			}
			clean, err := Clean(p.Sections)
			if err != nil {
				t.Fatalf("%s/%s: Clean: %v", th.ID, p.Path, err)
			}
			if len(clean) != len(p.Sections) {
				t.Errorf("%s/%s: Clean kept %d of %d sections", th.ID, p.Path, len(clean), len(p.Sections))
			}
			seen := map[string]bool{}
			for j, sec := range p.Sections {
				if !sec.Sample {
					t.Errorf("%s/%s: section %s is not marked as sample", th.ID, p.Path, sec.ID)
				}
				if seen[sec.ID] || !strings.HasPrefix(sec.ID, sec.Type+"-") {
					t.Errorf("%s/%s: section id %q", th.ID, p.Path, sec.ID)
				}
				seen[sec.ID] = true
				// Clean must have nothing to trim, cut or drop.
				if !bytes.Equal(clean[j].Data, sec.Data) {
					t.Errorf("%s/%s: Clean changed section %s:\n%s\n%s", th.ID, p.Path, sec.ID, sec.Data, clean[j].Data)
				}
				if sec.Type == "stats" {
					continue
				}
				for _, lang := range sampleLangs {
					if Text(sec, lang, "") == "" {
						t.Errorf("%s/%s: section %s has no text in %s", th.ID, p.Path, sec.ID, lang)
					}
				}
			}
		}
	}
	if got, first := SamplePages("nope", nil, store.SFAudience{}), SamplePages(Themes()[0].ID, []string{"en"}, store.SFAudience{}); homeOrder(got[0]) != homeOrder(first[0]) ||
		Text(got[0].Sections[0], "en", "") != Text(first[0].Sections[0], "en", "") {
		t.Error("an unknown theme without languages is not the first theme in English")
	}
}

func TestSamplePagesLanguages(t *testing.T) {
	for _, th := range Themes() {
		for _, p := range SamplePages(th.ID, []string{"de", "xx", "tr"}, store.SFAudience{}) {
			if _, ok := p.Description["en"]; ok || len(p.Description) != 2 || p.Title == nil {
				t.Errorf("%s/%s: description languages %v", th.ID, p.Path, p.Description)
			}
			raw, err := json.Marshal(p.Sections)
			if err != nil {
				t.Fatal(err)
			}
			for _, lang := range []string{"en", "es", "fr", "xx"} {
				if bytes.Contains(raw, []byte(`"`+lang+`":`)) {
					t.Errorf("%s/%s: sections carry %s", th.ID, p.Path, lang)
				}
			}
			for _, sec := range p.Sections {
				if sec.Type != "stats" && (Text(sec, "de", "") == "" || Text(sec, "tr", "") == "") {
					t.Errorf("%s/%s: section %s has no German or Turkish text", th.ID, p.Path, sec.ID)
				}
			}
		}
	}
}

// Storefronts that start from different themes must not look like copies:
// another order on the home page and not one line of text in common.
func TestSamplePagesDiffer(t *testing.T) {
	orders, headlines := map[string]string{}, map[string]string{}
	lines := map[string]string{} // lang + line -> theme
	for _, th := range Themes() {
		pages := SamplePages(th.ID, sampleLangs, store.SFAudience{})
		order := homeOrder(pages[0])
		if other, ok := orders[order]; ok {
			t.Errorf("%s and %s have the same home order", th.ID, other)
		}
		orders[order] = th.ID
		if pages[0].Sections[0].Type != "hero" {
			t.Fatalf("%s: home does not start with the hero", th.ID)
		}
		var h Hero
		if err := json.Unmarshal(pages[0].Sections[0].Data, &h); err != nil {
			t.Fatal(err)
		}
		if other, ok := headlines[h.Headline["en"]]; ok {
			t.Errorf("%s and %s share the hero headline", th.ID, other)
		}
		headlines[h.Headline["en"]] = th.ID
		for _, p := range pages {
			for _, lang := range sampleLangs {
				if other, ok := lines[lang+"\n"+p.Description[lang]]; ok && other != th.ID {
					t.Errorf("%s and %s share a description in %s: %q", th.ID, other, lang, p.Description[lang])
				}
				lines[lang+"\n"+p.Description[lang]] = th.ID
			}
			for _, sec := range p.Sections {
				for _, lang := range sampleLangs {
					for _, line := range strings.Split(strings.TrimSpace(Text(sec, lang, "")), "\n") {
						if line == "" {
							continue
						}
						key := lang + "\n" + strings.ToLower(line)
						if other, ok := lines[key]; ok && other != th.ID {
							t.Errorf("%s and %s share a line in %s: %q", th.ID, other, lang, line)
						}
						lines[key] = th.ID
					}
				}
			}
		}
	}
}

func TestSamplePagesFocus(t *testing.T) {
	at := func(theme, focus string, want ...string) {
		t.Helper()
		plain := SamplePages(theme, []string{"en"}, store.SFAudience{})[0]
		home := SamplePages(theme, []string{"en"}, store.SFAudience{Focus: focus})[0]
		if home.Sections[0].Type != "hero" || len(home.Sections) != len(plain.Sections) {
			t.Fatalf("%s/%s: home is %s", theme, focus, homeOrder(home))
		}
		for i, typ := range want {
			if home.Sections[i+1].Type != typ {
				t.Errorf("%s/%s: home is %s, want %v after the hero", theme, focus, homeOrder(home), want)
				return
			}
		}
		// The others keep the theme's order.
		rest := func(p store.StorefrontPage) string {
			var types []string
			for _, s := range p.Sections {
				if !in(want, s.Type) {
					types = append(types, s.Type)
				}
			}
			return strings.Join(types, ",")
		}
		if rest(home) != rest(plain) {
			t.Errorf("%s/%s: home is %s, the theme's is %s", theme, focus, homeOrder(home), homeOrder(plain))
		}
	}
	for _, th := range Themes() {
		at(th.ID, "sports", "logos", "stats")
		at(th.ID, "movies", "stats")
		at(th.ID, "family", "devices")
		at(th.ID, "expats", "logos")
		at(th.ID, "")
		at(th.ID, "unknown")
	}
}

// The sample text makes no promises and names nobody: a cheap net for the
// words that must not slip in.
func TestSamplePagesWords(t *testing.T) {
	forbidden := []string{"%", "#1", "netflix", "hbo", "disney", "premier league", "bundesliga", "champions", "uefa", "fifa", "nba", "nfl", "4k",
		"guarantee", "garantie", "garanti", "garantía"}
	for _, th := range Themes() {
		for _, p := range SamplePages(th.ID, sampleLangs, store.SFAudience{}) {
			for _, lang := range sampleLangs {
				text := p.Title[lang] + "\n" + p.Description[lang] + "\n"
				for _, sec := range p.Sections {
					text += Text(sec, lang, "")
				}
				text = strings.ToLower(text)
				for _, w := range forbidden {
					if strings.Contains(text, w) {
						t.Errorf("%s/%s (%s): the sample text contains %q", th.ID, p.Path, lang, w)
					}
				}
			}
		}
	}
}
