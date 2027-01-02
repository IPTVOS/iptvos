package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptrace"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// LB-to-LB relay (seed tree, internal/engine/seed):
//
//	GET /relay/v1/<id>.ts   the channel's normalized MPEG-TS for another LB
//
// In single source mode only the channel's source node (the seed) reads
// the provider; every other LB of the channel reads its parent's output
// through this endpoint, so a channel has one provider connection however
// many LBs deliver it. In multi source mode every LB of the channel is
// assigned as a seed and reads the provider itself. Main decides the plan
// and tells each LB its role per channel (AssignSeed, AssignParent).
//
// Authentication is mutual TLS with the LBs' link certificates (uplink):
// both sides present the client certificate Main's link CA issued them and
// accept only a peer whose certificate chains to that CA; the client also
// checks that the peer is the LB it meant to reach. No other secret is
// involved. The relay listener can share port 443 with the play domain:
// the client sends RelayServerName(lb) as SNI, and RelayTLSConfig's
// GetConfigForClient (or the caller's own) picks the link certificate for
// it.

const relayPrefix = "/relay/v1/"

// Upstream is the LB a channel is pulled from.
type Upstream struct {
	LB   uint32 // its link id, checked against its certificate
	Addr string // host:port of its relay listener
}

// RelayRoute is a channel's place in the seed tree as this agent sees it.
type RelayRoute struct {
	Seed      bool      // it reads the provider and may serve relays
	Parent    *Upstream // it reads this LB; nil for the seed
	Connected bool      // a relay connection to the parent delivers data
	Failures  int       // relay attempts in a row that brought no data (the hop's health)
	LastError string
	RTT       time.Duration // TCP connect time of the last relay connection
	Served    int           // relay connections this agent serves for the channel
	// Fallback: the parent could not be reached and the channel reads its
	// provider sources here until Main's next plan (#188)
	Fallback bool
}

// fallbackAfter is how many relay attempts in a row that did not reach the
// parent let a relay fall back to the provider (when Main's route allows
// it and Main is connected): as many as break the hop on Main's side
// (seed.HopHealth).
const fallbackAfter = 3

type route struct {
	seed      bool
	parent    Upstream
	relay     bool          // parent is set
	fallback  bool          // Main allows reading the provider when the parent cannot be reached (#188)
	fellBack  bool          // it does now, until the route changes
	changed   chan struct{} // closed when the route changes
	connected bool
	failures  int
	unreach   int // attempts in a row that did not reach the parent (TCP or TLS failed)
	lastErr   string
	rtt       time.Duration
	served    int
}

type relayState struct {
	mu     sync.Mutex
	self   uint32
	cert   *tls.Certificate
	cas    *x509.CertPool
	routes map[string]*route
	tokens map[string]uint64 // per channel: the highest fencing token applied from Main's routes
	out    atomic.Uint64     // bytes served to other LBs

	// retryBase is the first pause between relay attempts without data
	// (doubling up to 8×). Default 250 ms.
	retryBase time.Duration
}

// RelayServerName is the TLS server name an LB's relay listener answers to.
func RelayServerName(lb uint32) string {
	return "lb-" + strconv.FormatUint(uint64(lb), 10) + ".relay.iptv-os.invalid"
}

// SetRelayIdentity gives the agent its link identity (uplink.Identity's LB,
// TLS and CAs): it is needed both to serve and to pull relays.
func (a *Agent) SetRelayIdentity(lb uint32, cert tls.Certificate, cas *x509.CertPool) {
	r := &a.relay
	r.mu.Lock()
	defer r.mu.Unlock()
	r.self, r.cert, r.cas = lb, &cert, cas
}

// RelayTLSConfig is the relay listener's TLS configuration: the agent's
// link certificate, and only peers with a certificate from the link CA.
// With base set, the configuration serves base and switches to the relay
// configuration only for RelayServerName (one listener for viewers and
// relays).
func (a *Agent) RelayTLSConfig(base *tls.Config) *tls.Config {
	r := &a.relay
	// built per handshake: a renewed link certificate (SetRelayIdentity)
	// is served at once
	relay := func() *tls.Config {
		r.mu.Lock()
		defer r.mu.Unlock()
		c := &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: r.cas,
			NextProtos: []string{"http/1.1"}}
		if r.cert != nil {
			c.Certificates = []tls.Certificate{*r.cert}
		}
		return c
	}
	if base == nil {
		return &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert,
			GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) { return relay(), nil }}
	}
	cfg := base.Clone()
	cfg.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		r.mu.Lock()
		name := RelayServerName(r.self)
		r.mu.Unlock()
		if hello.ServerName == name {
			return relay(), nil
		}
		if base.GetConfigForClient != nil {
			return base.GetConfigForClient(hello)
		}
		return nil, nil
	}
	return cfg
}

// AssignSeed makes the agent the channel's seed: it reads the provider and
// serves relays. A running relay session of the channel ends; the channel
// joins the provider's stream like a new source session.
func (a *Agent) AssignSeed(id string) { a.relay.set(id, true, nil, false) }

// AssignParent makes the agent read the channel from up instead of the
// provider.
func (a *Agent) AssignParent(id string, up Upstream) { a.relay.set(id, false, &up, false) }

// AssignParentFallback is AssignParent where Main allows the channel to
// read its provider sources here while up cannot be reached (#188).
func (a *Agent) AssignParentFallback(id string, up Upstream) { a.relay.set(id, false, &up, true) }

// Unassign takes the channel out of the seed tree: it reads the provider
// again and serves no relays (an agent without Main).
func (a *Agent) Unassign(id string) { a.relay.set(id, false, nil, false) }

// RelayStatus returns the channels that have a route.
func (a *Agent) RelayStatus() map[string]RelayRoute {
	r := &a.relay
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]RelayRoute{}
	for id, rt := range r.routes {
		if !rt.seed && !rt.relay && rt.served == 0 {
			continue
		}
		s := RelayRoute{Seed: rt.seed, Connected: rt.connected, Failures: rt.failures, LastError: rt.lastErr, RTT: rt.rtt, Served: rt.served,
			Fallback: rt.fellBack}
		if rt.relay {
			up := rt.parent
			s.Parent = &up
		}
		out[id] = s
	}
	return out
}

// ApplyRoutes applies Main's routes (the `routes` control message): the
// list is whole, so a channel with a route that is not in it is unassigned.
// A route with a lower fencing token than the highest applied for its
// channel is stale and ignored (a plan Main has replaced since); so is a
// route with an unknown role or a relay without a parent. It returns how
// many routes were applied and how many ignored.
func (a *Agent) ApplyRoutes(rs []uplink.Route) (applied, ignored int) {
	r := &a.relay
	listed := map[string]bool{}
	type change struct {
		id       string
		seed     bool
		up       *Upstream
		fallback bool
	}
	var todo []change
	r.mu.Lock()
	if r.tokens == nil {
		r.tokens = map[string]uint64{}
	}
	for _, rt := range rs {
		if rt.Channel == "" {
			ignored++
			continue
		}
		listed[rt.Channel] = true
		if rt.Token < r.tokens[rt.Channel] {
			ignored++
			continue
		}
		switch {
		case rt.Role == uplink.RoleSeed:
			todo = append(todo, change{id: rt.Channel, seed: true})
		case rt.Role == uplink.RoleRelay && rt.ParentLB != 0 && rt.ParentAddr != "" && rt.ParentLB != r.self:
			todo = append(todo, change{id: rt.Channel, up: &Upstream{LB: rt.ParentLB, Addr: rt.ParentAddr}, fallback: rt.Fallback})
		default:
			ignored++
			continue
		}
		r.tokens[rt.Channel] = rt.Token
	}
	for id, rt := range r.routes {
		if !listed[id] && (rt.seed || rt.relay) {
			todo = append(todo, change{id: id})
		}
	}
	r.mu.Unlock()
	for _, c := range todo {
		r.set(c.id, c.seed, c.up, c.fallback)
		if c.seed || c.up != nil {
			applied++
		}
	}
	return applied, ignored
}

// resetRouteTokens forgets the fencing tokens applied so far (a new
// control stream); the routes themselves stay until Main sends new ones.
func (a *Agent) resetRouteTokens() {
	r := &a.relay
	r.mu.Lock()
	r.tokens = nil
	r.mu.Unlock()
}

// relayHops lists the channels this agent reads from a parent LB, for the
// report (Main counts each hop's failures).
func (a *Agent) relayHops() []uplink.RelayHop {
	r := &a.relay
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []uplink.RelayHop
	for id, rt := range r.routes {
		if !rt.relay {
			continue
		}
		out = append(out, uplink.RelayHop{Channel: id, ParentLB: rt.parent.LB, Connected: rt.connected, Failures: rt.failures,
			Unreachable: rt.unreach, RTTMillis: rt.rtt.Milliseconds(), LastError: rt.lastErr, Fallback: rt.fellBack})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Channel < out[j].Channel })
	return out
}

// RelayBytes is the number of bytes served to other LBs.
func (a *Agent) RelayBytes() uint64 { return a.relay.out.Load() }

func (r *relayState) get(id string) *route {
	if r.routes == nil {
		r.routes = map[string]*route{}
	}
	rt := r.routes[id]
	if rt == nil {
		rt = &route{changed: make(chan struct{})}
		r.routes[id] = rt
	}
	return rt
}

func (r *relayState) set(id string, seed bool, up *Upstream, fallback bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rt := r.get(id)
	same := rt.seed == seed && rt.relay == (up != nil) && (up == nil || rt.parent == *up)
	if same && rt.fallback == fallback {
		return
	}
	if same && !rt.fellBack { // only the permission changed: the session goes on
		rt.fallback = fallback
		return
	}
	rt.fallback, rt.fellBack = fallback, false
	close(rt.changed)
	rt.changed = make(chan struct{})
	rt.seed, rt.relay, rt.parent = seed, up != nil, Upstream{}
	if up != nil {
		rt.parent = *up
	}
	rt.connected, rt.failures, rt.unreach, rt.lastErr, rt.rtt = false, 0, 0, "", 0
}

// snapshot returns the channel's route and the channel closed when it
// changes.
func (r *relayState) snapshot(id string) (seed bool, up *Upstream, changed <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rt := r.get(id)
	if rt.relay {
		p := rt.parent
		up = &p
	}
	return rt.seed, up, rt.changed
}

// pulls tells whether the channel reads its parent, not its own sources.
func (r *relayState) pulls(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	rt := r.routes[id]
	return rt != nil && rt.relay && !rt.fellBack
}

// fallBack tells whether the channel reads its provider now instead of the
// parent that cannot be reached (#188): Main's route allows it, the last
// fallbackAfter attempts did not reach the parent, and Main is connected
// (connected is asked only then). It marks the route until it changes.
func (r *relayState) fallBack(id string, changed <-chan struct{}, connected func() bool) bool {
	r.mu.Lock()
	rt := r.get(id)
	if rt.changed != changed || !rt.relay || !rt.fallback {
		r.mu.Unlock()
		return false
	}
	if rt.fellBack {
		r.mu.Unlock()
		return true
	}
	ok := rt.unreach >= fallbackAfter
	r.mu.Unlock()
	if !ok || !connected() {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if rt.changed != changed {
		return false
	}
	rt.fellBack = true
	return true
}

// mainConnected tells whether Main is reachable now (a relay may fall back
// to the provider only then, #188).
func (a *Agent) mainConnected() bool {
	if a.mainUp != nil {
		return a.mainUp()
	}
	return a.lb != nil && a.lb.decide().Connected
}

// record notes one relay attempt on the current route (ignored when the
// route changed meanwhile); reached tells whether the parent answered the
// TLS handshake.
func (r *relayState) record(id string, changed <-chan struct{}, data, reached bool, err error, rtt time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rt := r.get(id)
	if rt.changed != changed {
		return
	}
	if rtt > 0 {
		rt.rtt = rtt
	}
	if reached || data {
		rt.unreach = 0
	} else {
		rt.unreach++
	}
	switch {
	case data && err == nil:
		rt.connected, rt.failures, rt.lastErr = true, 0, ""
	case data:
		rt.connected, rt.lastErr = false, err.Error()
	default:
		rt.connected = false
		rt.failures++
		if err != nil {
			rt.lastErr = err.Error()
		}
	}
}

// errRouteChanged ends a source session whose route changed after it sent
// data: the channel starts a new session (a joint) on the new route.
var errRouteChanged = errors.New("relay: route changed")

// relayRunner reads a channel by its route: the provider through inner
// (seed or no route) or the parent LB's relay endpoint.
type relayRunner struct {
	a     *Agent
	id    string
	inner channel.Runner
}

func (a *Agent) relayRunner(id string, inner channel.Runner) channel.Runner {
	return &relayRunner{a: a, id: id, inner: inner}
}

// Quarantined forwards to the provider runner (status page).
func (rr *relayRunner) Quarantined() bool {
	q, ok := rr.inner.(interface{ Quarantined() bool })
	return ok && q.Quarantined()
}

// Run reads one source session. A session is one stream for the
// normalizer, so a session that already sent data ends when its route
// changes or its relay connection breaks (the channel then starts a new
// one, joined seamlessly). Before the first data it follows route changes
// and retries the parent itself, so a parent that is away does not count
// against the provider's sources and their breakers.
func (rr *relayRunner) Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	r := &rr.a.relay
	sent := false
	pause := r.retryBase
	if pause <= 0 {
		pause = 250 * time.Millisecond
	}
	tries := 0
	for {
		_, up, changed := r.snapshot(rr.id)
		if up != nil && channel.Racing(ctx) { // the parent has the channel's sources, and one relay is enough
			return &source.Error{Kind: source.KindTransient, Err: channel.ErrNoConnection}
		}
		fell := up != nil && r.fallBack(rr.id, changed, rr.a.mainConnected)
		if fell {
			rr.a.log.Warn("relay: the parent cannot be reached; reading the provider until the next plan", "channel", rr.id, "parent", up.LB)
			up = nil
		}
		sctx, cancel := context.WithCancel(ctx)
		go func() {
			select {
			case <-changed:
				cancel()
			case <-sctx.Done():
			}
		}()
		got := false
		var err error
		if up == nil { // the seed, or no route: the provider (a slot of its pool, #119; counted against the share, never refused)
			open, freeSlot, serr := rr.a.openSlot(sctx, rr.id, spec, "")
			if serr != nil {
				cancel()
				if ctx.Err() != nil {
					return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
				}
				if fell && !sent { // no provider connection to spare now: wait for the parent or the next plan
					if err := rr.wait(ctx, changed, pause, &tries); err != nil {
						return err
					}
					continue
				}
				return &source.Error{Kind: source.KindTransient, Err: serr}
			}
			release, _ := rr.a.prov.take(rr.a.tab().configs[rr.id].ProviderOf(spec), false, false)
			err = scrubSlot(rr.inner.Run(sctx, open, stall, func(b []byte) { got = true; sink(b) }), open.URL, spec.URL)
			release()
			// a session's end (a restart, a switch) keeps it: the channel's stop
			// gives it back (slotsChannelEnded); the loser of a race at once
			freeSlot(channel.RaceLost(ctx))
		} else {
			err = rr.pull(sctx, *up, changed, func() time.Duration { return stall() + parentPause }, func(b []byte) { got = true; sink(b) })
		}
		routeChanged := sctx.Err() != nil && ctx.Err() == nil
		cancel()
		sent = sent || got
		switch {
		case ctx.Err() != nil:
			return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
		case routeChanged && sent:
			return &source.Error{Kind: source.KindTransient, Err: errRouteChanged}
		case routeChanged:
			tries = 0
			continue // nothing sent yet: the new route serves this session
		case up == nil:
			return err // the provider's own rules
		case sent:
			if source.KindOf(err) == source.KindDead {
				err = &source.Error{Kind: source.KindTransient, Err: err}
			}
			return err
		}
		// the parent brought no data: wait and try again (or follow a change)
		if err := rr.wait(ctx, changed, pause, &tries); err != nil {
			return err
		}
	}
}

// wait pauses before the next relay attempt (doubling up to 8× pause), or
// until the route changes.
func (rr *relayRunner) wait(ctx context.Context, changed <-chan struct{}, pause time.Duration, tries *int) error {
	d := min(pause<<min(*tries, 3), 8*pause)
	*tries++
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
	case <-changed:
		*tries = 0
	case <-t.C:
	}
	return nil
}

// parentPause: how much longer than a source a parent may send nothing. It
// pauses while its own source fails over; to connect again would only play
// its buffer a second time. A parent that is gone ends the connection.
const parentPause = 5 * time.Second

// pull reads the channel from up's relay endpoint once.
func (rr *relayRunner) pull(ctx context.Context, up Upstream, changed <-chan struct{}, stall func() time.Duration, sink func([]byte)) error {
	r := &rr.a.relay
	r.mu.Lock()
	cert, cas := r.cert, r.cas
	r.mu.Unlock()
	if cert == nil || cas == nil {
		err := &source.Error{Kind: source.KindTransient, Err: errors.New("relay: no link identity")}
		r.record(rr.id, changed, false, false, err, 0)
		return err
	}
	var rtt atomic.Int64
	var reached atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
		if err == nil {
			reached.Store(true)
		}
	}})
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 15 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			start := time.Now()
			c, err := dialer.DialContext(ctx, network, addr)
			if err == nil {
				rtt.Store(int64(time.Since(start)))
			}
			return c, err
		},
		TLSClientConfig:       relayClientTLS(*cert, cas, up.LB),
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: rr.a.StartWait + 5*time.Second,
		DisableKeepAlives:     true,
		DisableCompression:    true,
	}
	rr.a.peers.secure(tr)
	defer tr.CloseIdleConnections()
	rd := &source.Reader{Client: &http.Client{Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	got := false
	err := rd.Run(ctx, source.Spec{URL: "https://" + up.Addr + relayPrefix + rr.id + ".ts", UserAgent: "iptv-os-relay"},
		stall, func(b []byte) {
			if !got {
				got = true
				r.record(rr.id, changed, true, true, nil, time.Duration(rtt.Load()))
			}
			sink(b)
		})
	if ctx.Err() == nil {
		r.record(rr.id, changed, got, reached.Load(), err, time.Duration(rtt.Load()))
	}
	return err
}

// relayClientTLS presents the agent's link certificate and accepts only
// the LB lb, by a certificate from the link CA. The peer's certificate is a
// client certificate (the LBs have no other), so it is verified here with
// the client-auth usage instead of the default server check.
func relayClientTLS(cert tls.Certificate, cas *x509.CertPool, lb uint32) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		Certificates:       []tls.Certificate{cert},
		ServerName:         RelayServerName(lb),
		NextProtos:         []string{"http/1.1"},
		InsecureSkipVerify: true, // verified in VerifyConnection below
		VerifyConnection: func(cs tls.ConnectionState) error {
			id, err := verifyLB(cs.PeerCertificates, cas)
			if err != nil {
				return err
			}
			if id != lb {
				return fmt.Errorf("relay: reached lb-%d instead of lb-%d", id, lb)
			}
			return nil
		},
	}
}

// verifyLB checks a peer's chain against the link CA (client-auth usage)
// and returns its LB id.
func verifyLB(chain []*x509.Certificate, cas *x509.CertPool) (uint32, error) {
	if len(chain) == 0 || cas == nil {
		return 0, errors.New("relay: no peer certificate")
	}
	inter := x509.NewCertPool()
	for _, c := range chain[1:] {
		inter.AddCert(c)
	}
	if _, err := chain[0].Verify(x509.VerifyOptions{Roots: cas, Intermediates: inter,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return 0, fmt.Errorf("relay: peer certificate: %w", err)
	}
	id, ok := uplink.LBFromCert(chain[0])
	if !ok {
		return 0, errors.New("relay: the peer is not an LB")
	}
	return id, nil
}

// serveRelay: GET /relay/v1/<id>.ts for another LB of the channel's tree.
func (a *Agent) serveRelay(w http.ResponseWriter, req *http.Request) {
	r := &a.relay
	r.mu.Lock()
	cas, self := r.cas, r.self
	r.mu.Unlock()
	if req.TLS == nil {
		http.Error(w, "relay needs TLS", http.StatusForbidden)
		return
	}
	peer, err := verifyLB(req.TLS.PeerCertificates, cas)
	if err != nil {
		http.Error(w, "not an LB of this Main", http.StatusForbidden)
		return
	}
	id, ok := strings.CutSuffix(req.PathValue("file"), ".ts")
	if !ok {
		http.NotFound(w, req)
		return
	}
	if _, known := a.tab().configs[id]; !known {
		http.NotFound(w, req)
		return
	}
	seed, up, _ := r.snapshot(id)
	switch {
	case peer == self:
		http.Error(w, "an LB does not pull from itself", http.StatusConflict)
		return
	case !seed && up == nil:
		// not in the channel's tree: serving would open a second provider
		// connection
		http.Error(w, "not in the channel's seed tree", http.StatusConflict)
		return
	case up != nil && up.LB == peer:
		http.Error(w, "the requester is this LB's parent (cycle)", http.StatusConflict)
		return
	}
	ch, err := a.channel(id)
	if err != nil {
		a.fail(w, req, id, err)
		return
	}
	ctx, end := context.WithCancel(req.Context())
	defer end()
	rd, release, err := ch.Attach(ctx, a.StartWait)
	if errors.Is(err, channel.ErrStopped) {
		if ch, err = a.channel(id); err == nil {
			rd, release, err = ch.Attach(ctx, a.StartWait)
		}
	}
	if err != nil {
		a.fail(w, req, id, err)
		return
	}
	defer release()
	r.served(id, 1)
	defer r.served(id, -1)
	kept := a.keepAnswer(keptView{Kind: keptRelay, Channel: id}, ch, end) // an agent upgrade leaves it here
	defer kept.drop()

	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	bp := readBufs.Get().(*[]byte)
	defer readBufs.Put(bp)
	for {
		n, err := rd.Read(ctx, *bp, a.GapClose)
		if err != nil {
			if errors.Is(err, buffer.ErrIdle) {
				a.log.Info("relay closed after a gap", "channel", id, "lb", peer)
			}
			return
		}
		_ = rc.SetWriteDeadline(time.Now().Add(a.WriteTimeout))
		if _, err := w.Write((*bp)[:n]); err != nil {
			return
		}
		_ = rc.Flush()
		r.out.Add(uint64(n))
		kept.sent(n)
	}
}

func (r *relayState) served(id string, d int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.get(id).served += d
}
