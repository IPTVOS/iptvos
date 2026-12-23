package storefront

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// postsPerLang is how many posts the bank has in every language.
const postsPerLang = 10

var (
	postTagRe  = regexp.MustCompile(`</?([a-z0-9]+)[^>]*>`)
	postWordRe = regexp.MustCompile(`[\pL\pN'’-]+`)
)

// Every language has the posts of the bank, each a real read: a title, a
// summary and a text of the length of a short article, in the HTML a post
// is stored as, with nothing a shop could not stand behind.
func TestPostBank(t *testing.T) {
	list, err := loadPosts()
	if err != nil {
		t.Fatalf("the embedded post bank: %v", err)
	}
	allowed := map[string]bool{"p": true, "h2": true, "h3": true, "ul": true, "ol": true, "li": true, "strong": true, "em": true}
	banned := regexp.MustCompile(`(?i)\b(for free|free (channels|tv|iptv)|unlimited|all channels|cheap|crack|jailbreak|sideload|vpn|guaranteed)\b`)
	kinds := map[string]int{}
	for _, l := range PostLangs {
		n := 0
		for i := range list {
			p := &list[i]
			title, summary, body := p.Title.Text[l], p.Summary.Text[l], p.Body.Text[l]
			if title == "" || summary == "" || body == "" {
				t.Errorf("%s/%s: a text is missing", p.Slug, l)
				continue
			}
			n++
			if utf8.RuneCountInString(title) > 120 || utf8.RuneCountInString(summary) > 300 {
				t.Errorf("%s/%s: title or summary too long", p.Slug, l)
			}
			for _, m := range postTagRe.FindAllStringSubmatch(body, -1) {
				if !allowed[m[1]] || strings.Contains(m[0], "=") {
					t.Errorf("%s/%s: tag %s", p.Slug, l, m[0])
				}
			}
			if strings.Contains(strings.ReplaceAll(title+summary+body, "{name}", ""), "{") {
				t.Errorf("%s/%s: a placeholder other than {name}", p.Slug, l)
			}
			words := len(postWordRe.FindAllString(postTagRe.ReplaceAllString(body, " "), -1))
			lo, hi := 250, 500
			if l != "en" {
				lo, hi = 200, 650 // a translation runs shorter or longer
			}
			if words < lo || words > hi {
				t.Errorf("%s/%s: %d words", p.Slug, l, words)
			}
			if l == "en" {
				kinds[p.Kind]++
				if m := banned.FindString(title + " " + summary + " " + body); m != "" {
					t.Errorf("%s: %q", p.Slug, m)
				}
			}
		}
		if n != postsPerLang {
			t.Errorf("%s: %d posts, want %d", l, n, postsPerLang)
		}
	}
	if kinds["help"] == 0 || kinds["blog"] == 0 || kinds["news"] == 0 {
		t.Errorf("kinds: %v", kinds)
	}
}

// A post bank that does not parse, or has a post without a language, an
// unknown kind or picture or a slug twice, is an error.
func TestPostBankParse(t *testing.T) {
	all := func(s string) string {
		return `{"en":"` + s + `","de":"` + s + `","tr":"` + s + `","es":"` + s + `","fr":"` + s + `"}`
	}
	post := func(kind, slug, hero, title string) string {
		return `{"kind":"` + kind + `","slug":"` + slug + `","tone":"short","tags":["a"],"hero":"` + hero + `","title":` + title + `,"summary":` + all("s") + `,"body":` + all("<p>b</p>") + `}`
	}
	if _, err := parsePosts([]byte(`[` + post("help", "a-b", "dusk", all("T")) + `]`)); err != nil {
		t.Fatalf("a good bank: %v", err)
	}
	for name, raw := range map[string]string{
		"cut off":     `[{"kind":`,
		"empty":       `[]`,
		"kind":        `[` + post("ad", "a-b", "dusk", all("T")) + `]`,
		"slug":        `[` + post("help", "A b", "dusk", all("T")) + `]`,
		"twice":       `[` + post("help", "a-b", "dusk", all("T")) + `,` + post("blog", "a-b", "dusk", all("T")) + `]`,
		"picture":     `[` + post("help", "a-b", "sunset", all("T")) + `]`,
		"no language": `[` + post("help", "a-b", "dusk", `{"en":"T"}`) + `]`,
	} {
		if _, err := parsePosts([]byte(raw)); err == nil {
			t.Errorf("%s: parses", name)
		}
	}
}

// The editor's "Sample post" adds a post the storefront does not have yet,
// in each of its languages, and none when it has them all.
func TestSamplePostsExcept(t *testing.T) {
	w, err := NewWriter("Harbour TV", "", "clean", store.SFAudience{}, []string{"en", "de"})
	if err != nil {
		t.Fatal(err)
	}
	list, _ := loadPosts()
	keep := list[3].Slug
	got := w.SamplePostsExcept(1, func(slug string) bool { return slug != keep })
	if len(got) != 2 || got[0].Slug != keep || got[1].Slug != keep || got[0].Lang == got[1].Lang {
		t.Fatalf("posts: %+v", got)
	}
	if got[0].Hero == "" || got[0].Tone == "" || len(got[0].Tags) == 0 || strings.Contains(got[0].Body, "{name}") {
		t.Errorf("post: %+v", got[0])
	}
	if got := w.SamplePostsExcept(1, func(string) bool { return true }); len(got) != 0 {
		t.Errorf("a storefront with every post gets %d more", len(got))
	}
	seen := map[string]bool{}
	for _, p := range w.SamplePosts(postsPerLang) {
		seen[p.Slug] = true
	}
	if len(seen) != postsPerLang {
		t.Errorf("%d distinct posts of %d", len(seen), postsPerLang)
	}
}
