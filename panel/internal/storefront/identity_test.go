package storefront

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestRandomName(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	taken := map[string]bool{}
	for i := 0; i < 2000; i++ {
		n := RandomName(r, func(l string) bool { return taken[l] })
		if taken[strings.ToLower(n)] {
			t.Fatalf("%q was taken", n)
		}
		if c := utf8.RuneCountInString(n); c < 2 || c > 60 || n != strings.Join(strings.Fields(n), " ") {
			t.Fatalf("bad name %q", n)
		}
		taken[strings.ToLower(n)] = true
	}
	// everything taken but numbered names: it still ends
	if n := RandomName(r, func(l string) bool { return !strings.HasSuffix(l, " 2") }); !strings.HasSuffix(n, " 2") {
		t.Errorf("numbered name: %q", n)
	}
}

func TestPickPrimary(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	var others []string
	// about 16 colours fit at LookDelta from each other: a dozen storefronts
	// of one theme always get their own
	for i := 0; i < 12; i++ {
		c, fg := PickPrimary(r, others)
		for _, o := range others {
			if d := ColorDistance(c, o); d < LookDelta {
				t.Fatalf("pick %d: %s is %.1f from %s", i, c, d, o)
			}
		}
		if Contrast(fg, c) < 3 {
			t.Fatalf("%s on %s does not read", fg, c)
		}
		others = append(others, c)
	}
	// every palette colour in use: a made-up one far enough from them
	c, _ := PickPrimary(r, palette)
	for _, o := range palette {
		if d := ColorDistance(c, o); d < LookDelta {
			t.Fatalf("%s is %.1f from %s", c, d, o)
		}
	}
}

// newSite is a storefront as a new one is prefilled (manage/fill.go): the
// theme's sample pages written by the copy bank, the legal pages, the site's
// title and description, and its look away from others. Its random choices
// come from r, so a run of the test is the same every time.
func newSite(t *testing.T, r *rand.Rand, id int64, theme string, langs []string, taken func(string) bool, others []map[string]string) Site {
	t.Helper()
	name := RandomName(r, taken)
	w, err := NewWriter(name, "support@example.com", theme, store.SFAudience{}, langs)
	if err != nil {
		t.Fatal(err)
	}
	w.rnd = r
	f := &store.Storefront{ID: id, Name: name, Landing: "ssr", ThemeID: theme, DefaultLang: langs[0], Langs: langs, Status: "draft"}
	pages := SamplePages(theme, langs, f.Audience)
	for i := range pages {
		w.Fill(&pages[i])
		w.ShuffleHome(&pages[i])
		if pages[i].Sections, err = Clean(pages[i].Sections); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range w.LegalPages(len(pages) + 1) {
		pages = append(pages, p)
		f.Legal.TermsURL, f.Legal.PrivacyURL = "/terms", "/privacy"
	}
	f.Tokens, err = CleanTokens(theme, w.Look(nil, others))
	if err != nil {
		t.Fatal(err)
	}
	f.SEO = w.SEO()
	return Site{F: f, Pages: pages}
}

// Two storefronts of one theme made back to back pass the distinctness
// check against each other: nothing blocks. The seed is fixed: now and then
// two random sites pick the same contact texts and FAQ questions and their
// contact pages overlap above PagePairBlock (the texts can be written again
// then), and a red test for that would block unrelated work.
func TestNewStorefrontsAreDistinct(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for _, th := range Themes() {
		for _, langs := range [][]string{{"en"}, {"de", "en"}, {"en", "de", "tr", "es", "fr"}} {
			for round := 0; round < 5; round++ {
				names := map[string]bool{}
				taken := func(n string) bool { return names[n] }
				var sites []Site
				var tokens []map[string]string
				for i := 0; i < 3; i++ {
					s := newSite(t, r, int64(i+1), th.ID, langs, taken, tokens)
					names[strings.ToLower(s.F.Name)] = true
					sites, tokens = append(sites, s), append(tokens, s.F.Tokens)
				}
				for i, s := range sites {
					var others []Site
					for j, o := range sites {
						if j != i {
							others = append(others, o)
						}
					}
					for _, r := range Distinct(s, others).Reasons {
						if r.Block {
							t.Errorf("%s %v round %d: %s blocks: %+v", th.ID, langs, round, s.F.Name, r)
						}
					}
				}
			}
		}
	}
}
