package source

// The HLS playlist parser (RFC 8216): master playlists (variants) and media
// playlists (segments). Only what reading a live source needs is kept.

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// hlsVariant is one EXT-X-STREAM-INF entry of a master playlist.
type hlsVariant struct {
	bandwidth int64
	uri       *url.URL
	// audio is the rendition of the variant's AUDIO group that plays with
	// it: the DEFAULT=YES one, else the group's first; nil without a group.
	// Its uri is nil when the audio is in the variant's own segments.
	audio *hlsRendition
}

// hlsRendition is an EXT-X-MEDIA TYPE=AUDIO entry of a master playlist.
type hlsRendition struct {
	group    string
	name     string
	language string
	def      bool
	uri      *url.URL // nil: the audio is in the variant's segments
}

// hlsKey is the EXT-X-KEY that applies to a segment.
type hlsKey struct {
	method string   // AES-128 (NONE is no key at all)
	uri    *url.URL // the key file
	iv     []byte   // 16 bytes; nil: the segment's media sequence number
}

// hlsSegment is one media segment.
type hlsSegment struct {
	seq  int64
	uri  *url.URL
	dur  time.Duration
	disc bool    // EXT-X-DISCONTINUITY before it, or segments are missing before it
	key  *hlsKey // nil: not encrypted
	off  int64   // byte range start (EXT-X-BYTERANGE)
	size int64   // byte range length; -1: the whole resource
}

// hlsMedia is a media playlist.
type hlsMedia struct {
	target time.Duration // EXT-X-TARGETDURATION
	seq    int64         // EXT-X-MEDIA-SEQUENCE of the first segment
	segs   []hlsSegment
	ended  bool   // EXT-X-ENDLIST
	refuse string // why the playlist cannot be read (fMP4, an encryption other than AES-128)
}

// maxPlaylist bounds a playlist body.
const maxPlaylist = 4 << 20

var errNotPlaylist = errors.New("not an HLS playlist (no #EXTM3U)")

// parsePlaylist reads a master or a media playlist; base resolves its
// relative URIs. A master playlist returns its variants (media is nil).
func parsePlaylist(body []byte, base *url.URL) ([]hlsVariant, *hlsMedia, error) {
	body = bytes.TrimPrefix(body, []byte("\xEF\xBB\xBF"))
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 0, 64<<10), maxPlaylist)
	first := true
	var (
		variants []hlsVariant
		groups   []string             // the AUDIO group of each variant
		audio    []*hlsRendition      // EXT-X-MEDIA TYPE=AUDIO, in order
		pendBW   int64           = -1 // an EXT-X-STREAM-INF waiting for its URI
		pendAG   string               // its AUDIO group
		m        = &hlsMedia{}
		dur      time.Duration
		haveInf  bool
		disc     bool
		key      *hlsKey
		rangeLen int64 = -1
		rangeOff int64 // -1: continues the previous range of the same URI
	)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if first {
			if line != "#EXTM3U" {
				return nil, nil, errNotPlaylist
			}
			first = false
			continue
		}
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "#") {
			u, err := base.Parse(line)
			if err != nil {
				return nil, nil, fmt.Errorf("bad playlist URI %q", line)
			}
			if pendBW >= 0 {
				variants = append(variants, hlsVariant{bandwidth: pendBW, uri: u})
				groups = append(groups, pendAG)
				pendBW = -1
				continue
			}
			if !haveInf {
				continue // a URI without EXTINF: not a segment
			}
			s := hlsSegment{seq: m.seq + int64(len(m.segs)), uri: u, dur: dur, disc: disc, key: key, size: -1}
			if rangeLen >= 0 {
				s.off, s.size = rangeOff, rangeLen
			}
			m.segs = append(m.segs, s)
			haveInf, disc, rangeLen = false, false, -1
			continue
		}
		tag, val, _ := strings.Cut(line, ":")
		switch tag {
		case "#EXT-X-STREAM-INF":
			a := hlsAttrs(val)
			pendBW, pendAG = 0, a["AUDIO"]
			if bw, err := strconv.ParseInt(a["BANDWIDTH"], 10, 64); err == nil && bw > 0 {
				pendBW = bw
			}
		case "#EXT-X-MEDIA":
			a := hlsAttrs(val)
			if !strings.EqualFold(a["TYPE"], "AUDIO") || a["GROUP-ID"] == "" {
				continue // video, subtitles and closed captions are not read
			}
			r := &hlsRendition{group: a["GROUP-ID"], name: a["NAME"], language: a["LANGUAGE"], def: strings.EqualFold(a["DEFAULT"], "YES")}
			if a["URI"] != "" {
				u, err := base.Parse(a["URI"])
				if err != nil {
					return nil, nil, fmt.Errorf("bad EXT-X-MEDIA URI %q", a["URI"])
				}
				r.uri = u
			}
			audio = append(audio, r)
		case "#EXT-X-TARGETDURATION":
			if n, err := strconv.Atoi(val); err == nil && n > 0 {
				m.target = time.Duration(n) * time.Second
			}
		case "#EXT-X-MEDIA-SEQUENCE":
			if n, err := strconv.ParseInt(val, 10, 64); err == nil && n >= 0 && len(m.segs) == 0 {
				m.seq = n
			}
		case "#EXTINF":
			d, _, _ := strings.Cut(val, ",")
			f, err := strconv.ParseFloat(strings.TrimSpace(d), 64)
			if err != nil || f < 0 || f > 3600 {
				return nil, nil, fmt.Errorf("bad EXTINF %q", val)
			}
			dur, haveInf = time.Duration(f*float64(time.Second)), true
		case "#EXT-X-DISCONTINUITY":
			disc = true
		case "#EXT-X-BYTERANGE":
			n, o, hasOff := strings.Cut(val, "@")
			l, err := strconv.ParseInt(n, 10, 64)
			if err != nil || l <= 0 {
				return nil, nil, fmt.Errorf("bad EXT-X-BYTERANGE %q", val)
			}
			rangeLen, rangeOff = l, -1
			if hasOff {
				if rangeOff, err = strconv.ParseInt(o, 10, 64); err != nil || rangeOff < 0 {
					return nil, nil, fmt.Errorf("bad EXT-X-BYTERANGE %q", val)
				}
			}
		case "#EXT-X-KEY":
			a := hlsAttrs(val)
			switch method := strings.ToUpper(a["METHOD"]); method {
			case "NONE":
				key = nil
			case "AES-128":
				u, err := base.Parse(a["URI"])
				if a["URI"] == "" || err != nil {
					return nil, nil, fmt.Errorf("EXT-X-KEY without a usable URI")
				}
				k := &hlsKey{method: method, uri: u}
				if iv := a["IV"]; iv != "" {
					h := strings.TrimPrefix(strings.TrimPrefix(iv, "0x"), "0X")
					b, err := hex.DecodeString(h)
					if err != nil || len(b) > 16 {
						return nil, nil, fmt.Errorf("bad EXT-X-KEY IV %q", iv)
					}
					k.iv = make([]byte, 16)
					copy(k.iv[16-len(b):], b)
				}
				key = k
			default:
				if m.refuse == "" {
					m.refuse = fmt.Sprintf("segments encrypted with %s are not supported (only AES-128)", method)
				}
			}
		case "#EXT-X-MAP":
			if m.refuse == "" {
				m.refuse = "fMP4/CMAF segments (EXT-X-MAP) are not supported yet; only MPEG-TS segments"
			}
		case "#EXT-X-ENDLIST":
			m.ended = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, nil, fmt.Errorf("playlist: %w", err)
	}
	if first {
		return nil, nil, errNotPlaylist
	}
	if len(variants) > 0 {
		for i, g := range groups {
			variants[i].audio = groupAudio(audio, g)
		}
		return variants, nil, nil
	}
	// byte ranges without an offset: continue where the previous range of
	// the same URI ended (the first one starts at 0)
	ends := map[string]int64{}
	for i := range m.segs {
		s := &m.segs[i]
		if s.size < 0 {
			continue
		}
		k := s.uri.String()
		if s.off < 0 {
			s.off = ends[k]
		}
		ends[k] = s.off + s.size
	}
	for _, s := range m.segs {
		if m.refuse == "" && isFMP4Path(s.uri.Path) {
			m.refuse = "fMP4/CMAF segments (" + path.Ext(s.uri.Path) + ") are not supported yet; only MPEG-TS segments"
		}
		if m.refuse == "" && isPackedAudioPath(s.uri.Path) {
			m.refuse = "packed audio segments (" + path.Ext(s.uri.Path) + ", raw audio with ID3) are not supported; only MPEG-TS segments"
		}
	}
	if m.target <= 0 {
		for _, s := range m.segs { // no EXT-X-TARGETDURATION: the longest segment
			m.target = max(m.target, s.dur)
		}
		if m.target <= 0 {
			m.target = 6 * time.Second
		}
	}
	return nil, m, nil
}

// groupAudio is the rendition of an AUDIO group that plays: the DEFAULT=YES
// one, else the first (RFC 8216 4.3.4.1.1: a client without a preference
// takes the default).
func groupAudio(all []*hlsRendition, group string) *hlsRendition {
	if group == "" {
		return nil
	}
	var first *hlsRendition
	for _, r := range all {
		if r.group != group {
			continue
		}
		if r.def {
			return r
		}
		if first == nil {
			first = r
		}
	}
	return first
}

// isPackedAudioPath tells a packed audio segment (raw AAC, MP3, AC-3,
// E-AC-3 with an ID3 timestamp) by its extension.
func isPackedAudioPath(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".aac", ".mp3", ".ac3", ".ec3", ".eac3":
		return true
	}
	return false
}

func isFMP4Path(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".mp4", ".m4s", ".m4v", ".m4a", ".cmfv", ".cmfa":
		return true
	}
	return false
}

// hlsAttrs parses an attribute list: NAME=value,NAME="quoted, value".
func hlsAttrs(s string) map[string]string {
	out := map[string]string{}
	for len(s) > 0 {
		k, rest, ok := strings.Cut(s, "=")
		if !ok {
			break
		}
		k = strings.TrimSpace(k)
		var v string
		if strings.HasPrefix(rest, `"`) {
			end := strings.IndexByte(rest[1:], '"')
			if end < 0 {
				v, s = rest[1:], ""
			} else {
				v, s = rest[1:1+end], rest[2+end:]
			}
			s = strings.TrimPrefix(s, ",")
		} else {
			v, s, _ = strings.Cut(rest, ",")
		}
		out[strings.ToUpper(k)] = strings.TrimSpace(v)
	}
	return out
}

// chooseVariant picks the variant with the highest bandwidth, or with
// maxBW > 0 the highest at or below it (the lowest when every one is
// above).
func chooseVariant(vs []hlsVariant, maxBW int64) hlsVariant {
	best, low := -1, 0
	for i, v := range vs {
		if v.bandwidth < vs[low].bandwidth {
			low = i
		}
		if maxBW > 0 && v.bandwidth > maxBW {
			continue
		}
		if best < 0 || v.bandwidth > vs[best].bandwidth {
			best = i
		}
	}
	if best < 0 {
		return vs[low]
	}
	return vs[best]
}
