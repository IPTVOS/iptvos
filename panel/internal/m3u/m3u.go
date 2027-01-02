// Package m3u downloads and parses extended M3U playlists (XUI / Xtream
// Codes "m3u_plus" style) for the importer and the provider browser.
package m3u

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"

	"golang.org/x/text/encoding/charmap"
)

// MaxPlaylistBytes is the largest playlist that is read (download or upload).
// A larger one is refused as a whole – never imported cut short.
const MaxPlaylistBytes = 256 << 20

// maxLineBytes: a longer line is skipped (and counted), not the whole playlist.
const maxLineBytes = 1 << 20

// maxNameBytes: channel names are cut to this length (on a character boundary).
const maxNameBytes = 200

// maxHeaderBytes: a longer user agent / referer is left out.
const maxHeaderBytes = 512

// ErrTooLarge: the playlist is larger than MaxPlaylistBytes.
var ErrTooLarge = fmt.Errorf("the playlist is larger than %d MB – nothing was imported", MaxPlaylistBytes>>20)

var attrRe = regexp.MustCompile(`([a-zA-Z0-9_-]+)=(?:"([^"]*)"|'(.*?)'(?:[\s,]|$))`)

// attrs reads the attributes of a #EXTINF or #EXTM3U line, their names in
// lower case. Values are in double or single quotes.
func attrs(line string) [][2]string {
	var out [][2]string
	for _, m := range attrRe.FindAllStringSubmatch(line, -1) {
		out = append(out, [2]string{strings.ToLower(m[1]), m[2] + m[3]}) // one of the two is empty
	}
	return out
}

// filmExt are the endings of files: an entry with one is a film, no channel
// (a .ts may be either and stays a channel).
var filmExt = map[string]bool{".mkv": true, ".mp4": true, ".avi": true, ".m4v": true}

// isFile tells whether the address names a film file.
func isFile(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && filmExt[strings.ToLower(path.Ext(u.Path))]
}

// Result is a parsed playlist and what was left out of it.
type Result struct {
	Entries   []store.ImportEntry
	LongLines int      // lines over 1 MB, skipped (an entry whose #EXTINF or URL was one is left out)
	Rejected  int      // entries whose URL is not a stream protocol (file:, pipe:, …)
	EPGURLs   []string // guides named in the #EXTM3U header (x-tvg-url / url-tvg), http(s) only
}

// FetchOptions control how a playlist is downloaded.
type FetchOptions struct {
	UserAgent string   // "" = IPTVOS-Importer/1.0
	Proxy     *url.URL // optional HTTP(S)/SOCKS5 proxy
	// Client replaces the client (a provider's playlist through its
	// proxies); it must keep requests out of the server's own network.
	Client *http.Client
}

// FetchTimeout bounds a playlist download: large provider lists take minutes.
const FetchTimeout = 10 * time.Minute

const fetchTimeout = FetchTimeout

// Fetch downloads and parses a playlist (a plain HTTP download, not a stream).
func Fetch(ctx context.Context, raw string, o FetchOptions) (Result, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Result{}, fmt.Errorf("url must be an http(s) playlist URL")
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Result{}, err
	}
	ua := o.UserAgent
	if ua == "" {
		ua = "IPTVOS-Importer/1.0"
	}
	req.Header.Set("User-Agent", ua)
	client := o.Client
	if client == nil {
		client = webhooks.SourceClient(fetchTimeout, o.Proxy) // never into the server's own network
	}
	resp, err := client.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("playlist download failed: %s", resp.Status)
	}
	if resp.ContentLength > MaxPlaylistBytes {
		return Result{}, ErrTooLarge
	}
	res, err := Parse(resp.Body)
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("playlist download took longer than %d minutes", int(fetchTimeout/time.Minute))
	}
	return res, err
}

// capReader fails with ErrTooLarge once more than n bytes were read.
type capReader struct {
	r io.Reader
	n int64
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.n < 0 {
		return 0, ErrTooLarge
	}
	if int64(len(p)) > c.n+1 {
		p = p[:c.n+1]
	}
	k, err := c.r.Read(p)
	c.n -= int64(k)
	if c.n < 0 {
		return k, ErrTooLarge
	}
	return k, err
}

// readLine returns the next line (with its line end); long reports a line
// over maxLineBytes (its content is dropped).
func readLine(br *bufio.Reader) (line string, long bool, err error) {
	var buf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if !long {
			if len(buf)+len(chunk) > maxLineBytes+2 { // + "\r\n"
				long, buf = true, nil
			} else {
				buf = append(buf, chunk...)
			}
		}
		switch {
		case err == bufio.ErrBufferFull:
			continue
		case err == io.EOF && len(buf) == 0 && !long:
			return "", false, io.EOF
		case err == io.EOF:
			return string(buf), long, nil // the last line has no line end
		}
		return string(buf), long, err
	}
}

// Parse reads an extended M3U playlist (#EXTINF with tvg-* / group-title
// attributes; #EXTGRP names the group of an entry without group-title).
// Per-channel request headers (#EXTVLCOPT http-user-agent /
// http-referrer, #EXTHTTP, #KODIPROP stream headers, a "|User-Agent=…" URL
// suffix) are kept on the entry. A playlist over MaxPlaylistBytes fails with
// ErrTooLarge.
func Parse(r io.Reader) (Result, error) {
	br := bufio.NewReaderSize(&capReader{r: r, n: MaxPlaylistBytes}, 64<<10)
	var res Result
	var cur *store.ImportEntry
	var group string // the #EXTGRP of the entry
	live := false    // its tvg-type says it is a channel
	var hdr headers  // options seen since the last URL (some lists put them before #EXTINF)
	for {
		raw, long, err := readLine(br)
		if err == io.EOF {
			break
		}
		if err != nil {
			return Result{}, err
		}
		if long {
			res.LongLines++
			cur, hdr, group = nil, headers{}, ""
			continue
		}
		line := cleanLine(decodeLine(raw))
		switch {
		case strings.HasPrefix(line, "#EXTM3U"):
			res.EPGURLs = appendGuides(res.EPGURLs, line)
		case strings.HasPrefix(line, "#EXTINF"):
			e := store.ImportEntry{}
			head, name := splitExtinf(line)
			live = false
			for _, m := range attrs(head) {
				switch m[0] {
				case "tvg-name":
					if e.Name == "" {
						e.Name = m[1]
					}
				case "tvg-logo":
					e.Logo = m[1]
				case "tvg-id":
					e.TvgID = m[1]
				case "group-title":
					e.Group = m[1]
				case "tvg-type":
					switch strings.ToLower(strings.TrimSpace(m[1])) {
					case "radio":
						live, e.Radio = true, true
					case "live", "stream", "channel":
						live = true
					case "movie", "movies", "vod":
						e.Kind = "movie"
					case "series", "serie", "episode":
						e.Kind = "series"
					}
				case "catchup-days", "tvg-rec", "timeshift":
					if d := atoi(m[1]); d > e.CatchupDays {
						e.CatchupDays = min(d, maxCatchupDays)
					}
				case "radio":
					if v := strings.ToLower(strings.TrimSpace(m[1])); v == "true" || v == "1" || v == "yes" {
						e.Radio = true
					}
				case "tvg-shift":
					e.EPGShift = shiftMinutes(m[1])
				case "tvg-chno":
					if n := atoi(m[1]); n > 0 && n < 1_000_000 {
						e.ChNo = n
					}
				}
			}
			if name != "" {
				e.Name = name // the display name after the comma wins
			}
			cur = &e
		case hdr.directive(line):
		case strings.HasPrefix(line, "#EXTGRP:"):
			group = strings.TrimSpace(line[len("#EXTGRP:"):])
		case line == "" || strings.HasPrefix(line, "#"):
			// other directives (#EXT-X-…) are ignored
		case cur == nil:
			hdr, group = headers{}, "" // a URL without #EXTINF
		default:
			u, suffix := splitURLHeaders(line)
			hdr.pipe(suffix)
			if !store.ValidSourceURL(u) {
				res.Rejected++ // not a stream protocol (file:, pipe:, …): left out
				cur, hdr, group = nil, headers{}, ""
				continue
			}
			cur.URL = u
			cur.UserAgent, cur.Referer = hdr.ua, hdr.referer
			cur.Name = truncate(strings.TrimSpace(cur.Name), maxNameBytes)
			cur.Group = strings.TrimSpace(cur.Group)
			if cur.Group == "" {
				cur.Group = group
			}
			if cur.Group == "" {
				cur.Group = "Uncategorized"
			}
			cur.Type = "live"
			if p := strings.ToLower(u); cur.Kind != "" || strings.Contains(p, "/movie/") || strings.Contains(p, "/series/") || !live && isFile(u) {
				cur.Type = "vod"
			}
			res.Entries = append(res.Entries, *cur)
			cur, hdr, group = nil, headers{}, ""
		}
	}
	return res, nil
}

// maxCatchupDays bounds a playlist's archive length (a typo is not a year).
const maxCatchupDays = 365

// atoi reads a small non-negative number ("7", " 7 "); 0 when it is none.
func atoi(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 || n > 1_000_000 {
		return 0
	}
	return n
}

// shiftMinutes turns tvg-shift (hours, "+1", "-2.5") into minutes, at most a day either way.
func shiftMinutes(s string) int {
	h, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(h) || h < -24 || h > 24 {
		return 0
	}
	return int(math.Round(h * 60))
}

// appendGuides adds the guide URLs of an #EXTM3U header (comma-separated in
// x-tvg-url / url-tvg) that are not there yet.
func appendGuides(out []string, line string) []string {
	for _, m := range attrs(line) {
		if k := m[0]; k != "x-tvg-url" && k != "url-tvg" {
			continue
		}
		for _, u := range strings.Split(m[1], ",") {
			u = strings.TrimSpace(u)
			p, err := url.Parse(u)
			if err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" || len(u) > 2048 || slices.Contains(out, u) || len(out) >= 10 {
				continue
			}
			out = append(out, u)
		}
	}
	return out
}

// truncate cuts s to at most n bytes without splitting a UTF-8 character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.TrimSpace(s[:n])
}

// headers are the request headers a player sends for one entry.
type headers struct{ ua, referer string }

// set keeps a user agent or referer by its header name (others are ignored).
// A value with control characters (CR/LF from #EXTHTTP JSON or a %0D%0A URL
// suffix) is dropped, as the channel editor would refuse it.
func (h *headers) set(name, value string) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > maxHeaderBytes || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "user-agent", "http-user-agent":
		h.ua = value
	case "referer", "referrer", "http-referer", "http-referrer":
		h.referer = value
	}
}

// directive reads an #EXTVLCOPT, #EXTHTTP or #KODIPROP line (true: it was one).
func (h *headers) directive(line string) bool {
	tag, rest, ok := strings.Cut(line, ":")
	if !ok {
		return false
	}
	switch strings.ToUpper(tag) {
	case "#EXTVLCOPT": // http-user-agent=… / http-referrer=…
		if k, v, ok := strings.Cut(rest, "="); ok {
			h.set(k, v)
		}
	case "#EXTHTTP": // {"User-Agent":"…","Referer":"…"}
		var m map[string]string
		if json.Unmarshal([]byte(rest), &m) == nil {
			for k, v := range m {
				h.set(k, v)
			}
		}
	case "#KODIPROP": // inputstream.adaptive.stream_headers=User-Agent=…&Referer=…
		if k, v, ok := strings.Cut(rest, "="); ok && strings.HasSuffix(strings.ToLower(k), "_headers") {
			h.pipe(v)
		}
	default:
		return false
	}
	return true
}

// pipe reads Kodi-style headers: "User-Agent=…&Referer=…" (values URL-encoded).
func (h *headers) pipe(s string) {
	for _, kv := range strings.Split(s, "&") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if dv, err := url.QueryUnescape(v); err == nil {
			v = dv
		}
		h.set(k, v)
	}
}

// splitURLHeaders splits "http://x/1.ts|User-Agent=…" into the URL and the
// header part ("" when there is none).
func splitURLHeaders(line string) (string, string) {
	if i := strings.LastIndexByte(line, '|'); i > 0 && strings.Contains(line[i+1:], "=") {
		return strings.TrimSpace(line[:i]), line[i+1:]
	}
	return line, ""
}

var singleQuoted = regexp.MustCompile(`^='.*?'(?:[\s,]|$)`)

// splitExtinf splits "#EXTINF:-1 attr="x, y" ...,Display Name" at the first
// comma outside quotes. A single quote counts only around a whole value
// (attr='x, y'): a name may have an apostrophe.
func splitExtinf(line string) (head, name string) {
	inQuote, skip := false, 0
	for i, r := range line {
		switch r {
		case '"':
			if i >= skip {
				inQuote = !inQuote
			}
		case '=':
			if m := singleQuoted.FindStringIndex(line[i:]); m != nil && !inQuote && i >= skip {
				skip = i + m[1] - 1
			}
		case ',':
			if !inQuote && i >= skip {
				return line[:i], strings.TrimSpace(line[i+1:])
			}
		}
	}
	return line, ""
}

// PrefixOf returns the part before " | " ("DE | SPORT" → "DE"), or "".
func PrefixOf(group string) string {
	if i := strings.Index(group, "|"); i > 0 {
		return strings.TrimSpace(group[:i])
	}
	return ""
}

// decodeLine reads what is no UTF-8 in a line as Windows-1252, the encoding of
// older playlists (ISO-8859-1 is a part of it). In a URL such a byte is
// escaped: the server knows it as that byte.
func decodeLine(raw string) string {
	if utf8.ValidString(raw) {
		return raw
	}
	isURL := !strings.HasPrefix(strings.TrimSpace(raw), "#")
	var b strings.Builder
	for i := 0; i < len(raw); {
		r, n := utf8.DecodeRuneInString(raw[i:])
		switch {
		case r != utf8.RuneError || n > 1:
			b.WriteString(raw[i : i+n])
		case isURL:
			fmt.Fprintf(&b, "%%%02X", raw[i])
		default:
			b.WriteRune(charmap.Windows1252.DecodeByte(raw[i]))
		}
		i += n
	}
	return b.String()
}

// cleanLine trims a playlist line and drops control characters inside it (a
// bare \r, a U+2028): a name must never be able to add lines to a playlist.
func cleanLine(raw string) string {
	raw = strings.TrimPrefix(raw, string(rune(0xFEFF)))
	if strings.IndexFunc(raw, isControl) >= 0 {
		raw = strings.Map(func(c rune) rune {
			if isControl(c) {
				return -1
			}
			return c
		}, raw)
	}
	return strings.TrimSpace(raw)
}

func isControl(c rune) bool {
	return c < 0x20 || c == 0x7f || c == 0x2028 || c == 0x2029 || c == 0x85
}
