package admin

import (
	"html"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The import review suggests bouquets per playlist group from its name: the
// country or language ("DE | Allgemein", "DE.General", "DEUTSCH - ALLGEMEIN",
// "ITALIA Sky" → Germany / Italy) and, for VOD groups, Movies or Series. An
// existing bouquet whose name reads the same is ticked; otherwise the name is
// offered as a new bouquet. Adult groups only ever get an Adult bouquet.

// groupRegion is a country (or language / region) as playlist groups name it.
type groupRegion struct {
	name  string // bouquet name for a new bouquet
	short string // codes, only as the leading word ("DE", "GER")
	words string // names, anywhere in the group name ("_" joins words)
}

var groupRegions = []groupRegion{
	{"Germany", "de ger deu", "germany german deutsch deutschland deutsche deutscher"},
	{"Austria", "at aut", "austria osterreich austrian"},
	{"Switzerland", "ch sui", "switzerland swiss schweiz suisse svizzera"},
	{"Italy", "it ita", "italy italia italian italiano italiana"},
	{"France", "fr fra", "france french francais francaise"},
	{"Spain", "es esp spa", "spain espana spanish espanol"},
	{"Portugal", "pt por", "portugal portuguese portugues"},
	{"Brazil", "br bra", "brazil brasil brasileiro"},
	{"Netherlands", "nl ned hol", "netherlands nederland holland dutch nederlands"},
	{"Belgium", "be bel", "belgium belgique belgie belgian"},
	{"United Kingdom", "uk gb gbr", "united_kingdom england british britain scotland wales"},
	{"Ireland", "ie irl", "ireland irish"},
	{"United States", "us usa", "united_states america american"},
	{"Canada", "ca can", "canada canadian"},
	{"Turkey", "tr tur", "turkey turkiye turkish turk turkce"},
	{"Poland", "pl pol", "poland polska polish polski"},
	{"Albania", "al alb", "albania albanian shqip shqiperia"},
	{"Ex-Yu", "yu exyu", "ex_yu exyu balkan yugoslavia"},
	{"Serbia", "rs srb", "serbia srbija serbian"},
	{"Croatia", "hr cro", "croatia hrvatska croatian"},
	{"Bosnia", "ba bih", "bosnia bosna"},
	{"Slovenia", "si slo", "slovenia slovenija"},
	{"North Macedonia", "mk mkd", "macedonia makedonija"},
	{"Romania", "ro rom", "romania romanian"},
	{"Bulgaria", "bg bul", "bulgaria bulgarian"},
	{"Greece", "gr gre", "greece greek hellas ellada"},
	{"Cyprus", "cy cyp", "cyprus"},
	{"Hungary", "hu hun", "hungary hungarian magyar"},
	{"Czechia", "cz cze", "czech czechia cesko"},
	{"Slovakia", "sk svk", "slovakia slovensko"},
	{"Russia", "ru rus", "russia russian"},
	{"Ukraine", "ua ukr", "ukraine ukrainian"},
	{"Sweden", "se swe", "sweden swedish sverige svenska"},
	{"Norway", "no nor", "norway norwegian norge norsk"},
	{"Denmark", "dk den", "denmark danish danmark dansk"},
	{"Finland", "fi fin", "finland finnish suomi"},
	{"Arabic", "ar ara arb", "arabic arab arabia"},
	{"Kurdistan", "kur", "kurdistan kurdish kurdi"},
	{"Iran", "ir irn", "iran persian farsi"},
	{"Afghanistan", "af afg", "afghanistan afghan"},
	{"India", "in ind", "india indian hindi"},
	{"Pakistan", "pk pak", "pakistan urdu"},
	{"Israel", "il isr", "israel hebrew"},
	{"Africa", "afr", "africa african"},
	{"Latino", "lt lat", "latino latin latina latinoamerica"},
	{"Mexico", "mx mex", "mexico mexican"},
	{"Argentina", "arg", "argentina"},
	{"Caribbean", "car", "caribbean"},
	{"Philippines", "ph phl", "philippines filipino pinoy"},
	{"China", "cn chn", "china chinese"},
	{"Japan", "jp jpn", "japan japanese"},
	{"Korea", "kr kor", "korea korean"},
	{"Vietnam", "vn vie", "vietnam vietnamese"},
	{"Thailand", "th tha", "thailand thai"},
}

// Bouquet kinds of VOD and adult groups.
const (
	kindMovies = "movies"
	kindSeries = "series"
	kindVOD    = "vod"
	kindAdult  = "adult"
)

var kindNames = map[string]string{kindMovies: "Movies", kindSeries: "Series", kindAdult: "Adult"}

var kindWords = map[string]string{}

func init() {
	for kind, words := range map[string]string{
		kindMovies: "movie movies movi film films filme filmes filmi filmovi filmler pelicula peliculas cine cinema kino sinema",
		kindSeries: "series serie serien serije serija seriale seriali sorozat sorozatok dizi diziler dizileri staffel staffeln tv_shows shows temporada temporadas",
		kindVOD:    "vod video_on_demand",
		kindAdult:  "adult adults xxx porn 18+",
	} {
		for _, w := range strings.Fields(words) {
			kindWords[strings.ReplaceAll(w, "_", " ")] = kind
		}
	}
	for i, r := range groupRegions {
		for _, w := range strings.Fields(r.short) {
			regionShort[w] = i
		}
		for _, w := range strings.Fields(r.words) {
			regionWords[strings.ReplaceAll(w, "_", " ")] = i
		}
	}
}

var (
	regionShort = map[string]int{}
	regionWords = map[string]int{}
	// filler words of a bouquet name ("Italy TV", "Germany Package")
	bouquetFiller = map[string]bool{"tv": true, "channels": true, "kanale": true, "bouquet": true, "package": true, "paket": true, "pack": true, "all": true}
	adultGroupRe  = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:xxx|porn\w*|adults?|18\+)(?:[^\pL+]|$)|^\s*(?:x4|pb)\s*\|`)
	// separators that mark a leading code as one ("de: general", "de.general")
	codeSepRe = regexp.MustCompile(`^\s*[|:.\-_\])/»›▎┃│•]`)
	// codes that are words too ("IN CINEMAS", "NO SIGNAL", "AL JAZEERA"): only before a separator
	wordCodes = map[string]bool{"in": true, "no": true, "be": true, "at": true, "us": true, "al": true, "can": true, "car": true, "den": true, "nor": true, "fin": true, "spa": true, "rom": true}
)

var foldChain = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

// foldName lowercases and drops accents ("Österreich" → "osterreich", "Türkçe" → "turkce").
func foldName(s string) string {
	s = strings.NewReplacer("ß", "ss", "ı", "i", "İ", "i", "đ", "d", "Đ", "d", "ø", "o", "Ø", "o", "ł", "l", "Ł", "l").Replace(s)
	out, _, _ := transform.String(foldChain, strings.ToLower(s))
	return out
}

// flagCode reads a leading flag emoji ("🇩🇪 Allgemein" → "de").
func flagCode(s string) string {
	rs := []rune(strings.TrimSpace(s))
	if len(rs) >= 2 && rs[0] >= 0x1F1E6 && rs[0] <= 0x1F1FF && rs[1] >= 0x1F1E6 && rs[1] <= 0x1F1FF {
		return string([]rune{'a' + rs[0] - 0x1F1E6, 'a' + rs[1] - 0x1F1E6})
	}
	return ""
}

// groupWords splits a name into folded words; "18+" stays one word.
func groupWords(s string) []string {
	return strings.FieldsFunc(foldName(s), func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != '+' })
}

// readGroupName: the region (index into groupRegions, -1: none) and kind a
// name speaks of. strict: a leading code only counts in capitals or before a
// separator ("IT Sky", "de: general", not "In Cinemas") – bouquet names are
// read loosely ("it").
func readGroupName(name string, strict bool) (region int, kind string, words []string) {
	name = strings.TrimSpace(html.UnescapeString(name))
	region = -1
	if fc := flagCode(name); fc != "" {
		if i, ok := regionShort[fc]; ok {
			region = i
		}
	}
	words = groupWords(name)
	for i := 0; i < len(words); i++ {
		w := words[i]
		pair := ""
		if i+1 < len(words) {
			pair = w + " " + words[i+1]
		}
		if region < 0 {
			if r, ok := regionWords[pair]; ok {
				region = r
			} else if r, ok := regionWords[w]; ok {
				region = r
			} else if r, ok := regionShort[w]; ok && i == 0 && (!strict || leadingCode(name)) {
				region = r
			}
		}
		if k, ok := kindWords[pair]; ok && (kind == "" || k == kindAdult) {
			kind = k
		} else if k, ok := kindWords[w]; ok && (kind == "" || k == kindAdult) {
			kind = k
		}
	}
	if adultGroupRe.MatchString(name) {
		kind = kindAdult
	}
	return region, kind, words
}

// leadingCode: the name starts with a code in capitals or one followed by a
// separator ("IT Sky", "|DE| Sport", "de: general"); a code that is a word
// too only before a separator ("IN | Hindi", not "IN CINEMAS").
func leadingCode(name string) bool {
	rest := strings.TrimLeftFunc(name, func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) })
	end := strings.IndexFunc(rest, func(c rune) bool { return !unicode.IsLetter(c) })
	if end < 0 {
		end = len(rest)
	}
	code := rest[:end]
	if code == "" {
		return false
	}
	if codeSepRe.MatchString(rest[end:]) {
		return true
	}
	return code == strings.ToUpper(code) && !wordCodes[strings.ToLower(code)]
}

// bouquetSuggestion: the bouquets the review ticks for a group, and the name
// of a new one when no existing bouquet fits.
type bouquetSuggestion struct {
	IDs       []int  `json:"bouquet_ids,omitempty"`
	New       string `json:"new_bouquet,omitempty"`
	Ambiguous bool   `json:"ambiguous,omitempty"` // several bouquets fit, so not all are ticked: the admin picks
}

type readBouquet struct {
	id     int
	region int
	kind   string
	exact  bool // only region / kind words in the name ("Italy", "IT | Italia", "Movies")
}

func readBouquets(bqs []store.Bouquet) []readBouquet {
	out := make([]readBouquet, 0, len(bqs))
	for _, b := range bqs {
		region, kind, words := readGroupName(b.Name, false)
		out = append(out, readBouquet{id: b.ID, region: region, kind: kind, exact: len(words) > 0 && onlyNames(words, region)})
	}
	return out
}

// onlyNames: every word is a name of the region, a kind or a filler word.
func onlyNames(words []string, region int) bool {
	ofRegion := func(w string) bool {
		r, ok := regionWords[w]
		if !ok {
			r, ok = regionShort[w]
		}
		return ok && r == region
	}
	for i := 0; i < len(words); i++ {
		w := words[i]
		if i+1 < len(words) {
			pair := w + " " + words[i+1]
			if _, ok := kindWords[pair]; ok || ofRegion(pair) {
				i++
				continue
			}
		}
		if _, ok := kindWords[w]; !ok && !ofRegion(w) && !bouquetFiller[w] {
			return false
		}
	}
	return true
}

// suggestBouquets picks the bouquets of a playlist group (see the top of this file).
func suggestBouquets(g *previewGroup, bqs []readBouquet) *bouquetSuggestion {
	region, kind, _ := readGroupName(g.Name, true)
	switch {
	case kind == kindAdult:
		// adult content never goes into a country bouquet
		region = -1
	case g.Type != "vod":
		kind = ""
	case g.AsSeries || kind == kindSeries || seriesGroup(g.Name):
		kind = kindSeries
	default:
		kind = kindMovies
	}
	s := &bouquetSuggestion{}
	// pick: the bouquet of the first kind that has any; found without an id:
	// several fit, so none is ticked and no new one offered
	pick := func(region int, kinds ...string) (id int, found bool) {
		for _, k := range kinds {
			if id, found = onlyBouquet(bqs, region, k); found {
				return id, true
			}
		}
		return 0, false
	}
	regionDone := region < 0
	if kind != "" {
		kinds := []string{kind}
		if kind != kindAdult {
			kinds = append(kinds, kindVOD)
		}
		id, found := 0, false
		if region >= 0 {
			if id, found = pick(region, kinds...); found {
				regionDone = true // "Italy Movies"
			}
		}
		if !found {
			id, found = pick(-1, kinds...)
		}
		switch {
		case id != 0:
			s.IDs = append(s.IDs, id)
		case found:
			s.Ambiguous = true
		default:
			s.New = kindNames[kind]
		}
	}
	if !regionDone {
		if id, found := pick(region, ""); id != 0 {
			s.IDs = append(s.IDs, id)
		} else if found {
			s.Ambiguous = true
		} else if s.New == "" && !anyBouquet(bqs, region) {
			s.New = groupRegions[region].name
		}
	}
	if len(s.IDs) == 0 && s.New == "" && !s.Ambiguous {
		return nil
	}
	return s
}

// onlyBouquet: the bouquet of a region and kind – the one whose name says just
// that, or the only one that says it at all. Several ("Italy" and "Italia",
// "Italy Basic" and "Italy Premium"): none, found tells there are some.
func onlyBouquet(bqs []readBouquet, region int, kind string) (id int, found bool) {
	var exact, loose []int
	for _, b := range bqs {
		if b.region != region || b.kind != kind {
			continue
		}
		loose = append(loose, b.id)
		if b.exact {
			exact = append(exact, b.id)
		}
	}
	switch {
	case len(exact) == 1:
		return exact[0], true
	case len(exact) == 0 && len(loose) == 1:
		return loose[0], true
	}
	return 0, len(loose) > 0
}

// anyBouquet: some bouquet is about the region already (no new one then).
func anyBouquet(bqs []readBouquet, region int) bool {
	for _, b := range bqs {
		if b.region == region && b.kind == "" {
			return true
		}
	}
	return false
}
