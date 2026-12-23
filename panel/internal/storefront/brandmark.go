package storefront

import (
	"fmt"
	"html"
	"strings"
	"unicode"
)

// A new storefront gets a logo and a browser icon made from its name and
// main colour, so it never starts as a page without a mark: a monogram (the
// first letters of the name) in a rounded square, and the name next to it.
// The owner replaces them with real ones whenever they like.

// Initials are one or two letters of a name: the first letters of its first
// two words, or the first two letters of a single word.
func Initials(name string) string {
	var words []string
	for _, f := range strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		words = append(words, f)
	}
	if len(words) == 0 {
		return "S"
	}
	first := []rune(words[0])
	if len(words) == 1 {
		if len(first) >= 2 {
			return strings.ToUpper(string(first[:1])) + strings.ToLower(string(first[1:2]))
		}
		return strings.ToUpper(string(first))
	}
	second := []rune(words[1])
	return strings.ToUpper(string(first[:1]) + string(second[:1]))
}

const markFont = `ui-sans-serif, system-ui, -apple-system, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif`

// FaviconSVG is the browser icon: the monogram on the main colour.
func FaviconSVG(name, primary, primaryFG string) []byte {
	ini := html.EscapeString(Initials(name))
	size := 36
	if len([]rune(Initials(name))) == 1 {
		size = 42
	}
	return []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64">`+
		`<rect width="64" height="64" rx="14" fill="%s"/>`+
		`<text x="32" y="33" text-anchor="middle" dominant-baseline="central" font-family="%s" font-size="%d" font-weight="800" fill="%s">%s</text></svg>`,
		primary, markFont, size, primaryFG, ini))
}

// LogoSVG is the logo: the monogram and the name, the name in the text
// colour of the theme (fg) so it reads on the storefront's own background.
func LogoSVG(name, primary, primaryFG, fg string) []byte {
	ini := html.EscapeString(Initials(name))
	n := []rune(strings.TrimSpace(name))
	if len(n) > 32 {
		n = append(n[:31], '…')
	}
	label := html.EscapeString(string(n))
	// a rough width of the name in a bold sans at 26 px – the SVG scales, so a
	// little air at the end does no harm
	w := 64 + 14 + int(float64(len(n))*16.5) + 8
	return []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="64" viewBox="0 0 %d 64">`+
		`<rect width="64" height="64" rx="14" fill="%s"/>`+
		`<text x="32" y="33" text-anchor="middle" dominant-baseline="central" font-family="%s" font-size="30" font-weight="800" fill="%s">%s</text>`+
		`<text x="78" y="33" dominant-baseline="central" font-family="%s" font-size="26" font-weight="700" fill="%s">%s</text></svg>`,
		w, w, primary, markFont, primaryFG, ini, markFont, fg, label))
}
