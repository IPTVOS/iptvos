package agent

// LB mode: the agent as one of Main's stream servers. It is enrolled with
// Main (uplink.Enroll), keeps the control stream open (uplink.Client), takes
// Main's revocations, soft closes, "cancel server", the bridge, ACME answers
// and the play domain's certificate, reports every few seconds and admits
// viewers only with Main's token or an LB session. Without Main it admits
// nobody and ends its viewers after the bridge (K-251). Without a Main
// config the agent stays in its standalone mode and none of this runs.

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/certs"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// MainConfig turns LB mode on ("main" in the agent config).
type MainConfig struct {
	// StateDir holds the identity written by `iptv-agent enroll` and the
	// play domain's certificate (play/). The -state flag overrides it.
	StateDir   string `json:"state_dir"`
	PlayListen string `json:"play_listen,omitempty"` // TLS for viewers; default :443
	HTTPListen string `json:"http_listen,omitempty"` // ACME HTTP-01 answers and a redirect to TLS; default :80
	// ProxyListen (optional, loopback only) serves the viewer routes in
	// plain HTTP to a reverse proxy on the same server: Caddy on the
	// panel's own server ("Main", #69), which owns ports 80 and 443 there.
	ProxyListen string   `json:"proxy_listen,omitempty"`
	PlayNames   []string `json:"play_names,omitempty"` // names a certificate from Main must cover
}

// LBOptions configure LB mode.
type LBOptions struct {
	RequirePeerPins bool
	Identity        *uplink.Identity
	CertDir         string   // the play domain's certificate (certs.Store)
	PlayNames       []string // certs.Store.Names
	// UpdateDir is the updater's directory (<state_dir>/update, selfupdate.go):
	// the agent can update itself (protocol 20) when it exists.
	UpdateDir string
	// StateDir holds the identity (bundle.json): a new Main address from
	// Main's `main_moved` is kept there (#147). Empty: kept in memory only.
	StateDir string
	// Proxied: a reverse proxy on this server forwards viewers to
	// ProxyServer (MainConfig.ProxyListen); the reports say so.
	Proxied bool
	Policy  uplink.Policy
	// ReportEvery is the report interval (default 5 s); Tick how often the
	// policy is applied (default 1 s).
	ReportEvery time.Duration
	Tick        time.Duration
	// Silence: the control stream counts as dead after this long without
	// a message from Main (uplink.Client.Silence; default 4 × ReportEvery).
	Silence time.Duration
	Version string // agent version in the reports
}

// LB is the agent's LB mode.
type LB struct {
	a       *Agent
	log     *slog.Logger
	id      *uplink.Identity
	client  *uplink.Client
	verify  *access.Verifier
	sess    *access.Sessions
	certs   *certs.Store
	policy  uplink.Policy
	tick    time.Duration
	version string
	// updateDir: the updater's requests and results (selfupdate.go)
	updateDir string
	stateDir  string      // the identity's directory (moved.go)
	moving    atomic.Bool // a main_moved is being checked
	proxied   bool        // a reverse proxy on this server forwards viewers (reported)
	// bridge: how long running viewers play on once Main is gone (Main's
	// `policy` message, K-251; uplink.DefaultBridge until one came)
	bridge atomic.Int64
	// mainVersion: the panel's release from its `policy` message (#186:
	// what `iptvos update` on this server asks the updater for)
	mainVersion atomic.Value // string

	mu       sync.Mutex
	conns    map[string]*lbConn     // session → its MPEG-TS connection
	closing  map[string]*time.Timer // soft closes Main asked for
	segments map[string]map[*segmentLease]bool
	kinds    map[string]byte // session → what it serves: kindTS or kindHLS
	stopped  bool            // the policy said stop and everything was stopped
	shutdown bool

	fp    atomic.Pointer[fpState] // Main's fingerprint state (fingerprint.go)
	sent  sync.Map                // session → *atomic.Int64: bytes sent to its viewer (protocol 7)
	ua    sync.Map                // session → string: the viewer's user agent (protocol 7)
	skips sync.Map                // session → int: how often its MPEG-TS connection was too slow and lost a piece
	size  sync.Map                // session → int64: the size of the playlist's title it plays (protocol 28)
	parts sync.Map                // session → *atomic.Uint64: the parts of its title's file that went out (protocol 28)
	gone  map[string]bool         // sessions missing from the last report's snapshot (their entries go at the next)
	// how well the viewers keep up (viewquality.go): session → its MPEG-TS
	// connection's *tsReader, session → *segQuality (HLS), session →
	// keptQuality
	readers sync.Map
	keptq   sync.Map
	segq    sync.Map
	// quality: session → string: the lower quality an HLS viewer gets (protocol 28)
	quality sync.Map

	load       hostMeter    // the server's load in the report (protocol 17, hostload.go)
	restarting atomic.Bool  // an agent_restart from Main runs (protocol 17)
	reachTurn  sync.Mutex   // one reach check for Main at a time (reachcheck.go) …
	reachWait  atomic.Int32 // … and those that wait for it, with the running one

	// proxy servers (#191, proxyserver.go): Main's `proxy` message and, on
	// a proxy, its forwarding to the stream servers behind it
	proxy atomic.Pointer[proxyState]
	fwd   proxyFwd
}

type lbConn struct{ cancel context.CancelFunc }

// What a session serves: one session is one viewer, MPEG-TS or HLS.
const (
	kindTS  byte = 1
	kindHLS byte = 2
)

// EnableLB switches the agent to LB mode. Call it before serving; then run
// the link with Run.
func (a *Agent) EnableLB(o LBOptions) (*LB, error) {
	if o.Identity == nil {
		return nil, errors.New("agent: LB mode needs an enrolled identity")
	}
	st, err := certs.NewStore(o.CertDir)
	if err != nil {
		return nil, err
	}
	st.Names = o.PlayNames
	if o.Tick <= 0 {
		o.Tick = time.Second
	}
	a.peers.required = o.RequirePeerPins
	id := o.Identity
	l := &LB{a: a, log: a.log.With("lb", id.LB), id: id,
		verify: access.NewVerifier(id.TokenKey, id.LB),
		sess:   access.NewSessions(), certs: st, policy: o.Policy, tick: o.Tick,
		version: o.Version, updateDir: o.UpdateDir, stateDir: o.StateDir, proxied: o.Proxied,
		conns: map[string]*lbConn{}, closing: map[string]*time.Timer{}, kinds: map[string]byte{}}
	l.bridge.Store(int64(uplink.DefaultBridge))
	for _, c := range a.tab().configs {
		if c.Num == 0 {
			l.log.Warn("channel without a num: not served in LB mode", "channel", c.ID)
		}
	}
	// a new control stream: Main's routes start over (its lease counter may
	// have started over too: a Redis without its data), so the fencing
	// tokens seen on the earlier stream do not hold its new routes back
	l.client = &uplink.Client{ID: id, OnMessage: l.onMessage, Report: l.report, ReportEvery: o.ReportEvery, Silence: o.Silence, Log: l.log,
		OnStream: func() {
			a.resetRouteTokens()
			a.pics.ask(nil) // this Main says which pictures it wants
		}}
	a.lb = l
	return l, nil
}

// Run keeps the link to Main and applies the policy until ctx ends.
func (l *LB) Run(ctx context.Context) {
	go l.client.Run(ctx)
	go l.a.pics.run(ctx)
	t := time.NewTicker(l.tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			l.mu.Lock()
			l.shutdown = true
			for sid, tm := range l.closing {
				tm.Stop()
				delete(l.closing, sid)
			}
			l.mu.Unlock()
			return
		case <-t.C:
		}
		l.probeTick(ctx) // a proxy's failing stream servers (proxyserver.go)
		d := l.decide()
		l.mu.Lock()
		was := l.stopped
		l.stopped = d.Stop
		l.mu.Unlock()
		switch {
		case d.Stop && !was:
			l.log.Warn("stopping every channel and viewer", "cancelled", l.client.Cancelled(), "last_contact", l.client.LastContact(),
				"bridge", l.Bridge())
			l.stopAll()
		case d.Stop:
			// a request admitted just before the stop may have started
			// something after it
			if running, _ := l.a.load(); running > 0 || len(l.sess.Snapshot()) > 0 {
				l.stopAll()
			}
		case !d.Stop && was:
			l.log.Info("Main is back: viewers admitted again")
		}
	}
}

// decide applies the policy now.
func (l *LB) decide() uplink.Decision {
	return l.policy.Decide(time.Now(), l.client.LastContact(), l.client.Cancelled(), l.Bridge())
}

// Bridge is how long running viewers play on once Main is gone.
func (l *LB) Bridge() time.Duration { return time.Duration(l.bridge.Load()) }

// setBridge takes Main's bridge (the `policy` message), kept within 0 and
// uplink.MaxBridge.
func (l *LB) setBridge(d time.Duration) {
	d = uplink.ClampBridge(d)
	if old := l.bridge.Swap(int64(d)); old != int64(d) {
		l.log.Info("bridge from Main", "bridge", d)
	}
}

// TLSConfig serves the play domain with the certificate Main sent.
func (l *LB) TLSConfig() *tls.Config { return l.certs.TLSConfig() }

// PlayServer is the play domain's server: the viewer routes over TLS,
// HTTP/1.1 only. Serve it with srv.Serve(tls.NewListener(ln, srv.TLSConfig)).
func (l *LB) PlayServer(addr string) *http.Server {
	return &http.Server{Addr: addr, Handler: l.a.PlayHandler(),
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, peerSocketKey{}, c)
		},
		ConnState: func(c net.Conn, s http.ConnState) {
			if s == http.StateClosed || s == http.StateHijacked {
				l.a.peers.forget(c)
			}
		},
		TLSConfig:    l.certs.TLSConfig(),
		TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){}, ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout: 60 * time.Second}
}

// ProxyServer serves the viewer routes in plain HTTP to a reverse proxy on
// this server (MainConfig.ProxyListen; Caddy on the panel's own server,
// #69). Only loopback peers are served; the viewer's address is the last
// X-Forwarded-For entry, the one the proxy added (Caddy replaces what an
// untrusted client sent), so tokens, sessions and reports see the viewer,
// not the proxy.
func (l *LB) ProxyServer(addr string) *http.Server {
	return &http.Server{Addr: addr, Handler: BehindProxy(l.a.PlayHandler()), ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout: 60 * time.Second}
}

// BehindProxy takes the viewer's address from the local proxy's
// X-Forwarded-For (see ProxyServer): 403 for a peer that is not on
// loopback, 400 without a valid address.
func BehindProxy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := peerIP(r); !p.IsValid() || !p.IsLoopback() {
			refuse(w, http.StatusForbidden, "only the local proxy")
			return
		}
		ip, ok := forwardedFor(r)
		if !ok {
			refuse(w, http.StatusBadRequest, "no viewer address from the proxy")
			return
		}
		r2 := *r // a shallow copy: only the address changes
		r2.RemoteAddr = netip.AddrPortFrom(ip, 0).String()
		next.ServeHTTP(w, &r2)
	})
}

// forwardedFor is the last X-Forwarded-For entry (the proxy appends the
// address it saw).
func forwardedFor(r *http.Request) (netip.Addr, bool) {
	vs := r.Header.Values("X-Forwarded-For")
	if len(vs) == 0 {
		return netip.Addr{}, false
	}
	last := vs[len(vs)-1]
	if i := strings.LastIndexByte(last, ','); i >= 0 {
		last = last[i+1:]
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(last))
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}

// HTTPHandler is port 80: ACME HTTP-01 answers Main pushed, and the viewer
// routes in plain HTTP, the same as over TLS. Plain HTTP is the play address
// of a load balancer without a play domain (added by its IP: no certificate
// names it) and the one for players that cannot do TLS, such as older
// set-top boxes; with a play domain the panel hands out https, and a viewer
// that asked for TLS stays on it. The relay and VOD origin routes refuse
// here: they need an LB's link certificate, which only TLS carries.
func (l *LB) HTTPHandler() http.Handler {
	return l.certs.ChallengeHandler(l.a.PlayHandler())
}

// ReloadCert reads the play certificate from disk again (SIGHUP).
func (l *LB) ReloadCert() error { return l.certs.Reload() }

// onMessage handles one message from Main.
func (l *LB) onMessage(m uplink.Message) {
	switch m.Type {
	case uplink.MsgRevoke:
		l.verify.Revoke(m.Revoke)
		l.closeRevoked(m.Revoke)
	case uplink.MsgPolicy:
		if m.BridgeSeconds != nil {
			l.setBridge(time.Duration(*m.BridgeSeconds) * time.Second)
		}
		if releaseVersion.MatchString(m.MainVersion) {
			l.mainVersion.Store(m.MainVersion)
		}
		if m.VODPace != nil {
			l.a.vodPace.apply(*m.VODPace)
		}
	case uplink.MsgClose:
		for _, c := range m.Close {
			if c.Session == "" {
				if c.Session = l.sess.ByNonce(c.Nonce); c.Session == "" {
					continue // not opened (yet): Main ends it when a report shows it
				}
			}
			l.closeAt(c.Session, c.At)
		}
	case uplink.MsgCancel:
		l.log.Warn("Main cancelled this server")
		l.mu.Lock()
		l.stopped = true
		l.mu.Unlock()
		l.stopAll()
	case uplink.MsgACME:
		if m.ACMEKeyAuth == "" {
			l.certs.RemoveChallenge(m.ACMEToken)
		} else {
			l.certs.AddChallenge(m.ACMEToken, m.ACMEKeyAuth)
		}
	case uplink.MsgCert:
		if m.CertName != "" { // one play address's certificate (#190, protocol 23)
			if err := l.certs.SetNamed(m.CertName, m.CertPEM, m.KeyPEM); err != nil {
				l.log.Error("certificate for a play address refused", "name", m.CertName, "err", err)
				return
			}
			l.log.Info("certificate for a play address installed", "name", m.CertName, "removed", len(m.CertPEM) == 0)
			return
		}
		if err := l.certs.Set(m.CertPEM, m.KeyPEM); err != nil {
			l.log.Error("play certificate refused", "err", err)
			return
		}
		l.log.Info("play certificate installed", "not_after", l.certs.NotAfter())
	case uplink.MsgVOD:
		l.vodMessage(m)
	case uplink.MsgVODImport:
		l.vodImportMessage(m)
	case uplink.MsgVODWatch:
		l.vodWatchMessage(m)
	case uplink.MsgVODCopies:
		l.vodCopiesMessage(m)
	case uplink.MsgChannels:
		l.a.ApplyTranscoding(m.Transcoding) // first: a channel that starts finds its profile
		n := l.a.ApplyChannels(fromUplink(m.Channels))
		l.log.Info("channel list from Main applied", "channels", n)
	case uplink.MsgProxy:
		l.applyProxy(m.Proxy)
	case uplink.MsgRoutes:
		applied, ignored := l.a.ApplyRoutes(m.Routes)
		l.log.Info("routes from Main applied", "routes", applied, "ignored", ignored)
	case uplink.MsgPushes:
		l.a.SetPushes(m.Pushes)
	case uplink.MsgControl:
		for _, c := range m.Controls {
			l.a.Control(c.Channel, c.Action)
		}
	case uplink.MsgProviders:
		l.a.ApplyProviders(m.Providers)
	case uplink.MsgSourceProxies:
		if m.SourceProxies != nil {
			l.a.ApplySourceProxies(m.SourceProxies.List)
		}
	case uplink.MsgFingerprint:
		l.applyFingerprint(m.Fingerprint)
	case uplink.MsgPictures:
		l.a.pics.ask(m.Pictures)
	case uplink.MsgCards:
		l.a.cards.take(m.Cards)
	case uplink.MsgReachCheck:
		l.answerReachCheck(m.ReachCheck)
	case uplink.MsgLogs:
		l.answerLogs(m.Logs)
	case uplink.MsgAgentRestart:
		l.restart()
	case uplink.MsgAgentUpdate:
		l.update(m.Version)
	case uplink.MsgMainMoved:
		l.mainMoved(m.Moved)
	}
}

// restart hands over to a new process of the binary on disk, as an
// upgrade does (protocol 17: Main's "Restart agent"). It runs apart from
// the control stream, which the handover closes; a second request while
// one runs is ignored.
func (l *LB) restart() {
	if !l.restarting.CompareAndSwap(false, true) {
		l.log.Info("restart from Main ignored: one runs already")
		return
	}
	l.log.Info("Main asked for a restart of the agent")
	go func() {
		defer l.restarting.Store(false)
		if _, err := l.a.runUpgrade(false); err != nil {
			l.log.Error("restart from Main failed; this agent goes on", "err", err)
		}
	}()
}

// addSent counts bytes sent to a session's viewer (the report's Bytes).
func (l *LB) addSent(sid string, n int64) {
	if sid == "" || n <= 0 {
		return
	}
	c, ok := l.sent.Load(sid)
	if !ok {
		c, _ = l.sent.LoadOrStore(sid, &atomic.Int64{})
	}
	c.(*atomic.Int64).Add(n)
}

// noteSkips keeps how often an MPEG-TS viewer was too far behind and lost a
// piece on its connection (the report's Skips).
func (l *LB) noteSkips(sid string, n int) {
	if l == nil || sid == "" {
		return
	}
	l.skips.Store(sid, n)
}

// skipsOf is what noteSkips kept last.
func (l *LB) skipsOf(sid string) int {
	if l == nil {
		return 0
	}
	n, _ := l.skips.Load(sid)
	v, _ := n.(int)
	return v
}

// noteAgent keeps the user agent of a session's newest request.
func (l *LB) noteAgent(sid string, r *http.Request) {
	if ua := r.UserAgent(); sid != "" && ua != "" {
		if len(ua) > 256 {
			ua = ua[:256]
		}
		l.ua.Store(sid, ua)
	}
}

// closeRevoked ends the sessions of revoked lines that come from a token
// issued before the revocation. Main repeats its list on every new control
// stream: a viewer who came back since stays, and a paused film that went on
// while Main was away ends.
func (l *LB) closeRevoked(lines map[uint64]time.Time) {
	if len(lines) == 0 {
		return
	}
	for _, s := range append(l.sess.Snapshot(), l.sess.Parked()...) {
		if at, ok := lines[s.Line]; ok && s.RevokedBy(at) {
			l.endSession(s.ID)
		}
	}
}

// closeAt ends a session softly at at (Main spreads them out).
func (l *LB) closeAt(sid string, at time.Time) {
	d := time.Until(at)
	if d <= 0 {
		l.endSession(sid)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.shutdown {
		return
	}
	if old := l.closing[sid]; old != nil {
		old.Stop()
	}
	l.closing[sid] = time.AfterFunc(d, func() {
		l.mu.Lock()
		delete(l.closing, sid)
		l.mu.Unlock()
		l.endSession(sid)
	})
}

// endSession closes a session and its connection or HLS session.
func (l *LB) endSession(sid string) {
	l.sess.Close(sid)
	l.mu.Lock()
	for c := range l.segments[sid] {
		c.cancel()
	}
	c := l.conns[sid]
	delete(l.conns, sid)
	delete(l.kinds, sid)
	l.mu.Unlock()
	if c != nil {
		c.cancel()
	}
	l.a.hls.drop(sid)
	l.a.vodDrop(sid)
	l.a.remoteDrop(sid)
}

// stopAll ends every session and viewer and stops every channel.
func (l *LB) stopAll() {
	for _, s := range append(l.sess.Snapshot(), l.sess.Parked()...) {
		l.sess.Close(s.ID)
	}
	l.mu.Lock()
	conns := l.conns
	l.conns = map[string]*lbConn{}
	l.kinds = map[string]byte{}
	for _, set := range l.segments {
		for c := range set {
			c.cancel()
		}
	}
	l.mu.Unlock()
	for _, c := range conns {
		c.cancel()
	}
	l.a.hls.dropAll()
	l.a.vodDropAll()
	l.a.stopChannels()
}

// hold ties an MPEG-TS connection to its session: the session stays alive
// while the connection lasts, and the connection ends when the session is
// closed (revoked, closed by Main, cancel). One connection per session: a
// reconnect replaces the old one.
func (l *LB) hold(parent context.Context, p playPass) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	c := &lbConn{cancel: cancel}
	l.mu.Lock()
	old := l.conns[p.sid]
	l.conns[p.sid] = c
	stopped := l.stopped
	l.mu.Unlock()
	if old != nil {
		old.cancel()
	}
	if stopped { // the stop came after the admission
		cancel()
	}
	go func() {
		t := time.NewTicker(access.SessionIdle / 4)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if _, ok := l.sess.Touch(p.sid, p.num, p.ip); !ok {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, func() {
		cancel()
		l.mu.Lock()
		if l.conns[p.sid] == c {
			delete(l.conns, p.sid)
		}
		l.mu.Unlock()
	}
}

// claim marks what session sid serves; false when it already serves the
// other kind (one session is one viewer).
func (l *LB) claim(sid string, kind byte) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if k := l.kinds[sid]; k != 0 && k != kind {
		return false
	}
	l.kinds[sid] = kind
	return true
}

// reusable: an idle session of this kind a reconnecting viewer may take.
func (l *LB) reusable(sid string, kind byte) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := l.kinds[sid]
	return (k == 0 || k == kind) && l.conns[sid] == nil
}

// markAway says which live HLS players have left. target is a channel's
// longest piece in seconds (0: its output does not run).
func markAway(list []uplink.ReportSession, target func(ch uint64) int) {
	for i := range list {
		if s := &list[i]; s.QuietMS > uplink.AwayAfter(0).Milliseconds() {
			s.Away = s.QuietMS > uplink.AwayAfter(target(s.Channel)).Milliseconds()
		}
	}
}

// report is what goes to Main every few seconds.
func (l *LB) report() uplink.Report {
	rep := uplink.Report{AgentVersion: l.version, Proxied: l.proxied}
	live := map[string]bool{}
	now := time.Now()
	l.mu.Lock()
	for _, s := range l.sess.Snapshot() {
		live[s.ID] = true
		rs := uplink.ReportSession{Nonce: s.Nonce, Session: s.ID, Line: s.Line, Channel: s.Channel, Started: s.Started, IP: s.IP.String()}
		if s.Peer.IsValid() {
			rs.Peer = s.Peer.String()
		}
		rs.Archive = l.kinds[s.ID]&kindArchive != 0
		switch l.kinds[s.ID] {
		case kindVOD:
			rs.Idle = l.a.vodConns.idle(s.ID, s.Started, now)
		case kindTS:
			_, began := l.sent.Load(s.ID)
			rs.Idle = l.conns[s.ID] == nil && (began || now.Sub(s.Started) > 5*time.Second)
		default:
			rs.Idle = now.Sub(s.LastSeen) > segmentGap
			if !rs.Archive { // a recording's player fills its buffer and pauses
				rs.QuietMS = now.Sub(s.LastSeen).Milliseconds()
			}
		}
		if n, ok := l.sent.Load(s.ID); ok {
			rs.Bytes = n.(*atomic.Int64).Load()
		}
		if n, ok := l.skips.Load(s.ID); ok {
			rs.Skips = n.(int)
		}
		if n, ok := l.size.Load(s.ID); ok {
			rs.Size = n.(int64)
		}
		if n, ok := l.parts.Load(s.ID); ok {
			rs.Parts = n.(*atomic.Uint64).Load()
		}
		if q, ok := l.quality.Load(s.ID); ok {
			rs.Quality = q.(string)
		}
		if ua, ok := l.ua.Load(s.ID); ok {
			rs.UserAgent = ua.(string)
		}
		l.qualityReport(&rs)
		rep.Sessions = append(rep.Sessions, rs)
	}
	for sid := range l.kinds { // sessions that ended on their own
		if !live[sid] {
			delete(l.kinds, sid)
		}
	}
	l.mu.Unlock()
	// entries of sessions that ended go once two reports missed them (one
	// admitted after the snapshot has its entries already)
	gone := map[string]bool{}
	for _, m := range []*sync.Map{&l.sent, &l.ua, &l.skips, &l.size, &l.parts, &l.segq, &l.quality} {
		m.Range(func(k, _ any) bool {
			sid := k.(string)
			if !live[sid] {
				if l.gone[sid] {
					m.Delete(k)
				} else {
					gone[sid] = true
				}
			}
			return true
		})
	}
	l.gone = gone
	markAway(rep.Sessions, func(ch uint64) int {
		out, _, _ := l.a.hls.status(l.a.tab().byNum[ch])
		return out.TargetDuration
	})
	l.a.vodConns.forget(live)
	l.sess.Parked() // forgets those that waited too long
	rep.ChannelsRunning, rep.Viewers = l.a.load()
	l.a.vodReport(&rep)
	l.a.drainReport(&rep)
	rep.Relays = l.a.relayHops()
	rep.Record = l.a.recordReport()
	rep.Pushes = l.a.Pushes()
	l.a.detailReport(&rep, time.Now())
	rep.Providers = l.a.providerReport()
	rep.Slots = l.a.slotReport()
	rep.Overlays = l.a.ov.states()
	rep.Host = l.load.sample(time.Now())
	if rep.Host != nil {
		l.a.pics.cpu.Store(int64(rep.Host.CPUPct))
	}
	rep.Pictures = l.a.pics.available(l.a.ff.FFmpeg)
	rep.Cards = l.a.cards.report()
	rep.ReachCheck = true
	rep.TellsArrivals = true
	for _, a := range l.verify.Arrivals() {
		rep.Arrivals = append(rep.Arrivals, uplink.Arrival{Nonce: a.Nonce, MS: a.After.Milliseconds()})
	}
	rep.Logs = l.a.logRing.Load() != nil
	l.a.transcodeReport(&rep, time.Now())
	rep.Ingest = l.a.ingestReport()
	l.updateReport(&rep)
	for _, leaf := range l.certs.Named() {
		if ci := certInfo(leaf); ci != nil {
			rep.NamedCerts = append(rep.NamedCerts, *ci)
		}
	}
	rep.Proxy = l.proxyReport()
	rep.SourceProxies = &uplink.SourceProxyReport{States: l.a.proxies.States()}
	return rep
}

// LinkView is the link to Main on the status page.
type LinkView struct {
	LB            uint32     `json:"lb"`
	State         string     `json:"state"` // connected, away, never connected, cancelled
	AwaySince     *time.Time `json:"away_since,omitempty"`
	Decision      string     `json:"decision"`
	BridgeSeconds float64    `json:"bridge_seconds"` // running viewers play on this long once Main is gone (K-251)
	Sessions      int        `json:"sessions"`
	CertNotAfter  *time.Time `json:"cert_not_after,omitempty"`
	MainVersion   string     `json:"main_version,omitempty"` // the panel's release (policy); "": not told yet
	Version       string     `json:"version,omitempty"`      // this agent's
}

func (l *LB) view() *LinkView {
	d := l.decide()
	last := l.client.LastContact()
	v := &LinkView{LB: l.id.LB, BridgeSeconds: l.Bridge().Seconds(), Sessions: len(l.sess.Snapshot())}
	switch {
	case l.client.Cancelled():
		v.State = "cancelled"
	case last.IsZero():
		v.State = "never connected"
	case d.Connected:
		v.State = "connected"
	default:
		v.State = "away"
		v.AwaySince = &last
	}
	switch {
	case d.Stop:
		v.Decision = "everything stopped"
	case d.Connected:
		v.Decision = "viewers with Main's tokens"
	case d.Bridging:
		v.Decision = "Main away: no new viewers, running ones until the bridge ends"
	case last.IsZero():
		v.Decision = "nobody admitted until Main is reached"
	default:
		v.Decision = "no new viewers"
	}
	if na := l.certs.NotAfter(); !na.IsZero() {
		v.CertNotAfter = &na
	}
	v.MainVersion, _ = l.mainVersion.Load().(string)
	v.Version = l.version
	return v
}

// load counts the running channels and their viewers (HLS sessions
// included).
func (a *Agent) load() (running, viewers int) {
	for _, c := range a.runningChannels() {
		if st := c.Status(); st.Running {
			running++
			viewers += st.Viewers
		}
	}
	return running, viewers
}

func (a *Agent) runningChannels() []*channel.Channel {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]*channel.Channel, 0, len(a.running))
	for _, c := range a.running {
		out = append(out, c)
	}
	return out
}

// stopChannels stops every running channel (LB mode: Main cancelled the
// server, or it stayed away past the bridge). They start again on demand.
func (a *Agent) stopChannels() {
	for _, c := range a.runningChannels() {
		c.Stop()
	}
}

// drop ends the HLS session sid on every channel.
func (h *hlsServer) drop(sid string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, s := range h.sess {
		if strings.HasSuffix(k, "/"+sid) {
			s.end()
			delete(h.sess, k)
		}
	}
}

// dropAll ends every HLS session.
func (h *hlsServer) dropAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, s := range h.sess {
		s.end()
		delete(h.sess, k)
	}
}
