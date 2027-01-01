package store

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// Whether two playlist names stand for the same film or episode
// (SyncProviderFiles): without the quality, language and edition tags at
// their ends, without case, accents and punctuation.

// entryIdentity is one reading of a name: title, year (0 = none) and episode.
type entryIdentity struct {
	title           string
	year            int
	season, episode int
}

// likeness is what two names have to do with each other.
type likeness int

const (
	otherTitle  likeness = iota
	unsureTitle          // one is the other with words added: a longer name of it, or its sequel
	sameTitle
)

// identityOf reads a playlist name. A year without parentheses may be part of
// the title ("Blade Runner 2049"): such a name has two readings.
func identityOf(name string, episode bool) []entryIdentity {
	name = norm.NFKC.String(name) // "ᴴᴰ" is HD, every space a space
	s := rating.ReplaceAllString(idTag.ReplaceAllString(name, " "), "$1")
	s = bracketed.ReplaceAllStringFunc(s, func(g string) string {
		if g[0] == '(' {
			return g // a year, or a tag at the end (stripTags)
		}
		if in := g[1 : len(g)-1]; allTags(in, true) {
			return " "
		}
		return " " + g[1:len(g)-1] + " " // "[Part 1]" is the title's
	})
	if strings.TrimSpace(s) == "" {
		s = name
	}
	var season, number int
	var more []int // further episodes in the same file
	if episode {
		if ep, ok := vodparse.EpisodeName(s); ok {
			s, season, number = ep.Show, ep.Season, ep.Episode
			more = ep.Numbers()[1:]
			if ep.Year > 0 {
				s += " (" + strconv.Itoa(ep.Year) + ")"
			}
		}
	}
	year := 0
	if m := parenYear.FindAllStringSubmatchIndex(s, -1); m != nil {
		last := m[len(m)-1]
		if rest := s[:last[0]] + " " + s[last[1]:]; matchTitle(rest) != "" {
			year, _ = strconv.Atoi(s[last[2]:last[3]])
			s = rest
		}
	}
	s = stripTags(s)
	out := []entryIdentity{{matchTitle(s), year, season, number}}
	if year == 0 {
		words := strings.Fields(out[0].title)
		for i := len(words) - 1; i > 0; i-- {
			// "Title 2018", "Title.2018.1080p…"
			if bareYear.MatchString(words[i]) && (i == len(words)-1 || qualityTags[words[i+1]]) {
				y, _ := strconv.Atoi(words[i])
				out = append(out, entryIdentity{strings.Join(words[:i], " "), y, season, number})
				break
			}
		}
	}
	for _, r := range out {
		for _, n := range more { // "S01E01E02" is the second one, too
			r.episode = n
			out = append(out, r)
		}
	}
	return out
}

// libraryIdentity reads a library title: its year may be one that an import
// took from the title itself.
func libraryIdentity(title string, year, season, episode int) []entryIdentity {
	t := matchTitle(stripTags(norm.NFKC.String(title)))
	if y := strconv.Itoa(year); year > 0 && t == y {
		year = 0
	} else if year > 0 {
		return []entryIdentity{{t, year, season, episode}, {t + " " + y, 0, season, episode}}
	}
	return []entryIdentity{{t, year, season, episode}}
}

// compareTitles compares two names by the readings that fit best.
func compareTitles(a, b []entryIdentity) likeness {
	best := otherTitle
	for _, x := range a {
		for _, y := range b {
			best = max(best, x.like(y))
		}
	}
	return best
}

func (a entryIdentity) like(b entryIdentity) likeness {
	if a.title == "" || b.title == "" || a.season != b.season || a.episode != b.episode {
		return otherTitle
	}
	// lists disagree by a year: the festival, the cinema
	if d := a.year - b.year; a.year != 0 && b.year != 0 && (d > 1 || d < -1) {
		return otherTitle
	}
	if a.title == b.title {
		return sameTitle
	}
	long, short := " "+a.title+" ", " "+b.title+" "
	if len(long) < len(short) {
		long, short = short, long
	}
	more, ok := strings.CutPrefix(long, short)
	if !ok {
		more, ok = strings.CutSuffix(long, short)
	}
	if !ok {
		return otherTitle
	}
	for _, w := range strings.Fields(more) { // a part's number: another one
		if strings.ContainsFunc(w, unicode.IsNumber) || roman.MatchString(w) {
			return otherTitle
		}
	}
	return unsureTitle
}

// TitlesAlike: two titles of films or series may name the same one: the same
// words, one with a subtitle the other leaves out (another part's number makes
// another film), or a few letters apart.
func TitlesAlike(a, b string) bool {
	x, y := matchTitle(a), matchTitle(b)
	if x == "" || y == "" {
		return false
	}
	if (entryIdentity{title: x}).like(entryIdentity{title: y}) != otherTitle {
		return true
	}
	numbers := func(s string) string {
		var out []string
		for _, w := range strings.Fields(s) {
			if strings.ContainsFunc(w, unicode.IsNumber) || roman.MatchString(w) {
				out = append(out, w)
			}
		}
		return strings.Join(out, " ")
	}
	return numbers(x) == numbers(y) && pairsShared(x, y) >= 0.8
}

// pairsShared is the part of the pairs of neighbouring letters two strings
// have in common (0 to 1).
func pairsShared(a, b string) float64 {
	pairs := func(s string) []string {
		r := []rune(strings.ReplaceAll(s, " ", ""))
		out := make([]string, 0, len(r))
		for i := 0; i+1 < len(r); i++ {
			out = append(out, string(r[i:i+2]))
		}
		return out
	}
	x, y := pairs(a), pairs(b)
	if len(x)+len(y) == 0 {
		return 0
	}
	left := map[string]int{}
	for _, p := range x {
		left[p]++
	}
	same := 0
	for _, p := range y {
		if left[p] > 0 {
			left[p]--
			same++
		}
	}
	return 2 * float64(same) / float64(len(x)+len(y))
}

// TitleKey is a playlist name in every script without case, accents and
// punctuation; tags and year stay, they may tell two films apart.
func TitleKey(name string) string { return matchTitle(name) }

// matchTitle is a title in every script without case, accents and
// punctuation. Marks that are letters' own (Japanese, Thai, Indian scripts)
// stay: only accents and the vowel points of Arabic and Hebrew go.
func matchTitle(t string) string {
	t = strings.NewReplacer("ß", "ss", "ı", "i", "ø", "o", "æ", "ae", "&", " and ").Replace(strings.ToLower(norm.NFD.String(t)))
	var b strings.Builder
	base, gap := rune(0), false
	for _, r := range t {
		switch {
		case unicode.IsMark(r):
			if base == 0 || unicode.In(r, unicode.Mn) && (unicode.In(base, unicode.Latin, unicode.Greek, unicode.Cyrillic) || unicode.In(r, unicode.Arabic, unicode.Hebrew) || unicode.In(base, unicode.Arabic, unicode.Hebrew)) {
				continue
			}
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			if base = r; unicode.IsNumber(r) {
				base = 0
			}
			if gap && b.Len() > 0 {
				b.WriteByte(' ')
			}
			gap = false
		default:
			base, gap = 0, true
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// onceGarbled: old is the name as versions before 2.0.5 read it from a
// playlist that is not in UTF-8, with a U+FFFD for each byte above ASCII.
func onceGarbled(old, now string) bool {
	if !strings.ContainsRune(old, unicode.ReplacementChar) {
		return false
	}
	o, n := []rune(old), []rune(now)
	if len(n) < len(o) || len(n) > len(o) && len(old) < 190 { // a long name was cut short, at fewer letters
		return false
	}
	for i, r := range o {
		if r != n[i] && r != unicode.ReplacementChar {
			return false
		}
	}
	return true
}

// entryTitle is the title and year an import reads from a playlist name.
func entryTitle(name string, episode bool) (string, int) {
	if episode {
		if ep, ok := vodparse.EpisodeName(name); ok {
			return ep.Show, ep.Year
		}
	}
	return vodparse.MovieName(name)
}

var (
	idTag     = regexp.MustCompile(`(?i)[{\[](?:tmdb|imdb|tvdb)(?:id)?[-=][a-z0-9]+[}\]]`)
	bracketed = regexp.MustCompile(`\([^()]*\)|\[[^\[\]]*\]|\{[^{}]*\}`)
	parenYear = regexp.MustCompile(`\(\s*((?:19|20)\d{2})\s*\)`)
	bareYear  = regexp.MustCompile(`^(?:19|20)\d{2}$`)
	// at the end: "(2018) 7.4", "★ 7.4", "[7.4/10]", "IMDb 7.4"
	rating = regexp.MustCompile(`(?i)(?:(\((?:19|20)\d{2}\))[\s|–-]+|\s*[★⭐]\x{FE0F}?\s*|\s+imdb[:\s]*)\d{1,2}[.,]\d(?:\s*/\s*10)?\s*(?:[★⭐]\x{FE0F}?)?\s*$|\s*[\[(]\s*(?:imdb[:\s]*|[★⭐]\x{FE0F}?\s*)?\d{1,2}[.,]\d(?:\s*/\s*10)?\s*[\])]\s*$`)
	roman  = regexp.MustCompile(`^(?:[ivx]+)$`)

	// at the front: "|TR| ", "(DE) ", "4K-DE - ", "TR ▎ ", "DE: "
	frontBox = regexp.MustCompile(`^\s*(?:[|▎┃│]\s*([^|▎┃│()]+?)\s*[|▎┃│]|\(([^()]*)\))\s*`)
	frontTag = regexp.MustCompile(`^\s*([^|▎┃│:()]+?)\s*(?:[|▎┃│:]\s*|\s[-–—•]\s+|[-–—]\s+)`)
	// at the end: " (DE)", " | HEVC", " - DE"
	endBox = regexp.MustCompile(`\s*\(([^()]*)\)\s*$`)
	endTag = regexp.MustCompile(`\s*(?:[|▎┃│]|\s[-–—•]\s)\s*([^|▎┃│()]+?)\s*[|▎┃│]?\s*$`)

	tagSplit = regexp.MustCompile(`[\s,;/+&._-]+`)
	langCode = regexp.MustCompile(`^[A-Z]{2,4}$`)
)

// stripTags drops the tags at both ends of a name; a name that is nothing
// else keeps them.
func stripTags(s string) string {
	for {
		next := s
		if m := frontBox.FindStringSubmatchIndex(s); m != nil {
			in := submatch(s, m, 1) + submatch(s, m, 2)
			if allTags(in, true) || langCode.MatchString(in) {
				next = s[m[1]:]
			}
		} else if m := frontTag.FindStringSubmatchIndex(s); m != nil {
			if in := submatch(s, m, 1); allTags(in, false) || langCode.MatchString(in) {
				next = s[m[1]:]
			}
		}
		if next == s {
			if m := endBox.FindStringSubmatchIndex(s); m != nil {
				if allTags(submatch(s, m, 1), true) {
					next = s[:m[0]]
				}
			} else if m := endTag.FindStringSubmatchIndex(s); m != nil && allTags(submatch(s, m, 1), false) {
				next = s[:m[0]]
			}
		}
		if next == s { // "4K Title", "Title UHD HDR"
			w := strings.Fields(s)
			switch n := len(w); {
			case n < 2:
			case qualityTags[strings.ToLower(w[0])]:
				next = strings.Join(w[1:], " ")
			case qualityTags[strings.ToLower(w[n-1])]:
				next = strings.Join(w[:n-1], " ")
			}
		}
		if next == s || matchTitle(next) == "" {
			return s
		}
		s = next
	}
}

func submatch(s string, m []int, n int) string {
	if m[2*n] < 0 {
		return ""
	}
	return s[m[2*n]:m[2*n+1]]
}

// allTags: every word is a tag. In a box editions and languages written out
// count too, outside only codes in capitals ("Title - It" is no Italian).
func allTags(s string, box bool) bool {
	n := 0
	for _, w := range tagSplit.Split(strings.TrimSpace(s), -1) {
		if w == "" {
			continue
		}
		n++
		l := strings.ToLower(w)
		if !qualityTags[l] && !(languageTags[l] && w == strings.ToUpper(w)) && !(box && boxTags[l]) {
			return false
		}
	}
	return n > 0
}

func wordSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

var (
	qualityTags = wordSet(`4k 8k uhd qhd fhd hd sd hq lq hdr hdr10 hdr10+ dv dovi hevc avc av1 h264 h265 h.264 h.265 x264 x265 xvid
		2160p 1440p 1080p 1080i 720p 576p 480p 50fps 60fps 10bit web-dl webdl web-rip webrip bluray blu-ray bdrip brrip dvdrip hdrip hdtv remux`)
	// countries whose code tells two shows apart (US, UK, AU …) are none at the end
	languageTags = wordSet(`de en tr fr es it pt nl pl ru ar ara gr el al sq ro bg hr rs sr ba bs mk si sl sk cz cs hu dk da se sv no fi is ie lt lv et ee ua
		he il fa ir ku kur kr ko jp ja cn zh hi pk ur bn ta te ml th vi vn id ms ph az ka am kk uz latam lat br mx at ch be exyu ex-yu
		ger deu eng tur fra fre esp spa ita por pol rus nor swe dan fin gre alb rum bul cro hun cze srb
		multi dual vost vostfr vf vff vfq vo ov omu sub subs dub`)
	boxTags = wordSet(`german deutsch english turkish türkçe turkce french français francais spanish español espanol italian italiano portuguese polish russian
		arabic greek dutch albanian audio language lang subbed dubbed subtitles untertitel multi-audio dual-audio multisub
		extended uncut unrated remastered theatrical directors director's cut edition imax special final hybrid 3d web raw`)
)
