package agent

// Proxy servers (#191, K-252): a server Main gave the role "proxy" stands in
// front of chosen stream servers, so viewers never reach those servers'
// addresses (a block of one address does not stop them). It is the same
// agent in LB mode, enrolled like any server; Main sends it the stream
// servers it fronts (`proxy`, protocol 23) and no channels.
//
//	/x/<lb>/<path>   forwarded to stream server <lb> as /<path>, over mutual
//	                 TLS with the proxy's link certificate (as a relay)
//
// Only the viewer routes are forwarded (/live/, /vod/, /movie/, /series/,
// /timeshift/, /streaming/timeshift.php; HLS playlists and segments with
// them); nothing is cached. The stream server's redirects to its sessions
// come back with the /x/<lb> prefix, so the player stays on the proxy.
//
// The viewer's address: tokens are bound to it, so the proxy passes it in
// uplink.ViewerHeader inside the mutual-TLS link, and a stream server takes
// it only from a peer whose link certificate is one of the proxies Main
// named for it (`proxy` Peers). Everywhere else the header is refused: a
// viewer cannot claim another address by sending it.
//
// Without Main a proxy admits nobody new and stops with the policy, as a
// stream server does (K-251).
//
// A stream server the proxy failed to reach proxyUpFailures times in a row
// is not used through it by Main (the report's Failures). That is
// temporary: the proxy probes each failing stream server every
// proxyProbeEvery (a mutual-TLS handshake over the link) and a success
// resets the count; a failure older than proxyFailWindow no longer counts.
//
// A draining proxy takes no new viewers (drain.go's gate reads the path
// under /x/<lb>/) and its forwards in flight count as viewers.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// proxyPrefix is the forwarded routes' prefix on a proxy server.
const proxyPrefix = "/x/"

// A failing stream server behind a proxy: probed this often, and a failure
// older than the window no longer counts.
const (
	proxyProbeEvery = 15 * time.Second
	proxyFailWindow = 2 * time.Minute
	proxyProbeWait  = 5 * time.Second
)

// proxyState is Main's `proxy` message as the agent keeps it.
type proxyState struct {
	peers map[uint32]bool   // proxies trusted with the viewer's address
	ups   map[uint32]string // stream servers this proxy forwards to: relay address
}

// proxyUp is one stream server's forwarding state on a proxy.
type proxyUp struct {
	addr     string
	tr       *http.Transport
	cert     *tls.Certificate // the link identity the transport was built with
	cas      *x509.CertPool
	failures int
	lastErr  string
	lastOK   time.Time
	lastFail time.Time
	probing  bool      // a probe runs
	probed   time.Time // the last probe's start
}

// proxyFwd is a proxy server's forwarding (its own lock).
type proxyFwd struct {
	mu        sync.Mutex
	ups       map[uint32]*proxyUp
	forwarded atomic.Uint64
	failed    atomic.Uint64
	bytes     atomic.Int64
	active    atomic.Int64 // forwards in flight: the proxy's viewers (drain.go)
	// probeEvery and failWindow: proxyProbeEvery and proxyFailWindow
	// unless set (tests)
	probeEvery atomic.Int64
	failWindow atomic.Int64
}

// applyProxy takes Main's `proxy` message: the trusted proxies and the
// stream servers to forward to (the message is whole).
func (l *LB) applyProxy(c *uplink.ProxyConfig) {
	st := &proxyState{peers: map[uint32]bool{}, ups: map[uint32]string{}}
	if c == nil {
		l.a.peers.replace(nil)
	} else {
		l.a.peers.configure(c.Pins, c.PeerProtocol < 25)
		for _, p := range c.Peers {
			st.peers[p] = true
		}
		for _, u := range c.Upstreams {
			if u.LB != 0 && u.Addr != "" && u.LB != l.id.LB {
				st.ups[u.LB] = u.Addr
			}
		}
	}
	l.proxy.Store(st)
	f := &l.fwd
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, up := range f.ups {
		if addr, ok := st.ups[id]; !ok || addr != up.addr {
			up.tr.CloseIdleConnections()
			delete(f.ups, id)
		}
	}
	l.log.Info("proxy settings from Main applied", "trusted_proxies", len(st.peers), "stream_servers", len(st.ups))
}

// proxyPeers is the set of trusted proxies (nil: none).
func (l *LB) proxyPeers() map[uint32]bool {
	if st := l.proxy.Load(); st != nil {
		return st.peers
	}
	return nil
}

// forwardable is a path a proxy forwards: the viewer routes only.
func forwardable(p string) bool {
	if strings.HasPrefix(p, vodOriginPrefix) || strings.HasPrefix(p, relayPrefix) || p == "/vod/queue.json" {
		return false
	}
	for _, pre := range []string{"/live/", "/vod/", "/movie/", "/series/", "/timeshift/"} {
		if strings.HasPrefix(p, pre) {
			return true
		}
	}
	return p == "/streaming/timeshift.php"
}

// viewerFromProxy takes the viewer's address from uplink.ViewerHeader when
// the request came from a trusted proxy over mutual TLS, and refuses the
// header on any other request (403). Requests without it pass unchanged.
func (a *Agent) viewerFromProxy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := r.Header.Get(uplink.ViewerHeader)
		if v == "" || strings.HasPrefix(r.URL.Path, proxyPrefix) {
			// a proxy's own viewers: the forwarder sets the header anew
			next.ServeHTTP(w, r)
			return
		}
		ip, err := netip.ParseAddr(strings.TrimSpace(v))
		if err != nil || ip.Zone() != "" || !a.fromTrustedProxy(r) {
			refuse(w, http.StatusForbidden, "the viewer's address is taken only from a proxy server")
			return
		}
		r2 := *r // a shallow copy: only the address changes
		r2.Header = r.Header.Clone()
		r2.Header.Del(uplink.ViewerHeader)
		r2.RemoteAddr = netip.AddrPortFrom(ip.Unmap(), 0).String()
		next.ServeHTTP(w, &r2)
	})
}

// fromTrustedProxy: the request came over mutual TLS with the link
// certificate of a proxy Main named for this server.
func (a *Agent) fromTrustedProxy(r *http.Request) bool {
	if a.lb == nil || r.TLS == nil {
		return false
	}
	rs := &a.relay
	rs.mu.Lock()
	cas := rs.cas
	rs.mu.Unlock()
	id, err := verifyLB(r.TLS.PeerCertificates, cas)
	if err != nil {
		return false
	}
	return a.lb.proxyPeers()[id]
}

// serveProxy: GET /x/<lb>/<path> on a proxy server.
func (a *Agent) serveProxy(w http.ResponseWriter, r *http.Request) {
	l := a.lb
	if l == nil {
		http.NotFound(w, r)
		return
	}
	n, err := strconv.ParseUint(r.PathValue("lb"), 10, 32)
	st := l.proxy.Load()
	if err != nil || st == nil || st.ups[uint32(n)] == "" {
		http.NotFound(w, r)
		return
	}
	id := uint32(n)
	rest, ok := cleanRest(r.PathValue("rest"))
	if !ok || !forwardable(rest) {
		http.NotFound(w, r)
		return
	}
	d := l.decide()
	if l.blocked(w, d) {
		return
	}
	if r.URL.Query().Get("t") != "" && !d.AllowNew { // K-251: nobody new without Main
		refuse(w, http.StatusServiceUnavailable, "no new viewers now")
		return
	}
	viewer := peerIP(r)
	if !viewer.IsValid() {
		refuse(w, http.StatusBadRequest, "no viewer address")
		return
	}
	up, err := l.upstream(id, st.ups[id])
	if err != nil {
		refuse(w, http.StatusServiceUnavailable, "this proxy has no link identity")
		return
	}
	prefix := proxyPrefix + strconv.FormatUint(n, 10)
	l.fwd.forwarded.Add(1)
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = "https", up.addr, ""
			pr.Out.URL.Path, pr.Out.URL.RawPath = rest, ""
			pr.Out.Header.Del("X-Forwarded-For")
			pr.Out.Header.Set(uplink.ViewerHeader, viewer.String())
		},
		Transport:     up.tr,
		FlushInterval: -1, // live: every write goes out at once
		ModifyResponse: func(resp *http.Response) error {
			l.upResult(id, nil)
			// the stream server's own redirects stay on the proxy
			if loc := resp.Header.Get("Location"); strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") {
				resp.Header.Set("Location", prefix+loc)
			}
			resp.Header.Del("Access-Control-Allow-Origin") // viewerCORS sets it here
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			if req.Context().Err() != nil { // the viewer went away
				return
			}
			l.fwd.failed.Add(1)
			l.upResult(id, err)
			l.log.Warn("proxy: stream server not reached", "lb", id, "err", err)
			refuse(w, http.StatusBadGateway, "stream server not reached")
		},
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop, over := stopWrites(w)
	defer over()
	kept := l.a.keepAnswer(keptView{Kind: keptForward}, nil, func() { cancel(); stop() }) // an agent upgrade leaves it here
	defer kept.drop()
	r = r.WithContext(ctx)
	cw := &countingWriter{ResponseWriter: w, n: &l.fwd.bytes, kept: kept}
	l.fwd.active.Add(1)
	defer l.fwd.active.Add(-1)
	rp.ServeHTTP(cw, r)
}

// cleanRest is the forwarded path of /x/<lb>/<rest>: refused (false) when
// it holds a ".." segment or is not already clean (an escaped slash, a
// double slash, a dot segment), so nothing reaches a route but the one the
// path names.
func cleanRest(rest string) (string, bool) {
	p := "/" + rest
	if strings.Contains(p, "..") || path.Clean(p) != p {
		return "", false
	}
	return p, true
}

// upstream is the forwarding state of stream server id at addr.
func (l *LB) upstream(id uint32, addr string) (*proxyUp, error) {
	f := &l.fwd
	f.mu.Lock()
	defer f.mu.Unlock()
	rs := &l.a.relay
	rs.mu.Lock()
	cert, cas := rs.cert, rs.cas
	rs.mu.Unlock()
	if cert == nil || cas == nil {
		return nil, errors.New("proxy: no link identity")
	}
	old := f.ups[id]
	if old != nil && old.addr == addr && old.cert == cert && old.cas == cas {
		return old, nil
	}
	// new, moved, or the link identity changed (SetRelayIdentity): a new
	// transport, the counts kept for the same address
	if old != nil {
		old.tr.CloseIdleConnections()
	}
	d := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return d.DialContext(ctx, "tcp", addr)
		},
		TLSClientConfig:       relayClientTLS(*cert, cas, id),
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: l.a.StartWait + 10*time.Second,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       60 * time.Second,
		DisableCompression:    true,
		ForceAttemptHTTP2:     false,
	}
	l.a.peers.secure(tr)
	if f.ups == nil {
		f.ups = map[uint32]*proxyUp{}
	}
	up := &proxyUp{addr: addr, tr: tr, cert: cert, cas: cas}
	if old != nil && old.addr == addr {
		up.failures, up.lastErr, up.lastOK, up.lastFail = old.failures, old.lastErr, old.lastOK, old.lastFail
	}
	f.ups[id] = up
	return up, nil
}

// upResult counts a forward that reached stream server id (err nil) or not.
func (l *LB) upResult(id uint32, err error) {
	f := &l.fwd
	f.mu.Lock()
	defer f.mu.Unlock()
	up := f.ups[id]
	if up == nil {
		return
	}
	now := time.Now()
	if err == nil {
		up.failures, up.lastOK = 0, now
		return
	}
	if !up.lastFail.IsZero() && now.Sub(up.lastFail) > f.window() {
		up.failures = 0 // an old failure does not count
	}
	up.failures++
	up.lastFail = now
	if up.lastErr = plainErr(err); len(up.lastErr) > 300 {
		up.lastErr = up.lastErr[:300]
	}
}

func (f *proxyFwd) window() time.Duration {
	if d := time.Duration(f.failWindow.Load()); d > 0 {
		return d
	}
	return proxyFailWindow
}

func (f *proxyFwd) every() time.Duration {
	if d := time.Duration(f.probeEvery.Load()); d > 0 {
		return d
	}
	return proxyProbeEvery
}

// probeTick (LB.Run, every tick) probes each stream server this proxy
// failed to reach, at most every probeEvery each, and forgets failures
// older than the window: Main uses the proxy for it again without a
// restart once it is reachable.
func (l *LB) probeTick(ctx context.Context) {
	st := l.proxy.Load()
	if st == nil || len(st.ups) == 0 {
		return
	}
	f := &l.fwd
	now := time.Now()
	type probe struct {
		id uint32
		up *proxyUp
	}
	var todo []probe
	f.mu.Lock()
	for id, up := range f.ups {
		if up.failures == 0 {
			continue
		}
		if now.Sub(up.lastFail) > f.window() {
			up.failures = 0
			continue
		}
		if up.probing || now.Sub(up.probed) < f.every() {
			continue
		}
		up.probing, up.probed = true, now
		todo = append(todo, probe{id, up})
	}
	f.mu.Unlock()
	for _, p := range todo {
		go func() {
			err := l.probeUp(ctx, p.id, p.up)
			f.mu.Lock()
			p.up.probing = false
			f.mu.Unlock()
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				l.log.Info("proxy: stream server reached again", "lb", p.id)
			}
			l.upResultFor(p.id, p.up, err)
		}()
	}
}

// probeUp is a mutual-TLS handshake with stream server id over the link
// (its relay listener verifies this proxy's link certificate, as for a
// forward).
func (l *LB) probeUp(ctx context.Context, id uint32, up *proxyUp) error {
	ctx, cancel := context.WithTimeout(ctx, proxyProbeWait)
	defer cancel()
	d := &tls.Dialer{NetDialer: &net.Dialer{}, Config: up.tr.TLSClientConfig}
	c, err := d.DialContext(ctx, "tcp", up.addr)
	if err != nil {
		return err
	}
	return c.Close()
}

// upResultFor is upResult for the forwarding state up only (a probe that
// ends after its state was replaced changes nothing).
func (l *LB) upResultFor(id uint32, up *proxyUp, err error) {
	l.fwd.mu.Lock()
	cur := l.fwd.ups[id]
	l.fwd.mu.Unlock()
	if cur != up {
		return
	}
	l.upResult(id, err)
}

// proxyReport is the report's proxy part (nil: this server fronts nobody).
func (l *LB) proxyReport() *uplink.ProxyReport {
	st := l.proxy.Load()
	if st == nil || len(st.ups) == 0 {
		return nil
	}
	f := &l.fwd
	rep := &uplink.ProxyReport{Forwarded: f.forwarded.Load(), Failed: f.failed.Load(), Bytes: f.bytes.Load()}
	f.mu.Lock()
	for id := range st.ups {
		us := uplink.ProxyUpState{LB: id}
		if up := f.ups[id]; up != nil {
			us.Failures, us.LastError, us.LastOK = up.failures, up.lastErr, up.lastOK
			if us.Failures > 0 && time.Since(up.lastFail) > f.window() {
				us.Failures = 0 // an old failure does not count
			}
		}
		rep.Upstreams = append(rep.Upstreams, us)
	}
	f.mu.Unlock()
	slices.SortFunc(rep.Upstreams, func(a, b uplink.ProxyUpState) int { return int(a.LB) - int(b.LB) })
	return rep
}

// countingWriter counts the bytes a proxy sends to its viewers.
type countingWriter struct {
	http.ResponseWriter
	n    *atomic.Int64
	kept *keptAnswer
}

func (c *countingWriter) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.n.Add(int64(n))
	c.kept.sent(n)
	return n, err
}

func (c *countingWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *countingWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// plainErr is an error without the URL and the network operation around it
// (what the panel shows).
func plainErr(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		err = op.Err
	}
	return err.Error()
}
