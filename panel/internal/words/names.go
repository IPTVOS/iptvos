package words

import (
	_ "embed"
	"math/rand/v2"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Adjectives and nouns for made-up display names such as a new storefront's
// ("Bright Harbor TV"). Everyday words, brand-safe: no trademark, no name of
// a TV service, nothing for adults.
var (
	//go:embed adjectives.txt
	adjectivesTxt string
	//go:embed nouns.txt
	nounsTxt string

	adjectives = strings.Fields(adjectivesTxt)
	nouns      = strings.Fields(nounsTxt)
)

// Adjectives and Nouns return the lists (lower case, one word each). The
// caller must not change them.
func Adjectives() []string { return adjectives }
func Nouns() []string      { return nouns }

// Adjective and Noun return a random word of their list; r may be nil.
func Adjective(r *rand.Rand) string { return pick(r, adjectives) }
func Noun(r *rand.Rand) string      { return pick(r, nouns) }

func pick(r *rand.Rand, list []string) string {
	if r == nil {
		return list[rand.IntN(len(list))]
	}
	return list[r.IntN(len(list))]
}

// Title is a word with a capital first letter ("harbor" → "Harbor").
func Title(w string) string {
	r, n := utf8.DecodeRuneInString(w)
	if n == 0 {
		return w
	}
	return string(unicode.ToUpper(r)) + w[n:]
}
