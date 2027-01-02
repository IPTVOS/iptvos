package vodparse

import (
	"regexp"
	"slices"
	"strings"
)

// Content languages (#516): the TMDB language a category's titles get their
// metadata in. The admin offers the same list (LibrariesPage LANGUAGES).
var Languages = []string{"de-DE", "en-US", "tr-TR", "fr-FR", "es-ES", "it-IT", "nl-NL", "pl-PL", "pt-PT", "ar-SA", "pt-BR", "es-MX", "fr-CA"}

// ValidLanguage tells whether l is "" (none) or one of Languages.
func ValidLanguage(l string) bool {
	if l == "" {
		return true
	}
	for _, x := range Languages {
		if x == l {
			return true
		}
	}
	return false
}

// langCodes maps a playlist's language or country tag to a content language.
var langCodes = map[string]string{
	"DE": "de-DE", "GER": "de-DE", "DEU": "de-DE", "AT": "de-DE",
	"EN": "en-US", "ENG": "en-US", "UK": "en-US", "GB": "en-US", "US": "en-US", "USA": "en-US",
	"TR": "tr-TR", "TUR": "tr-TR",
	"FR": "fr-FR", "FRA": "fr-FR", "FRE": "fr-FR",
	"ES": "es-ES", "ESP": "es-ES", "SPA": "es-ES",
	"IT": "it-IT", "ITA": "it-IT",
	"NL": "nl-NL", "NLD": "nl-NL", "DUT": "nl-NL",
	"PL": "pl-PL", "POL": "pl-PL",
	"PT": "pt-PT", "POR": "pt-PT",
	"BR": "pt-BR", "BRA": "pt-BR", "MX": "es-MX", "MEX": "es-MX", // no tag for fr-CA: "CA" is Canada, in either language
	"AR": "ar-SA", "ARA": "ar-SA", "ARB": "ar-SA",
}

// langTag is the tag at the start of a group name: "DE | Movies", "DE: Filme",
// "DE - Filme", "|TR| Filmler", "[EN] Movies", "DE Movies". Upper case only, so
// a word ("De Niro", "It Follows") is no tag.
var langTag = regexp.MustCompile(`^\s*[\[|(]?\s*([A-Z]{2,3})\s*[\]|)]?(?:\s*[-:|]\s*|\s+)\S`)

// GroupLanguage reads the content language from a category / group name's
// language tag ("" = no known tag).
func GroupLanguage(name string) string {
	m := langTag.FindStringSubmatch(name)
	if m == nil {
		return ""
	}
	return langCodes[strings.ToUpper(m[1])]
}

// iso3 maps the three-letter codes of a file's tracks (ISO 639-2, both
// forms) to two letters.
var iso3 = map[string]string{
	"ger": "de", "deu": "de", "eng": "en", "tur": "tr", "fre": "fr", "fra": "fr", "spa": "es", "ita": "it",
	"dut": "nl", "nld": "nl", "pol": "pl", "por": "pt", "ara": "ar", "rus": "ru", "ukr": "uk", "jpn": "ja",
	"kor": "ko", "chi": "zh", "zho": "zh", "hin": "hi", "swe": "sv", "nor": "no", "nob": "nb", "dan": "da",
	"fin": "fi", "gre": "el", "ell": "el", "heb": "he", "hun": "hu", "cze": "cs", "ces": "cs", "slo": "sk",
	"slk": "sk", "rum": "ro", "ron": "ro", "bul": "bg", "hrv": "hr", "srp": "sr", "slv": "sl", "alb": "sq",
	"sqi": "sq", "per": "fa", "fas": "fa", "kur": "ku", "tha": "th", "vie": "vi", "ind": "id", "may": "ms",
	"msa": "ms", "cat": "ca", "baq": "eu", "eus": "eu", "ice": "is", "isl": "is", "lit": "lt", "lav": "lv",
	"est": "et", "bos": "bs", "mac": "mk", "mkd": "mk", "arm": "hy", "hye": "hy", "geo": "ka", "kat": "ka",
	"aze": "az", "ben": "bn", "tam": "ta", "tel": "te", "urd": "ur", "pan": "pa", "fil": "tl", "tgl": "tl",
}

// ShortLanguage is the two-letter language of a content language ("de-DE"),
// a track's code ("ger", "deu", "de") or a player's ("de_AT"); "" when it
// names none ("und", "mul", "").
func ShortLanguage(l string) string {
	l = strings.ToLower(strings.TrimSpace(l))
	if i := strings.IndexAny(l, "-_"); i > 0 {
		l = l[:i]
	}
	switch len(l) {
	case 2:
		if l[0] >= 'a' && l[0] <= 'z' && l[1] >= 'a' && l[1] <= 'z' {
			return l
		}
	case 3:
		return iso3[l]
	}
	return ""
}

// ShortLanguages: the two-letter languages of codes, once each, in order.
func ShortLanguages(codes []string) []string {
	out := []string{}
	for _, c := range codes {
		if s := ShortLanguage(c); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}
