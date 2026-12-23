package storefront

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// text makes n words that no other seed shares.
func text(seed string, n int) string {
	w := make([]string, n)
	for i := range w {
		w[i] = fmt.Sprintf("%s%d", seed, i)
	}
	return strings.Join(w, " ")
}

func sec(t *testing.T, typ, id string, data any) store.SFSection {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return store.SFSection{Type: typ, ID: id, Data: raw}
}

func rich(t *testing.T, id, lang, body string) store.SFSection {
	return sec(t, "richtext", id, RichText{HTML: L{lang: "<p>" + body + "</p>"}})
}

func hero(t *testing.T, headline, style string) store.SFSection {
	return sec(t, "hero", "hero-1", Hero{Headline: L{"en": headline}, Style: style})
}

// site builds a storefront with a home page of the given sections.
func site(id int64, name, theme string, sections ...store.SFSection) Site {
	return Site{
		F:     &store.Storefront{ID: id, Name: name, ThemeID: theme, Landing: "ssr", DefaultLang: "en", Langs: []string{"en"}, Tokens: map[string]string{}},
		Pages: []store.StorefrontPage{{Path: "", Kind: "home", Enabled: true, Sections: sections}},
	}
}

func codes(d store.SFDistinct, block bool) []string {
	var out []string
	for _, r := range d.Reasons {
		if r.Block == block {
			out = append(out, r.Code+":"+r.Detail)
		}
	}
	return out
}

func has(d store.SFDistinct, code string, block bool) bool {
	for _, r := range d.Reasons {
		if r.Code == code && r.Block == block {
			return true
		}
	}
	return false
}

func TestShinglesAndJaccard(t *testing.T) {
	if got := Words("Hello, World! Ünïcode-Wörter 4K"); strings.Join(got, "|") != "hello|world|ünïcode|wörter|4k" {
		t.Errorf("words: %v", got)
	}
	if n := len(Shingles(Words("one two three four"))); n != 0 {
		t.Errorf("four words make no shingle, got %d", n)
	}
	if n := len(Shingles(Words("one two three four five six"))); n != 2 {
		t.Errorf("six words make two shingles, got %d", n)
	}
	a, b := Shingles(Words(text("a", 30))), Shingles(Words(text("b", 30)))
	cases := []struct {
		name string
		x, y map[string]struct{}
		want float64
	}{
		{"same", a, a, 1},
		{"nothing shared", a, b, 0},
		{"one empty", a, map[string]struct{}{}, 0},
		{"half", map[string]struct{}{"1": {}, "2": {}}, map[string]struct{}{"2": {}, "3": {}}, 1.0 / 3},
	}
	for _, c := range cases {
		if got := Jaccard(c.x, c.y); got < c.want-1e-9 || got > c.want+1e-9 {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
		if Jaccard(c.x, c.y) != Jaccard(c.y, c.x) {
			t.Errorf("%s: not symmetric", c.name)
		}
	}
}

func TestDistinctAlone(t *testing.T) {
	s := site(1, "North", "cinema", hero(t, "Welcome", ""), rich(t, "r1", "en", text("own", 300)))
	d := Distinct(s, nil)
	if !d.Passed || d.Score != 100 || len(d.Reasons) != 0 {
		t.Fatalf("a storefront on its own with enough words passes: %+v", d)
	}
}

func TestDistinctRules(t *testing.T) {
	long := func(seed string) store.SFSection { return rich(t, "r1", "en", text(seed, 300)) }
	base := func() Site { return site(1, "North", "cinema", hero(t, "Welcome north", ""), long("north")) }
	other := func() Site {
		// another theme, other words, other build
		return site(2, "South", "clean", long("south"), hero(t, "Hello south", ""))
	}

	cases := []struct {
		name   string
		self   func() Site
		others func() []Site
		block  []string // codes that must block
		warn   []string // codes that must warn
		clean  []string // codes that must not appear at all
		passed bool
	}{
		{
			name: "different in everything", self: base, others: func() []Site { return []Site{other()} },
			clean: []string{"text_overlap", "same_title", "sample_text", "same_look", "same_identity", "thin", "same_structure"}, passed: true,
		},
		{
			name: "thin home page",
			self: func() Site {
				return site(1, "North", "cinema", hero(t, "Welcome", ""), rich(t, "r1", "en", text("n", 100)))
			},
			others: func() []Site { return nil }, block: []string{"thin"},
		},
		{
			name: "sample sections do not count as own words",
			self: func() Site {
				s := base()
				s.Pages[0].Sections[1].Sample = true
				return s
			},
			others: func() []Site { return nil }, block: []string{"thin", "sample_text"},
		},
		{
			name: "copied section",
			self: func() Site {
				s := site(1, "North", "cinema", hero(t, "Welcome", ""), long("north"), rich(t, "r2", "en", "a few copied words"))
				s.Pages[0].Sections[2].Copied = true
				return s
			},
			others: func() []Site { return nil }, block: []string{"sample_text"}, clean: []string{"thin"},
		},
		{
			name: "a flagged section without words is no finding",
			self: func() Site {
				s := site(1, "North", "cinema", hero(t, "Welcome", ""), long("north"), sec(t, "stats", "stats-1", Stats{Show: []string{"channels"}}))
				s.Pages[0].Sections[2].Sample = true
				return s
			},
			others: func() []Site { return nil }, clean: []string{"sample_text"}, passed: true,
		},
		{
			name: "a hidden sample section is no finding",
			self: func() Site {
				s := site(1, "North", "cinema", hero(t, "Welcome", ""), long("north"), rich(t, "r2", "en", "sample words here"))
				s.Pages[0].Sections[2].Sample, s.Pages[0].Sections[2].Hidden = true, true
				return s
			},
			others: func() []Site { return nil }, clean: []string{"sample_text"}, passed: true,
		},
		{
			name: "same name, other case",
			self: base,
			others: func() []Site {
				o := other()
				o.F.Name = "  NORTH "
				return []Site{o}
			},
			block: []string{"same_identity"},
		},
		{
			name: "same logo file in another storefront's folder",
			self: func() Site {
				s := base()
				s.F.Logo = "/sf/media/north/0123456789abcdef0123456789abcdef.png"
				return s
			},
			others: func() []Site {
				o := other()
				o.F.LogoDark = "/sf/media/south/0123456789abcdef0123456789abcdef.png"
				return []Site{o}
			},
			block: []string{"same_identity"},
		},
		{
			name: "same favicon only warns",
			self: func() Site {
				s := base()
				s.F.Favicon = "/sf/media/north/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.png"
				return s
			},
			others: func() []Site {
				o := other()
				o.F.Favicon = "/sf/media/south/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.png"
				return []Site{o}
			},
			warn: []string{"same_identity"}, passed: true,
		},
		{
			name: "same look: theme, colour and hero",
			self: base,
			others: func() []Site {
				return []Site{site(2, "South", "cinema", long("south"), hero(t, "Hello south", ""))}
			},
			block: []string{"same_look"}, clean: []string{"same_structure"},
		},
		{
			name: "same theme, a nearly equal colour",
			self: func() Site {
				s := base()
				s.F.Tokens["primary"] = "#e5484d"
				return s
			},
			others: func() []Site {
				o := site(2, "South", "cinema", long("south"), hero(t, "Hello south", ""))
				o.F.Tokens["primary"] = "#e24a50"
				return []Site{o}
			},
			block: []string{"same_look"},
		},
		{
			name: "same theme, another colour",
			self: base,
			others: func() []Site {
				o := site(2, "South", "cinema", long("south"), hero(t, "Hello south", ""))
				o.F.Tokens["primary"] = "#2563eb"
				return []Site{o}
			},
			clean: []string{"same_look"}, passed: true,
		},
		{
			name: "same theme and colour, another hero",
			self: base,
			others: func() []Site {
				return []Site{site(2, "South", "cinema", long("south"), hero(t, "Hello south", "plain"))}
			},
			clean: []string{"same_look"}, passed: true,
		},
		{
			name: "same theme, hero set by the token",
			self: base,
			others: func() []Site {
				o := site(2, "South", "cinema", long("south"), hero(t, "Hello south", ""))
				o.F.Tokens["hero_style"] = "gradient"
				return []Site{o}
			},
			clean: []string{"same_look"}, passed: true,
		},
		{
			name: "same structure in the same theme",
			self: base,
			others: func() []Site {
				o := site(2, "South", "cinema", hero(t, "Hello south", "plain"), long("south"))
				return []Site{o}
			},
			block: []string{"same_structure"}, clean: []string{"same_look"},
		},
		{
			name: "same structure in another theme",
			self: base,
			others: func() []Site {
				return []Site{site(2, "South", "clean", hero(t, "Hello south", ""), long("south"))}
			},
			clean: []string{"same_structure", "same_look"}, passed: true,
		},
		{
			name: "hidden sections are not part of the structure",
			self: base,
			others: func() []Site {
				o := site(2, "South", "cinema", hero(t, "Hello south", "plain"), sec(t, "stats", "s", Stats{}), long("south"))
				o.Pages[0].Sections[1].Hidden = true
				return []Site{o}
			},
			block: []string{"same_structure"},
		},
		{
			name: "the same home text",
			self: base,
			others: func() []Site {
				return []Site{site(2, "South", "clean", long("north"), hero(t, "Hello south", ""))}
			},
			block: []string{"text_overlap"},
		},
		{
			name: "pages of another kind are not paired, the site still is",
			self: base,
			others: func() []Site {
				o := other()
				o.Pages = append(o.Pages, store.StorefrontPage{Path: "about", Kind: "custom", Enabled: true, Sections: []store.SFSection{long("north")}})
				return []Site{o}
			},
			block: []string{"text_overlap"},
		},
		{
			name: "a disabled page of the other is not read",
			self: base,
			others: func() []Site {
				o := other()
				o.Pages = append(o.Pages, store.StorefrontPage{Path: "about", Kind: "custom", Enabled: false, Sections: []store.SFSection{long("north")}})
				return []Site{o}
			},
			clean: []string{"text_overlap"}, passed: true,
		},
		{
			name: "no language in common",
			self: base,
			others: func() []Site {
				o := site(2, "South", "clean", long("north"), hero(t, "Hello south", ""))
				o.F.Langs, o.F.DefaultLang = []string{"de"}, "de"
				return []Site{o}
			},
			clean: []string{"text_overlap"}, passed: true,
		},
		{
			name: "the same page title",
			self: func() Site {
				s := base()
				s.Pages[0].Title = map[string]string{"en": "The best TV for your home"}
				return s
			},
			others: func() []Site {
				o := other()
				o.Pages[0].Title = map[string]string{"en": "the best tv for your home!"}
				return []Site{o}
			},
			block: []string{"same_title"},
		},
		{
			name: "a one-word title on both is no copy",
			self: func() Site {
				s := base()
				s.Pages[0].Title = map[string]string{"en": "FAQ"}
				return s
			},
			others: func() []Site {
				o := other()
				o.Pages[0].Title = map[string]string{"en": "FAQ"}
				return []Site{o}
			},
			clean: []string{"same_title"}, passed: true,
		},
		{
			name: "the same description, on the site and on a page",
			self: func() Site {
				s := base()
				s.F.SEO.Description = map[string]string{"en": "Television for the whole family at home"}
				return s
			},
			others: func() []Site {
				o := other()
				o.Pages[0].Description = map[string]string{"en": "Television for the whole family at home"}
				return []Site{o}
			},
			block: []string{"same_title"},
		},
		{
			name: "the shop of before has no look to compare",
			self: base,
			others: func() []Site {
				o := site(2, "South", "cinema", hero(t, "Welcome north", ""), long("north"))
				o.F.Landing = "spa"
				return []Site{o}
			},
			clean: []string{"same_look", "same_structure", "text_overlap"}, passed: true,
		},
		{
			name: "the storefront itself in the list is skipped",
			self: base, others: func() []Site { return []Site{base()} },
			clean: []string{"same_identity", "same_look", "text_overlap"}, passed: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Distinct(c.self(), c.others())
			for _, code := range c.block {
				if !has(d, code, true) {
					t.Errorf("want blocking %s; blocking %v, warnings %v", code, codes(d, true), codes(d, false))
				}
			}
			for _, code := range c.warn {
				if !has(d, code, false) {
					t.Errorf("want warning %s; blocking %v, warnings %v", code, codes(d, true), codes(d, false))
				}
			}
			for _, code := range c.clean {
				if has(d, code, true) || has(d, code, false) {
					t.Errorf("unexpected %s; blocking %v, warnings %v", code, codes(d, true), codes(d, false))
				}
			}
			if len(c.block) > 0 && d.Passed {
				t.Error("passed with blocking findings")
			}
			if c.passed && !d.Passed {
				t.Errorf("should pass; blocking %v", codes(d, true))
			}
			if d.Score < 0 || d.Score > 100 {
				t.Errorf("score %d out of range", d.Score)
			}
			if d.Reasons == nil {
				t.Error("reasons must not be nil")
			}
		})
	}
}

// The overlap thresholds: 50 % per page pair, 35 % of the whole site, a
// warning from 25 %.
func TestDistinctOverlapThresholds(t *testing.T) {
	// A page of shared words followed by own words. With s shared and u own
	// words on each side the Jaccard value is about s / (s + 2u).
	mk := func(id int64, name, theme, seed string, shared, own int, kind string) Site {
		s := site(id, name, theme, rich(t, "r1", "en", text("shared", shared)+" . "+text(seed, own)))
		s.Pages[0].Kind = kind
		return s
	}
	cases := []struct {
		name        string
		shared, own int
		kindOther   string
		pageBlock   bool
		siteBlock   bool
		siteWarn    bool
	}{
		{"nearly the same", 400, 20, "home", true, true, false},
		{"just over half", 400, 190, "home", true, true, false},
		{"between site and page limit", 400, 300, "home", false, true, false},
		{"warning only", 300, 400, "home", false, false, true},
		{"under every limit", 100, 400, "home", false, false, false},
		{"other kind: no pair, site blocks", 400, 20, "custom", false, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := mk(1, "North", "cinema", "north", c.shared, c.own, "home")
			b := mk(2, "South", "clean", "south", c.shared, c.own, c.kindOther)
			if c.kindOther != "home" {
				b.Pages[0].Path = "about"
			}
			d := Distinct(a, []Site{b})
			var page, siteB, siteW bool
			for _, r := range d.Reasons {
				if r.Code != "text_overlap" {
					continue
				}
				switch {
				case strings.HasPrefix(r.Detail, "site") && r.Block:
					siteB = true
				case strings.HasPrefix(r.Detail, "site"):
					siteW = true
				case r.Block:
					page = true
				}
			}
			if page != c.pageBlock || siteB != c.siteBlock || siteW != c.siteWarn {
				t.Errorf("page %v site block %v site warn %v; findings %v / %v", page, siteB, siteW, codes(d, true), codes(d, false))
			}
			if (c.pageBlock || c.siteBlock) && d.Passed {
				t.Error("passed although the texts overlap")
			}
			if d.Score > 100-int(float64(c.shared)/float64(c.shared+2*c.own)*100)+2 {
				t.Errorf("score %d does not reflect the overlap", d.Score)
			}
		})
	}
}

func TestDistinctPerLanguage(t *testing.T) {
	// The English texts differ, the German ones are the same.
	mk := func(id int64, name, theme, seed string) Site {
		s := site(id, name, theme, sec(t, "richtext", "r1", RichText{HTML: L{"en": text(seed, 300), "de": text("gleich", 300)}}))
		s.F.Langs = []string{"en", "de"}
		return s
	}
	d := Distinct(mk(1, "North", "cinema", "north"), []Site{mk(2, "South", "clean", "south")})
	found := false
	for _, r := range d.Reasons {
		if r.Code == "text_overlap" && r.Block && strings.Contains(r.Detail, "(de)") {
			found = true
		}
	}
	if !found || d.Passed {
		t.Fatalf("the German copy must block: %v", codes(d, true))
	}
}

func TestHomeWordsAndTextIn(t *testing.T) {
	s := site(1, "North", "cinema", hero(t, "one two three", ""), rich(t, "r1", "en", "four five"))
	if n := HomeWords(s); n != 5 {
		t.Errorf("home words: %d", n)
	}
	s.Pages[0].Sections[1].Hidden = true
	if n := HomeWords(s); n != 3 {
		t.Errorf("hidden sections do not count: %d", n)
	}
	a := sec(t, "hero", "h", Hero{Headline: L{"en": "Hello", "de": "Hallo"}, Image: "/sf/media/x/0123456789abcdef.png"})
	b := sec(t, "hero", "h", Hero{Headline: L{"en": "Hello", "de": "Hallo"}, Style: "plain"})
	c := sec(t, "hero", "h", Hero{Headline: L{"en": "Hello", "de": "Hallo!"}})
	langs := []string{"en", "de"}
	if TextIn(a, langs) != TextIn(b, langs) {
		t.Error("a new picture or style is not a new text")
	}
	if TextIn(a, langs) == TextIn(c, langs) {
		t.Error("a changed German text must show")
	}
	if TextIn(a, []string{"en"}) != TextIn(c, []string{"en"}) {
		t.Error("only the asked languages are read")
	}
	if HasText(sec(t, "stats", "s", Stats{Show: []string{"channels"}}), langs) {
		t.Error("a figures strip has no words")
	}
	if !HasText(a, langs) {
		t.Error("a hero has words")
	}
}
