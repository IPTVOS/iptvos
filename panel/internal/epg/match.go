package epg

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/IPTVOS/iptvos/panel/internal/names"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// The second matcher. A channel the exact keys (channelKeys, streamKeys) find
// no guide for is read word by word here, with a small table of rules, and
// ends in one of three ways: sure (linked like an exact match), unsure (a
// suggestion a person decides on, with the reason in words) or nothing. In
// doubt it is unsure, never sure: a wrong guide is worse than none.
//
// What the rules know:
//   - quality and codec words say nothing about the channel (dropWords);
//     UHD is a channel of its own, as it is for the exact keys;
//   - words written two ways are one word (sameWords: "one"/"1", "&"/"and"/
//     "und"), and glued words are the words apart ("SampleSport1");
//   - a feed is the same channel at another time or for another region
//     ("+1", East/West): never sure, and two different feeds never match;
//   - numbered siblings are different channels: "Sport 1" is never "Sport 2";
//     a number only one of the two has is unsure;
//   - a local station of the USA or Canada is known by its call sign;
//   - a country is never crossed: where both name one, it is the same one.

// Why a guide channel was found (MatchReason…; the panel has a sentence for each).
const (
	WhySpelling  = "spelling" // sure: the same words, written differently
	WhyCallSign  = "callsign" // sure: the same call sign, marked as one
	WhyHand      = "hand"     // sure: chosen by hand for a channel of this name before
	WhyFeed      = "feed"     // the same channel, another feed
	WhyUHD       = "uhd"      // the same channel, one of them in UHD
	WhySign      = "sign"     // the name holds the call sign of this station
	WhyCountry   = "country"  // the same name, one of them without a country
	WhyNumber    = "number"   // the same name, one of them with a number
	WhyBare      = "bare"     // the name is only a number: many channels are called so
	WhyPrefix    = "prefix"   // the same name without the word the channel's name begins with
	WhyOther     = "other"    // chosen by hand for a channel of this name in another country
	scoreSure    = 100
	scoreFeed    = 80
	scoreUHD     = 75
	scoreSign    = 70
	scoreCountry = 60
	scoreNumber  = 50
	scoreBare    = 45
	scorePrefix  = 40
	scoreOther   = 55
)

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var (
	// dropWords: how a channel is sent, not which one it is.
	dropWords = wordSet("hd fhd sd hq lq hevc h265 h264 x265 x264 avc raw fps backup multi")
	uhdWords  = wordSet("uhd 4k 8k")
	// fillerWords: as names.Variants drops them.
	fillerWords = wordSet("the tv television channel network ch")
	// sameWords: one word for what is written two ways.
	sameWords = map[string]string{
		"und": "and", "one": "1", "two": "2", "three": "3", "four": "4", "five": "5",
		"six": "6", "seven": "7", "eight": "8", "nine": "9", "ten": "10", "eins": "1", "zwei": "2", "drei": "3",
		"uno": "1", "due": "2", "dos": "2", "tre": "3", "tres": "3", "deux": "2", "trois": "3", "ii": "2", "iii": "3",
	}
	// feedWords: a regional feed when it is the last word of a name. The
	// Pacific feed of a channel is its West feed.
	feedWords = map[string]string{
		"east": "east", "west": "west", "pacific": "west", "central": "central", "mountain": "mountain",
		"north": "north", "south": "south", "atlantic": "atlantic",
	}
	techRe   = regexp.MustCompile(`^(\d{3,4}[pi]|\d{2}fps)$`) // 1080p, 50fps
	copyRe   = regexp.MustCompile(`\(\d+\)`)                  // "(2)": a second source of the same channel
	shiftsRe = regexp.MustCompile(`\+\s?(\d{1,2})\b`)
	countRe  = regexp.MustCompile(`^[a-z]{2}$`)

	// Call signs: K or W and two or three letters in the USA, C and three
	// letters in Canada. Marked: in brackets, or with a station's ending.
	// The digit after the ending is a station of its own (its second, third
	// programme): it stays part of the sign.
	signMarked = regexp.MustCompile(`\(((?:[KW][A-Z]{2,3}|C[BFHIJK][A-Z]{2}))(?:-(?:DT|TV|HD|LD|CD|LP)(\d?))?\)|\b((?:[KW][A-Z]{2,3}|C[BFHIJK][A-Z]{2}))-?(?:DT|TV|LD|CD|LP)(\d?)\b`)
	signAlone  = regexp.MustCompile(`^(?:[KW][A-Z]{2,3}|C[BFHIJK][A-Z]{2})$`)
	signWord   = regexp.MustCompile(`\b(?:[KW][A-Z]{2,3}|C[BFHIJK][A-Z]{2})\b`)
)

// read is a name as the rules see it.
type read struct {
	key   string // its words glued, numbers among them
	base  string // the same without the numbers
	nums  string // its numbers
	fill  string // the filler words it has ("tv", "channel"), in order
	feed  string // "+1", "west"; "": the main feed
	uhd   bool
	sign  string   // a marked call sign, in lower case
	signs []string // every word that could be one
}

// readName reads a name without its country prefix.
func readName(name string) read {
	var r read
	if r.sign = stationSign(name); r.sign != "" { // ("-DT1" is the main station)
	} else if s := strings.TrimSpace(name); signAlone.MatchString(s) {
		r.sign = strings.ToLower(s)
	}
	for _, s := range signWord.FindAllString(strings.ToUpper(name), 4) {
		r.signs = append(r.signs, strings.ToLower(s))
	}
	s := copyRe.ReplaceAllString(names.Fold(name), " ")
	if m := shiftsRe.FindStringSubmatch(s); m != nil {
		r.feed = "+" + strings.TrimLeft(m[1], "0")
		s = shiftsRe.ReplaceAllString(s, " ")
	}
	s = strings.ReplaceAll(s, "&", " and ")
	var words, all []string
	for _, w := range strings.FieldsFunc(s, func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) && !unicode.IsMark(c) }) {
		switch {
		case uhdWords[w]:
			r.uhd = true
			continue
		case dropWords[w] || techRe.MatchString(w):
			continue
		}
		for _, part := range splitDigits(w) { // "sport1" is "sport 1"
			if same, ok := sameWords[part]; ok {
				part = same
			}
			all = append(all, part)
			if fillerWords[part] {
				r.fill += part + " "
			} else {
				words = append(words, part)
			}
		}
	}
	if len(words) == 0 { // "The Channel": nothing but filler words is a name too
		words, r.fill = all, ""
	}
	if n := len(words); n > 1 && r.feed == "" {
		if f, ok := feedWords[words[n-1]]; ok {
			r.feed, words = f, words[:n-1]
		}
	}
	for _, w := range words {
		r.key += w
		if w[0] >= '0' && w[0] <= '9' {
			r.nums += w + " "
		} else {
			r.base += w
		}
	}
	return r
}

// splitDigits parts a word where letters and digits meet.
func splitDigits(w string) []string {
	var out []string
	start := 0
	digit := func(i int) bool { return w[i] >= '0' && w[i] <= '9' }
	for i := 1; i < len(w); i++ {
		if w[i] < 0x80 && w[i-1] < 0x80 && digit(i) != digit(i-1) {
			out = append(out, w[start:i])
			start = i
		}
	}
	return append(out, w[start:])
}

// nameCountry reads what a channel's name begins with ("DE: …", "us | …"):
// its country and the name without it. A prefix that is a language is cut
// off as well; one that says how the channel is sent ("4K: …") is a word of
// the name. Any other ("VIP: …", a provider's own section or a brand) is
// returned as tag: it may be a part of the name, so the name without it is
// never a sure match.
func nameCountry(name string) (country, tag, rest string) {
	prefix, _ := names.Split(name)
	if prefix == "" {
		return "", "", name
	}
	if i := strings.IndexAny(name, ":|"); i >= 0 {
		rest = name[i+1:]
	}
	if prefix == "gb" {
		prefix = "uk"
	}
	switch {
	case countRe.MatchString(prefix) && (packOf[prefix] != "" || prefix == "uk"):
		return prefix, "", rest
	case countRe.MatchString(prefix) && vodparse.ShortLanguage(prefix) == prefix:
		return "", "", rest
	case dropWords[prefix] || uhdWords[prefix]:
		return "", "", prefix + " " + rest
	}
	return "", prefix, rest
}

// candidate is a guide channel as the rules see it.
type candidate struct {
	ch      store.EPGChannel
	country string
	read
}

// matcher finds guide channels by the rules: lookups in maps, whatever the
// number of channels.
type matcher struct {
	byKey  map[string][]*candidate // by read.key
	byBase map[string][]*candidate // by read.base
	bySign map[string]*candidate   // "us:wxyz": the local stations
}

// newMatcher reads the guide channels, the best source first.
func newMatcher(chans []store.EPGChannel) *matcher {
	m := &matcher{byKey: map[string][]*candidate{}, byBase: map[string][]*candidate{}, bySign: map[string]*candidate{}}
	seen := map[string]bool{}
	for _, ch := range chans {
		if seen[ch.ChannelID] { // the same id in a second source: the same guide
			continue
		}
		seen[ch.ChannelID] = true
		c := &candidate{ch: ch, country: countryOf(ch.ChannelID), read: readName(ch.Name)}
		asName := strings.ReplaceAll(ch.ChannelID, ".", " ")
		c.uhd = c.uhd || names.IsUHD(asName)
		// a station of the guide: its name or id marks the sign ("WXYZ-DT",
		// "Local 7 (WXYZ)"); a word of four letters alone may be any channel
		c.sign = stationSign(ch.Name)
		if i := strings.LastIndex(ch.ChannelID, "."); c.sign == "" && i > 0 {
			c.sign = stationSign(ch.ChannelID[:i])
		}
		if c.sign != "" && (c.country == "us" || c.country == "ca") {
			if k := c.country + ":" + c.sign; m.bySign[k] == nil {
				m.bySign[k] = c
			}
		}
		if c.key == "" {
			continue
		}
		m.byKey[c.key] = append(m.byKey[c.key], c)
		if c.base != "" && c.base != c.key {
			m.byBase[c.base] = append(m.byBase[c.base], c)
		}
	}
	return m
}

// stationSign is the call sign a name marks as one (in brackets, or with a
// station's ending), with the digit of a station's further programme
// ("wxyz", "wxyz2").
func stationSign(name string) string {
	m := signMarked.FindStringSubmatch(name)
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1]+m[3]) + strings.TrimLeft(m[2]+m[4], "01")
}

// Match is what the rules found for a channel.
type Match struct {
	Channel store.EPGChannel
	Sure    bool
	Why     string
	Score   int
}

// match looks for the guide of a channel by its name; country: the one its
// EPG id names when its name names none. refused: a guide channel a person
// ruled out for this name.
func (m *matcher) match(name, country string, refused func(channelID string) bool) (Match, bool) {
	prefix, tag, rest := nameCountry(name)
	if prefix != "" && country != "" && prefix != country {
		return Match{}, false // the name and the id name two countries: no guess
	}
	if prefix != "" {
		country = prefix
	}
	if tag == "" {
		return m.find(rest, country, refused)
	}
	// "ZORB: Sport 1": the first word may be the channel's brand. With it the
	// name is read like any other; without it a match is a suggestion.
	if got, ok := m.find(tag+" "+rest, country, refused); ok {
		return got, true
	}
	got, ok := m.find(rest, country, refused)
	if ok {
		got.Sure, got.Why, got.Score = false, WhyPrefix, scorePrefix
	}
	return got, ok
}

// find is match for a name without its prefix.
func (m *matcher) find(rest, country string, refused func(channelID string) bool) (Match, bool) {
	r := readName(rest)
	if r.key == "" {
		return Match{}, false
	}
	var best Match
	take := func(c *candidate, sure bool, why string, score int) {
		if score > best.Score {
			best = Match{Channel: c.ch, Sure: sure, Why: why, Score: score}
		}
	}
	// may: never another country, never what a person ruled out
	may := func(c *candidate) bool {
		return (country == "" || c.country == "" || c.country == country) && !refused(c.ch.ChannelID)
	}
	feeds := func(c *candidate) (same, one bool) { // the same feed; or one of them is the main feed
		return c.feed == r.feed, c.feed == "" || r.feed == ""
	}
	elsewhere := map[string]*candidate{} // by country: the same name where one of the two names no country
	for _, c := range m.byKey[r.key] {
		if !may(c) {
			continue
		}
		sameFeed, mainFeed := feeds(c)
		switch {
		case !sameFeed && !mainFeed: // East is never West, +1 never +2
		case r.base == "":
			// only a number ("TV 1", "One", "5"): in every country several
			// channels are called so. With the same words around it, or with
			// none on one side, it is a suggestion; "TV 1" is not "The 1".
			if c.country == country && sameFeed && c.uhd == r.uhd && (c.fill == r.fill || c.fill == "" || r.fill == "") {
				take(c, false, WhyBare, scoreBare)
			}
		case c.country != country:
			if sameFeed && c.uhd == r.uhd && elsewhere[c.country] == nil {
				elsewhere[c.country] = c
			}
		case sameFeed && c.uhd == r.uhd:
			take(c, true, WhySpelling, scoreSure)
		case sameFeed:
			take(c, false, WhyUHD, scoreUHD)
		case c.uhd == r.uhd:
			take(c, false, WhyFeed, scoreFeed)
		}
	}
	if len(elsewhere) == 1 { // in two countries: nobody can tell which
		for _, c := range elsewhere {
			take(c, false, WhyCountry, scoreCountry)
		}
	}
	if country == "us" || country == "ca" {
		if c := m.bySign[country+":"+r.sign]; r.sign != "" && c != nil && may(c) {
			take(c, true, WhyCallSign, scoreSure)
		}
		for _, s := range r.signs {
			if c := m.bySign[country+":"+s]; r.sign == "" && c != nil && may(c) {
				take(c, false, WhySign, scoreSign)
			}
		}
	}
	// A number only one of the two has: "Sample Sport" and "Sample Sport 1".
	// Where the guide has several numbers of the name, nobody can tell which.
	var numbered []*candidate
	if r.nums == "" {
		numbered = m.byBase[r.key]
	} else if r.base != "" && r.base != r.key {
		for _, c := range m.byKey[r.base] {
			if c.nums == "" {
				numbered = append(numbered, c)
			}
		}
	}
	var only *candidate
	for _, c := range numbered {
		if sameFeed, _ := feeds(c); !may(c) || c.country != country || !sameFeed || c.uhd != r.uhd {
			continue
		}
		if only != nil && only.key != c.key {
			only = nil
			break
		}
		if only == nil {
			only = c
		}
	}
	if only != nil {
		take(only, false, WhyNumber, scoreNumber)
	}
	return best, best.Score > 0
}
