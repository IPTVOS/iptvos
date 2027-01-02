package source

import (
	"errors"
	"net/url"
	"strings"
	"time"
)

// DASHInfo is what a DASH manifest says a session plays: for a source check
// that shows it without starting one.
type DASHInfo struct {
	Live            bool
	Video, Audio    string // "H.264", "AAC", …; "": none, or the manifest does not say
	Width, Height   int
	Bandwidth       int64 // bits/s of what would play, as the manifest says
	Representations int   // the pictures to choose from
	// one segment of the main track that should be there now, to ask for
	Segment      *url.URL
	Offset, Size int64 // its bytes in Segment; Size -1: all of it
}

// ErrDASHEncrypted: the manifest names an encryption (ContentProtection).
var ErrDASHEncrypted = errors.New("the DASH stream is encrypted")

// ErrDASHEmpty: the manifest can be read and lists no segment.
var ErrDASHEmpty = errors.New("the DASH manifest has no segment")

// DescribeDASH reads a manifest fetched from base as a session would at the
// time now: the picture at or below maxBandwidth bits/s (0: the highest) and
// the sound beside it. The error says why a session would refuse it
// (ErrDASHEncrypted among them).
func DescribeDASH(body []byte, base *url.URL, maxBandwidth int64, now time.Time) (DASHInfo, error) {
	v, err := parseMPD(body, base)
	if err != nil {
		return DASHInfo{}, err
	}
	d := &dashState{s: &hlsSession{spec: Spec{HLSMaxBandwidth: maxBandwidth}}}
	var p *dashPeriod
	var main, sound *dashRep
	refuse := ""
	for _, next := range v.periods { // as dashState.open does
		if !v.static && !v.start.IsZero() && now.Sub(v.start) < next.start && main != nil {
			break
		}
		m, a, why := d.layout(next)
		if v.static && (main != nil || why != "" && refuse != "") {
			continue
		}
		p, main, sound, refuse = next, m, a, why
	}
	info := DASHInfo{Live: !v.static}
	switch {
	case main == nil && strings.Contains(refuse, "encrypted"):
		return info, ErrDASHEncrypted
	case main == nil && (refuse == "" || refuse == dashNothing):
		return info, ErrDASHEmpty
	case main == nil:
		return info, errors.New(refuse)
	}
	for _, r := range p.reps {
		if r.video && r.refuse == "" {
			info.Representations++
		}
	}
	info.Bandwidth = main.bandwidth
	for _, r := range []*dashRep{main, sound} {
		if r == nil {
			continue
		}
		if r.video {
			info.Width, info.Height = r.width, r.height
		}
		if r != main {
			info.Bandwidth += r.bandwidth
		}
		for _, c := range strings.Split(r.codecs, ",") {
			switch name, rest, _ := strings.Cut(strings.ToLower(strings.TrimSpace(c)), "."); name {
			case "avc1", "avc3":
				info.Video = "H.264"
			case "hvc1", "hev1":
				info.Video = "HEVC"
			case "ac-3":
				info.Audio = "AC-3"
			case "ec-3":
				info.Audio = "E-AC-3"
			case "mp4a":
				if info.Audio = "AAC"; rest == "40.34" || rest == "6b" || rest == "69" {
					info.Audio = "MP3"
				}
			}
		}
	}
	segs, _, err := main.segments(v, now, dashWindow)
	if err != nil {
		var e *Error
		if errors.As(err, &e) && e.Err != nil {
			err = e.Err // the reason, without the session's word for its kind
		}
		return info, err
	}
	if len(segs) == 0 {
		return info, ErrDASHEmpty
	}
	s := segs[max(0, len(segs)-3)] // a live stream's newest ones may not be written yet
	info.Segment, info.Offset, info.Size = s.uri, s.off, s.size
	return info, nil
}
