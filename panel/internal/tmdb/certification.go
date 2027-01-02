package tmdb

import (
	"slices"
	"strconv"
	"strings"
)

// Age ratings. TMDB has a title's certification per country ("16" in DE,
// "PG-13" in US); Age turns one into the age it stands for.

// letters: the certifications of a country that are not a number.
var letters = map[string]map[string]int{
	"US": {"G": 0, "PG": 10, "PG-13": 13, "R": 17, "NC-17": 18, "TV-Y": 0, "TV-Y7": 7, "TV-G": 0, "TV-PG": 10, "TV-14": 14, "TV-MA": 17},
	"GB": {"U": 0, "PG": 8, "R18": 18},
	"CA": {"G": 0, "PG": 8, "R": 18, "A": 18, "C": 0, "C8": 8},
	"AU": {"G": 0, "PG": 8, "M": 15, "P": 0, "C": 0},
	"NZ": {"G": 0, "PG": 8, "M": 16},
	"IE": {"G": 0, "PG": 8},
	"FR": {"U": 0, "TP": 0},
	"ES": {"A": 0, "APTA": 0, "TP": 0, "X": 18},
	"IT": {"T": 0},
	"NL": {"AL": 0},
	"BE": {"AL": 0, "KT": 0, "KNT": 16},
	"BR": {"L": 0},
	"PT": {"M/3": 3, "M/6": 6, "M/12": 12, "M/14": 14, "M/16": 16, "M/18": 18},
	"TR": {"GENEL İZLEYİCİ": 0, "GENEL İZLEYICI": 0, "GENEL IZLEYICI": 0, "G": 0},
	"SE": {"BTL": 0},
	"DK": {"A": 0},
	"NO": {"A": 0},
	"FI": {"S": 0, "K-7": 7, "K-12": 12, "K-16": 16, "K-18": 18},
	"MX": {"AA": 0, "A": 0, "B": 12, "B-15": 15, "C": 18, "D": 18},
	"AR": {"ATP": 0},
	"IN": {"U": 0, "UA": 12, "U/A": 12, "A": 18},
	"JP": {"G": 0},
	"KR": {"ALL": 0},
}

// Age is the age a country's certification stands for; false: not known (a
// film "not rated", or a rating this table does not have).
func Age(country, cert string) (int, bool) {
	c := strings.ToUpper(strings.TrimSpace(cert))
	if c == "" {
		return 0, false
	}
	if a, ok := letters[strings.ToUpper(country)][c]; ok {
		return a, true
	}
	// "12", "12A", "16+", "FSK 16", "VM14", "MA15+", "R18+", "-12": the number in it
	i := strings.IndexFunc(c, func(r rune) bool { return r >= '0' && r <= '9' })
	if i < 0 {
		return 0, false
	}
	j := i
	for j < len(c) && c[j] >= '0' && c[j] <= '9' {
		j++
	}
	if n, err := strconv.Atoi(c[i:j]); err == nil && n <= 21 {
		return n, true
	}
	return 0, false
}

// Certification is a title's rating in one country.
type Certification struct {
	Country string // ISO 3166-1, upper case
	Text    string // as the country writes it
	Age     int
}

// Label is how the rating is shown: "PG-13 (US)".
func (c Certification) Label() string { return c.Text + " (" + c.Country + ")" }

// next: the countries asked after the wanted one has no rating for a title,
// the ones that rate most titles first.
var next = []string{"US", "GB", "DE", "FR", "ES", "NL", "IT", "BR", "AU", "CA"}

// PickCertification is the rating of the wanted country, else of the next
// best one that has a rating this panel can read: the countries of next in
// their order, then any other by its code. false: the title has none.
func PickCertification(certs map[string]string, country string) (Certification, bool) {
	order := append([]string{strings.ToUpper(country)}, next...)
	rest := make([]string, 0, len(certs))
	for c := range certs {
		if !slices.Contains(order, c) {
			rest = append(rest, c)
		}
	}
	slices.Sort(rest)
	for _, c := range append(order, rest...) {
		if age, ok := Age(c, certs[c]); ok {
			return Certification{Country: c, Text: strings.TrimSpace(certs[c]), Age: age}, true
		}
	}
	return Certification{}, false
}
