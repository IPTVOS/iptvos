// Package source reads a channel's source natively, without FFmpeg: HTTP(S)
// MPEG-TS, HLS (hls.go), MPEG-DASH without encryption (dash.go), RTSP(S)
// (muxed into MPEG-TS, rtsp.go) and UDP (udp.go). HTTPS and RTSP(S) sources
// (HLS and DASH over https too) run in worker
// processes (internal/engine/worker). The sources only FFmpeg reads (RTMP,
// SRT, MP4/FLV over HTTP, playout lists; ViaFFmpeg) are checked here and run
// by internal/engine/ffsrc.
//
// A sink may get an empty batch: it marks the start of a new stream inside
// the session (the next file of a playout list, an HLS discontinuity), which
// the channel joins like a new session.
package source

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Spec is one source of a channel.
type Spec struct {
	URL       string `json:"url"`
	UserAgent string `json:"user_agent,omitempty"`
	Cookie    string `json:"cookie,omitempty"`
	// Proxy is the HTTP proxy an HTTP(S) source is read through,
	// http://[user:pass@]host:port ("": none). Other sources ignore it.
	Proxy string `json:"proxy,omitempty"`
	// Route is the operator's proxies an HTTP(S) source goes out through
	// (internal/engine/srcproxy): one, or a group with failover. It takes
	// the place of Proxy. RouteKey is what remembers the proxy it used:
	// the channel.
	Route    *srcproxy.Route   `json:"route,omitempty"`
	RouteKey string            `json:"route_key,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	// Playout is the file list of a "playout:" source (a 24/7 channel made
	// of files; ffsrc plays it).
	Playout *Playout `json:"playout,omitempty"`
	// HLSMaxBandwidth picks the variant of an HLS master playlist: the
	// highest bandwidth at or below it (bits/s; the lowest when every one is
	// above). 0: the highest. The video of a DASH manifest is picked by it
	// the same way.
	HLSMaxBandwidth int64 `json:"hls_max_bandwidth,omitempty"`

	// The channel's settings for how its sources are read (plan §8, #102);
	// the channel sets them on every source it opens.
	GenPTS       bool `json:"gen_pts,omitempty"`       // FFmpeg: generate missing PTS (-fflags +genpts)
	NativeFrames bool `json:"native_frames,omitempty"` // FFmpeg: read the input at its native frame rate (-re)
	Probesize    int  `json:"probesize,omitempty"`     // FFmpeg: bytes probed before the start (0: FFmpeg's own)
	LowLatency   bool `json:"low_latency,omitempty"`   // LLOD v2: FFmpeg without input buffering and with a short analysis
	LiveEdge     bool `json:"live_edge,omitempty"`     // LLOD v3: an HLS source starts at its newest segment
}

// MaxProbesize is the largest Spec.Probesize (50 MB).
const MaxProbesize = 50 << 20

// Kind classifies how a source session ended.
type Kind int

// Kinds of Error.
const (
	KindTransient Kind = iota // network error, 5xx, 401, 403, an ended body: try again
	KindDead                  // 404, 410, an RTSP source without a usable track: go to the next one
	KindStall                 // connected, but no packets for the stall time
	KindStopped               // the caller stopped it
	KindEnded                 // the source said that it is over (a DASH presentation that ended): the next one; nothing is gained by asking it again at once
)

func (k Kind) String() string {
	switch k {
	case KindDead:
		return "dead"
	case KindStall:
		return "stall"
	case KindStopped:
		return "stopped"
	case KindEnded:
		return "ended"
	}
	return "transient"
}

// Error is how a session ended.
type Error struct {
	Kind   Kind
	Status int // HTTP or RTSP status, 0 when there was none
	Err    error
	// Of a session through a proxy (Spec.Route): whether an answer came
	// through one, and what the proxy did wrong (srcproxy.Fault; ProxyWhy
	// names it). A worker's session tells the agent so, which keeps the
	// proxies' state.
	ProxyAnswered bool
	ProxyFault    srcproxy.Fault
	ProxyWhy      string
}

func (e *Error) Error() string {
	if Empty(e) {
		return fmt.Sprintf("%s: status %d without any data", e.Kind, e.Status)
	}
	if e.Status != 0 {
		return fmt.Sprintf("%s: status %d", e.Kind, e.Status)
	}
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Kind, e.Err)
	}
	return e.Kind.String()
}

func (e *Error) Unwrap() error { return e.Err }

var errEmpty = errors.New("the answer had no data")

// Empty tells whether a session ended because the source answered that all
// is well and then sent nothing at all: a transient error with a status of
// success (so it is the same after it crossed from a worker process). Once
// may be a hiccup; a source that does it again refuses in its own way, and
// trying it a third time only keeps the viewers from the next one.
func Empty(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == KindTransient && e.Status >= 200 && e.Status <= 299
}

// KindOf returns the kind of a session error.
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return KindTransient
}

// hopHeaders may not be set per source.
var hopHeaders = map[string]bool{"host": true, "content-length": true, "transfer-encoding": true,
	"connection": true, "te": true, "trailer": true, "upgrade": true, "keep-alive": true,
	"proxy-authorization": true, "proxy-authenticate": true, "proxy-connection": true}

// rtspOwnHeaders are set by the RTSP client per request; a source may not
// set them.
var rtspOwnHeaders = map[string]bool{"cseq": true, "session": true, "transport": true, "require": true,
	"proxy-require": true, "authorization": true, "range": true, "accept": true}

func cleanValue(v string) bool {
	for _, c := range v {
		if (c < 0x20 && c != '\t') || c == 0x7F {
			return false
		}
	}
	return true
}

// headerAllowed checks a custom header: a token name that is not a hop or
// framing header, and a value without control characters.
func headerAllowed(k, v string) bool {
	if k == "" || !cleanValue(v) {
		return false
	}
	for _, c := range k {
		if c <= ' ' || c >= 0x7F || strings.ContainsRune("()<>@,;:\\\"/[]?={}", c) {
			return false
		}
	}
	return !hopHeaders[strings.ToLower(k)]
}

// Validate checks a source's settings; a bad one is a configuration error,
// not something to retry. User-Agent, cookie and headers are used by HTTP(S)
// and RTSP(S) sources only (the others ignore them), but they are checked
// on every source.
func (s Spec) Validate() error {
	if s.HLSMaxBandwidth < 0 {
		return fmt.Errorf("hls_max_bandwidth must not be negative")
	}
	if s.Probesize < 0 || s.Probesize > MaxProbesize {
		return fmt.Errorf("probesize must be 0 to %d bytes", MaxProbesize)
	}
	if !cleanValue(s.UserAgent) || !cleanValue(s.Cookie) {
		return fmt.Errorf("user agent or cookie has control characters")
	}
	for k, v := range s.Headers {
		if !headerAllowed(k, v) || (IsRTSP(s.URL) && rtspOwnHeaders[strings.ToLower(k)]) {
			return fmt.Errorf("header %q not allowed", k)
		}
	}
	if _, err := ProxyURL(s.Proxy); err != nil {
		return err
	}
	if err := s.Route.Validate(); err != nil {
		return err
	}
	if IsIngest(s.URL) {
		if IngestProto(s.URL) == "" || s.Playout != nil {
			return fmt.Errorf("an own encoder's source is %s or %s", IngestSRT, IngestRTMP)
		}
		return nil
	}
	u, err := url.Parse(s.URL)
	if err != nil {
		return errBadURL
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "playout" {
		if s.Playout == nil {
			return fmt.Errorf("a playout: source needs its file list")
		}
		return s.Playout.Validate()
	}
	if s.Playout != nil {
		return fmt.Errorf("a file list belongs to a playout: source")
	}
	switch scheme {
	case "http", "https", "rtsp", "rtsps", "rtmp", "rtmps":
		if u.Host == "" {
			return errBadURL
		}
	case "srt":
		if u.Hostname() == "" || u.Port() == "" {
			return fmt.Errorf("an srt:// source needs host and port")
		}
	case "udp", "rtp":
		_, err := parseUDP(u)
		return err
	default:
		return errBadURL
	}
	return nil
}

var errBadURL = errors.New("source url must be http(s), rtsp(s), rtmp(s), srt, udp or rtp with a host")

// ffmpegExt are the paths of HTTP(S) sources that are files, not MPEG-TS:
// FFmpeg reads them.
var ffmpegExt = map[string]bool{".mp4": true, ".m4v": true, ".mov": true, ".flv": true}

// ViaFFmpeg tells whether FFmpeg reads the source (internal/engine/ffsrc):
// RTMP(S), SRT, a playout list and HTTP(S) paths ending in .mp4, .m4v,
// .mov or .flv. Everything else is read natively.
func ViaFFmpeg(spec Spec) bool {
	u, err := url.Parse(spec.URL)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "rtmp", "rtmps", "srt", "playout":
		return true
	case "http", "https":
		return ffmpegExt[strings.ToLower(path.Ext(u.Path))]
	}
	return false
}

// Reader opens sources. It is safe for concurrent use.
type Reader struct {
	Client   *http.Client
	Resolver *Resolver
	// ConnectTimeout bounds DNS, TCP, TLS and the response header. Default 5 s.
	ConnectTimeout time.Duration
	// BatchPackets is the number of packets handed over at once. Default 64.
	BatchPackets int
	// ReadBuffer is the size of the read buffer of one session. Default 64 KB.
	ReadBuffer int
	// RTSPTLS is the TLS configuration of rtsps:// sources; nil uses the
	// system roots.
	RTSPTLS *tls.Config

	// HLSTLSInWorker: an HLS source over HTTP whose variant, rendition,
	// key or segments are HTTPS ends with ErrNeedsWorker instead of being
	// read here (the agent's reader, when it has worker processes).
	HLSTLSInWorker bool

	hlsOnce sync.Once
	hlsTr   http.RoundTripper // Client's transport with keep-alive (hls.go)
	hlsMu   sync.Mutex
	hlsLast map[string]hlsResume  // where a retry of a media playlist continues
	dashMem map[string]dashMemory // what sessions of a DASH source learned (dash.go)
	quiet   time.Duration         // hlsQuiet of a test
	hlsTLS  map[string]time.Time  // HLS sources over HTTP that need a worker (NeedsWorker)

	proxyMu sync.Mutex
	proxied map[string]*http.Client // per proxy (Spec.Proxy)

	// Proxies knows the proxies of Spec.Route and their state. Without it
	// a source with a route is not read (never directly instead).
	Proxies *srcproxy.Pool
	// ProxyTLS is the TLS configuration for HTTPS proxies; nil uses the
	// system roots.
	ProxyTLS *tls.Config
}

// NewReader returns a reader with its own transport and resolver.
func NewReader() *Reader {
	r := &Reader{Resolver: NewResolver(30 * time.Second), ConnectTimeout: 5 * time.Second}
	tr := &http.Transport{
		DialContext:           wired(icyDial(r.Resolver.DialContext)),
		TLSHandshakeTimeout:   r.ConnectTimeout,
		ResponseHeaderTimeout: r.ConnectTimeout,
		ForceAttemptHTTP2:     false,
		DisableCompression:    true,
		MaxIdleConnsPerHost:   0,
		DisableKeepAlives:     true,
	}
	r.Client = &http.Client{Transport: tr}
	return r
}

// ProxyURL reads Spec.Proxy ("": nil).
func ProxyURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "http") || u.Host == "" {
		return nil, errors.New("proxy must be http://host:port") // never the value: it may carry a login
	}
	return u, nil
}

// client is the reader's client, through the source's proxy when it has one.
func (r *Reader) client(spec Spec) (*http.Client, error) {
	if spec.Proxy == "" {
		return r.Client, nil
	}
	proxy, err := ProxyURL(spec.Proxy)
	if err != nil {
		return nil, err
	}
	base := http.DefaultTransport
	if r.Client != nil && r.Client.Transport != nil {
		base = r.Client.Transport
	}
	t, ok := base.(*http.Transport)
	if !ok {
		return nil, errors.New("this reader cannot use a proxy")
	}
	r.proxyMu.Lock()
	defer r.proxyMu.Unlock()
	if c := r.proxied[spec.Proxy]; c != nil {
		return c, nil
	}
	t = t.Clone()
	t.Proxy = http.ProxyURL(proxy)
	c := &http.Client{Transport: t}
	if r.proxied == nil || len(r.proxied) >= 256 { // proxies changed long ago
		r.proxied = map[string]*http.Client{}
	}
	r.proxied[spec.Proxy] = c
	return c, nil
}

var batchPool sync.Pool

// GetBatch returns an empty batch buffer for n packets; give it back with
// PutBatch.
func GetBatch(n int) []byte {
	if b, ok := batchPool.Get().(*[]byte); ok && cap(*b) >= n*ts.PacketSize {
		return (*b)[:0]
	}
	return make([]byte, 0, n*ts.PacketSize)
}

// PutBatch returns a batch the sink no longer needs.
func PutBatch(b []byte) { b = b[:0]; batchPool.Put(&b) }

// Routed tells whether spec goes out through the operator's proxies: it has
// a route and is of a kind that can (HTTP and HLS; RTSP, UDP, RTMP and SRT
// cannot and are read directly).
func Routed(spec Spec) bool {
	if spec.Route == nil {
		return false
	}
	u, err := url.Parse(spec.URL)
	return err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https"))
}

// way is the way out of a session with a route.
type way struct {
	*srcproxy.Session
	keep atomic.Bool // keep-alive connections (HLS: many requests to the same hosts)
}

// proxyDialer reaches the proxies as t reaches a source.
func (r *Reader) proxyDialer(t *http.Transport) *srcproxy.Dialer {
	return &srcproxy.Dialer{Dial: t.DialContext, TLS: r.ProxyTLS, ConnectTimeout: r.ConnectTimeout}
}

// AliveProxy looks whether a proxy answers at all (srcproxy.Pool.Check).
func (r *Reader) AliveProxy(ctx context.Context, p srcproxy.Proxy) (srcproxy.Fault, string) {
	t, ok := http.DefaultTransport.(*http.Transport)
	if r.Client != nil && r.Client.Transport != nil {
		t, ok = r.Client.Transport.(*http.Transport)
	}
	if !ok {
		return srcproxy.FaultNone, ""
	}
	return r.proxyDialer(t).Alive(ctx, p)
}

// proxySession is the way out of a session of spec through pool's proxies.
func (r *Reader) proxySession(spec Spec, pool *srcproxy.Pool) (*way, error) {
	base := http.DefaultTransport
	if r.Client != nil && r.Client.Transport != nil {
		base = r.Client.Transport
	}
	t, ok := base.(*http.Transport)
	if !ok || pool == nil {
		return nil, errors.New("this reader cannot use a proxy")
	}
	d := r.proxyDialer(t)
	w := &way{}
	w.Session = &srcproxy.Session{Pool: pool, Route: *spec.Route, Key: spec.RouteKey, Alive: d.Alive, Make: func(via *srcproxy.Proxy) http.RoundTripper {
		var c *http.Transport
		if via == nil {
			c = t.Clone()
		} else {
			c = d.Transport(t, *via)
			c.DialContext = icyDial(c.DialContext) // the base's saw a SOCKS5 or TLS answer of the proxy first, not the station's
		}
		if w.keep.Load() {
			c.DisableKeepAlives = false
			c.MaxIdleConnsPerHost = 8
			c.IdleConnTimeout = 30 * time.Second
		}
		return c
	}}
	return w, nil
}

// Run reads spec until ctx ends or the source fails, handing aligned packet
// batches to sink (the sink owns a batch and gives it back with PutBatch).
// stall returns the current stall time (it may change while running: a
// channel with viewers is stricter). Run always returns an *Error.
//
// With a Handoff in ctx the session may end with ErrHanded, or go on with a
// source of the process before.
func (r *Reader) Run(ctx context.Context, spec Spec, stall func() time.Duration, sink func([]byte)) error {
	h := handoffOf(ctx)
	if h == nil {
		return r.runRouted(ctx, spec, r.Proxies, nil, stall, sink)
	}
	if Routed(spec) { // the proxies' connections are counted in each process
		h.Drop()
		return r.runRouted(WithoutHandoff(ctx), spec, r.Proxies, nil, stall, sink)
	}
	hash := SpecHash(spec)
	defer h.offer(nil)
	from := h.take(hash)
	var err error
	switch {
	case from == nil:
		err = r.runRouted(ctx, spec, nil, nil, stall, sink)
	case from.State.Kind == kindHLS:
		err = r.runHLS(ctx, spec, stall, sink, r.batchPackets(), nil, nil, from)
	default:
		err = r.runHanded(ctx, from, stall, sink)
	}
	if errors.Is(err, ErrHanded) {
		h.Handed().State.Spec = hash
	}
	return err
}

func (r *Reader) batchPackets() int {
	if r.BatchPackets <= 0 {
		return 64
	}
	return r.BatchPackets
}

// RunVia is Run for a session whose proxy was chosen elsewhere (a worker
// process: the agent keeps the proxies' state): through via and no other
// (nil: directly). answered is called once an answer came through the
// proxy; the *Error says what the proxy did.
func (r *Reader) RunVia(ctx context.Context, spec Spec, via *srcproxy.Proxy, answered func(), stall func() time.Duration, sink func([]byte)) error {
	if via == nil {
		spec.Route = nil
		return r.runRouted(ctx, spec, nil, nil, stall, sink)
	}
	spec.Route = &srcproxy.Route{Proxies: []int64{via.ID}, Table: []srcproxy.Proxy{*via}}
	return r.runRouted(ctx, spec, srcproxy.NewPool(), answered, stall, sink)
}

func (r *Reader) runRouted(ctx context.Context, spec Spec, pool *srcproxy.Pool, answered func(), stall func() time.Duration, sink func([]byte)) error {
	if err := spec.Validate(); err != nil {
		return &Error{Kind: KindDead, Err: err}
	}
	var w *way
	if Routed(spec) && !ViaFFmpeg(spec) {
		var err error
		if w, err = r.proxySession(spec, pool); err != nil {
			return &Error{Kind: KindTransient, Err: err} // not dead: the proxies may come
		}
		w.OnAnswered = answered
		defer w.Close()
	}
	err := r.run(ctx, spec, stall, sink, w, 0)
	var e *Error
	if w != nil && errors.As(err, &e) {
		e.ProxyAnswered, e.ProxyFault, e.ProxyWhy = w.Outcome()
	}
	return err
}

// run is Run with the way out of a routed session (w; nil: none); hops counts
// the station lists (radio.go) that led here.
func (r *Reader) run(ctx context.Context, spec Spec, stall func() time.Duration, sink func([]byte), w *way, hops int) error {
	batchN := r.batchPackets()
	if IsRTSP(spec.URL) {
		return r.runRTSP(ctx, spec, stall, sink, batchN)
	}
	if IsUDP(spec.URL) {
		return r.runUDP(ctx, spec, stall, sink, batchN)
	}
	if ViaFFmpeg(spec) {
		return &Error{Kind: KindDead, Err: errors.New("this source is read by FFmpeg, not here")}
	}
	if IsHLS(spec.URL) {
		return r.runHLS(ctx, spec, stall, sink, batchN, nil, w, nil)
	}
	if IsDASH(spec.URL) {
		return r.runDASH(ctx, spec, stall, sink, batchN, nil, w)
	}
	outer := ctx
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var conn net.Conn
	req, err := http.NewRequestWithContext(connOf(ctx, &conn), http.MethodGet, spec.URL, nil)
	if err != nil {
		return &Error{Kind: KindDead, Err: err}
	}
	setHeaders(req, spec)
	client, err := r.client(spec)
	if err != nil {
		return &Error{Kind: KindDead, Err: err}
	}
	if w != nil {
		client = &http.Client{Transport: w}
	}
	// The session's own cookie jar: a cookie that an answer on the way sets
	// (a login that redirects to the stream) goes with the requests that
	// follow it, to the hosts it is meant for by the jar's rules. The
	// source's own Cookie header is sent as before: the standard library
	// leaves it out when a redirect leads to another domain.
	session := *client
	session.Jar, _ = cookiejar.New(nil)
	resp, err := session.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return &Error{Kind: KindStopped, Err: ctx.Err()}
		}
		return &Error{Kind: KindTransient, Err: err}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return &Error{Kind: KindDead, Status: resp.StatusCode}
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return &Error{Kind: KindTransient, Status: resp.StatusCode}
	}
	ct := resp.Header.Get("Content-Type")
	station := isStationList(ct, resp.Request.URL)
	if isPlaylistType(ct) || station { // an HLS playlist behind a URL without .m3u8, or a radio station's list
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylist+1))
		if err != nil || len(body) > maxPlaylist {
			return &Error{Kind: KindTransient, Err: errors.New("playlist could not be read")}
		}
		if next, ok := stationAddress(body, resp.Request.URL); ok {
			if hops >= maxListHops {
				return &Error{Kind: KindDead, Err: errors.New("the list of addresses leads to further lists")}
			}
			resp.Body.Close()
			cancel(nil)
			spec.URL = next
			return r.run(outer, spec, stall, sink, w, hops+1)
		} else if station && !bytes.Contains(body, []byte("#EXT-X-")) {
			return &Error{Kind: KindDead, Err: errors.New("the list names no address")}
		}
		return r.runHLS(ctx, spec, stall, sink, batchN, &hlsFetched{url: resp.Request.URL, body: body, jar: session.Jar}, w, nil)
	}
	if isManifestType(resp.Header.Get("Content-Type")) { // a DASH manifest behind a URL without .mpd
		body, err := io.ReadAll(io.LimitReader(resp.Body, mpdMaxBytes+1))
		if err != nil {
			return &Error{Kind: KindTransient, Err: errors.New("manifest could not be read")}
		}
		return r.runDASH(ctx, spec, stall, sink, batchN, &hlsFetched{url: resp.Request.URL, body: body, jar: session.Jar}, w)
	}

	metaint := icyInterval(resp.Header.Get("icy-metaint"))
	return r.stream(ctx, cancel, stall, sink, &answer{body: bodyOf(resp, conn), status: resp.StatusCode, audio: audioType(ct), metaint: metaint})
}

// runHanded goes on with an MPEG-TS source of the process before.
func (r *Reader) runHanded(ctx context.Context, from *Handed, stall func() time.Duration, sink func([]byte)) error {
	body, err := newHandedBody(from)
	if err != nil {
		return &Error{Kind: KindTransient, Err: err}
	}
	defer body.Close()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stop := context.AfterFunc(ctx, func() { body.Close() }) // net/http does this for its own
	defer stop()
	return r.stream(ctx, cancel, stall, sink, &answer{body: body, status: http.StatusOK, from: &from.State})
}

// answer is a source's answer to be read as a stream.
type answer struct {
	body    io.ReadCloser
	status  int
	audio   audioKind    // what its type says
	metaint int          // ICY metadata every so many bytes (0: none)
	from    *HandedState // it began in the process before
}

// carriedFor is how long a handed source's head start counts that it had in
// the process before: by then it has sent its next burst.
const carriedFor = 30 * time.Second

// stream hands on an answer's packets until it ends.
func (r *Reader) stream(ctx context.Context, cancel context.CancelCauseFunc, stall func() time.Duration, sink func([]byte), ans *answer) error {
	batchN := r.batchPackets()
	began := time.Now() // monotonic: a step of the server's clock is no silence
	var last, burst atomic.Int64
	if ans.from != nil {
		burst.Store(int64(ans.from.Burst))
	}
	errStall := errors.New("stall")
	go func() { // stall watchdog
		t := time.NewTicker(100 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if time.Since(began)-time.Duration(last.Load()) > quiet(stall(), time.Duration(burst.Load())) {
					cancel(errStall)
					ans.body.Close()
					return
				}
			}
		}
	}()

	// ended says how the session ended when reading gave rerr.
	ended := func(rerr error, empty bool) error {
		var known *Error
		switch {
		case errors.Is(context.Cause(ctx), errStall):
			return &Error{Kind: KindStall}
		case ctx.Err() != nil:
			return &Error{Kind: KindStopped, Err: ctx.Err()}
		case errors.As(rerr, &known):
			return known
		case rerr == io.EOF && empty:
			return &Error{Kind: KindTransient, Status: ans.status, Err: errEmpty}
		case rerr == io.EOF:
			return &Error{Kind: KindTransient, Err: io.ErrUnexpectedEOF}
		}
		return &Error{Kind: KindTransient, Err: rerr}
	}

	// A radio station: MP3 or AAC frames, not MPEG-TS (radio.go).
	var body io.Reader = ans.body
	mv, _ := ans.body.(movable)
	if kind := ans.audio; kind != notAudio || ans.metaint > 0 {
		br := audioBody(ans.body, ans.metaint)
		body = br
		head, _ := br.Peek(audioSniff)
		if len(head) > 0 {
			last.Store(int64(time.Since(began)))
		}
		switch sniffed := sniffAudio(head); {
		case looksTS(head): // whatever the type says
			kind = notAudio
		case kind == audioFrames:
		case kind != audioOther || sniffed == audioFrames:
			kind = sniffed
		}
		switch kind {
		case audioOther:
			return &Error{Kind: KindDead, Err: errNoTS}
		case audioFrames:
			rerr := runAudio(ctx, br, batchN, touchAt(began, &last), sink)
			return ended(rerr, false)
		}
		if ans.metaint > 0 {
			mv = nil // the metadata between the bytes has a state of its own
		} else if mv != nil {
			ahead, _ := br.Peek(br.Buffered())
			looked := &lookedAt{movable: mv, ahead: bytes.Clone(ahead), read: int64(len(ahead))}
			mv, body = looked, looked
		}
	}

	h := handoffOf(ctx)
	var file *os.File            // the connection's copy, once the session is asked to leave
	leave := make(chan struct{}) // closed then
	if h != nil && mv != nil {
		h.offer(func() bool {
			f, err := mv.detach()
			if err != nil {
				return false
			}
			file = f
			close(leave)
			return true
		})
	}
	leaving := func() bool {
		select {
		case <-leave:
			return true
		default:
			return false
		}
	}

	bufSize := r.ReadBuffer
	if bufSize < 4*ts.MaxStride { // the aligner may keep two packets back
		bufSize = 64 * 1024
	}
	buf := make([]byte, bufSize)
	have := 0
	var consumed int64 // of the body
	var lead ts.Lead
	var rate governor
	al := newCounting(ctx)
	if ans.from != nil {
		al.Resume(ans.from.Grid)
	}
	empty := ans.from == nil // nothing came yet
	for {
		n, rerr := body.Read(buf[have:])
		if errors.Is(rerr, os.ErrDeadlineExceeded) {
			h.settle() // Ask ended the read, a moment before leave is closed
		}
		have += n
		consumed += int64(n)
		empty = empty && have == 0
		data, used := al.Align(buf[:have])
		al.tell()
		if len(data) > 0 {
			now := time.Now()
			lead.Add(data, now)
			ahead := lead.Burst()
			if ans.from != nil && now.Sub(began) < carriedFor {
				ahead = max(ahead, ans.from.Burst)
			}
			burst.Store(int64(ahead))
			last.Store(int64(now.Sub(began)))
			for len(data) > 0 {
				k := min(len(data)/ts.PacketSize, batchN)
				b := append(GetBatch(batchN), data[:k*ts.PacketSize]...)
				sink(b)
				data = data[k*ts.PacketSize:]
			}
		}
		have = copy(buf, buf[used:have])
		for d := rate.hold(&lead); d > 0 && ctx.Err() == nil && !leaving(); { // steps: the watchdog must not take the wait for silence
			step := min(d, 200*time.Millisecond)
			sleepCtx(ctx, step)
			last.Store(int64(time.Since(began)))
			d -= step
		}
		if leaving() {
			if rest, f, ok := mv.rest(consumed); ok && ctx.Err() == nil && (rerr == nil || errors.Is(rerr, os.ErrDeadlineExceeded)) {
				h.give(&Handed{File: file, State: HandedState{Kind: kindTS, Rest: append(append([]byte(nil), buf[:have]...), rest...),
					Framing: f, Grid: al.Grid(), Burst: time.Duration(burst.Load())}})
				return &Error{Kind: KindStopped, Err: ErrHanded}
			}
			file.Close() // it ended, or nobody knows where it stands
		}
		if rerr != nil {
			return ended(rerr, empty)
		}
	}
}

// Resolver resolves a host on every connection and falls back to the last
// good answer for a while when DNS fails.
type Resolver struct {
	keep   time.Duration
	mu     sync.Mutex
	good   map[string]goodAnswer
	lookup func(ctx context.Context, host string) ([]net.IPAddr, error)
	dialer net.Dialer
}

type goodAnswer struct {
	addrs []net.IPAddr
	at    time.Time
}

// NewResolver keeps the last good answer of a host for keep.
func NewResolver(keep time.Duration) *Resolver {
	return &Resolver{keep: keep, good: map[string]goodAnswer{}, lookup: net.DefaultResolver.LookupIPAddr,
		dialer: net.Dialer{Timeout: 5 * time.Second, KeepAlive: 15 * time.Second}}
}

// Lookup resolves host (an IP is returned as is).
func (r *Resolver) Lookup(ctx context.Context, host string) ([]net.IPAddr, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IPAddr{{IP: ip}}, nil
	}
	lctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	addrs, err := r.lookup(lctx, host)
	cancel()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil && len(addrs) > 0 {
		r.good[host] = goodAnswer{addrs: addrs, at: time.Now()}
		return addrs, nil
	}
	if g, ok := r.good[host]; ok && time.Since(g.at) <= r.keep {
		return g.addrs, nil
	}
	if err == nil {
		err = fmt.Errorf("no address for %s", host)
	}
	return nil, err
}

// DialContext dials the addresses of a host in turn.
func (r *Resolver) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addrs, err := r.Lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	var last error
	for _, a := range addrs {
		c, err := r.dialer.DialContext(ctx, network, net.JoinHostPort(a.IP.String(), port))
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, last
}
