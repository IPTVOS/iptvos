// Package probe checks a single upstream stream without FFmpeg: it opens one
// connection, reads a short sample (MPEG-TS) or one segment (HLS, DASH),
// detects codecs, resolution and bitrate, and closes the connection again.
//
// Exactly one connection is open at any time (HLS playlists or the DASH
// manifest and the segment are fetched one after another, keep-alive is
// off), so a check never uses more than one slot of a provider line.
package probe

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
)

type Options struct {
	UserAgent string        // "" = an FFmpeg-like default, as the ingest uses
	Referer   string        // optional (the channel's, from its playlist)
	Proxy     *url.URL      // optional HTTP(S)/SOCKS5 proxy
	Timeout   time.Duration // whole check (default 20s)
	Sample    time.Duration // MPEG-TS sample length (default 3s)
	// MaxBandwidth is the source row's highest bandwidth (bits/s, 0: none):
	// the check of a DASH source reads what the channel would play.
	MaxBandwidth int64
	// Dial replaces the plain dialer (nil: net.Dialer), e.g. to keep a check
	// run for the panel off this machine's own services.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Transport replaces the check's own transport (a provider's source
	// through its proxies); Proxy and Dial are then not used.
	Transport http.RoundTripper
}

// DefaultUserAgent mirrors FFmpeg's libavformat, which the ingest uses when
// no user agent is configured.
const DefaultUserAgent = "Lavf/61.7.100"

type Result struct {
	OK          bool      `json:"ok"`
	Error       string    `json:"error,omitempty"`
	ErrorKey    string    `json:"error_key,omitempty"` // the text of Error in the reader's language, where there is one (DASH)
	HTTPStatus  int       `json:"http_status,omitempty"`
	Format      string    `json:"format,omitempty"` // mpegts | hls | dash | mp4 | mkv | radio | unknown
	LatencyMS   int       `json:"latency_ms"`
	BitrateKbps int       `json:"bitrate_kbps,omitempty"`
	Video       string    `json:"video,omitempty"`
	Audio       []string  `json:"audio,omitempty"`
	Width       int       `json:"width,omitempty"`
	Height      int       `json:"height,omitempty"`
	Variants    int       `json:"variants,omitempty"` // HLS master playlists; the pictures of a DASH manifest
	CheckedAt   time.Time `json:"checked_at"`
}

type prober struct {
	client *http.Client
	ua     string
	ref    string
}

func Probe(ctx context.Context, raw string, o Options) Result {
	res := Result{CheckedAt: time.Now().UTC()}
	if o.Timeout <= 0 {
		o.Timeout = 20 * time.Second
	}
	if o.Sample <= 0 {
		o.Sample = 3 * time.Second
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		res.Error = "unsupported URL (only http/https can be checked)"
		return res
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()

	tr := &http.Transport{
		DisableKeepAlives:     true, // the provider sees the connection end right away
		ResponseHeaderTimeout: 10 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		MaxConnsPerHost:       1,
	}
	dial := o.Dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	}
	tr.DialContext = source.ICYDial(dial) // older radio servers answer "ICY 200 OK"
	if o.Proxy != nil {
		tr.Proxy = http.ProxyURL(o.Proxy)
	}
	defer tr.CloseIdleConnections()
	var rt http.RoundTripper = tr
	if o.Transport != nil {
		rt = o.Transport
	}
	p := &prober{client: &http.Client{Transport: rt}, ua: o.UserAgent, ref: o.Referer}
	if p.ua == "" {
		p.ua = DefaultUserAgent
	}

	start := time.Now()
	resp, err := p.get(ctx, u.String())
	if err != nil {
		res.Error = cleanErr(err)
		return res
	}
	defer resp.Body.Close()
	res.LatencyMS = int(time.Since(start).Milliseconds())
	res.HTTPStatus = resp.StatusCode
	if resp.StatusCode != http.StatusOK {
		res.Error = "HTTP " + resp.Status
		return res
	}

	br := bufio.NewReaderSize(resp.Body, 64<<10)
	head, _ := br.Peek(1024)
	// A radio station's .m3u or .pls list names the stream's address: the
	// check goes on there, after this connection ended.
	for hop := 0; hop < 2 && source.MayBeStationList(resp.Header.Get("Content-Type"), resp.Request.URL); hop++ {
		list, _ := br.Peek(16 << 10)
		next, ok := source.StationAddress(list, resp.Request.URL)
		if !ok {
			break
		}
		resp.Body.Close()
		if resp, err = p.get(ctx, next); err != nil {
			res.Error = cleanErr(err)
			return res
		}
		defer resp.Body.Close()
		if res.HTTPStatus = resp.StatusCode; resp.StatusCode != http.StatusOK {
			res.Error = "HTTP " + resp.Status
			return res
		}
		br = bufio.NewReaderSize(resp.Body, 64<<10)
		head, _ = br.Peek(1024)
	}
	switch {
	case bytes.Contains(head, []byte("#EXTM3U")):
		res.Format = "hls"
		p.hls(ctx, br, resp.Request.URL, &res)
	case isMPD(br, head):
		res.Format = "dash"
		p.dash(ctx, br, resp, o.MaxBandwidth, &res)
	case syncOffset(head) >= 0:
		res.Format = "mpegts"
		p.mpegts(ctx, br, o.Sample, &res)
	case len(head) >= 8 && string(head[4:8]) == "ftyp":
		res.Format, res.OK = "mp4", true
	case len(head) >= 4 && bytes.Equal(head[:4], []byte{0x1A, 0x45, 0xDF, 0xA3}):
		res.Format, res.OK = "mkv", true
	case p.radio(br, resp.Header.Get("Content-Type"), &res):
	default:
		res.Format = "unknown"
		res.Error = "no playable data (content type " + resp.Header.Get("Content-Type") + ")"
	}
	return res
}

// radio checks an answer that is a radio station's sound (MP3 or AAC
// frames, not MPEG-TS); false: it is none.
func (p *prober) radio(br *bufio.Reader, contentType string, res *Result) bool {
	head, _ := br.Peek(3000)
	switch codec := source.Station(contentType, head); codec {
	case "":
		return false
	case "other":
		res.Format, res.Error = "radio", source.ErrNoTS.Error()
	default:
		res.Format, res.Audio, res.OK = "radio", []string{codec}, true
	}
	return true
}

func (p *prober) get(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", p.ua)
	if p.ref != "" {
		req.Header.Set("Referer", p.ref)
	}
	req.Header.Set("Accept", "*/*")
	return p.client.Do(req)
}

func cleanErr(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err.Error()
	}
	return err.Error()
}

// mpegts samples a continuous TS stream for d (or 6 MB) and analyzes it.
func (p *prober) mpegts(ctx context.Context, r io.Reader, d time.Duration, res *Result) {
	var buf bytes.Buffer
	start := time.Now()
	chunk := make([]byte, 32<<10)
	for time.Since(start) < d && buf.Len() < 6<<20 && ctx.Err() == nil {
		n, err := r.Read(chunk)
		buf.Write(chunk[:n])
		if err != nil {
			break
		}
	}
	elapsed := time.Since(start).Seconds()
	if buf.Len() < 188*10 {
		res.Error = "stream sent almost no data"
		return
	}
	if elapsed > 0.5 {
		res.BitrateKbps = int(float64(buf.Len()) * 8 / elapsed / 1000)
	}
	info := analyzeTS(buf.Bytes())
	info.apply(res)
	res.OK = res.Video != "" || len(res.Audio) > 0
	if !res.OK {
		res.Error = "no audio or video tracks found"
	}
}

// isMPD tells whether the answer is a DASH manifest: its root element may
// come after a declaration and comments that fill more than the first
// kilobyte, so a text that begins like XML is read on for it (64 KB).
func isMPD(br *bufio.Reader, head []byte) bool {
	if bytes.Contains(head, []byte("<MPD")) {
		return true
	}
	if !bytes.HasPrefix(bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xEF\xBB\xBF")), " \t\r\n"), []byte("<")) || len(head) < 1024 {
		return false
	}
	more, _ := br.Peek(64 << 10)
	return bytes.Contains(more, []byte("<MPD"))
}

// dash reads a manifest as the stream servers do (source.DescribeDASH): what
// would play comes from the manifest, and one segment of it is asked for to
// see that it is there. The bitrate is the one the manifest names.
func (p *prober) dash(ctx context.Context, r io.Reader, resp *http.Response, maxBandwidth int64, res *Result) {
	body, _ := io.ReadAll(io.LimitReader(r, 8<<20+1))
	now := time.Now()
	if at, err := http.ParseTime(resp.Header.Get("Date")); err == nil {
		now = at // a live manifest counts by its server's clock
	}
	info, err := source.DescribeDASH(body, resp.Request.URL, maxBandwidth, now)
	res.Video, res.Width, res.Height, res.Variants = info.Video, info.Width, info.Height, info.Representations
	res.BitrateKbps = int(info.Bandwidth / 1000)
	if info.Audio != "" {
		res.Audio = []string{info.Audio}
	}
	switch {
	case errors.Is(err, source.ErrDASHEncrypted):
		res.Error, res.ErrorKey = err.Error(), "admin.chk_err_dash_encrypted"
		return
	case errors.Is(err, source.ErrDASHEmpty):
		res.Error, res.ErrorKey = err.Error(), "admin.chk_err_dash_empty"
		return
	case err != nil:
		res.Error, res.ErrorKey = err.Error(), "admin.chk_err_dash_unsupported"
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.Segment.String(), nil)
	if err != nil {
		res.Error = "bad segment URL"
		return
	}
	req.Header.Set("User-Agent", p.ua)
	if p.ref != "" {
		req.Header.Set("Referer", p.ref)
	}
	if info.Size >= 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", info.Offset, info.Offset+info.Size-1))
	}
	seg, err := p.client.Do(req)
	if err != nil {
		res.Error = cleanErr(err)
		return
	}
	n, _ := io.Copy(io.Discard, io.LimitReader(seg.Body, 16<<20))
	seg.Body.Close()
	switch {
	case seg.StatusCode != http.StatusOK && seg.StatusCode != http.StatusPartialContent:
		res.Error, res.ErrorKey = "segment: HTTP "+seg.Status, "admin.chk_err_dash_segment"
	case n == 0:
		res.Error = "empty segment"
	default:
		res.OK = true
	}
}

type variant struct {
	uri       string
	bandwidth int
	w, h      int
}

// hls resolves a master playlist to its best variant, then downloads the
// newest complete segment and analyzes it. Requests run strictly in sequence.
func (p *prober) hls(ctx context.Context, r io.Reader, base *url.URL, res *Result) {
	body, _ := io.ReadAll(io.LimitReader(r, 2<<20))
	variants, segs := parsePlaylist(string(body))
	if len(variants) > 0 {
		res.Variants = len(variants)
		best := variants[0]
		for _, v := range variants[1:] {
			if v.bandwidth > best.bandwidth {
				best = v
			}
		}
		res.Width, res.Height = best.w, best.h
		vu, err := base.Parse(best.uri)
		if err != nil {
			res.Error = "bad variant URL"
			return
		}
		resp, err := p.get(ctx, vu.String())
		if err != nil {
			res.Error = cleanErr(err)
			return
		}
		body, _ = io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			res.Error = "variant playlist: HTTP " + resp.Status
			return
		}
		base = resp.Request.URL
		_, segs = parsePlaylist(string(body))
	}
	if len(segs) == 0 {
		res.Error = "playlist has no segments"
		return
	}
	// The newest segment can still be incomplete on some origins; take the one before.
	seg := segs[len(segs)-1]
	if len(segs) > 2 {
		seg = segs[len(segs)-2]
	}
	su, err := base.Parse(seg.uri)
	if err != nil {
		res.Error = "bad segment URL"
		return
	}
	resp, err := p.get(ctx, su.String())
	if err != nil {
		res.Error = cleanErr(err)
		return
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		res.Error = "segment: HTTP " + resp.Status
		return
	}
	if seg.dur > 0 {
		res.BitrateKbps = int(float64(len(data)) * 8 / seg.dur / 1000)
	}
	if syncOffset(data) < 0 {
		// fMP4 / CMAF segments: reachable and non-empty is all we verify.
		res.OK = len(data) > 0
		if !res.OK {
			res.Error = "empty segment"
		}
		return
	}
	info := analyzeTS(data)
	w, h := res.Width, res.Height
	info.apply(res)
	if res.Width == 0 {
		res.Width, res.Height = w, h
	}
	res.OK = res.Video != "" || len(res.Audio) > 0
	if !res.OK {
		res.Error = "no audio or video tracks found"
	}
}

type segment struct {
	uri string
	dur float64
}

func parsePlaylist(s string) (variants []variant, segs []segment) {
	var pendingVar *variant
	var pendingDur float64
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF:"):
			v := variant{}
			attrs := line[len("#EXT-X-STREAM-INF:"):]
			for _, kv := range splitAttrs(attrs) {
				k, val, _ := strings.Cut(kv, "=")
				switch k {
				case "BANDWIDTH":
					v.bandwidth, _ = strconv.Atoi(val)
				case "RESOLUTION":
					ws, hs, _ := strings.Cut(val, "x")
					v.w, _ = strconv.Atoi(ws)
					v.h, _ = strconv.Atoi(hs)
				}
			}
			pendingVar = &v
		case strings.HasPrefix(line, "#EXTINF:"):
			d, _, _ := strings.Cut(line[len("#EXTINF:"):], ",")
			pendingDur, _ = strconv.ParseFloat(strings.TrimSpace(d), 64)
		case strings.HasPrefix(line, "#"):
		default:
			if pendingVar != nil {
				pendingVar.uri = line
				variants = append(variants, *pendingVar)
				pendingVar = nil
			} else {
				segs = append(segs, segment{uri: line, dur: pendingDur})
				pendingDur = 0
			}
		}
	}
	return variants, segs
}

// splitAttrs splits an HLS attribute list on commas outside quotes.
func splitAttrs(s string) []string {
	var out []string
	inQ, start := false, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			inQ = !inQ
		case ',':
			if !inQ {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// Summary is a short human-readable line, e.g. "H.264 1920×1080 · AAC · 5.2 Mbit/s".
func (r Result) Summary() string {
	var parts []string
	if r.Video != "" {
		v := r.Video
		if r.Width > 0 {
			v += fmt.Sprintf(" %d×%d", r.Width, r.Height)
		}
		parts = append(parts, v)
	}
	if len(r.Audio) > 0 {
		parts = append(parts, strings.Join(r.Audio, "+"))
	}
	if r.BitrateKbps > 0 {
		parts = append(parts, fmt.Sprintf("%.1f Mbit/s", float64(r.BitrateKbps)/1000))
	}
	return strings.Join(parts, " · ")
}
