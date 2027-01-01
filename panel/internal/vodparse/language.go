package vodparse

import (
	"regexp"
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
