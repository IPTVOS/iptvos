// Package epg imports XMLTV guides from any number of sources (free or paid),
// maps them to channels and serves them to players (xmltv.php, short EPG).
package epg

import (
	"bufio"
	"compress/gzip"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// xmltvTime parses "20261005203000 +0200" (offset optional, seconds optional).
func xmltvTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	stamp, zone, _ := strings.Cut(s, " ")
	layout := "20060102150405"
	if len(stamp) == 12 {
		layout = "200601021504"
	}
	if len(stamp) < 12 {
		return time.Time{}, false
	}
	if len(stamp) > 14 {
		stamp = stamp[:14]
	}
	zone = strings.TrimSpace(zone)
	if zone != "" {
		if t, err := time.Parse(layout+" -0700", stamp+" "+zone); err == nil {
			return t.UTC(), true
		}
	}
	t, err := time.Parse(layout, stamp)
	return t.UTC(), err == nil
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
// A document that breaks off after something was read ends there without an
// error (what a truncated file had is kept); ErrTooLarge and emit's own error
// always come back.
func ParseEach(r io.Reader, from, to time.Time, emit func([]store.EPGChannel, []store.EPGProgramme) error) error {
	br := bufio.NewReaderSize(r, 256<<10)
	var src io.Reader = br
	if magic, _ := br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return err
		}
		defer gz.Close()
		src = gz
	}
	dec := xml.NewDecoder(bufio.NewReaderSize(&capReader{r: src, left: maxUnpacked}, 256<<10))
	dec.Strict = false
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil } // UTF-8 / Latin-1 tolerant enough

	var chans []store.EPGChannel
	var progs []store.EPGProgramme
	known := map[string]bool{}  // channel ids handed over or waiting: true from a <channel> element, false named by programmes only
	waiting := map[string]int{} // the latter still in chans: where
	read := false               // something was read: a document that breaks off now is kept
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
			if read && !errors.Is(err, ErrTooLarge) {
				break // keep what we have from a truncated file
			}
			return err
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
			known[id], read = true, true
		case "programme":
			var p xProgramme
			if err := dec.DecodeElement(&p, &se); err != nil || p.Channel == "" {
				continue
			}
			start, ok1 := xmltvTime(p.Start)
			stop, ok2 := xmltvTime(p.Stop)
			if !ok1 {
				continue
			}
			if !ok2 || !stop.After(start) {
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
			read = true
			if len(progs) >= parseBatch {
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
	return flush()
}
