package source

// The MPEG-DASH manifest (ISO/IEC 23009-1): what reading a live source
// without encryption needs. A manifest is untrusted input: its size, its
// depth and the number of its elements are bounded, a document type
// declaration (and so every entity of its own) is refused, and no segment
// list is made longer than what is read of it.

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/fmp4"
)

const (
	mpdMaxBytes    = 8 << 20
	mpdMaxDepth    = 32
	mpdMaxElements = 200_000
	mpdMaxRepeat   = 10_000_000 // segments one timeline entry may stand for
	dashWindow     = 64         // segments before the live edge that are looked at
	dashMaxStatic  = 50_000     // segments of a presentation that has ended
	dashMaxTarget  = 30 * time.Second
	// what a manifest may make of its own text, so that none within the
	// 8 MB costs more than some tens of megabytes in a session
	mpdMaxPeriods = 1024
	mpdMaxReps    = 4096    // representations in all, and AdaptationSets
	mpdMaxAttrs   = 4096    // "=" between two "<": attributes of one element
	mpdMaxID      = 256     // bytes of an id
	mpdMaxAddress = 8 << 10 // bytes of one segment's address
	mpdMaxBase    = 2 << 10 // bytes of an address others are resolved against
	mpdMaxText    = 8 << 20 // bytes of the addresses of one list
	mpdMaxQuote   = 80      // bytes of the manifest's own words in a reason
)

// quoted is a value of the manifest for a reason: cut short, in quotes.
func quoted(s string) string {
	if len(s) > mpdMaxQuote {
		s = s[:mpdMaxQuote] + "…"
	}
	return strconv.Quote(strings.ToValidUTF8(s, "?"))
}

// manifestErr is a parser error without the manifest's own text at length.
func manifestErr(err error) error {
	s := err.Error()
	if len(s) > 2*mpdMaxQuote {
		s = strings.ToValidUTF8(s[:2*mpdMaxQuote], "?") + "…"
	}
	return errors.New("manifest: " + s)
}

type mpdScheme struct {
	URI   string `xml:"schemeIdUri,attr"`
	Value string `xml:"value,attr"`
}

// mpdAddr is how segments are addressed, at any level.
type mpdAddr struct {
	BaseURL  []string    `xml:"BaseURL"`
	Template *mpdSegment `xml:"SegmentTemplate"`
	List     *mpdSegment `xml:"SegmentList"`
	Base     *mpdSegment `xml:"SegmentBase"`
}

// mpdSegment is a SegmentTemplate, SegmentList or SegmentBase.
type mpdSegment struct {
	Media       string `xml:"media,attr"`
	Init        string `xml:"initialization,attr"`
	Timescale   string `xml:"timescale,attr"`
	Duration    string `xml:"duration,attr"`
	StartNumber string `xml:"startNumber,attr"`
	Offset      string `xml:"presentationTimeOffset,attr"`
	InitURL     *struct {
		Source string `xml:"sourceURL,attr"`
		Range  string `xml:"range,attr"`
	} `xml:"Initialization"`
	Timeline *struct {
		S []mpdS `xml:"S"`
	} `xml:"SegmentTimeline"`
	URLs []struct {
		Media string `xml:"media,attr"`
		Range string `xml:"mediaRange,attr"`
	} `xml:"SegmentURL"`
}

type mpdS struct {
	T *uint64 `xml:"t,attr"`
	D uint64  `xml:"d,attr"`
	R int64   `xml:"r,attr"`
}

// mpdCommon is what an AdaptationSet and a Representation both may say.
type mpdCommon struct {
	Mime       string      `xml:"mimeType,attr"`
	Codecs     string      `xml:"codecs,attr"`
	Width      string      `xml:"width,attr"`
	Height     string      `xml:"height,attr"`
	Protection []mpdScheme `xml:"ContentProtection"`
	Essential  []mpdScheme `xml:"EssentialProperty"`
	mpdAddr
}

type mpdDoc struct {
	XMLName   xml.Name
	Type      string      `xml:"type,attr"`
	Start     string      `xml:"availabilityStartTime,attr"`
	Update    *string     `xml:"minimumUpdatePeriod,attr"`
	Depth     string      `xml:"timeShiftBufferDepth,attr"`
	Delay     string      `xml:"suggestedPresentationDelay,attr"`
	Duration  string      `xml:"mediaPresentationDuration,attr"`
	BaseURL   []string    `xml:"BaseURL"`
	Location  []string    `xml:"Location"`
	UTCTiming []mpdScheme `xml:"UTCTiming"`
	Periods   []struct {
		ID       string `xml:"id,attr"`
		Start    string `xml:"start,attr"`
		Duration string `xml:"duration,attr"`
		mpdAddr
		Sets []struct {
			mpdCommon
			ContentType string      `xml:"contentType,attr"`
			Lang        string      `xml:"lang,attr"`
			Roles       []mpdScheme `xml:"Role"`
			Components  []struct {
				ContentType string `xml:"contentType,attr"`
			} `xml:"ContentComponent"`
			Reps []struct {
				mpdCommon
				ID        string `xml:"id,attr"`
				Bandwidth int64  `xml:"bandwidth,attr"`
			} `xml:"Representation"`
		} `xml:"AdaptationSet"`
	} `xml:"Period"`
}

// dashView is a manifest as the reader uses it.
type dashView struct {
	static   bool
	start    time.Time     // availabilityStartTime (zero: none)
	update   time.Duration // minimumUpdatePeriod; -1: none
	depth    time.Duration // timeShiftBufferDepth; 0: none
	delay    time.Duration // suggestedPresentationDelay; 0: none
	location *url.URL      // where the manifest asks to be read again (nil: where it was)
	timing   []mpdScheme   // UTCTiming
	periods  []*dashPeriod
}

type dashPeriod struct {
	key        string        // its id, else its start
	named      bool          // key is its id
	start, end time.Duration // on the presentation's timeline; end -1: not known
	reps       []*dashRep
}

type dashRep struct {
	p                      *dashPeriod
	set                    int // its AdaptationSet in the period
	id                     string
	bandwidth              int64
	codecs, lang           string
	width, height          int
	video, audio           bool   // what it is (neither: subtitles, pictures)
	muxed                  bool   // a video with its sound in the same segments
	role                   int    // audio: 2 main, 1 none, 0 anything else
	refuse                 string // why it cannot be read ("": it can)
	protected              bool   // (refuse says so)
	base                   *url.URL
	addr                   *mpdSegment
	list, whole            bool // a SegmentList; no addressing but its BaseURL (a file)
	scale, dur, first, pto uint64
}

// dashSeg is a segment and what names it across two manifests.
type dashSeg struct {
	hlsSegment
	period string
	id     int64         // its time on the representation's timeline, or its index
	at     time.Duration // where it starts on the presentation's timeline
}

var errNotMPD = errors.New("not a DASH manifest (no MPD element)")

// parseMPD reads a manifest; base is the address that answered.
func parseMPD(body []byte, base *url.URL) (*dashView, error) {
	if len(body) > mpdMaxBytes {
		return nil, errors.New("manifest larger than 8 MB")
	}
	attrs := 0
	for _, c := range body { // (the decoder reads an element's attributes as a whole)
		if c == '<' {
			attrs = 0
		} else if c == '=' {
			if attrs++; attrs > mpdMaxAttrs {
				return nil, errors.New("a manifest with too many attributes in one element")
			}
		}
	}
	dec := xml.NewDecoder(bytes.NewReader(body))
	depth, elements, periods, sets, reps := 0, 0, 0, 0, 0
	for {
		tok, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, manifestErr(err)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			depth++
			elements++
			if depth > mpdMaxDepth || elements > mpdMaxElements {
				return nil, errors.New("manifest nested too deep or with too many elements")
			}
			// (before the document is read into memory as a whole)
			switch tok.Name.Local {
			case "Period":
				if periods++; periods > mpdMaxPeriods {
					return nil, fmt.Errorf("a manifest with more than %d periods", mpdMaxPeriods)
				}
			case "AdaptationSet":
				if sets++; sets > mpdMaxReps {
					return nil, fmt.Errorf("a manifest with more than %d adaptation sets", mpdMaxReps)
				}
			case "Representation":
				if reps++; reps > mpdMaxReps {
					return nil, fmt.Errorf("a manifest with more than %d representations", mpdMaxReps)
				}
			}
		case xml.EndElement:
			depth--
		case xml.Directive:
			return nil, errors.New("manifest with a document type declaration")
		}
	}
	var doc mpdDoc
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, manifestErr(err)
	}
	if doc.XMLName.Local != "MPD" {
		return nil, errNotMPD
	}
	v := &dashView{static: !strings.EqualFold(doc.Type, "dynamic"), update: -1, timing: doc.UTCTiming}
	v.start, _ = xsTime(doc.Start)
	if doc.Update != nil {
		v.update, _ = xsDuration(*doc.Update)
	}
	v.depth, _ = xsDuration(doc.Depth)
	v.delay, _ = xsDuration(doc.Delay)
	total, hasTotal := xsDuration(doc.Duration)
	if len(doc.Location) > 0 && len(doc.Location[0]) <= mpdMaxAddress {
		v.location, _ = base.Parse(strings.TrimSpace(doc.Location[0]))
	}
	base = baseURL(base, doc.BaseURL)
	at := time.Duration(0)
	for i := range doc.Periods {
		dp := &doc.Periods[i]
		p := &dashPeriod{key: dp.ID, start: at, end: -1}
		if s, ok := xsDuration(dp.Start); ok {
			p.start = s
		}
		if p.key == "" {
			p.key = "@" + p.start.String()
		} else {
			p.named = true
		}
		if len(p.key) > mpdMaxID {
			p.key = p.key[:mpdMaxID]
		}
		if d, ok := xsDuration(dp.Duration); ok {
			p.end = p.start + d
		}
		if n := len(v.periods); n > 0 && v.periods[n-1].end < 0 {
			v.periods[n-1].end = p.start // (a period lasts until the next one starts)
		}
		at = max(p.start, p.end)
		pbase := baseURL(base, dp.BaseURL)
		for j := range dp.Sets {
			set := &dp.Sets[j]
			kind := set.ContentType
			if kind == "" && len(set.Components) == 1 {
				kind = set.Components[0].ContentType
			}
			kind = strings.ToLower(kind[:min(len(kind), mpdMaxID)])
			sbase := baseURL(pbase, set.BaseURL)
			role := 1 // none
			for _, x := range set.Roles {
				if role = 0; strings.EqualFold(x.Value, "main") {
					role = 2
					break
				}
			}
			trick := trickMode(set.Essential)
			for k := range set.Reps {
				in := &set.Reps[k]
				r := &dashRep{p: p, set: j, id: in.ID, bandwidth: in.Bandwidth, lang: set.Lang, role: role,
					codecs: first(in.Codecs, set.Codecs), base: baseURL(sbase, in.BaseURL)}
				r.width, _ = strconv.Atoi(first(in.Width, set.Width))
				r.height, _ = strconv.Atoi(first(in.Height, set.Height))
				mime := first(in.Mime, set.Mime)
				mime = strings.ToLower(mime[:min(len(mime), mpdMaxID)])
				r.describe(kind, mime)
				if trick || trickMode(in.Essential) {
					r.video, r.audio = false, false // fast forward pictures, not a quality
				}
				if len(set.Protection)+len(in.Protection) > 0 {
					r.protected, r.refuse = true, "the DASH stream is encrypted (ContentProtection): encrypted sources are not supported"
				}
				r.address(dp.mpdAddr, set.mpdAddr, in.mpdAddr)
				if len(r.id) > mpdMaxID || len(r.lang) > mpdMaxID {
					r.id, r.lang = r.id[:min(len(r.id), mpdMaxID)], r.lang[:min(len(r.lang), mpdMaxID)]
					r.refuse = first(r.refuse, "the DASH manifest has an id that is too long")
				}
				p.reps = append(p.reps, r)
			}
		}
		v.periods = append(v.periods, p)
	}
	if n := len(v.periods); n > 0 && v.periods[n-1].end < 0 && hasTotal && v.static {
		v.periods[n-1].end = total
	}
	return v, nil
}

func trickMode(list []mpdScheme) bool {
	for _, e := range list {
		if strings.Contains(e.URI, "trickmode") {
			return true
		}
	}
	return false
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// baseURL resolves the first BaseURL of a level (others name the same
// content elsewhere). One that is too long is left out.
func baseURL(base *url.URL, list []string) *url.URL {
	if len(list) == 0 || len(list[0]) > mpdMaxBase {
		return base
	}
	if u, err := base.Parse(strings.TrimSpace(list[0])); err == nil && len(u.Path)+len(u.RawQuery) <= mpdMaxBase {
		return u
	}
	return base
}

// describe sets what the representation is and whether its container and
// codecs are ones the converter to MPEG-TS reads.
func (r *dashRep) describe(kind, mime string) {
	switch {
	case kind == "video" || strings.HasPrefix(mime, "video/"):
		r.video = true
	case kind == "audio" || strings.HasPrefix(mime, "audio/"):
		r.audio = true
	default:
		return
	}
	if len(r.codecs) > 4*mpdMaxID {
		r.refuse = "the DASH stream's codec " + quoted(r.codecs) + " is not supported (H.264, HEVC, AAC, MP3, AC-3, E-AC-3)"
		return
	}
	if mime != "" && !strings.HasSuffix(mime, "/mp4") && !strings.HasSuffix(mime, "/mp2t") {
		r.refuse = "DASH segments of type " + quoted(mime) + " are not supported (only MP4 and MPEG-TS)"
		return
	}
	pictures, sounds := 0, 0
	for _, c := range strings.Split(r.codecs, ",") {
		c = strings.ToLower(strings.TrimSpace(c))
		name, _, _ := strings.Cut(c, ".")
		switch {
		case c == "":
		case name == "avc1" || name == "avc3" || name == "hvc1" || name == "hev1":
			pictures++
		case name == "mp4a" || name == "ac-3" || name == "ec-3":
			sounds++
		default:
			r.refuse = "the DASH stream's codec " + quoted(c) + " is not supported (H.264, HEVC, AAC, MP3, AC-3, E-AC-3)"
		}
	}
	r.muxed = r.video && sounds > 0
	if r.refuse == "" && (r.video && sounds > 0 && pictures == 0 || r.audio && pictures > 0) {
		r.video, r.audio, r.muxed = pictures > 0, pictures == 0, false // named by what is in it
	}
}

// address takes the addressing of the lowest level that has one, with the
// attributes the levels above it give that kind.
func (r *dashRep) address(levels ...mpdAddr) {
	pick := func(a mpdAddr, kind int) *mpdSegment { return [...]*mpdSegment{a.Template, a.List, a.Base}[kind] }
	kind := -1
	for i := len(levels) - 1; i >= 0 && kind < 0; i-- {
		for k := range 3 {
			if pick(levels[i], k) != nil {
				kind = k
				break
			}
		}
	}
	a := &mpdSegment{}
	if kind >= 0 {
		for i := len(levels) - 1; i >= 0; i-- {
			up := pick(levels[i], kind)
			if up == nil {
				continue
			}
			a.Media, a.Init = first(a.Media, up.Media), first(a.Init, up.Init)
			a.Timescale, a.Duration = first(a.Timescale, up.Timescale), first(a.Duration, up.Duration)
			a.StartNumber, a.Offset = first(a.StartNumber, up.StartNumber), first(a.Offset, up.Offset)
			if a.InitURL == nil {
				a.InitURL = up.InitURL
			}
			if a.Timeline == nil {
				a.Timeline = up.Timeline
			}
			if a.URLs == nil {
				a.URLs = up.URLs
			}
		}
	}
	r.addr, r.list, r.whole = a, kind == 1, kind != 0 && kind != 1
	num := func(s string, def uint64) uint64 {
		if n, err := strconv.ParseUint(s, 10, 64); err == nil {
			return n
		}
		return def
	}
	r.scale, r.dur, r.first, r.pto = num(a.Timescale, 1), num(a.Duration, 0), num(a.StartNumber, 1), num(a.Offset, 0)
	if r.scale == 0 || r.scale > 1<<32-1 || r.pto > 1<<62 {
		r.scale, r.pto = 1, 0
		r.refuse = first(r.refuse, "the DASH stream has a timescale that cannot be read")
	}
}

// xsDuration reads an xs:duration (PT1H2M3.5S; years and months by their
// usual length).
func xsDuration(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "P") || len(s) > 64 {
		return 0, false
	}
	s = s[1:]
	var total float64
	inTime, any := false, false
	for len(s) > 0 {
		if s[0] == 'T' {
			inTime, s = true, s[1:]
			continue
		}
		i := 0
		for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
			i++
		}
		if i == 0 || i == len(s) {
			return 0, false
		}
		n, err := strconv.ParseFloat(s[:i], 64)
		if err != nil {
			return 0, false
		}
		var u float64
		switch c := s[i]; {
		case inTime && c == 'H':
			u = 3600
		case inTime && c == 'M':
			u = 60
		case inTime && c == 'S':
			u = 1
		case !inTime && c == 'Y':
			u = 365 * 86400
		case !inTime && c == 'M':
			u = 30 * 86400
		case !inTime && c == 'D':
			u = 86400
		default:
			return 0, false
		}
		total += n * u
		any, s = true, s[i+1:]
	}
	if !any || total > 100*365*86400 {
		return 0, false
	}
	return time.Duration(total * float64(time.Second)), true
}

// xsTime reads an xs:dateTime; one without a zone is UTC.
func xsTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// expand fills a segment template ($RepresentationID$, $Number$, $Time$,
// $Bandwidth$, each with an optional %0<width>d, and $$).
func (r *dashRep) expand(tmpl string, number, at uint64) string {
	if !strings.Contains(tmpl, "$") {
		return tmpl
	}
	var sb strings.Builder
	for sb.Len() <= mpdMaxAddress { // (the caller refuses a longer one)
		i := strings.IndexByte(tmpl, '$')
		if i < 0 {
			break
		}
		sb.WriteString(tmpl[:i])
		tmpl = tmpl[i+1:]
		j := strings.IndexByte(tmpl, '$')
		if j < 0 {
			sb.WriteByte('$')
			break
		}
		name, format, _ := strings.Cut(tmpl[:j], "%")
		tmpl = tmpl[j+1:]
		width := 0
		if w, ok := strings.CutSuffix(format, "d"); ok {
			width, _ = strconv.Atoi(w)
		}
		pad := func(n uint64) {
			s := strconv.FormatUint(n, 10)
			for k := len(s); k < min(width, 32); k++ {
				sb.WriteByte('0')
			}
			sb.WriteString(s)
		}
		switch name {
		case "":
			sb.WriteByte('$')
		case "RepresentationID":
			sb.WriteString(r.id)
		case "Number":
			pad(number)
		case "Time":
			pad(at)
		case "Bandwidth":
			pad(uint64(max(r.bandwidth, 0)))
		default: // not an identifier: as it stands
			sb.WriteString("$" + name + "$")
		}
	}
	sb.WriteString(tmpl)
	return sb.String()
}

// byteRange reads "first-last".
func byteRange(s string) (off, size int64, ok bool) {
	a, b, found := strings.Cut(strings.TrimSpace(s), "-")
	first, err1 := strconv.ParseInt(a, 10, 64)
	last, err2 := strconv.ParseInt(b, 10, 64)
	if !found || err1 != nil || err2 != nil || first < 0 || last < first {
		return 0, -1, false
	}
	return first, last - first + 1, true
}

// initOf is the representation's initialization segment (nil: none, the
// segments bring their own).
func (r *dashRep) initOf() *hlsInit {
	in := &hlsInit{size: -1}
	var err error
	switch {
	case r.addr.InitURL != nil:
		in.uri, err = r.base.Parse(r.addr.InitURL.Source)
		if off, size, ok := byteRange(r.addr.InitURL.Range); ok {
			in.off, in.size = off, size
		}
	case r.addr.Init != "":
		in.uri, err = r.base.Parse(r.expand(r.addr.Init, 0, 0))
	default:
		return nil
	}
	if err != nil || in.uri == nil {
		return nil
	}
	return in
}

// ticks is a time on the representation's timeline as a duration.
func (r *dashRep) ticks(n uint64) time.Duration {
	return time.Duration(n/r.scale)*time.Second + time.Duration(n%r.scale)*time.Second/time.Duration(r.scale)
}

// segments lists the representation's segments that can be read at now (the
// source's clock): all of an ended presentation, else the last limit ones.
// clock: they are counted by the clock, the manifest does not list them.
func (r *dashRep) segments(v *dashView, now time.Time, limit int) (out []dashSeg, clock bool, err error) {
	return r.listed(v, now, limit, dashMaxStatic, -1)
}

var errTooLong = fmt.Errorf("a DASH presentation of more than %d segments is too long", dashMaxStatic)

var errAddresses = errors.New("the DASH manifest has segment addresses that are too long")

var errAddress = errors.New("the DASH manifest has a segment address that cannot be read")

// listed is segments for a list that may have most segments of an ended
// presentation (a session's list goes over several periods). anchor is the
// period's start that the times of the samples are moved by, when that is
// not the one the manifest names now (negative: it is).
func (r *dashRep) listed(v *dashView, now time.Time, limit, most int, anchor time.Duration) (out []dashSeg, clock bool, err error) {
	p := r.p
	if anchor < 0 {
		anchor = p.start
	}
	text, baseText := 0, len(r.base.Path)+len(r.base.RawPath)+len(r.base.Host)
	// how much of the period there is, on the representation's timeline
	span, bounded := uint64(0), false
	if length := p.end - p.start; p.end >= 0 && length >= 0 {
		span, bounded = uint64(length.Seconds()*float64(r.scale)), true
	}
	live := !v.static && !v.start.IsZero()
	if live {
		el := now.Sub(v.start) - p.start
		if el <= 0 {
			return nil, false, nil // the period has not begun
		}
		if n := uint64(el.Seconds() * float64(r.scale)); !bounded || n < span {
			span, bounded = n, true
		} else {
			live = false // it is over: all of it is there
		}
	}
	init := r.initOf()
	shift := fmp4.Ticks(int64(anchor/time.Microsecond), 1_000_000) - fmp4.Ticks(int64(r.pto), uint32(r.scale))
	add := func(at uint64, id int64, d uint64, u *url.URL, disc bool) {
		seg := dashSeg{period: p.key, id: id, at: p.start + r.ticks(at) - r.ticks(r.pto),
			hlsSegment: hlsSegment{uri: u, dur: r.ticks(d), disc: disc, size: -1, init: init, shift: shift}}
		out = append(out, seg)
	}
	parse := func(ref string) (*url.URL, error) {
		if text += baseText + len(ref); len(ref) > mpdMaxAddress || text > mpdMaxText {
			return nil, errAddresses
		}
		u, err := r.base.Parse(ref)
		if err != nil {
			return nil, errAddress
		}
		return u, nil
	}
	media := func(number, at uint64) (*url.URL, error) { return parse(r.expand(r.addr.Media, number, at)) }
	if init != nil && len(init.uri.String()) > mpdMaxAddress {
		return nil, false, deadErr(errAddresses)
	}
	switch {
	case r.whole: // one file
		if !v.static {
			return nil, false, deadErr(errors.New("a live DASH stream that names one file per quality (SegmentBase) is not supported"))
		}
		add(r.pto, 0, span, r.base, false)
		return out, false, nil
	case r.addr.Timeline != nil:
		type run struct{ at, d, n uint64 }
		var runs []run
		total, at := uint64(0), uint64(0)
		for i, e := range r.addr.Timeline.S {
			if e.T != nil {
				at = *e.T
			}
			if e.D == 0 || e.D > 1<<40 || e.R > mpdMaxRepeat || at > 1<<62 {
				return nil, false, transientErr(errors.New("the DASH manifest's timeline cannot be read"))
			}
			n := uint64(e.R + 1)
			if e.R < 0 { // until the next entry, the end of the period, or now
				n = 1
				if next := i + 1; next < len(r.addr.Timeline.S) && r.addr.Timeline.S[next].T != nil {
					if t := *r.addr.Timeline.S[next].T; t > at {
						n = (t - at) / e.D
					}
				} else if end := span + r.pto; bounded && end > at {
					n = (end - at) / e.D
				}
				n = min(max(n, 1), mpdMaxRepeat)
			}
			runs = append(runs, run{at, e.D, n})
			total += n
			at += n * e.D
		}
		if v.static && total > uint64(most) {
			return nil, false, deadErr(errTooLong)
		}
		skip := uint64(0)
		if !v.static && total > uint64(limit) {
			skip = total - uint64(limit)
		}
		index, end, have := uint64(0), uint64(0), false
		for _, x := range runs {
			if index+x.n <= skip {
				index, end, have = index+x.n, x.at+x.n*x.d, true
				continue
			}
			k := uint64(0)
			if index < skip {
				k, index = skip-index, skip
			}
			for ; k < x.n; k++ {
				t := x.at + k*x.d
				u, err := media(r.first+index, t)
				if err != nil {
					return nil, false, deadErr(err)
				}
				add(t, int64(t), x.d, u, have && k == 0 && x.at != end) // a hole in the timeline
				index++
			}
			end, have = x.at+x.n*x.d, true
		}
		return out, false, nil
	case r.dur == 0 && !r.list:
		return nil, false, deadErr(errors.New("the DASH stream's segments have neither a duration nor a timeline"))
	}
	// numbered: a list, or a template with a duration
	count := uint64(len(r.addr.URLs))
	from := uint64(0)
	if !r.list {
		clock = live
		switch {
		case !bounded:
			return nil, false, deadErr(errors.New("a DASH presentation without a duration or a start time cannot be read"))
		case live: // whole segments only: the one being written is not there yet
			count = span / r.dur
			if v.depth > 0 {
				if d := uint64(v.depth.Seconds() * float64(r.scale)); span > d {
					from = (span - d + r.dur - 1) / r.dur
				}
			}
		default:
			count = (span + r.dur - 1) / r.dur
		}
	}
	if v.static && count > uint64(most) {
		return nil, false, deadErr(errTooLong)
	}
	if !v.static && count > uint64(limit) {
		from = max(from, count-uint64(limit))
	}
	for i := from; i < count; i++ {
		d := r.dur
		if r.list {
			u, err := parse(r.addr.URLs[i].Media)
			if err != nil {
				return nil, false, deadErr(err)
			}
			add(i*d+r.pto, int64(r.first+i), d, u, false)
			if off, size, ok := byteRange(r.addr.URLs[i].Range); ok {
				out[len(out)-1].off, out[len(out)-1].size = off, size
			}
			continue
		}
		u, err := media(r.first+i, i*d)
		if err != nil {
			return nil, false, deadErr(err)
		}
		add(i*d+r.pto, int64(i), d, u, false)
	}
	return out, clock, nil
}

// dashChoice is the representation a track plays.
type dashChoice struct {
	set       bool
	id, lang  string
	bandwidth int64
}

// pick chooses the period's representation for a track: the one that plays
// already when the period still has it (the same id and bandwidth, else the
// same bandwidth), else the video with the highest bandwidth up to maxBW
// (the lowest when every one is above), the audio with the highest
// bandwidth of the first AdaptationSet whose role is main (else of the
// first one without a role, else of the first). nil with a reason: there is
// one, but none that can be read.
func (p *dashPeriod) pick(audio bool, maxBW int64, was dashChoice) (best *dashRep, refuse string) {
	var low, same *dashRep
	for _, r := range p.reps {
		if r.audio != audio || r.video == audio {
			continue
		}
		if r.refuse != "" {
			if refuse == "" || r.protected {
				refuse = r.refuse
			}
			continue
		}
		if was.set && r.bandwidth == was.bandwidth && (r.id == was.id || same == nil && r.lang == was.lang) {
			if same = r; r.id == was.id {
				return r, ""
			}
		}
		if audio {
			if best == nil || r.role > best.role || r.set == best.set && r.bandwidth > best.bandwidth {
				best = r
			}
			continue
		}
		if low == nil || r.bandwidth < low.bandwidth {
			low = r
		}
		if maxBW > 0 && r.bandwidth > maxBW {
			continue
		}
		if best == nil || r.bandwidth > best.bandwidth {
			best = r
		}
	}
	switch {
	case same != nil:
		return same, ""
	case best != nil:
		return best, ""
	case low != nil:
		return low, ""
	}
	return nil, refuse
}
