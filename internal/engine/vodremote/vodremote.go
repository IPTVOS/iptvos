// Package vodremote passes a movie or an episode from the address its
// playlist names on to a viewer: the bytes as they come, with the player's
// Range requests, and HLS with its links rewritten. The stream servers use
// it for the titles assigned to them, the panel for the others, so a title
// plays the same way wherever it is delivered from. The viewer never sees
// the source's address.
package vodremote

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
)

// Source is where a title comes from and how its provider wants to be asked.
type Source struct {
	URL       string            `json:"url"`
	UserAgent string            `json:"user_agent,omitempty"`
	Cookie    string            `json:"cookie,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Proxy     string            `json:"proxy,omitempty"` // http://[user:pass@]host:port
	// Route is the provider's proxies (internal/engine/srcproxy), with
	// their table: it takes the place of Proxy.
	Route   *srcproxy.Route `json:"route,omitempty"`
	Private bool            `json:"private,omitempty"` // the source may be in a private network
	// The login in URL when another account of the provider may take its place.
	User string `json:"user,omitempty"`
	Pass string `json:"pass,omitempty"`
}

const (
	bufSize     = 64 << 10
	maxPlaylist = 8 << 20
	maxResumes  = 4 // reconnects in a row without a byte in between
	// DefaultAgent is sent when neither the source nor the player has one.
	DefaultAgent = "VLC/3.0.20 LibVLC/3.0.20"
)

// stallAfter: a source that sends nothing for this long is broken.
var stallAfter = 30 * time.Second

var buffers = sync.Pool{New: func() any { b := make([]byte, bufSize); return &b }}

// StatusError is a source that answered with a status that is no title.
type StatusError struct{ Status int }

func (e *StatusError) Error() string { return "source answered " + strconv.Itoa(e.Status) }

// Refused: the source does not let us in (or has no such title): its address
// may have changed since it was read.
func Refused(err error) bool {
	var s *StatusError
	return errors.As(err, &s) && (s.Status == 401 || s.Status == 403 || s.Status == 404 || s.Status == 410)
}

var (
	// ErrType is an answer that is no media: an error page, for example.
	ErrType    = errors.New("the source's answer is not a video")
	errPrivate = errors.New("the source's address is in a private network")
	errLink    = errors.New("bad link")
)

// Relay passes titles on. The zero value is not usable: New.
type Relay struct {
	seal sealer
	// ResumeWait is the pause before a broken source is asked again
	// (default 500 ms, longer with every try).
	ResumeWait time.Duration
	// Proxies knows the proxies of a source's route and their state.
	// Without it a source with a route is not read.
	Proxies *srcproxy.Pool

	// DialProxy opens the connection to a route's proxy. nil: as to a title's
	// address, so not in a private network unless the title may be in one. A
	// stream server's channels use the same proxies without that rule.
	DialProxy srcproxy.DialFunc

	// ProxyTLS is the TLS configuration for HTTPS proxies; nil uses the
	// system roots.
	ProxyTLS *tls.Config

	mu      sync.Mutex
	clients map[clientKey]*http.Client
	routed  map[clientKey]*http.Transport // per proxy of a route
}

type clientKey struct {
	proxy   string
	private bool
}

// New returns a relay; key seals the links of HLS titles, and links stay
// good as long as the key does.
func New(key []byte) *Relay {
	return &Relay{seal: newSealer(key), clients: map[clientKey]*http.Client{}}
}

// Request is one request of a viewer for a title.
type Request struct {
	Source Source
	// ID names the title: a link of one title is refused for another.
	ID string
	// Link makes the viewer's address of a sealed link of an HLS title;
	// ext is a file extension with its dot. nil: HLS is refused.
	Link func(sealed, ext string) string
	// Sealed is the link the viewer asks for ("": the title itself).
	Sealed string
	// Sent is told how many bytes went out since its last call; false
	// ends the answer.
	Sent func(n int) bool
	// Size is told the file's size once its source said it, before the
	// first byte goes out (never for a link of an HLS title).
	Size func(n int64)
}

// Serve answers a viewer's GET or HEAD. An error before the first byte is
// returned with nothing written, so the caller can answer or try again; one
// after it just ends the answer (nil).
func (rl *Relay) Serve(w http.ResponseWriter, r *http.Request, q Request) error {
	target := q.Source.URL
	if q.Sealed != "" {
		u, err := rl.seal.open(q.ID, q.Sealed)
		if err != nil {
			return errLink
		}
		if target, err = withLogin(u, q.Source); err != nil {
			return err
		}
	}
	tu, err := url.Parse(target)
	if err != nil || (tu.Scheme != "http" && tu.Scheme != "https") || tu.Host == "" {
		return errors.New("the source is no http address")
	}
	if (q.Source.Proxy != "" || q.Source.Route != nil) && !q.Source.Private && !publicName(tu.Hostname()) {
		return errPrivate // the proxy would open it in its own network
	}
	client, err := rl.client(q.Source)
	if err != nil {
		return err
	}
	if q.Source.Route != nil {
		// one request of a viewer is one session: its first fetch chooses
		// the proxy (the title prefers the one it used last), what follows
		// it (a redirect, the rest after a break) goes the same way
		if rl.Proxies == nil {
			return srcproxy.ErrNoProxy
		}
		sess := &srcproxy.Session{Pool: rl.Proxies, Route: *q.Source.Route, Key: "title/" + q.ID,
			Alive: rl.proxyDialer(transport(q.Source.Private)).Alive,
			Make:  func(via *srcproxy.Proxy) http.RoundTripper { return rl.via(via, q.Source.Private) }}
		defer sess.Close()
		client = &http.Client{Transport: sess, CheckRedirect: client.CheckRedirect}
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	rng := r.Header.Get("Range")
	if isPlaylistPath(tu.Path) {
		rng = "" // a playlist is rewritten: always whole
	}
	resp, err := fetch(ctx, client, r, q.Source, target, rng, r.Header.Get("If-Range"))
	if err != nil {
		return err
	}
	defer func() { resp.Body.Close() }()
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		if v := resp.Header.Get("Content-Range"); v != "" {
			w.Header().Set("Content-Range", v)
		}
		w.WriteHeader(resp.StatusCode)
		return nil
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return &StatusError{resp.StatusCode}
	}

	list := isPlaylistType(resp.Header.Get("Content-Type"))
	if !list && isPlaylistPath(resp.Request.URL.Path) && r.Method != http.MethodHead {
		list = peekPlaylist(resp)
	}
	if list {
		if resp.StatusCode == http.StatusPartialContent && r.Method != http.MethodHead {
			resp.Body.Close()
			if resp, err = fetch(ctx, client, r, q.Source, target, "", ""); err != nil {
				return err
			}
			if resp.StatusCode != http.StatusOK {
				return &StatusError{resp.StatusCode}
			}
		}
		return rl.playlist(w, r, resp, q)
	}

	media, err := mediaType(resp.Header.Get("Content-Type"), tu.Path)
	if err != nil {
		return err
	}
	h := w.Header()
	safeHeaders(h, media)
	for _, k := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	if h.Get("Accept-Ranges") == "" && resp.StatusCode == http.StatusPartialContent {
		h.Set("Accept-Ranges", "bytes")
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return nil
	}
	b := newBody(resp)
	b.again = func(rng, ifRange string) (*http.Response, error) {
		return fetch(ctx, client, r, q.Source, target, rng, ifRange)
	}
	if q.Size != nil && q.Sealed == "" && b.total > 0 {
		q.Size(b.total)
	}
	b.wait = rl.ResumeWait
	if b.wait <= 0 {
		b.wait = 500 * time.Millisecond
	}
	defer func() { resp = b.resp }() // the last one is closed above
	b.copy(ctx, w, q.Sent)
	return nil
}

// safeHeaders: the bytes come from a third party. They are shown as media
// and never as a page of this server.
func safeHeaders(h http.Header, media string) {
	h.Set("Content-Type", media)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "no-store")
}

// body is a file on its way, with what is needed to go on after the source
// broke off.
type body struct {
	resp  *http.Response
	pos   int64 // the file's position of the next byte
	end   int64 // the position after the last byte; -1: not known
	total int64 // the file's size; -1: not known
	valid string
	again func(rng, ifRange string) (*http.Response, error)
	wait  time.Duration
}

func newBody(resp *http.Response) *body {
	b := &body{resp: resp, end: -1, total: -1}
	if resp.StatusCode == http.StatusPartialContent {
		start, end, total, ok := contentRange(resp.Header.Get("Content-Range"))
		if !ok {
			return b
		}
		b.pos, b.end, b.total = start, end+1, total
	} else if resp.ContentLength >= 0 {
		b.end, b.total = resp.ContentLength, resp.ContentLength
	}
	if t := resp.Header.Get("ETag"); t != "" && !strings.HasPrefix(t, "W/") {
		b.valid = t
	}
	return b
}

func (b *body) copy(ctx context.Context, w http.ResponseWriter, sent func(int) bool) {
	fl, _ := w.(http.Flusher)
	bp := buffers.Get().(*[]byte)
	defer buffers.Put(bp)
	buf := *bp
	broken := 0
	for {
		n, err := b.resp.Body.Read(buf)
		if n > 0 {
			broken = 0
			if _, werr := w.Write(buf[:n]); werr != nil {
				return // the player went away
			}
			b.pos += int64(n)
			if fl != nil {
				fl.Flush()
			}
			if sent != nil && !sent(n) {
				return
			}
		}
		if err == nil {
			continue
		}
		if b.end < 0 || b.pos >= b.end { // all of it, or no way to tell
			return
		}
		// the source broke off: go on where it stopped
		for {
			if broken++; broken > maxResumes || !sleep(ctx, b.wait*time.Duration(broken)) {
				return
			}
			if done, ok := b.resume(); ok {
				break
			} else if done {
				return
			}
		}
	}
}

// resume asks for the rest. done: the source has another file by now, or no
// Range requests: what was sent cannot be continued.
func (b *body) resume() (done, ok bool) {
	resp, err := b.again(fmt.Sprintf("bytes=%d-%d", b.pos, b.end-1), b.valid)
	if err != nil {
		return false, false
	}
	if resp.StatusCode != http.StatusPartialContent {
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusRequestedRangeNotSatisfiable, false
	}
	start, _, total, good := contentRange(resp.Header.Get("Content-Range"))
	tag := resp.Header.Get("ETag")
	if !good || start != b.pos || (b.total >= 0 && total >= 0 && total != b.total) || (b.valid != "" && tag != "" && tag != b.valid) {
		resp.Body.Close()
		return true, false
	}
	b.resp.Body.Close()
	b.resp = resp
	return false, true
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// contentRange reads "bytes a-b/total" (total -1: "*").
func contentRange(v string) (start, end, total int64, ok bool) {
	v, found := strings.CutPrefix(v, "bytes ")
	if !found {
		return 0, 0, 0, false
	}
	span, size, found := strings.Cut(v, "/")
	if !found {
		return 0, 0, 0, false
	}
	a, z, found := strings.Cut(span, "-")
	if !found {
		return 0, 0, 0, false
	}
	start, err1 := strconv.ParseInt(strings.TrimSpace(a), 10, 64)
	end, err2 := strconv.ParseInt(strings.TrimSpace(z), 10, 64)
	total = -1
	var err3 error
	if s := strings.TrimSpace(size); s != "*" {
		total, err3 = strconv.ParseInt(s, 10, 64)
	}
	return start, end, total, err1 == nil && err2 == nil && err3 == nil && start >= 0 && end >= start
}

func fetch(ctx context.Context, c *http.Client, r *http.Request, src Source, target, rng, ifRange string) (*http.Response, error) {
	ctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(ctx, r.Method, target, nil)
	if err != nil {
		cancel()
		return nil, errors.New("bad source address")
	}
	ua := src.UserAgent
	if ua == "" {
		ua = r.UserAgent()
	}
	if ua == "" {
		ua = DefaultAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")
	if src.Cookie != "" {
		req.Header.Set("Cookie", src.Cookie)
	}
	for k, v := range src.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept-Encoding", "identity")
	if rng != "" {
		req.Header.Set("Range", rng)
		if ifRange != "" {
			req.Header.Set("If-Range", ifRange)
		}
	}
	resp, err := c.Do(req)
	if err != nil {
		cancel()
		return nil, plain(err)
	}
	resp.Body = &stalling{resp.Body, cancel}
	return resp, nil
}

// stalling ends a read that brings nothing for stallAfter; the time a slow
// viewer takes between two reads does not count.
type stalling struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (s *stalling) Read(p []byte) (int, error) {
	t := time.AfterFunc(stallAfter, s.cancel)
	defer t.Stop()
	return s.ReadCloser.Read(p)
}

func (s *stalling) Close() error {
	s.cancel()
	return s.ReadCloser.Close()
}

// publicName: not a name or an address inside a network, as far as it shows.
func publicName(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if a, err := netip.ParseAddr(host); err == nil {
		return Public(a)
	}
	if !strings.Contains(host, ".") { // a local name
		return false
	}
	if last := host[strings.LastIndexByte(host, '.')+1:]; last == "" || last[0] >= '0' && last[0] <= '9' { // an address in another spelling: no top-level domain starts with a digit
		return false
	}
	for _, end := range []string{".localhost", ".local", ".internal", ".lan", ".home.arpa"} {
		if strings.HasSuffix(host, end) {
			return false
		}
	}
	return true
}

// plain is a request's error without the source's address (it often carries
// the provider's login).
func plain(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	switch {
	case errors.Is(err, errPrivate):
		return errPrivate
	case errors.Is(err, errRedirect):
		return errRedirect
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, srcproxy.ErrNoProxy):
		return srcproxy.ErrNoProxy
	case errors.Is(err, srcproxy.ErrFull):
		return srcproxy.ErrFull
	}
	var pe *srcproxy.Error
	if errors.As(err, &pe) && pe.Fault != srcproxy.FaultNone {
		return errors.New(pe.Error()) // names the proxy's failure, never its login
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return errors.New("the source did not answer in time")
	}
	return errors.New("the source could not be reached")
}

var errRedirect = errors.New("the source redirects to an address that is not allowed")

// ProxyURL reads a provider's proxy ("" → nil).
func ProxyURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return nil, errors.New("the provider's proxy is no http address")
	}
	return u, nil
}

// transport is the relay's transport for sources in the given networks.
func transport(private bool) *http.Transport {
	d := &net.Dialer{Timeout: 10 * time.Second}
	if !private {
		// checked after DNS, on the address that is really dialled
		d.Control = func(_, addr string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(addr)
			if err != nil || !Public(ap.Addr()) {
				return errPrivate
			}
			return nil
		}
	}
	return &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 30 * time.Second,
		MaxIdleConnsPerHost: 8, IdleConnTimeout: 90 * time.Second, DisableCompression: true}
}

// kept is a transport several sessions share: a session that ends leaves
// its idle connections to the next.
type kept struct{ http.RoundTripper }

// via is the transport through a route's proxy (nil: directly), kept per
// proxy so that a title's requests reuse their connections. Of a proxy with a
// connection limit none stays open behind a session: nobody counts it there.
func (rl *Relay) via(p *srcproxy.Proxy, private bool) http.RoundTripper {
	k := clientKey{private: private}
	if p != nil {
		k.proxy = "\x00" + p.Kind + "\x00" + p.Addr + "\x00" + p.User + "\x00" + p.Pass
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()
	share := func(t *http.Transport) http.RoundTripper {
		if p != nil && rl.Proxies.Limited(p.ID) {
			return t
		}
		return kept{t}
	}
	if t := rl.routed[k]; t != nil {
		return share(t)
	}
	t := transport(private)
	if p != nil {
		t = rl.proxyDialer(t).Transport(t, *p)
	}
	if rl.routed == nil || len(rl.routed) >= 256 { // proxies that were changed long ago
		for _, old := range rl.routed {
			old.CloseIdleConnections()
		}
		rl.routed = map[clientKey]*http.Transport{}
	}
	rl.routed[k] = t
	return share(t)
}

// proxyDialer reaches the proxies as t reaches a source.
func (rl *Relay) proxyDialer(t *http.Transport) *srcproxy.Dialer {
	dial := rl.DialProxy
	if dial == nil {
		dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := t.DialContext(ctx, network, addr)
			if errors.Is(err, errPrivate) { // that says nothing about the proxy
				return nil, &srcproxy.Error{Fault: srcproxy.FaultProxy, Why: srcproxy.WhyPrivate, Err: err}
			}
			return c, err
		}
	}
	return &srcproxy.Dialer{Dial: dial, ConnectTimeout: 10 * time.Second, TLS: rl.ProxyTLS}
}

func (rl *Relay) client(src Source) (*http.Client, error) {
	k := clientKey{src.Proxy, src.Private}
	if src.Route != nil {
		k.proxy = "\x00route" // the session brings its own transport: only the redirect rule is used
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if c := rl.clients[k]; c != nil {
		return c, nil
	}
	proxy, err := ProxyURL(src.Proxy)
	if err != nil {
		return nil, err
	}
	proxied := proxy != nil || src.Route != nil
	tr := transport(src.Private)
	if proxy != nil {
		tr.Proxy = http.ProxyURL(proxy)
	}
	c := &http.Client{Transport: tr, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.User != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
			return errRedirect
		}
		if proxied && !src.Private && !publicName(req.URL.Hostname()) {
			return errPrivate
		}
		// never the address we came from: it carries the provider's login
		req.Header.Del("Referer")
		if v := via[0].Header.Get("Referer"); v != "" {
			req.Header.Set("Referer", v)
		}
		return nil
	}}
	if len(rl.clients) >= 256 { // proxies that were changed long ago
		for k, old := range rl.clients {
			old.CloseIdleConnections()
			delete(rl.clients, k)
		}
	}
	rl.clients[k] = c
	return c, nil
}

var special = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("64:ff9b::/96")}

// Public: an address on the internet, not in a server's own network.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	for _, p := range special {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// byExt are the types of what titles are made of, for sources that send a
// wrong or no type.
var byExt = map[string]string{".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/quicktime", ".mkv": "video/x-matroska",
	".webm": "video/webm", ".avi": "video/x-msvideo", ".ts": "video/mp2t", ".mpg": "video/mpeg", ".mpeg": "video/mpeg",
	".wmv": "video/x-ms-wmv", ".flv": "video/x-flv", ".m4s": "video/iso.segment", ".aac": "audio/aac", ".m4a": "audio/mp4",
	".mp3": "audio/mpeg", ".ac3": "audio/ac3", ".vtt": "text/vtt", ".key": "application/octet-stream"}

// mediaType is the type the viewer gets. Many providers send movies as a
// download or as plain text: the file's name decides then. Pages and JSON
// (an error with status 200) are refused.
func mediaType(ct, p string) (string, error) {
	media, _, _ := mime.ParseMediaType(ct)
	switch media {
	case "text/html", "application/xhtml+xml", "application/json", "text/xml", "application/xml", "text/javascript", "application/javascript", "image/svg+xml":
		return "", ErrType
	case "text/vtt", "application/mp4", "application/x-matroska":
		return media, nil
	}
	if strings.HasPrefix(media, "video/") || strings.HasPrefix(media, "audio/") {
		return media, nil
	}
	if t := byExt[strings.ToLower(path.Ext(p))]; t != "" {
		return t, nil
	}
	return "application/octet-stream", nil
}

func isPlaylistPath(p string) bool {
	e := strings.ToLower(path.Ext(p))
	return e == ".m3u8" || e == ".m3u"
}

func isPlaylistType(ct string) bool { return strings.Contains(strings.ToLower(ct), "mpegurl") }

// peekPlaylist looks whether the answer to a .m3u8 address is a playlist
// (its type did not say so).
func peekPlaylist(resp *http.Response) bool {
	head := make([]byte, 16)
	n, _ := io.ReadFull(resp.Body, head)
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(head[:n]), resp.Body), resp.Body}
	return bytes.HasPrefix(bytes.TrimPrefix(head[:n], []byte("\xEF\xBB\xBF")), []byte("#EXTM3U"))
}
