package words

import (
	"math/rand/v2"
	"regexp"
	"testing"
)

func TestNameLists(t *testing.T) {
	word := regexp.MustCompile(`^[a-z]{2,14}$`)
	for name, list := range map[string][]string{"adjectives": Adjectives(), "nouns": Nouns()} {
		if len(list) < 200 {
			t.Errorf("%s: %d words, want at least 200", name, len(list))
		}
		seen := map[string]bool{}
		for _, w := range list {
			if !word.MatchString(w) {
				t.Errorf("%s: %q is not a plain lower-case word", name, w)
			}
			if seen[w] {
				t.Errorf("%s: %q twice", name, w)
			}
			seen[w] = true
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	if Adjective(r) == "" || Noun(r) == "" || Noun(nil) == "" {
		t.Error("empty word")
	}
	if Title("harbor") != "Harbor" || Title("") != "" {
		t.Error(Title("harbor"))
	}
}
