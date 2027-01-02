// Package names normalizes channel names for matching across sources:
// provider playlists ("DE: Sky Sport 1 HD"), logo files ("sky-sport-1-de.png")
// and EPG channels ("Sky Sport 1", id "Sky.Sport.1.de").
package names

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

var (
	qualityRe = regexp.MustCompile(`\b(uhd|fhd|hd|sd|4k|8k|hevc|h265|h264|raw|50fps|60fps|backup|multi|\(\d+\))\b`)
	prefixRe  = regexp.MustCompile(`^([a-z0-9]{2,4})\s*[:|]\s*`)
	shiftRe   = regexp.MustCompile(`\+(\d{1,2})\b`) // "Sample TV +1": the channel an hour later
)

func fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.Predicate(accent)), norm.NFC)
	out, _, _ := transform.String(t, strings.ToLower(strings.TrimSpace(s)))
	return out
}

// Fold is a name in lower case without accents, as names are compared.
func Fold(s string) string { return fold(s) }

// accent is a mark a name may be written without: accents and the vowel
// points of Arabic and Hebrew. The vowel signs of Indian and Thai script and
// the marks of Japanese (NFD splits them off) make another word.
func accent(r rune) bool {
	return unicode.Is(unicode.Mn, r) && r != 0x3099 && r != 0x309A &&
		(unicode.In(r, unicode.Inherited, unicode.Common, unicode.Arabic, unicode.Hebrew, unicode.Latin, unicode.Greek, unicode.Cyrillic))
}

// OtherScript reports a letter, digit or vowel sign of a script other than
// Latin. Letter-like symbols ("ᴴᴰ", "𝐇𝐃") belong to none.
func OtherScript(r rune) bool {
	if r < 0x80 || unicode.In(r, unicode.Latin, unicode.Inherited) && r != 0x3099 && r != 0x309A {
		return false
	}
	if unicode.Is(unicode.Common, r) {
		return r == 'ー' // the long vowel of Japanese
	}
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.Is(unicode.Nd, r)
}

// squash keeps what a folded name is compared by: a-z, 0-9 and the letters of
// other scripts.
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || OtherScript(r) {
			return r
		}
		return -1
	}, shiftRe.ReplaceAllString(s, "plus$1"))
}

// Split returns the country prefix ("de") and the name key ("skysport1") of
// a channel name. Quality tags (HD, FHD, RAW …) and punctuation are dropped.
func Split(name string) (prefix, key string) {
	s := fold(name)
	if m := prefixRe.FindStringSubmatch(s); m != nil {
		prefix = m[1]
		s = s[len(m[0]):]
	}
	return prefix, Key(s)
}

// Key normalizes a bare name (no country prefix).
func Key(s string) string {
	s = qualityRe.ReplaceAllString(fold(s), " ")
	return squash(s)
}

// Match is "prefix:key" (or just "key"); equal values mean the same channel
// ("" = nothing to compare).
func Match(name string) string {
	p, k := Split(name)
	if p != "" && k != "" {
		return p + ":" + k
	}
	return k
}

// Title turns "sky-sport-1" into "Sky Sport 1".
func Title(slug string) string {
	parts := strings.FieldsFunc(slug, func(r rune) bool { return r == '-' || r == '_' || r == ' ' })
	for i, p := range parts {
		if len(p) <= 3 && strings.ToUpper(p) == p {
			continue
		}
		if len(p) <= 3 && !strings.ContainsAny(p, "aeiou") {
			parts[i] = strings.ToUpper(p) // zdf, rtl, ntv
			continue
		}
		r := []rune(p)
		parts[i] = strings.ToUpper(string(r[:1])) + string(r[1:])
	}
	return strings.Join(parts, " ")
}

var uhdRe = regexp.MustCompile(`\b(uhd|4k|8k)\b`)

// IsUHD reports whether a name marks a separate UHD/4K channel (for EPG and
// logo matching these are different channels, unlike HD/FHD variants).
func IsUHD(name string) bool { return uhdRe.MatchString(fold(name)) }

var fillerRe = regexp.MustCompile(`\b(the|tv|television|channel|network|ch)\b`)

// Variants returns the name key and, as fallbacks, the key without filler
// words ("Fox News Channel HD" -> foxnewschannel, foxnews; "The Weather
// Channel" -> theweatherchannel, weather). The exact key comes first.
func Variants(s string) []string {
	exact := Key(s)
	out := []string{exact}
	loose := squash(fillerRe.ReplaceAllString(qualityRe.ReplaceAllString(fold(s), " "), " "))
	if loose != "" && loose != exact {
		out = append(out, loose)
	}
	return out
}
