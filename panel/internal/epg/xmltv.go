// Package epg imports XMLTV guides from any number of sources (free or paid),
// maps them to channels and serves them to players (xmltv.php, short EPG).
package epg

import (
	"bufio"
	"compress/gzip"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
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
		z = strings.TrimPrefix(z, p)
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
	return off, true
}

var (
	errTime = errors.New("not a time")
	errZone = errors.New("a time zone the panel does not know")
)

// xmltvTime parses "20261005203000 +0200" (seconds optional, with or without
// the space). A time without a zone is UTC, as the XMLTV standard says; one
// with a zone that is not known is errZone, never taken for UTC.
func xmltvTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	stamp, zone := s[:n], strings.TrimSpace(s[n:])
	layout := "20060102150405"
	switch {
	case n > 14:
		stamp = stamp[:14]
	case n == 12:
		layout = "200601021504"
	case n != 14:
		return time.Time{}, errTime
	}
	t, err := time.Parse(layout, stamp)
	if err != nil {
		return time.Time{}, errTime
	}
	if zone == "" {
		return t.UTC(), nil
	}
	off, ok := xmltvZone(zone)
	if !ok {
		return time.Time{}, errZone
	}
	return t.Add(-time.Duration(off) * time.Minute).UTC(), nil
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
	Titles   []string `xml:"title"`
	Subs     []string `xml:"sub-title"`
	Descs    []string `xml:"desc"`
	Category []string `xml:"category"`
}

func first(v []string) string {
	for _, s := range v {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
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

// ErrTimeZone: every programme of a guide names a time zone the panel does not
// know. ErrNoProgrammes: a guide without a programme from now on.
var (
	ErrTimeZone     = errors.New("the guide's time zone is not known")
	ErrNoProgrammes = errors.New("the guide contains no programmes from now on")
)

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
// small. Nothing of the document is kept: emit must not keep the slices (they
// are used again), and it is emit's business that a programme may come twice
// (the same channel and start – the first one counts).
//
// A channel comes once, with two exceptions emit has to take as "the later
// one replaces the one before": a channel only programmes name comes with its
// id as its name when the first of them does, and comes again when its
// <channel> element follows further down.
//
// Any encoding is read as its characters (utf8Reader). A document that is
// damaged or breaks off before its end is an error, whatever was read: half a
// guide must not replace a whole one. refused counts the programmes left out
// because their time zone is not known; when there are no others, that is the
// error (ErrTimeZone).
func ParseEach(r io.Reader, from, to time.Time, emit func([]store.EPGChannel, []store.EPGProgramme) error) (refused int, err error) {
	br := bufio.NewReaderSize(r, 256<<10)
	var src io.Reader = br
	if magic, _ := br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return 0, err
		}
		defer gz.Close()
		src = gz
	}
	text, err := utf8Reader(&capReader{r: src, left: maxUnpacked})
	if err != nil {
		return 0, err
	}
	dec := xml.NewDecoder(bufio.NewReaderSize(text, 256<<10))
	dec.Strict = false
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil } // UTF-8 by now

	var chans []store.EPGChannel
	var progs []store.EPGProgramme
	known := map[string]bool{}  // channel ids handed over or waiting: true from a <channel> element, false named by programmes only
	waiting := map[string]int{} // the latter still in chans: where
	good, closed := 0, false    // programmes with a time; the guide's end was read: what follows it (padding) does not matter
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
			if closed && !errors.Is(err, ErrTooLarge) {
				break
			}
			return refused, err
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
			known[id] = true
		case "programme":
			var p xProgramme
			if err := dec.DecodeElement(&p, &se); err != nil || p.Channel == "" {
				continue
			}
			start, err := xmltvTime(p.Start)
			if err != nil {
				if err == errZone {
					refused++
				}
				continue
			}
			stop, err := xmltvTime(p.Stop)
			if err == errZone {
				refused++
				continue
			}
			good++
			if err != nil || !stop.After(start) {
				stop = start.Add(30 * time.Minute)
			}
			if !stop.After(from) || !start.Before(to) {
				continue
			}
			id := clip(p.Channel, 200)
			if _, ok := known[id]; !ok { // a channel only programmes name still needs a row
				known[id] = false
				waiting[id] = len(chans)
				chans = append(chans, store.EPGChannel{ChannelID: id, Name: id})
			}
			progs = append(progs, store.EPGProgramme{
				ChannelID: id, Start: start, Stop: stop,
				Title: clip(first(p.Titles), 500), SubTitle: clip(first(p.Subs), 500),
				Description: clip(first(p.Descs), 4000), Category: clip(first(p.Category), 200),
			})
			if len(progs) >= parseBatch {
				if err := flush(); err != nil {
					return refused, err
				}
			}
		}
	}
	if refused > 0 && good == 0 {
		return refused, ErrTimeZone
	}
	return refused, flush()
}
