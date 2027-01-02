// Package vodparse reads Radarr / Sonarr style paths:
//
//	Inception (2010) {tmdb-27205}/Inception (2010) {tmdb-27205} [Bluray-1080p][DTS 5.1][x264]-GROUP.mkv
//	The Office (US) (2005) {tvdb-73244}/Season 02/The Office (US) (2005) - S02E01 - The Dundies [WEBDL-1080p].mkv
//
// Ids in folder names ({tmdb-…}, [tmdbid-…], {imdb-tt…}, {tvdb-…}) make
// matching exact; title + year is the fallback.
package vodparse

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Video file extensions taken into the library.
var VideoExt = map[string]bool{
	".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".ts": true, ".m2ts": true,
	".mov": true, ".wmv": true, ".webm": true, ".mpg": true, ".mpeg": true,
}

type Info struct {
	Folder  string // top-level folder = the movie / series
	Title   string
	Year    int
	TMDB    int
	IMDB    string
	TVDB    int
	Season  int // series only; -1 when unknown
	Episode int // -1 when unknown

	Resolution int
	Quality    string // "Bluray-1080p" (Radarr/Sonarr quality token) or derived
	Codec      string
	HDR        bool
	Group      string
	Container  string
	Sample     bool // sample / trailer / extras: skipped
}

var (
	tmdbRe    = regexp.MustCompile(`(?i)[{\[]tmdb(?:id)?[-=](\d+)[}\]]`)
	imdbRe    = regexp.MustCompile(`(?i)[{\[]imdb(?:id)?[-=](tt\d+)[}\]]`)
	tvdbRe    = regexp.MustCompile(`(?i)[{\[]tvdb(?:id)?[-=](\d+)[}\]]`)
	tagRe     = regexp.MustCompile(`\s*[{\[][^}\]]*[}\]]`)
	yearRe    = regexp.MustCompile(`\((\d{4})\)\s*$`)
	looseYear = regexp.MustCompile(`[ ._(\[]((?:19|20)\d{2})[ ._)\]]`)
	boxedYear = regexp.MustCompile(`\s*\[((?:19|20)\d{2})\]`)
	seRe      = regexp.MustCompile(`(?i)\bS(\d{1,3})(?:[ ._-]?| - )E(?:P[ ._-]?)?(\d{1,4})`) // S01E02, S01 EP02, S01 - E02
	tRe       = regexp.MustCompile(`(?i)\bT(\d{1,2})[ ._-]?E(\d{1,3})\b`)                    // T01E05 (temporada)
	// "2. Staffel 5. Folge"; with spaces only: "Babylon.5.Staffel.1.Folge.7" is season 1
	ordinalRe = regexp.MustCompile(`(?i)\b(\d{1,3})\. ?staffel[ ,-]+(\d{1,4})\. ?folge\b`)
	// "Show E05": an episode without a season (the first one)
	bareRe    = regexp.MustCompile(`[ ._-]EP?[ ._]?(\d{2,3})\b`)
	seasonish = regexp.MustCompile(`(?i)season|staffel|saison|sezon|temporada|stagione|\b[ST]\d{1,3}\b`)
	andRe     = regexp.MustCompile(`(?i)^(?:[ ._]*[-+&]?[ ._]*E(?:P[ ._]?)?(\d{1,4})|-(\d{2,3}))`) // the next episode of the same file
	xRe       = regexp.MustCompile(`(?i)\b(\d{1,2})x(\d{2,3})\b`)
	// "Season 1 Episode 2", "Staffel 1 Folge 2", "Sezon 1 Bölüm 2", "1. Sezon 2. Bölüm"
	wordRe    = regexp.MustCompile(`(?i)(?:\b(?:season|staffel|saison|sezon|temporada|stagione)[ ._-]*(\d{1,3})|\b(\d{1,3})\.?[ ._-]*sezon)[ ._,-]*(?:\b(?:episode|episodio|folge|bölüm|bolum|capitulo|capítulo|ep\.?)[ ._-]*(\d{1,4})|\b(\d{1,4})\.?[ ._-]*b[öo]l[üu]m|(?:é|e)pisode[ ._-]*(\d{1,4}))`)
	seasonDir = regexp.MustCompile(`(?i)^(?:season|staffel|saison|sezon)[ ._-]*(\d{1,3})$`)
	specials  = regexp.MustCompile(`(?i)^specials?$`)
	resRe     = regexp.MustCompile(`(?i)\b(2160|1080|720|576|480)[pi]\b`)
	uhdRe     = regexp.MustCompile(`(?i)\b(4k|uhd)\b`)
	qualTok   = regexp.MustCompile(`(?i)\[((?:Bluray|Remux|WEBDL|WEBRip|HDTV|DVD|SDTV|Raw-HD|BR-DISK)[^\]]*)\]`)
	codecRe   = regexp.MustCompile(`(?i)\b(x265|h\.?265|hevc|x264|h\.?264|avc|av1|xvid|vc-?1|mpeg-?2)\b`)
	hdrRe     = regexp.MustCompile(`(?i)\b(hdr10\+?|hdr|dv|dovi|dolby[ .]?vision)\b`)
	groupRe   = regexp.MustCompile(`-([A-Za-z0-9]+)$`)
	sampleRe  = regexp.MustCompile(`(?i)(^|[ ._-])(sample|trailer|featurette|behind[ ._-]the[ ._-]scenes|deleted[ ._-]scenes?)([ ._-]|$)`)
	extrasDir = regexp.MustCompile(`(?i)^(extras?|featurettes?|samples?|trailers?|behind the scenes|deleted scenes|interviews|shorts|other)$`)
)

// Parse reads a path relative to a library root ("/" separated).
func Parse(rel string, series bool) Info {
	rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
	parts := strings.Split(rel, "/")
	file := parts[len(parts)-1]
	ext := strings.ToLower(path.Ext(file))
	base := strings.TrimSuffix(file, path.Ext(file))

	in := Info{Season: -1, Episode: -1, Container: strings.TrimPrefix(ext, ".")}
	in.Folder = parts[0]
	if len(parts) == 1 { // loose file directly in the root: the file is its own folder
		in.Folder = base
	}
	for i := 1; i < len(parts)-1; i++ {
		if extrasDir.MatchString(parts[i]) {
			in.Sample = true
		}
	}
	if sampleRe.MatchString(base) {
		in.Sample = true
	}

	// Ids: folder first, then the file name.
	for _, s := range []string{in.Folder, base} {
		if in.TMDB == 0 {
			if m := tmdbRe.FindStringSubmatch(s); m != nil {
				in.TMDB = extID(m[1])
			}
		}
		if in.IMDB == "" {
			if m := imdbRe.FindStringSubmatch(s); m != nil {
				in.IMDB = strings.ToLower(m[1])
			}
		}
		if in.TVDB == 0 {
			if m := tvdbRe.FindStringSubmatch(s); m != nil {
				in.TVDB = extID(m[1])
			}
		}
	}

	in.Title, in.Year = titleYear(in.Folder)

	if series {
		if m := seRe.FindStringSubmatch(base); m != nil {
			in.Season, _ = strconv.Atoi(m[1])
			in.Episode, _ = strconv.Atoi(m[2])
		} else if m := xRe.FindStringSubmatch(base); m != nil {
			in.Season, _ = strconv.Atoi(m[1])
			in.Episode, _ = strconv.Atoi(m[2])
		}
		if in.Season < 0 && len(parts) >= 3 {
			if m := seasonDir.FindStringSubmatch(parts[len(parts)-2]); m != nil {
				in.Season, _ = strconv.Atoi(m[1])
			} else if specials.MatchString(parts[len(parts)-2]) {
				in.Season = 0
			}
		}
	}

	// Quality
	if m := resRe.FindStringSubmatch(base); m != nil {
		in.Resolution, _ = strconv.Atoi(m[1])
	} else if uhdRe.MatchString(base) {
		in.Resolution = 2160
	}
	if m := qualTok.FindStringSubmatch(base); m != nil {
		in.Quality = strings.TrimSpace(m[1])
		if in.Resolution == 0 {
			if r := resRe.FindStringSubmatch(in.Quality); r != nil {
				in.Resolution, _ = strconv.Atoi(r[1])
			}
		}
	} else if in.Resolution > 0 {
		in.Quality = strconv.Itoa(in.Resolution) + "p"
	}
	if m := codecRe.FindStringSubmatch(base); m != nil {
		in.Codec = normCodec(m[1])
	}
	in.HDR = hdrRe.MatchString(base)
	// "…[x264]-GROUP": a dash directly before the last word (not " - Title").
	if m := groupRe.FindStringSubmatch(strings.TrimSpace(tagRe.ReplaceAllString(base, ""))); m != nil {
		in.Group = m[1]
	}
	return in
}

// extID is an id of TMDB or TVDB; 0 for a number neither can have (the
// library keeps them as 32 bits).
func extID(s string) int {
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil {
		return 0
	}
	return int(n)
}

// titleYear: "Inception (2010) {tmdb-27205}" -> "Inception", 2010; "Inception
// [2010] 4K" and "Inception (2010) 4K" are the same.
func titleYear(folder string) (string, int) {
	folder = boxedYear.ReplaceAllString(folder, " ($1)")
	s := strings.TrimSpace(tagRe.ReplaceAllString(folder, ""))
	year := 0
	if m := yearRe.FindStringSubmatchIndex(s); m != nil {
		year, _ = strconv.Atoi(s[m[2]:m[3]])
		s = strings.TrimSpace(s[:m[0]])
	} else {
		// scene style "Inception.2010.1080p…": title is everything before the
		// year; a title that is only a number ("1917") is not one
		padded := " " + s + " "
		for from := 0; ; {
			m := looseYear.FindStringSubmatchIndex(padded[from:])
			if m == nil {
				break
			}
			y, _ := strconv.Atoi(padded[from+m[2] : from+m[3]])
			// no film is of a later year than the next: "Harbour 2049" is a title
			if before := padded[:from+m[2]]; strings.Trim(before, " ._([-|:") != "" && y <= time.Now().Year()+1 {
				year = y
				s = strings.NewReplacer(".", " ", "_", " ").Replace(strings.TrimRight(before, " (["))
				break
			}
			from += m[3]
		}
	}
	return strings.TrimSpace(s), year
}

func normCodec(c string) string {
	c = strings.ToLower(strings.ReplaceAll(c, ".", ""))
	switch c {
	case "x265", "h265", "hevc":
		return "HEVC"
	case "x264", "h264", "avc":
		return "H.264"
	case "av1":
		return "AV1"
	case "xvid":
		return "XviD"
	}
	return strings.ToUpper(c)
}

// langPrefix is a playlist's language / country tag before a title
// ("EN - ", "DE: ", "|TR| ").
var langPrefix = regexp.MustCompile(`^(?:\|[A-Z]{2,4}\|\s*|[A-Z]{2,4}\s*[-:|]\s+)`)

// MovieName reads a playlist entry's name as a film: its title and year,
// without the language tag ("DE | Inception (2010)" → "Inception", 2010).
func MovieName(name string) (string, int) {
	t, y := titleYear(langPrefix.ReplaceAllString(strings.TrimSpace(name), ""))
	t = strings.Trim(t, " -._|:")
	if t == "" {
		return strings.TrimSpace(name), y
	}
	return t, y
}

// Episode is a series episode read from a playlist name.
type Episode struct {
	Show    string // the series, without its year and language tag
	Year    int
	Season  int
	Episode int
	Last    int    // the last episode in the file ("S01E01E02" = 2); 0 = Episode is the only one
	Title   string // the episode's own title after the marker ("" = none)
	// Loose: the marker was "1x02" or a bare "E05" – a film title may have one too ("Show 2x04" is
	// a series, "Mission 1x10" may not be), so it needs another sign of a series.
	Loose bool
}

// Numbers are the episodes in the file: one, or "S01E01E02" and
// "S01E01-E03" all from the first to the last.
func (ep Episode) Numbers() []int {
	out := []int{ep.Episode}
	for n := ep.Episode + 1; n <= ep.Last; n++ {
		out = append(out, n)
	}
	return out
}

// maxPerFile: more episodes in one file are another number ("S01E01-720").
const maxPerFile = 10

// lastEpisode reads what follows an episode's marker: "E02", "-E02", "-02"
// say that the file goes on to that episode. It returns the last one (0 =
// only the first) and the length of what it read.
func lastEpisode(rest string, first int) (last, length int) {
	prev := first
	for {
		m := andRe.FindStringSubmatchIndex(rest[length:])
		if m == nil {
			return last, length
		}
		n, end := firstNum(rest[length:], m[2:6]), length+m[1]
		if n <= prev || n-first >= maxPerFile || !markerEnds(rest[end:]) {
			return last, length
		}
		last, prev, length = n, n, end
	}
}

// markerEnds: the number before s is over, or the next episode follows at once ("E02E03").
func markerEnds(s string) bool {
	if s == "" {
		return true
	}
	c := s[0] | 0x20
	if c == 'e' && len(s) > 1 && s[1] >= '0' && s[1] <= '9' {
		return true
	}
	return !(c >= 'a' && c <= 'z' || s[0] >= '0' && s[0] <= '9')
}

// EpisodeName reads a playlist entry's name such as "EN - Show (2019) S01 E02",
// "Show 1x02 - Pilot", "Show T01E05", "Show 2. Staffel 5. Folge" or "Show E05"
// (season 1); ok is false without a
// season/episode marker or a series name before it.
func EpisodeName(name string) (Episode, bool) {
	var ep Episode
	var start, end int
	switch {
	case seRe.MatchString(name):
		loc := seRe.FindStringSubmatchIndex(name)
		ep.Season, ep.Episode = num(name, loc[2], loc[3]), num(name, loc[4], loc[5])
		start, end = loc[0], loc[1]
	case ordinalRe.MatchString(name):
		loc := ordinalRe.FindStringSubmatchIndex(name)
		ep.Season, ep.Episode = num(name, loc[2], loc[3]), num(name, loc[4], loc[5])
		start, end = loc[0], loc[1]
	case wordRe.MatchString(name):
		loc := wordRe.FindStringSubmatchIndex(name)
		ep.Season = firstNum(name, loc[2:6])
		ep.Episode = firstNum(name, loc[6:12])
		start, end = loc[0], loc[1]
	case xRe.MatchString(name):
		loc := xRe.FindStringSubmatchIndex(name)
		ep.Season, ep.Episode = num(name, loc[2], loc[3]), num(name, loc[4], loc[5])
		start, end = loc[0], loc[1]
		ep.Loose = true
	case tRe.MatchString(name):
		loc := tRe.FindStringSubmatchIndex(name)
		ep.Season, ep.Episode = num(name, loc[2], loc[3]), num(name, loc[4], loc[5])
		start, end = loc[0], loc[1]
	case bareRe.MatchString(name) && !seasonish.MatchString(name):
		loc := bareRe.FindStringSubmatchIndex(name)
		ep.Season, ep.Episode = 1, num(name, loc[2], loc[3])
		start, end = loc[0], loc[1]
		ep.Loose = true
	default:
		return Episode{}, false
	}
	last, n := lastEpisode(name[end:], ep.Episode)
	ep.Last, end = last, end+n
	show := strings.Trim(name[:start], " -._|:")
	show = langPrefix.ReplaceAllString(show, "")
	if !strings.Contains(show, " ") {
		show = strings.NewReplacer(".", " ", "_", " ").Replace(show) // scene style "Show.Name"
	}
	ep.Show, ep.Year = titleYear(show)
	ep.Show = strings.Trim(ep.Show, " -._|:")
	ep.Title = strings.Trim(name[end:], " -._|:")
	if ep.Show == "" {
		return Episode{}, false
	}
	return ep, true
}

func num(s string, from, to int) int {
	n, _ := strconv.Atoi(s[from:to])
	return n
}

// firstNum is the first matched group of the (from, to) pairs in loc.
func firstNum(s string, loc []int) int {
	for i := 0; i+1 < len(loc); i += 2 {
		if loc[i] >= 0 {
			return num(s, loc[i], loc[i+1])
		}
	}
	return 0
}
