// Package epg imports XMLTV guides from any number of sources (free or paid),
// maps them to channels and serves them to players (xmltv.php, short EPG).
package epg

import (
	"bufio"
	"compress/gzip"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// zoneNames are the time zones guides name instead of a number: those of the
// XMLTV and mail standards and the European ones, in minutes east of UTC.
var zoneNames = map[string]int{
	"Z": 0, "UT": 0, "UTC": 0, "GMT": 0, "WET": 0,
	"BST": 60, "WEST": 60, "CET": 60, "MEZ": 60,
	"CEST": 120, "MESZ": 120, "EET": 120, "EEST": 180, "MSK": 180, "TRT": 180,
	"EST": -300, "EDT": -240, "CST": -360, "CDT": -300, "MST": -420, "MDT": -360, "PST": -480, "PDT": -420,
}

// xmltvZone reads a time zone: "+0200", "+02:00", "+02", a name of zoneNames
// or "UTC+2". Minutes east of UTC; false: not known.
func xmltvZone(z string) (int, bool) {
	z = strings.ToUpper(strings.TrimSpace(z))
	if off, ok := zoneNames[z]; ok {
		return off, true
	}
	for _, p := range []string{"UTC", "GMT"} {
		z = strings.TrimSpace(strings.TrimPrefix(z, p))
	}
	if len(z) < 2 || (z[0] != '+' && z[0] != '-') {
		return 0, false
	}
	hh, mm, colon := strings.Cut(z[1:], ":")
	if !colon && len(hh) > 2 {
		hh, mm = hh[:len(hh)-2], hh[len(hh)-2:]
	}
	h, err := strconv.ParseUint(hh, 10, 8)
	m := uint64(0)
	if err == nil && mm != "" {
		if len(mm) != 2 {
			return 0, false
		}
		m, err = strconv.ParseUint(mm, 10, 8)
	}
	if err != nil || len(hh) > 2 || h > 14 || m > 59 || (colon && mm == "") {
		return 0, false
	}
	off := int(h*60 + m)
	if z[0] == '-' {
		off = -off
	}
	return off, off >= -12*60 && off <= 14*60 // no place on earth is further from UTC
}

var errTime = errors.New("not a time")

// zones reads the times of one guide.
type zones struct {
	seen map[string]*time.Location // nil: not known
	// named is the first zone that shifts times and is not written "+0200":
	// panels before 2.0.4 read such times as UTC (Parsed.Zone).
	named string
	// unknown is the first one the panel does not know (Parsed.Unknown).
	unknown string
}

func newZones() *zones { return &zones{seen: map[string]*time.Location{}} }

// zone finds a time zone: a number, a name of zoneNames, one of the tz
// database ("Europe/Berlin"), or something that begins with one of these
// ("+0100 CET"). nil: not known.
func (z *zones) zone(name string) *time.Location {
	if loc, ok := z.seen[name]; ok {
		return loc
	}
	var loc *time.Location
	try := []string{name}
	if first, _, more := strings.Cut(name, " "); more {
		try = append(try, first)
	}
	for _, s := range try {
		if off, ok := xmltvZone(s); ok {
			loc = time.FixedZone("", off*60)
			break
		}
		if s != "Local" && len(s) <= 64 {
			if l, err := time.LoadLocation(s); err == nil {
				loc = l
				break
			}
		}
	}
	if len(z.seen) < 1000 { // a guide has one or two
		z.seen[strings.Clone(name)] = loc
	}
	return loc
}

// time parses "20261005203000 +0200" (seconds optional, with or without the
// space, with a fraction of a second or not) into the clock time it names and
// its zone. A time without a zone is UTC, as the XMLTV standard says; loc nil:
// its zone is not known.
func (z *zones) time(s string) (clock time.Time, loc *time.Location, err error) {
	s = strings.TrimSpace(s)
	digits := func(s string) int {
		n := 0
		for n < len(s) && s[n] >= '0' && s[n] <= '9' {
			n++
		}
		return n
	}
	n := digits(s)
	stamp, rest := s[:n], s[n:]
	layout := "20060102150405"
	switch {
	case n > 14:
		stamp = stamp[:14]
	case n == 12:
		layout = "200601021504"
	case n != 14:
		return time.Time{}, nil, errTime
	}
	if rest != "" && (rest[0] == '.' || rest[0] == ',') {
		rest = rest[1+digits(rest[1:]):]
	}
	clock, err = time.Parse(layout, stamp)
	if err != nil {
		return time.Time{}, nil, errTime
	}
	name := strings.TrimSpace(rest)
	if name == "" {
		return clock, time.UTC, nil
	}
	if loc = z.zone(name); loc == nil {
		if z.unknown == "" {
			z.unknown = clip(name, 64)
		}
		return clock, nil, nil
	}
	if z.named == "" && !in(clock, loc).Equal(clock) {
		_, before, _ := strings.Cut(s, " ")
		if _, err := time.Parse("-0700", strings.TrimSpace(before)); err != nil {
			z.named = clip(name, 64)
		}
	}
	return clock, loc, nil
}

// in is a clock time in a zone (nil: not known, UTC).
func in(t time.Time, loc *time.Location) time.Time {
	if loc == nil {
		return t
	}
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, loc).UTC()
}

// maxLength: a stop further from its start than this was not meant so.
const maxLength = 24 * time.Hour

// span reads a programme's start and stop. A stop that is missing, not a time
// or not after the start gives 30 minutes and open (the import lets it run
// until the channel's next programme). When the zone of only one of the
// two is known, the stop counts in the zone of the start.
func (z *zones) span(from, to string) (start, stop time.Time, open bool, err error) {
	clock, loc, err := z.time(from)
	if err != nil {
		return start, stop, false, err
	}
	start = in(clock, loc)
	end, endLoc, err := z.time(to)
	if err == nil {
		if stop = in(end, endLoc); (loc == nil) != (endLoc == nil) {
			if stop = in(end, loc); stop.Sub(start) > maxLength {
				stop = start
			}
		}
	}
	if err != nil || !stop.After(start) {
		return start, start.Add(30 * time.Minute), true, nil
	}
	return start, stop, false, nil
}

type xChannel struct {
	ID    string   `xml:"id,attr"`
	Names []string `xml:"display-name"`
	Icon  struct {
		Src string `xml:"src,attr"`
	} `xml:"icon"`
}

type xProgramme struct {
	Start    string   `xml:"start,attr"`
	Stop     string   `xml:"stop,attr"`
	Channel  string   `xml:"channel,attr"`
	Titles   []xText  `xml:"title"`
	Subs     []xText  `xml:"sub-title"`
	Descs    []xText  `xml:"desc"`
	Category []string `xml:"category"`
	Episodes []struct {
		System string `xml:"system,attr"`
		Value  string `xml:",chardata"`
	} `xml:"episode-num"`
	New        *struct{} `xml:"new"`
	Premiere   *struct{} `xml:"premiere"`
	Previously *struct{} `xml:"previously-shown"`
}

var onscreenEpisode = regexp.MustCompile(`(?i)\bs(?:eason)?\s*(\d{1,3})\s*[.,:-]?\s*e(?:p(?:isode)?)?\s*(\d{1,4})\b`)

// episode is the season and number a programme names (0: not named): the
// xmltv_ns form counts from zero ("1.4." is season 2, episode 5), the
// onscreen form is what a viewer reads ("S02E05").
func (p xProgramme) episode() (season, number int) {
	for _, e := range p.Episodes {
		v := strings.TrimSpace(e.Value)
		switch e.System {
		case "xmltv_ns":
			parts := strings.Split(v, ".")
			if len(parts) < 2 {
				continue
			}
			n := func(s string) int { // "4/12": the fourth of twelve
				s, _, _ = strings.Cut(strings.TrimSpace(s), "/")
				v, err := strconv.Atoi(strings.TrimSpace(s))
				if err != nil || v < 0 || v > 9998 {
					return -1
				}
				return v
			}
			if ep := n(parts[1]); ep >= 0 {
				return min(n(parts[0])+1, 999), ep + 1
			}
		case "onscreen", "":
			if m := onscreenEpisode.FindStringSubmatch(v); m != nil {
				season, _ = strconv.Atoi(m[1])
				number, _ = strconv.Atoi(m[2])
			}
		}
	}
	return season, number
}

// shown tells whether the guide calls the programme new or a repeat.
func (p xProgramme) shown() int {
	switch {
	case p.Previously != nil:
		return store.EPGRepeat
	case p.New != nil || p.Premiere != nil:
		return store.EPGNew
	}
	return 0
}

// xText is a text of a programme and the language the guide says it is in.
type xText struct {
	Lang  string `xml:"lang,attr"`
	Value string `xml:",chardata"`
}

func first[T string | xText](v []T) string {
	for _, e := range v {
		s := ""
		switch e := any(e).(type) {
		case string:
			s = e
		case xText:
			s = e.Value
		}
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

// textIn is the first text in a language ("" = there is none).
func textIn(v []xText, lang string) string {
	for _, e := range v {
		if vodparse.ShortLanguage(e.Lang) == lang {
			if s := strings.TrimSpace(e.Value); s != "" {
				return s
			}
		}
	}
	return ""
}

// texts are a programme's texts in the languages kept, when the guide gives
// it in several: a programme in one language has its first title and
// nothing else, as before.
func (p *xProgramme) texts(keep []string) []store.EPGText {
	if len(keep) == 0 || len(p.Titles)+len(p.Descs) < 2 {
		return nil
	}
	one, several := "", false
	for _, v := range [][]xText{p.Titles, p.Descs} {
		for _, e := range v {
			if l := vodparse.ShortLanguage(e.Lang); l != "" && one == "" {
				one = l
			} else if l != "" && l != one {
				several = true
			}
		}
	}
	if !several {
		return nil
	}
	var out []store.EPGText
	for _, l := range keep {
		t := store.EPGText{Lang: l, Title: clip(textIn(p.Titles, l), 500), SubTitle: clip(textIn(p.Subs, l), 500), Description: clip(textIn(p.Descs, l), 4000)}
		if t.Title != "" || t.Description != "" {
			out = append(out, t)
		}
	}
	return out
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// cut on a rune boundary
	for n > 0 && !utf8Start(s[n]) {
		n--
	}
	return s[:n]
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// ErrTooLarge: a guide past maxGuide (as downloaded) or maxUnpacked (as XML).
// The import fails with it and the guide before stays – a guide is never cut
// off at a limit without a word.
var ErrTooLarge = errors.New("the guide is too large")

// ErrNoProgrammes: a guide without a programme from now on.
var ErrNoProgrammes = errors.New("the guide contains no programmes from now on")

// Parsed tells how a guide was read.
type Parsed struct {
	// Damage is why the guide could not be read to its end, or its characters
	// not as what it says they are (ErrCharset); nil = it is whole.
	Damage error
	// Zone is the first zone that shifts times and is not written as "+0200"
	// ("CET", "Europe/Berlin", "+02:00"), Unknown the first the panel does not
	// know: those times are read as UTC. "" = there is none.
	Zone, Unknown string
}

// parseBatch: the programmes ParseEach hands over at a time. The memory an
// import needs follows this number, not the size of the guide.
const parseBatch = 5000

// capReader reads up to left bytes of r and fails with ErrTooLarge past them.
type capReader struct {
	r    io.Reader
	left int64
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.left < 0 {
		return 0, ErrTooLarge
	}
	n, err := c.r.Read(p)
	if c.left -= int64(n); c.left < 0 {
		return 0, ErrTooLarge
	}
	return n, err
}

// ParseEach streams an XMLTV document (plain or gzip) and hands it to emit in
// parts of at most parseBatch programmes, with the channels read up to there.
// Programmes outside [from, to) are skipped so huge multi-week guides stay
// small, and none ends after to. Nothing of the document is kept: emit must not keep the slices (they
// are used again), and it is emit's business that a programme may come twice
// (the same channel and start – the first one counts).
//
// A channel comes once, with two exceptions emit has to take as "the later
// one replaces the one before": a channel only programmes name comes with its
// id as its name when the first of them does, and comes again when its
// <channel> element follows further down.
//
// Any encoding is read as its characters (utf8Reader). A document that is
// damaged or breaks off after something was read ends there, and Parsed says
// so (Damage): what was read was handed over, and the caller decides whether
// it is worth more than the guide before. An error is a document nothing was
// read from, ErrTooLarge or emit's own.
func ParseEach(r io.Reader, from, to time.Time, emit func([]store.EPGChannel, []store.EPGProgramme) error) (read Parsed, err error) {
	return ParseEachIn(r, from, to, nil, emit)
}

// ParseEachIn is ParseEach that also keeps the texts of a programme in the
// languages of keep (two letters), where the guide gives it in several
// (EPGProgramme.Texts).
func ParseEachIn(r io.Reader, from, to time.Time, keep []string, emit func([]store.EPGChannel, []store.EPGProgramme) error) (read Parsed, err error) {
	br := bufio.NewReaderSize(r, 256<<10)
	var src io.Reader = br
	if magic, _ := br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return read, err
		}
		defer gz.Close()
		src = gz
	}
	text := utf8Reader(&capReader{r: src, left: maxUnpacked})
	dec := xml.NewDecoder(bufio.NewReaderSize(text, 256<<10))
	dec.Strict = false
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil } // UTF-8 by now

	var chans []store.EPGChannel
	var progs []store.EPGProgramme
	known := map[string]bool{}  // channel ids handed over or waiting: true from a <channel> element, false named by programmes only
	waiting := map[string]int{} // the latter still in chans: where
	closed := false             // the guide's end was read: what follows it (padding) does not matter
	some := false               // something was read
	at := newZones()
	flush := func() error {
		if len(chans) == 0 && len(progs) == 0 {
			return nil
		}
		err := emit(chans, progs)
		chans, progs = chans[:0], progs[:0]
		clear(waiting)
		return err
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if errors.Is(err, ErrTooLarge) || !closed && !some {
				return read, err
			}
			if !closed {
				read.Damage = err
			}
			break
		}
		if e, ok := tok.(xml.EndElement); ok && e.Name.Local == "tv" {
			closed = true
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "channel":
			var c xChannel
			if err := dec.DecodeElement(&c, &se); err != nil || c.ID == "" {
				continue
			}
			id := clip(c.ID, 200)
			if known[id] {
				continue
			}
			name := first(c.Names)
			if name == "" {
				name = c.ID
			}
			ch := store.EPGChannel{ChannelID: id, Name: clip(name, 200), Icon: clip(c.Icon.Src, 500)}
			if i, ok := waiting[id]; ok {
				chans[i] = ch
				delete(waiting, id)
			} else {
				chans = append(chans, ch)
			}
			known[id], some = true, true
		case "programme":
			var p xProgramme
			if err := dec.DecodeElement(&p, &se); err != nil || p.Channel == "" {
				continue
			}
			start, stop, open, err := at.span(p.Start, p.Stop)
			if err != nil {
				continue
			}
			if !stop.After(from) || !start.Before(to) {
				continue
			}
			if stop.After(to) { // "no information" until 2099: how long the guide lasts is counted by its last stop
				stop = to
			}
			id := clip(p.Channel, 200)
			if _, ok := known[id]; !ok { // a channel only programmes name still needs a row
				known[id] = false
				waiting[id] = len(chans)
				chans = append(chans, store.EPGChannel{ChannelID: id, Name: id})
			}
			season, episode := p.episode()
			progs = append(progs, store.EPGProgramme{
				ChannelID: id, Start: start, Stop: stop, Open: open, Season: season, Episode: episode, Shown: p.shown(),
				Title: clip(first(p.Titles), 500), SubTitle: clip(first(p.Subs), 500),
				Description: clip(first(p.Descs), 4000), Category: clip(first(p.Category), 200),
			})
			some = true
			if keep != nil {
				progs[len(progs)-1].Texts = p.texts(keep)
			}
			if len(progs) >= parseBatch {
				if err := flush(); err != nil {
					return read, err
				}
			}
		}
	}
	if read.Damage == nil && text.garbled() {
		read.Damage = ErrCharset
	}
	read.Zone, read.Unknown = at.named, at.unknown
	return read, flush()
}
