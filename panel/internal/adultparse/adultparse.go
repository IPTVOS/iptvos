// Package adultparse reads the names of XXX releases (no TMDB covers them):
//
//	Studio.26.11.01.Performer.Name.Scene.Title.XXX.1080p.MP4-GRP   a scene
//	Movie.Title.29.XXX.720p.WEB-DL.x264                            a movie
//
// and refuses what must never enter a library: a name cannot prove anyone's
// age, so anything that suggests a minor is blocked. That list is not a
// setting.
package adultparse

import (
	"hash/fnv"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type Kind string

const (
	Unknown Kind = ""      // not recognised: for review, not indexed as a title
	Scene   Kind = "scene" // of a studio, on a date
	Movie   Kind = "movie"
	Skip    Kind = "skip" // picture sets and packs: never taken
)

type Release struct {
	Kind    Kind
	Blocked string // the word that blocked it ("" = fine)
	Studio  string // scene: "Studio Name"
	Date    time.Time
	Title   string
	Year    int
}

var (
	sceneRe   = regexp.MustCompile(`^([A-Za-z0-9]{2,})[._ ](\d{2})[._ ](\d{2})[._ ](\d{2})(?:[._ ](.*))?$`)
	xxxRe     = regexp.MustCompile(`(?i)(^|[._ -])XXX([._ -]|$)`)
	cutRe     = regexp.MustCompile(`(?i)[._ -](?:XXX|2160p|1080p|720p|576p|480p|4k|uhd|web-?dl|webrip|bluray|dvdrip|mp4|x264|x265|h\.?264|h\.?265|hevc)([._ -]|$)`)
	yearRe    = regexp.MustCompile(`[._ (]((?:19|20)\d{2})\)?$`)
	skipRe    = regexp.MustCompile(`(?i)(^|[._ -])(imagesets?|images?|pics?|photos?|pack|megapack|siterip)([._ -]|$)`)
	separator = regexp.MustCompile(`[._]+`)
	spaces    = regexp.MustCompile(`\s+`)
	wordRe    = regexp.MustCompile(`[A-Za-z]+`)
)

// blockedWords: a word starting with one of these blocks the release, also
// inside a run-together name (StudioTeens -> studio, teens).
var blockedWords = []string{"teen", "young", "underage", "minor", "child", "kid", "preteen", "schoolgirl", "schoolboy", "lolita", "loli", "shota", "jailbait", "pthc", "incest", "babysit", "barely", "virgin", "juvenile", "pubescent"}

// agePattern: a stated age under 18 ("16yo", "15 years old").
var agePattern = regexp.MustCompile(`(?i)(^|[^0-9])(?:[0-9]|1[0-7])[._ -]?(?:yo|y\.o|yrs?|years?)([^a-z]|$)`)

// Block returns the word that blocks a release name ("" = none).
func Block(name string) string {
	if m := agePattern.FindString(name); m != "" {
		return strings.Trim(m, "._- ")
	}
	words := blockedWords
	for _, chunk := range wordRe.FindAllString(name, -1) {
		for _, word := range splitCamel(chunk) {
			w := strings.ToLower(word)
			for _, b := range words {
				if strings.HasPrefix(w, b) {
					return b
				}
			}
		}
		// a run-together name in one case ("bestteens")
		low := strings.ToLower(chunk)
		for _, b := range words {
			if (len(b) >= 5 || (b == "teen" && len(low) >= 8)) && strings.Contains(low, b) {
				return b
			}
		}
	}
	return ""
}

// splitCamel: "BigStudioTV" -> Big, Studio, TV.
func splitCamel(s string) []string {
	var out []string
	r := []rune(s)
	start := 0
	for i := 1; i < len(r); i++ {
		if unicode.IsUpper(r[i]) && (!unicode.IsUpper(r[i-1]) || (i+1 < len(r) && !unicode.IsUpper(r[i+1]))) {
			out = append(out, string(r[start:i]))
			start = i
		}
	}
	return append(out, string(r[start:]))
}

func clean(s string) string {
	s = separator.ReplaceAllString(s, " ")
	return strings.TrimSpace(spaces.ReplaceAllString(s, " "))
}

// beforeTags: the name up to XXX or the first technical word.
func beforeTags(s string) string {
	if loc := cutRe.FindStringIndex(s); loc != nil {
		return s[:loc[0]]
	}
	return s
}

// Parse reads a release name without a file extension.
func Parse(name string) Release {
	name = strings.TrimSpace(name)
	r := Release{Blocked: Block(name)}
	if skipRe.MatchString(name) {
		r.Kind = Skip
		return r
	}
	if m := sceneRe.FindStringSubmatch(name); m != nil {
		yy, _ := strconv.Atoi(m[2])
		mm, _ := strconv.Atoi(m[3])
		dd, _ := strconv.Atoi(m[4])
		d := time.Date(2000+yy, time.Month(mm), dd, 0, 0, 0, 0, time.UTC)
		if mm >= 1 && mm <= 12 && dd >= 1 && dd <= 31 && d.Day() == dd {
			r.Kind, r.Date, r.Year = Scene, d, d.Year()
			r.Studio = strings.Join(splitCamel(m[1]), " ")
			r.Title = clean(beforeTags("." + m[5]))
			return r
		}
	}
	if xxxRe.MatchString(name) {
		t := beforeTags(name)
		if m := yearRe.FindStringSubmatch(t); m != nil {
			r.Year, _ = strconv.Atoi(m[1])
			t = t[:len(t)-len(m[0])]
		}
		if r.Title = clean(t); r.Title != "" {
			r.Kind = Movie
		}
	}
	return r
}

// SeriesSep stands between a studio and a series of it ("Studio - Mind Games").
const SeriesSep = " - "

// markerRe: "Mind Games Episode 1", "Mind Games - Part 2".
var markerRe = regexp.MustCompile(`(?i)^(.+?)[\s-]+(?:episode|ep|part|pt|chapter|chap)\.?\s*0*(\d{1,3})(?:\s|$)`)

// Series: the series a scene belongs to and its part, always 1 or more ("" = a scene on its own).
func (r Release) Series() (string, int) {
	if m := markerRe.FindStringSubmatch(r.Title); m != nil {
		part, _ := strconv.Atoi(m[2])
		if part > 0 {
			return strings.TrimRight(m[1], " -"), part
		}
	}
	return "", 0
}

// Slot: where a scene goes in the library: under its series when it has one
// (numbered parts as season 1), else under its studio by date.
func (r Release) Slot() (folder string, season, episode int) {
	if name, part := r.Series(); name != "" {
		return r.Studio + SeriesSep + name, 1, part
	}
	season, episode = r.EpisodeNumbers()
	return r.Studio, season, episode
}

// EpisodeNumbers: a scene as a series episode – the year as the season, month
// and day as the number, two more digits apart scenes of the same day.
func (r Release) EpisodeNumbers() (season, episode int) {
	h := 0
	for _, c := range strings.ToLower(r.Title) {
		h = (h*31 + int(c)) % 100
	}
	return r.Date.Year(), (int(r.Date.Month())*100+r.Date.Day())*100 + h
}

// StudioID stands in for a TMDB id: a studio is not on TMDB, but in the
// library it is a series like any other. Always negative.
func StudioID(studio string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(Normal(studio)))
	return -int(h.Sum32()>>1) - 1
}

// Normal: a name for comparing, letters and digits only ("Studio Name" = "StudioName").
func Normal(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}
