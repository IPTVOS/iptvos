// Package streamlink makes the panel the Main of the 2.0 stream engine
// (docs/stream-engine.md, issue #45): stream servers (iptv-agent in LB
// mode) enroll with a one-time code and keep a control stream to the
// panel over mutual TLS (uplink.Hub); the panel sends each one its
// channels, revocations at once (and first on every new stream), the bridge
// (K-251) and soft closes after an outage, and it sends viewers to a server
// with a viewer token (access.Sign) after checking the line's connection
// limit against the servers' reports. Without the panel a server admits
// nobody (K-251).
//
// The engine packages live in the root module (github.com/IPTVOS/iptvos,
// internal/engine/...); the panel's module requires it with a replace to
// ../, and Go's internal rule lets panel packages import them (their path
// starts with the root module's), so nothing had to move.
package streamlink

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/mainmove"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
	"github.com/IPTVOS/iptvos/panel/internal/proxyset"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	settingDist   = "engine_distribution"
	settingBridge = "engine_bridge_minutes" // K-251: how long a server's viewers play on without the panel (0–10)
	settingPoor   = "engine_leave_poor"     // "off": a source with a still picture or without its sound goes on playing
	settingRace   = "engine_early_backup"   // "off": a channel's sources are always tried one after the other
	settingPics   = "engine_live_pictures"  // "off": no live pictures of the channels (pictures.go)
	settingStart  = "engine_start_buffer"   // one of store.StartBuffers: what a new viewer gets at once (default "auto")
	settingPace   = "engine_vod_pace"       // films go out at this multiple of their bitrate (vodpace.go); "0": as fast as they are read
)

// Options configure the engine.
type Options struct {
	Pool    *pgxpool.Pool
	Box     *secure.Box // SECRET_KEY: the link keys and the servers' enrollment keys at rest
	DataDir string      // the link keys (engine-link.key, 0600)
	// LinkAddr is the control port's listen address (default ":8444");
	// LinkHost the name or IP the stream servers reach it at (its
	// certificate names it). LinkHost may carry a port when it differs from
	// the listener's (a port mapping).
	LinkAddr string
	LinkHost string
	Log      *slog.Logger
	// Suspended tells whether an owner's lines are suspended (their unpaid
	// plan): they are revoked on the servers.
	Suspended func(owner int64) bool
	// SourceProxies reads the operator's source proxies and groups
	// (sourceproxies.go); OwnProxies is the panel's own pool of them, which
	// gets its part of their connection limits. Nil: a provider with a
	// proxy entry is off.
	SourceProxies func(ctx context.Context) (*proxyset.Set, error)
	OwnProxies    *srcproxy.Pool

	// Tick, CacheEvery and Ping shorten the engine's timing in tests:
	// the main loop (1 s), the build of lines and channels (5 s), the pings (5 s).
	Tick       time.Duration
	CacheEvery time.Duration
	Ping       time.Duration
	// BridgeUnit is what one minute of the bridge setting is on the servers
	// (K-251; default a minute, tests shorten it).
	BridgeUnit time.Duration
	// WrapLink wraps the control port's handler (tests take the panel away).
	WrapLink func(http.Handler) http.Handler
	// SoftClose moves a reconcile's close time (tests: sooner). Nil: the
	// 30–90 s access.Reconcile chose.
	SoftClose func(at time.Time) time.Time
	// Lease is the channels' source lease (the panel passes RedisLease on
	// its Redis); nil: in memory (seed.MemLease). LeaseTTL is its TTL
	// (30 s; it must match the lease's own).
	Lease    seed.Lease
	LeaseTTL time.Duration
	// Location is the panel's time zone: the times of day a channel is kept
	// running between (keeprun.go). Nil: UTC.
	Location func() *time.Location
	// ListlessEverywhere (tests only): a channel without a server list runs
	// on every server as before the owner's correction of #188. In the
	// panel a channel without a server is "No server" and does not run.
	ListlessEverywhere bool

	// The play domain's certificate (playcert.go). ACMEDirectory overrides
	// the CA chosen in the settings (ENGINE_ACME_DIRECTORY); ACMEHTTPClient
	// and ChallengeAddr (a server's port 80) are for tests. Notify gets the
	// alarm when renewing fails.
	ACMEDirectory  string
	ACMEHTTPClient *http.Client
	ChallengeAddr  func(lb uint32) string
	// IPCertPrivate: private addresses get certificates for their address
	// too (ipcert.go; tests, whose servers are on 127.0.0.1).
	IPCertPrivate bool
	Notify        alert.Notifier
	// RecordAlarmAfter: a recording problem raises its alarm when it lasted
	// this long (recording.go; default 30 s, tests shorten it).
	RecordAlarmAfter time.Duration
	// StatEvery is how often the statistics sample the reports
	// (statmeter.go; default 5 s, tests shorten it).
	StatEvery time.Duration

	// Installing a load balancer (install.go, #65): its agent comes from
	// Main only (releaseserve.go): ReleaseDir holds the release files the
	// host keeps (RELEASE_DIST_DIR/<version>/), Version is this panel's
	// version (the one the load balancers get) and ReleaseKey the release
	// signing key lbinstall.sh checks them with (default the installer's;
	// tests sign with their own).
	ReleaseDir string
	Version    string
	ReleaseKey string

	// Country maps a public address to its country (ISO code; the panel's
	// GeoIP database): the servers' countries on the Servers page (#145).
	// Nil: none shown.
	Country func(ip string) string
	// ASN maps a public address to its network (number and name; the
	// panel's GeoIP ASN database): the reach watch (#193). Nil: countries only.
	ASN func(ip string) (int64, string)
	// GeoReady tells whether the country and the network database are
	// loaded (prefer.go). Nil: what Country and ASN say.
	GeoReady func() (country, network bool)

	// The load balancers' own updates (agentupdate.go, #181):
	// AutoUpdateAgents tells whether they follow the panel's version (the
	// auto_update_agents setting; nil: they do); UpdateDelay, UpdateEvery
	// and UpdateTimeout shorten the rollout's timing in tests.
	AutoUpdateAgents func() bool
	UpdateDelay      time.Duration
	UpdateEvery      time.Duration
	UpdateTimeout    time.Duration
	// PortEvery is how often the panel checks the load balancers' play
	// ports from outside (serverissues.go; default 2 min, tests shorten it).
	PortEvery time.Duration

	// The play addresses' checks (addrhealth.go, #190): how often (default
	// 2 min), the resolver and the roots their TLS step trusts (nil: the
	// system's); tests set them.
	AddrEvery  time.Duration
	LookupHost func(ctx context.Context, host string) ([]string, error)
	AddrRoots  *x509.CertPool
	// MainHTTPAddr: tests: where Main's names answer HTTP (Caddy's port;
	// default each name's address and port 80).
	MainHTTPAddr string
	// MainLocalHTTP: where Caddy listens for HTTP on the panel's own host
	// (default 127.0.0.1:80): a Main name whose public address does not
	// answer from the server itself (NAT without hairpin) is checked there.
	MainLocalHTTP string

	// PublicURL is the panel's address (PUBLIC_URL): Main's play address
	// unless one is set on the Servers page (Caddy on the panel's server
	// forwards the agent's paths, #69).
	PublicURL string
	// PanelHTTPSIP is the IP address Caddy on the panel's server holds an
	// IP certificate for when the panel has no domain (PANEL_HTTPS_IP in
	// core.env, written by `iptvos render` from panel_ip_cert, #192): Main
	// serves HTTPS on it, so a browser on https://<ip> gets HTTPS stream
	// addresses (no mixed content). "": none.
	PanelHTTPSIP string
	// Move is the move of Main to another server (#147, move.go); nil: none.
	Move *mainmove.Service
	// CaddyCertDir is Caddy's certificate storage on the panel's server
	// (CADDY_CERT_DIR in core.env, written by `iptvos render`; read only,
	// maindomains.go): Main hands out HTTPS for a name, and for
	// PanelHTTPSIP, only while Caddy holds a valid certificate for it
	// (#198). "": not known (development: PanelHTTPSIP is taken as it is,
	// Main's names stay HTTP).
	CaddyCertDir string
	// PanelDomain is the panel's domain (DOMAIN in core.env; reserved.go:
	// no play address takes it). "": none.
	PanelDomain string

	// ReachAlerts: the alert threshold tells the reach watch's findings. Only
	// then a drop of the same network is not told as well (reach.go). nil: no.
	ReachAlerts func() bool

	// Events takes what goes wrong with the channels and servers (Streams ›
	// Events, events.go); nil: none is noted.
	Events EventSink
}

// Timing.
const (
	reportFresh  = 15 * time.Second // an older report does not count (three report intervals)
	revokeKeep   = time.Hour        // revocations sent again to a server that connects
	reconcileLag = 10 * time.Second // wait for every server's report before reconciling
)

// Engine is Main's side of the 2.0 stream engine.
type Engine struct {
	claiming bool // transfer in progress, retry reports after restoring bindings
	o        Options
	d        db
	log      *slog.Logger
	keys     *Keys
	hub      *uplink.Hub
	enroll   *uplink.Enroller
	srvCert  tls.Certificate
	mainURL  string
	ln       net.Listener
	lag      time.Duration // reconcileLag (tests shorten it)

	relMu     sync.Mutex         // the download tokens (releaseserve.go)
	relTokens map[string]dlToken // by the token's hash

	build     sync.Mutex // one build at a time
	refreshMu sync.Mutex
	lease     seed.Lease
	leaseTTL  time.Duration

	routeMu  sync.Mutex            // one plan at a time; holds plans
	plans    map[string]*chanPlan  // per channel ("c<id>")
	playing  map[int64]uint32      // per custom channel: the server noted as the one that plays its files
	playouts *playoutCache         // the custom channels' lists (sources.go; under build)
	seen     map[uint32]serverSeen // since when each server is usable, or not (sources.go)

	mu          sync.Mutex
	servers     map[uint32]Server
	hmac        map[uint32][]byte
	live        map[uint32]*lbLive
	tokens      []issued
	cursors     map[uint64]*seed.Cursor
	dist        string
	bridge      int                  // minutes (settingBridge)
	noRace      bool                 // settingRace is off
	noPoor      bool                 // settingPoor is off
	startBuf    string               // settingStart
	pics        picMain              // live pictures (pictures.go)
	cardsM      cardMain             // cards over the picture (cards.go)
	vodPace     atomic.Int32         // settingPace
	vodFree     []uint64             // the lines that are never paced, sorted (vodpace.go)
	vodFetch    VODFetch             // what the lines fetch of the titles (vodfetch.go)
	provOff     []ChannelRef         // live channels whose sources are all of disabled providers: they do not run (sources.go), but on agents before backupsProtocol
	noServer    []int64              // live channels with no server in their list: they do not run (#188, plan.go)
	snapshot    map[int64]lineInfo   // the lines of the last build
	revoked     map[uint64]time.Time // revocations of the last 60 min: sent again to a server that connects
	closing     map[string]time.Time // sessions a reconcile closes: until when it is not asked again
	reconcileAt time.Time
	// closeFrom: until then after the start no session over a limit is
	// closed. The panel does not know who was just changing channels; by then
	// the reports show what was left.
	closeFrom time.Time
	// policyChanged: the bridge changed; the main loop sends it to every
	// connected server (sendPolicy)
	policyChanged bool
	dirty         bool // a line changed: build now
	lastBuild     time.Time
	chans         []uplink.Channel       // the live channels as the servers get them
	chanInfo      map[string]liveChannel // by channel id ("c<id>"); nil before the first build
	stoppedRec    map[int64]bool         // the stopped channels with catch-up: what was recorded of them plays
	confs         map[int64]chanConf     // the channels' server settings
	hops          map[string]*seed.HopHealth
	hopSeen       map[hopKey]int // unreachable attempts last reported per hop
	brokenAt      map[hopAt]time.Time
	pushes        map[string][]ChannelPush // per channel: where it is sent (push.go)
	pushTo        map[string][]uplink.PushTarget
	pushAt        map[string]uint32   // and the server that sends it
	orders        map[string][]uint32 // per channel: its servers in priority order
	dists         map[string]seed.Distribution
	sources       map[string]uint32     // per channel: its source node
	kept          map[string]bool       // the channels to keep running now (keeprun.go)
	stoppedNow    []int64               // the channels stopped from the panel (Build)
	planView      map[string]*seed.Plan // the plans in force
	fellBack      map[string][]uint32   // per channel: servers cut off from the tree that read the provider (#188)
	vod           vodMain               // VOD on the stream servers (vod.go); its own lock
	plan          planState             // planned recordings (planned.go)
	recAl         recAlarms             // recording alarms (recording.go)
	alarmsRead    bool                  // those open from before the restart are known (Start, then the main loop)
	remoteTitles  RemoteTitles          // the library's titles of playlists (vodremote.go); set before Start
	panelConns    func(ctx context.Context, line int64, ip string) int
	remoteItems   map[uint64]int64 // per title number of a playlist: its movie or series
	provMax       map[int64]int    // providers with a connection limit (providers.go)
	// transcoding (transcoding.go): the own profiles by key, and what
	// conversion may take of a server
	tcProfiles map[string]uplink.TranscodeProfile
	tcLimits   map[uint32]transcodeLimits
	// the provider account pool (pool.go): the pools of the limited
	// providers, the connections their lines have open elsewhere, the
	// slots the servers hold, each channel's last account per provider,
	// the sources the servers got per channel, since when slots are counted
	pools      map[int64]*provPool
	elsewhere  map[int64]int
	slots      map[slotKey]*poolSlot
	titleAcct  map[slotKey]lastAcct  // the account a title was read with last (pooltitles.go)
	released   map[slotKey]time.Time // slots given back lately (a report built before must not bring them back)
	slotAcct   map[string]int64
	chanSrc    map[string][]uplink.Source
	idleChecks map[string]time.Time   // channels a check runs, until when (idlecheck.go)
	chanRows   map[string][]int       // where chanSrc's sources stand in the channel's list, when some are left out (sources.go)
	chanFirst  map[string]chanSources // the lists of agents before backupsProtocol (sources.go)
	poolSince  time.Time

	// the admin views (#82): kicked sessions, the start history and health
	// events waiting for the main loop, the statistics' minute (views.go,
	// starts.go, statmeter.go)
	kicked   map[string]time.Time
	waiting  map[lineAt]int       // requests that wait for their line (untilFree)
	zaps     map[lineAt]*zapState // viewers who change channels on a full line (zap.go)
	outcomes map[trackKey]startEvent
	starts   []startEvent
	fails    []failEvent
	health   HealthSink
	stat     statMeter
	load     loadMeter   // the servers' load per minute (serverload.go)
	flushing atomic.Bool // flushStarts runs

	instOnce sync.Once // load balancers installed over SSH (install.go)
	installs *installer

	fp fpMain // the fingerprint (fingerprint.go); its own lock

	certMu   sync.Mutex // the play certificate (playcert.go); not held with mu
	cs       certState
	certKick chan struct{}

	// play addresses (#190, addresses.go) and proxy servers (#191,
	// proxies.go), read with the servers; the round-robin cursors; the
	// lines' owners and the resellers' parents (the reseller rule)
	addrs     map[uint32][]PlayAddress
	addrRR    map[string]uint64
	proxies   map[uint32][]ServerProxy
	lineOwner map[int64]int64
	parents   map[int64]int64
	addrChk   addrChecks                      // the addresses' health checks (addrhealth.go)
	mainTLS   mainTLS                         // Main's names with HTTPS and Caddy's certificates (maindomains.go)
	mainHosts atomic.Pointer[map[string]bool] // Main's play domains: serve the panels (MainHost)

	upd       updState   // the load balancers' own updates (agentupdate.go)
	ports     portProbes // their play ports from outside (serverissues.go)
	ipc       ipCerts    // certificates for IP-only load balancers (ipcert.go)
	reach     reachState // viewers and starts by country and network (reach.go, #193)
	reachAsks reachAsks  // the servers asked to look at play addresses (reachdiag.go); its own lock

	groupCursors map[groupKey]*seed.Cursor // the cursors where the servers' rules apply (prefer.go); mu

	// the operator's source proxies (sourceproxies.go; mu)
	srcSet    *proxyset.Set             // as of the last build (nil: no provider uses one)
	srcVia    map[string][]int64        // channel → the proxies of its sources
	srcTitles map[uint32]map[int64]bool // server → the proxies of the titles it asked for
	srcNeed   map[uint32]map[int64]bool // server → the proxies it needs (nil: to be worked out)
	srcOwn    map[int64]int             // the panel's own part of the limits
	srcTick   sync.Mutex                // one sourceProxyTick at a time (before mu)

	started  time.Time        // when this engine was made (events.go: a server that never connected since)
	eventSrv map[uint32]bool  // the servers events were said of (events.go); mu
	qual     viewQuality      // how well the viewers keep up (viewquality.go); mu
	qualSum  qualSummaryCache // the viewers' quality summed up, for a few seconds
	logAsk   logAsks          // questions for the servers' logs that wait for their answer (logs.go); its own lock

	// the lines' rules (linerule.go)
	lost      map[homeAt]lostNote                               // homes that lost a connection to a rule, and take none back
	limitWhy  map[lineAt]limitNote                              // why a rule refused an address
	watching  map[lineAt]watchSpan                              // the rule "longest": since when an address watches
	pairs     map[uint64][]homePair                             // which IPv4 address and IPv6 network of a line are one home
	apiSeen   map[uint64]addrAt                                 // where a line's app asked the player API last
	held      map[lineAt]heldNote                               // what the panel holds for a line, read for a viewer's request
	due       map[lineAt]dueNote                                // what ends when the panel's own connection for a viewer is there
	ruled     atomic.Int32                                      // how many lines have a rule
	panelHeld func(ctx context.Context, line int64) []PanelHeld // SetPanelSessions
	panelEnd  func(ctx context.Context, line int64, id string)
}

type lbLive struct {
	awaitingRelease map[string]time.Time // shared channels stopped for reauthorization
	rep             uplink.Report
	repAt           time.Time // when the panel got it
	fullAt          time.Time // when it last had no room for a channel, and
	keptFullAt      time.Time // for one without a viewer (room.go)
	saved           time.Time
	connected       bool
	lostAt          time.Time
	chanHash        [32]byte
	routeHash       [32]byte
	pushHash        [32]byte                   // the pushes last sent (push.go)
	provHash        [32]byte                   // the provider shares last sent (providers.go)
	proxyHash       [32]byte                   // its part in the proxy servers last sent (proxies.go)
	srcProxyHash    [32]byte                   // the source proxies last sent (sourceproxies.go)
	srcCaps         map[int64]srcCap           // its part of their connection limits
	picHash         [32]byte                   // the live pictures it was last asked for (pictures.go; zero: none)
	carry           map[string]bool            // the channels it carries (its list and routes were sent)
	routes          map[string]uplink.Route    // the routes last sent, by channel
	overshares      map[string]time.Time       // seen overshares (outage/session) → when; agents before protocol 21
	drops           []time.Time                // its control stream's drops in the last hour (linkhealth.go)
	upSince         time.Time                  // the current control stream's start
	parked          map[string]parkedSession   // paused films (vodremote.go)
	parkedOf        map[uint64]map[string]bool // line → its sessions in parked
	parkedSwept     time.Time
	tracks          map[string]*chanTrack // its channels as the last report showed them (starts.go)
	outs            map[string]outMark    // its channels whose sources fail (starts.go)
	clock           clockWatch            // its clock against the panel's (clock.go)

	events map[string]*chanEvents // its channels' problems as the last report showed them (events.go)
	lost   map[string]time.Time   // away: the channels that were down on it then, and since when
}

type issued struct {
	holder string
	nonce  uint64
	spent  bool
	line   uint64
	ch     uint64
	lb     uint32
	ip     netip.Addr
	at     time.Time
	probe  bool // for a request that only asked (HEAD): its play may never come
	asked  bool // it sends nobody anywhere (notSent)
	// archive: for the channel's recording (catch-up)
	archive bool
	agent   string // the player that asked (takePlace)
}

// probePending is how long such a token counts as a connection on its way.
const probePending = 5 * time.Second

type lineInfo struct {
	passHash string
	maxConn  int
	// how the line is served (linerule.go)
	prefer uint32 // the stream server its viewers go to first (0: none)
	rule   string // store.ConnRules
	box    bool   // a MAG line
}

// New loads (or makes once) the link keys and prepares the hub; Start
// opens the control port.
func New(o Options) (*Engine, error) {
	if o.Pool == nil {
		return nil, errors.New("streamlink: no database")
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.LinkAddr == "" {
		o.LinkAddr = ":8444"
	}
	if o.Tick <= 0 {
		o.Tick = time.Second
	}
	if o.CacheEvery <= 0 {
		o.CacheEvery = 5 * time.Second
	}
	keys, err := LoadKeys(o.DataDir, o.Box)
	if err != nil {
		return nil, err
	}
	e := &Engine{o: o, d: db{o.Pool}, log: o.Log.With("component", "stream engine"), keys: keys,
		servers: map[uint32]Server{}, hmac: map[uint32][]byte{}, live: map[uint32]*lbLive{}, cursors: map[uint64]*seed.Cursor{},
		revoked: map[uint64]time.Time{}, closing: map[string]time.Time{}, dist: string(seed.Weighted), lag: reconcileLag,
		lease: o.Lease, leaseTTL: o.LeaseTTL, plans: map[string]*chanPlan{}, hops: map[string]*seed.HopHealth{}, hopSeen: map[hopKey]int{},
		brokenAt: map[hopAt]time.Time{}, kicked: map[string]time.Time{}, remoteItems: map[uint64]int64{}, outcomes: map[trackKey]startEvent{},
		cs: certState{chals: map[string]string{}, peers: map[uint32]string{}}, certKick: make(chan struct{}, 1),
		elsewhere: map[int64]int{}, slots: map[slotKey]*poolSlot{}, released: map[slotKey]time.Time{}, slotAcct: map[string]int64{}, poolSince: time.Now(),
		addrRR: map[string]uint64{}, lineOwner: map[int64]int64{}, parents: map[int64]int64{}, seen: map[uint32]serverSeen{}}
	e.started = time.Now()
	if e.leaseTTL <= 0 {
		e.leaseTTL = 30 * time.Second
	}
	if e.lease == nil {
		e.lease = &seed.MemLease{TTL: e.leaseTTL}
	}
	e.bridge = int(uplink.DefaultBridge / time.Minute)
	e.hub = &uplink.Hub{CA: keys.CA, Registry: registry{e}, OnReport: e.onReport, Ping: o.Ping, OnConnect: e.onConnect, OnSlot: e.onSlot, OnSourceProxy: e.onSourceProxy, OnVODSource: e.onVODSource,
		Hello: e.hello, OnPicture: e.onPicture, OnReachCheck: e.onReachCheck, OnLogs: e.onLogs}
	e.enroll = &uplink.Enroller{CA: keys.CA, TokenKey: keys.Token.Public().(ed25519.PublicKey), Store: e.storeEnrollment}
	e.shareOwnProxies()
	return e, nil
}

// ErrNoLinkHost: the panel has neither ENGINE_LINK_HOST nor a PUBLIC_URL
// (installed without --domain), so the stream servers cannot reach it and
// the engine stays off (#170).
var ErrNoLinkHost = errors.New("streamlink: no link host (ENGINE_LINK_HOST or PUBLIC_URL)")

// Start opens the control port and runs the engine until ctx ends.
func (e *Engine) Start(ctx context.Context) error {
	host, port := e.o.LinkHost, ""
	if h, p, err := net.SplitHostPort(host); err == nil {
		host, port = h, p
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return ErrNoLinkHost
	}
	ln, err := net.Listen("tcp", e.o.LinkAddr)
	if err != nil {
		return err
	}
	if port == "" {
		_, port, _ = net.SplitHostPort(ln.Addr().String())
	}
	cert, err := e.keys.CA.ServerCert(uniq([]string{host, "localhost", "127.0.0.1"}), 2*365*24*time.Hour)
	if err != nil {
		ln.Close()
		return err
	}
	e.srvCert, e.ln = cert, ln
	e.mainURL = "https://" + net.JoinHostPort(host, port)
	e.enroll.MainURL = e.mainURL
	// installs a stopped panel left half done (install.go)
	if n, err := e.d.dropUnfinishedInstalls(ctx); err != nil {
		e.log.Warn("unfinished load balancer installs not removed", "err", err)
	} else if n > 0 {
		e.log.Info("unfinished load balancer installs removed", "servers", n)
	}
	if err := e.refresh(ctx); err != nil {
		e.log.Warn("stream servers not loaded", "err", err)
	} else {
		e.readAlarms(ctx)
	}
	e.restoreGrants()
	e.loadRevoked(ctx)
	link := e.linkHandler()
	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Second))
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			w.Header().Set("Connection", "close")
		}
		link.ServeHTTP(w, r)
	})
	if e.o.WrapLink != nil {
		h = e.o.WrapLink(h)
	}
	tlsCfg := e.hub.TLSConfig(cert)
	tlsCfg.ClientAuth = tls.VerifyClientCertIfGiven // enrollment comes without a certificate; the hub refuses streams without one
	srv := &http.Server{Handler: h, TLSConfig: tlsCfg, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
		ErrorLog: slog.NewLogLogger(e.log.Handler(), slog.LevelDebug)}
	go func() {
		if err := srv.Serve(tls.NewListener(ln, tlsCfg)); err != nil && !errors.Is(err, http.ErrServerClosed) {
			e.log.Error("control port", "err", err)
		}
	}()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
		srv.Close()
	}()
	e.mu.Lock()
	e.reconcileAt = time.Now().Add(reportFresh + e.lag) // the panel was away from every server
	e.closeFrom = time.Now().Add(zapGrace + e.lag)
	e.mu.Unlock()
	if err := e.loadPlayCert(ctx); err != nil {
		e.log.Error("play certificate not loaded", "err", err)
	}
	go e.listenLines(ctx)
	go e.loop(ctx)
	go e.certLoop(ctx)
	go e.agentUpdateLoop(ctx)
	go e.portLoop(ctx)
	go e.addrLoop(ctx)
	go e.caddyLoop(ctx)
	go e.reachLoop(ctx)
	e.log.Info("control port listening", "addr", ln.Addr().String(), "url", e.mainURL)
	return nil
}

// LinkURL is the control port's URL as the stream servers reach it.
func (e *Engine) LinkURL() string { return e.mainURL }

func (e *Engine) linkHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST /lb/v1/enroll", e.enroll)
	mux.HandleFunc("POST "+moveClaimPath, e.moveClaimHandler)      // a new Main claims a move of Main (move.go, #147)
	mux.HandleFunc("GET /lb/v1/vod-upload/{id}", e.serveVODUpload) // an uploaded VOD file for its home node
	mux.HandleFunc("GET /lb/v1/vod-subs/{id}", e.serveVODSubs)     // the subtitles added to a file's title, for its home node
	e.registerRelease(mux)                                         // the release for the load balancers, from Main only (releaseserve.go)
	mux.Handle("/lb/v1/", e.notePeer(e.hub.Handler()))
	return e.movedLink(mux) // a panel that moved away only says where it went
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// registry tells the hub which certificates are allowed: an active
// server's current one. A cancelled or removed server's is refused.
type registry struct{ e *Engine }

func (r registry) Allowed(lb uint32, cert *x509.Certificate) bool {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	s, ok := r.e.servers[lb]
	return ok && s.Status == StatusActive && s.CertFP != "" && s.CertFP == uplink.Fingerprint(cert.Raw)
}

// storeEnrollment keeps a new server's certificate and its enrollment HMAC
// key (uplink.Enroll still issues one; the line cache it keyed is gone, K-251).
func (e *Engine) storeEnrollment(lb uint32, cert *x509.Certificate, hmacKey []byte) error {
	if e.o.Move.Pending() { // a move of Main is prepared: its backup holds the servers as they are (#147)
		e.log.Warn("enrollment refused: a move of Main is prepared", "lb", lb)
		return mainmove.ErrPending
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.d.enrolled(ctx, lb, uplink.Fingerprint(cert.Raw), e.o.Box.Seal(base64.StdEncoding.EncodeToString(hmacKey))); err != nil {
		e.log.Warn("enrollment refused", "lb", lb, "err", err)
		return err
	}
	e.hub.Drop(lb)           // a stream with an earlier certificate
	e.dropDownloadTokens(lb) // its install command has done its work
	if err := e.refresh(ctx); err != nil {
		return err
	}
	e.log.Info("stream server enrolled", "lb", lb)
	return nil
}

// refresh reads the servers and the engine settings.
func (e *Engine) refresh(ctx context.Context) error {
	e.refreshMu.Lock() // one at a time: an older read never lands after a newer one
	defer e.refreshMu.Unlock()
	list, err := e.d.servers(ctx)
	if err != nil {
		return err
	}
	dist, err := e.d.setting(ctx, settingDist, string(seed.Weighted))
	if err != nil {
		return err
	}
	bridgeS, err := e.d.setting(ctx, settingBridge, strconv.Itoa(int(uplink.DefaultBridge/time.Minute)))
	if err != nil {
		return err
	}
	bridge, err := strconv.Atoi(bridgeS)
	if err != nil || bridge < 0 || bridge > int(uplink.MaxBridge/time.Minute) {
		bridge = int(uplink.DefaultBridge / time.Minute)
	}
	raceS, err := e.d.setting(ctx, settingRace, "on")
	if err != nil {
		return err
	}
	poorS, err := e.d.setting(ctx, settingPoor, "on")
	if err != nil {
		return err
	}
	startS, err := e.d.setting(ctx, settingStart, "auto")
	if err != nil {
		return err
	}
	if !slices.Contains(store.StartBuffers, startS) {
		startS = "auto"
	}
	picsS, err := e.d.setting(ctx, settingPics, "on")
	if err != nil {
		return err
	}
	pace, err := e.d.vodPace(ctx)
	if err != nil {
		return err
	}
	if err := e.d.ensureFirstAddresses(ctx); err != nil {
		return err
	}
	addrs, err := e.d.playAddresses(ctx)
	if err != nil {
		return err
	}
	proxies, err := e.d.serverProxies(ctx)
	if err != nil {
		return err
	}
	if len(addrs) > 0 { // play_url follows the first enabled general address (a server made since)
		for i, s := range list {
			if a, ok := firstGeneral(addrs[s.ID]); ok {
				list[i].PlayURL = a.URL
			}
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.addrs, e.proxies = addrs, proxies
	e.setMainHosts(list, addrs)
	known := map[uint32]bool{}
	for _, s := range list {
		known[s.ID] = true
		old, had := e.servers[s.ID]
		if had && (old.CertFP != s.CertFP || s.Status != StatusActive) {
			if l := e.live[s.ID]; l != nil {
				l.rep.Sessions = nil
			}
			for k := range e.slots {
				if k.lb == s.ID {
					delete(e.slots, k)
				}
			}
			keep := e.tokens[:0]
			for _, t := range e.tokens {
				if t.lb != s.ID {
					keep = append(keep, t)
				}
			}
			e.tokens = keep
		}
		s = e.withDefaults(s)
		e.servers[s.ID] = s
		if s.HMACEnc != "" && (!had || old.HMACEnc != s.HMACEnc || e.hmac[s.ID] == nil) {
			if plain, err := e.o.Box.Open(s.HMACEnc); err == nil {
				if k, err := base64.StdEncoding.DecodeString(plain); err == nil {
					e.hmac[s.ID] = k
				}
			} else {
				e.log.Error("a stream server's enrollment key cannot be opened (another SECRET_KEY?)", "lb", s.ID)
			}
		}
	}
	for id := range e.servers {
		if !known[id] {
			delete(e.servers, id)
			delete(e.hmac, id)
			delete(e.live, id)
		}
	}
	e.dist = dist
	if off := raceS == "off"; e.noRace != off {
		e.noRace, e.dirty = off, true // the channel lists are made again
	}
	if off := poorS == "off"; e.noPoor != off {
		e.noPoor, e.dirty = off, true
	}
	if e.startBuf != startS {
		e.startBuf, e.dirty = startS, true
	}
	if off := picsS == "off"; e.pics.off != off {
		e.pics.off, e.pics.at = off, time.Time{} // the next tick tells the servers and drops the pictures
	}
	if e.bridge != bridge {
		e.bridge = bridge
		e.policyChanged = true
	}
	if int(e.vodPace.Load()) != pace {
		e.vodPace.Store(int32(pace))
		e.policyChanged = true
	}
	return nil
}

func (e *Engine) loop(ctx context.Context) {
	defer e.saveGrants()
	t := time.NewTicker(e.o.Tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		e.tick(ctx)
	}
}

func (e *Engine) tick(ctx context.Context) {
	if err := e.refresh(ctx); err == nil {
		e.readAlarms(ctx)
	} else if ctx.Err() == nil {
		e.log.Warn("stream servers not loaded", "err", err)
	}
	now := time.Now()
	connected := map[uint32]bool{}
	for _, id := range e.hub.Connected() {
		connected[id] = true
	}
	var drop []uint32
	fresh := false
	e.mu.Lock()
	for id := range connected {
		s, ok := e.servers[id]
		if !ok || s.Status != StatusActive {
			drop = append(drop, id)
			continue
		}
		l := e.lb(id)
		if !l.connected {
			l.connected, fresh, l.upSince = true, true, now
			// send everything again
			l.chanHash, l.routeHash, l.provHash, l.proxyHash, l.picHash, l.pushHash, l.srcProxyHash = [32]byte{}, [32]byte{}, [32]byte{}, [32]byte{}, [32]byte{}, [32]byte{}, [32]byte{}
			if !l.lostAt.IsZero() { // back after an outage: its sessions and shares may be over the limits
				e.reconcileSoon(now)
			}
		}
	}
	for id, l := range e.live {
		if l.connected && !connected[id] {
			l.connected, l.lostAt = false, now
			l.noteDrop(now)
		}
	}
	due := fresh || e.dirty || now.Sub(e.lastBuild) >= e.o.CacheEvery
	reconcile := !e.reconcileAt.IsZero() && !now.Before(e.reconcileAt)
	reconcile = e.zapsEnded(now) || reconcile
	if reconcile {
		e.reconcileAt = time.Time{}
	}
	e.mu.Unlock()
	for _, id := range drop {
		e.hub.Drop(id)
	}
	if due {
		if err := e.Build(ctx); err != nil && ctx.Err() == nil {
			e.log.Warn("lines and channels not read", "err", err)
		}
	}
	e.sendPolicy()
	e.route(ctx) // with the source proxies, ahead of the channels (sourceproxies.go)
	e.proxyTick()
	e.providerTick(now)
	e.pictureTick(now)
	e.fingerprintTick(ctx, now)
	e.vodTick(ctx, now)
	e.planTick(ctx, now)
	if e.alarmsRead {
		e.recordTick(now)
	}
	if reconcile {
		e.reconcile(now)
	}
	e.mu.Lock()
	e.statSample(now)
	loadRows := e.loadSample(now) // the server page's charts (serverload.go)
	e.eventsTick(now)
	e.mu.Unlock()
	e.saveLoad(ctx, loadRows, now)
	e.flushStarts(ctx)
	e.persist(ctx)
}

// hello is what a new control stream starts with, before anything else
// (K-251): the revocations of the last hour, so a server back from an
// outage ends the sessions of lines revoked meanwhile first, then the
// bridge.
func (e *Engine) hello(id uint32) []uplink.Message {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s, ok := e.servers[id]; !ok || s.Status != StatusActive {
		return nil
	}
	var out []uplink.Message
	if len(e.revoked) > 0 {
		rev := make(map[uint64]time.Time, len(e.revoked))
		for ln, at := range e.revoked {
			rev[ln] = at
		}
		out = append(out, uplink.Message{Type: uplink.MsgRevoke, Revoke: rev})
	}
	return append(out, e.policyMsg())
}

// policyMsg is the bridge and the films' pace as servers get them (e.mu held).
func (e *Engine) policyMsg() uplink.Message {
	unit := cmp.Or(e.o.BridgeUnit, time.Minute)
	sec := int(time.Duration(e.bridge) * unit / time.Second)
	return uplink.Message{Type: uplink.MsgPolicy, BridgeSeconds: &sec, MainVersion: e.releaseTarget(),
		VODPace: &uplink.VODPace{Multiple: int(e.vodPace.Load()), Free: e.vodFree}}
}

// sendPolicy sends a changed bridge or pace to every connected server (the main
// loop; a new stream gets it with hello).
func (e *Engine) sendPolicy() {
	e.mu.Lock()
	if !e.policyChanged {
		e.mu.Unlock()
		return
	}
	e.policyChanged = false
	m := e.policyMsg()
	e.mu.Unlock()
	for _, id := range e.hub.Connected() {
		if !e.hub.Send(id, m) {
			e.mu.Lock()
			e.policyChanged = true // tried again on the next tick
			e.mu.Unlock()
		}
	}
}

// onConnect: a new control stream (also a quick reconnect the main loop
// would not notice): everything is sent again on the next tick (the
// revocations and the bridge went first, with hello).
func (e *Engine) onConnect(id uint32) {
	now := time.Now()
	e.mu.Lock()
	if s, ok := e.servers[id]; !ok || s.Status != StatusActive {
		e.mu.Unlock()
		return
	}
	l := e.lb(id)
	if l.connected || !l.lostAt.IsZero() { // a reconnect: sessions and shares may be over the limits
		e.reconcileSoon(now)
	}
	if l.connected { // a new stream replaced one the main loop still had: a drop too
		l.noteDrop(now)
	}
	l.connected, l.upSince = true, now
	l.chanHash, l.routeHash, l.provHash, l.proxyHash, l.picHash, l.pushHash, l.srcProxyHash = [32]byte{}, [32]byte{}, [32]byte{}, [32]byte{}, [32]byte{}, [32]byte{}, [32]byte{}
	e.dirty = true
	e.mu.Unlock()
	e.vodConnected(id)
	e.fingerprintForget(id)
	e.sendPlayCert(id)
}

// lb returns the live state of a server (e.mu held).
func (e *Engine) lb(id uint32) *lbLive {
	l := e.live[id]
	if l == nil {
		l = &lbLive{overshares: map[string]time.Time{}}
		e.live[id] = l
	}
	return l
}

func (e *Engine) reconcileSoon(now time.Time) {
	if at := now.Add(e.lag); e.reconcileAt.IsZero() || at.Before(e.reconcileAt) {
		e.reconcileAt = at
	}
}

// onReport takes a server's report (the hub's handler goroutine).
func (e *Engine) onReport(rep uplink.Report) {
	if len(rep.Sessions) > 50000 || len(rep.Relays) > 32768 || len(rep.Slots) > 32768 || len(rep.VODReady) > 32768 || len(rep.VODMedia) > 32768 || len(rep.Overshares) > 256 || len(rep.Providers) > 32768 || (rep.SourceProxies != nil && len(rep.SourceProxies.States) > 32768) || len(rep.AgentVersion) > 128 {
		return
	}
	for _, r := range rep.Relays {
		if len(r.Channel) > 128 {
			return
		}
	}
	for _, r := range rep.Slots {
		if len(r.Holder) > 256 {
			return
		}
	}
	for _, r := range rep.VODMedia {
		if len(r.ID) > 128 || (r.Probe != nil && len(r.Probe.Streams) > 4096) {
			return
		}
	}
	if len(rep.VODSubs) > 32768 {
		return
	}
	for _, r := range rep.VODSubs {
		if len(r.ID) > 128 || len(r.Rev) > 64 {
			return
		}
	}
	for _, r := range rep.VODReady {
		if len(r.ID) > 128 || len(r.Name) > 1024 || len(r.ETag) > 256 || len(r.Kind) > 16 {
			return
		}
	}

	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if s, ok := e.servers[rep.LB]; !ok || s.Status != StatusActive {
		return
	}
	if e.claiming {
		return
	}
	l := e.lb(rep.LB)
	l.noteRoom(&rep, now)
	if h := rep.Host; h != nil { // the agent keeps to these; a wrong one must not grow the page (#145)
		if len(h.Disks) > uplink.MaxHostDisks {
			h.Disks = h.Disks[:uplink.MaxHostDisks]
		}
		if len(h.Addrs) > uplink.MaxHostAddrs {
			h.Addrs = h.Addrs[:uplink.MaxHostAddrs]
		}
	}
	reported := rep.Sessions
	rep.Sessions = e.grantedSessions(l, rep, now)
	e.park(l, reported, now)
	if len(reported) != len(rep.Sessions) && e.hub != nil {
		// A pre-checkpoint upgrade has no trusted sessions to restore.
		// Ask only the reporting server to reconnect these viewers.
		valid := make(map[string]bool, len(rep.Sessions))
		for _, s := range rep.Sessions {
			valid[s.Session] = true
		}
		var closeList []uplink.SessionClose
		for _, s := range reported {
			if !valid[s.Session] && len(s.Session) > 0 && len(s.Session) <= 96 {
				closeList = append(closeList, uplink.SessionClose{Session: s.Session, At: now})
				if len(closeList) >= 512 {
					break
				}
			}
		}
		if len(closeList) > 0 {
			e.hub.Send(rep.LB, uplink.Message{Type: uplink.MsgClose, Close: closeList})
		}
	}
	rep.Providers = e.assignedProviders(l, rep)
	e.sourceRows(&rep)
	if rep.Protocol < idleProtocol {
		idleByAge(rep.Sessions)
	}
	rep.Viewers = reportViewers(rep)
	l.rep, l.repAt = rep, now
	l.clock.seen(rep.At, now)
	behind, _ := l.clock.behind()
	e.reachSeen(rep.LB, rep, behind, now) // the viewers that came (reach.go, #193)
	e.slotReport(rep.LB, rep, now)
	e.hopReport(rep.LB, rep.Relays)
	e.trackReport(rep.LB, l, rep, now)
	e.eventsReport(rep.LB, l, rep, now)
	e.qualityReport(rep.LB, rep, now)
	e.noteReport(rep.LB, now)
	e.fetchReport(rep.LB, rep.Sessions)
	e.cardReport(rep, now)
	for _, o := range rep.Overshares { // an agent before protocol 21 (K-251) that admitted by share
		key := strconv.FormatUint(o.Outage, 10) + "/" + o.Session
		if _, seen := l.overshares[key]; seen {
			continue
		}
		for k, at := range l.overshares {
			if now.Sub(at) > time.Hour {
				delete(l.overshares, k)
			}
		}
		l.overshares[key] = now
		e.log.Warn("viewer admitted over its share while the panel was away", "lb", rep.LB, "line", o.Line, "outage", o.Outage, "session", o.Session)
		e.reconcileSoon(now)
	}
}

// persist writes the newest reports to the database (the servers page).
func (e *Engine) persist(ctx context.Context) {
	type row struct {
		id  uint32
		at  time.Time
		rep uplink.Report
	}
	var rows []row
	e.mu.Lock()
	for id, l := range e.live {
		if !l.repAt.IsZero() && l.repAt.After(l.saved) && time.Since(l.saved) >= 5*time.Second {
			l.saved = l.repAt
			rows = append(rows, row{id, l.repAt, l.rep})
		}
	}
	e.mu.Unlock()
	if len(rows) > 0 {
		e.saveGrants()
	}
	for _, r := range rows {
		if err := e.d.saveReport(ctx, r.id, r.at, r.rep); err != nil && ctx.Err() == nil {
			e.log.Warn("report not saved", "lb", r.id, "err", err)
		}
	}
}

// ---- channels, revocations --------------------------------------------------

// Build builds the channel list (route sends it); it also revokes the lines that may no longer
// watch since the last build (expired, disabled, deleted, password
// changed) and closes the sessions on channels their line may no longer
// watch (bouquets, adult mode: chanaccess.go). The main loop calls it every 5 s.
func (e *Engine) Build(ctx context.Context) error {
	e.build.Lock()
	defer e.build.Unlock()
	now := time.Now() // before the lines: a revocation after it is newer than this read
	lines, owners, err := e.d.lines(ctx)
	if err != nil {
		return err
	}
	chans, stopped, err := e.d.channels(ctx)
	if err != nil {
		return err
	}
	stoppedNow, err := e.d.stoppedChannels(ctx)
	if err != nil {
		return err
	}
	recording, err := e.d.recordingPlans(ctx)
	if err != nil {
		return err
	}
	if planned := plannedOf(recording); len(planned) > 0 {
		for i := range chans {
			if chans[i].Opts.Recorded() && !isPlayout(chans[i].Source) {
				chans[i].Plan = planned[chans[i].ID]
			}
		}
	}
	confs, err := e.d.channelConfs(ctx)
	if err != nil {
		return err
	}
	tcProfiles, err := e.d.ownProfiles(ctx)
	if err != nil {
		return err
	}
	tcLimits, err := e.d.transcodeLimits(ctx)
	if err != nil {
		return err
	}
	bq, err := e.d.bouquetChannels(ctx)
	if err != nil {
		return err
	}
	pushes, pushTo, err := e.readPushes(ctx)
	if err != nil {
		return err
	}
	if err := e.readIngest(ctx, chans); err != nil {
		return err
	}
	playouts, copies, err := e.playoutLists(ctx, time.Now())
	if err != nil {
		return err
	}
	e.playoutWants(ctx, copies, time.Now())
	provMax, err := e.d.providerLimits(ctx)
	if err != nil {
		return err
	}
	unseal := func(enc string) (string, error) {
		if e.o.Box == nil {
			return "", errors.New("no secret key")
		}
		return e.o.Box.Open(enc)
	}
	provs, err := e.d.sourceProviders(ctx)
	if err != nil {
		return err
	}
	for id, p := range provs {
		if p.Proxy == "" {
			continue
		}
		raw, err := unseal(p.Proxy)
		if err == nil {
			_, err = source.ProxyURL(raw)
		}
		if err != nil { // never read past the proxy: the provider would see the server's own address
			e.log.Warn("a provider's proxy cannot be used, its channels are off", "provider", id, "err", err)
			p.Off, raw = true, ""
		}
		p.Proxy = raw
		provs[id] = p
	}
	srcSet, err := e.routeProviders(ctx, provs) // a proxy entry or a group (sourceproxies.go)
	if err != nil {
		return err
	}
	pools, err := e.d.providerPools(ctx, unseal)
	if err != nil {
		return err
	}
	if e.o.Suspended != nil {
		keep := lines[:0]
		for _, l := range lines {
			if o := owners[l.ID]; o == nil || !e.o.Suspended(*o) {
				keep = append(keep, l)
			}
		}
		lines = keep
	}

	// revocations: lines of the last build that may not watch any more
	snap := make(map[int64]lineInfo, len(lines))
	ruled := int32(0)
	byLine := make(map[int64]line, len(lines))
	lineOwner := make(map[int64]int64, len(lines))
	for _, l := range lines {
		snap[l.ID] = lineInfo{passHash: l.PassHash, maxConn: l.MaxConn, prefer: l.Prefer, rule: l.Rule, box: l.Kind == "mag"}
		if l.Rule != "" && l.Rule != store.ConnRefuse && l.MaxConn > 0 {
			ruled++
		}
		byLine[l.ID] = l
		if o := owners[l.ID]; o != nil {
			lineOwner[l.ID] = *o
		}
	}
	parents, err := e.d.resellerParents(ctx)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.lineOwner, e.parents = lineOwner, parents
	prev, noRace, noPoor, startBuf := e.snapshot, e.noRace, e.noPoor, e.startBuf
	e.snapshot, e.dirty, e.lastBuild = snap, false, now
	e.ruled.Store(ruled)
	e.pruneRules(now)
	e.mu.Unlock()
	revoke := map[uint64]time.Time{}
	for id, old := range prev {
		if cur, ok := snap[id]; !ok || cur.passHash != old.passHash {
			revoke[uint64(id)] = now
		}
	}
	if len(revoke) > 0 {
		e.revoke(revoke)
	}

	// the channel list (route sends each server the channels it carries)
	live, adult := map[int64]bool{}, map[int64]bool{}
	list := make([]uplink.Channel, 0, len(chans))
	stoppedRec := make(map[int64]bool, len(stopped)) // their catch-up goes on
	for _, c := range stopped {
		stoppedRec[c.ID], adult[c.ID] = true, c.Adult
	}
	info := make(map[string]liveChannel, len(chans))
	chanRows := map[string][]int{}
	chanFirst := map[string]chanSources{}
	var provOff []ChannelRef // every source is a disabled provider's
	pooled := func(p int64) bool { return pools[p] != nil }
	for _, c := range chans {
		c.Playout = playouts[c.ID]
		info[chanID(c.ID)] = c
		live[c.ID] = true
		adult[c.ID] = c.Adult
		ch := uplink.Channel{ID: "c" + strconv.FormatInt(c.ID, 10), Num: uint64(c.ID)}
		var off bool
		var place []int
		if isIngest(c.Source) { // one encoder sends it: no viewer reads the source for itself
			c.Opts.DirectStream = false
		}
		ch.Sources, place, off = channelSources(c, c.Playout.list(0), provs, pooled)
		applyOptions(&ch, c.Opts)
		ch.Race = !noRace && mayBeside(ch, provs, 2)
		ch.LeavePoor = !noPoor && mayBeside(ch, provs, len(ch.Sources))
		ch.StartBuffer = startBuffer(c.Opts.StartBuffer, startBuf)
		first := ch.Sources
		if !isPlayout(c.Source) {
			old := firstChannelSources(c, pooled)
			chanFirst[ch.ID] = old
			if len(first) == 0 {
				first = old.list
			}
		}
		if off {
			provOff = append(provOff, ChannelRef{ID: c.ID, Name: c.Name})
		}
		if len(first) > 0 {
			c.First = first[0].Provider // without a main source: the first backup's (providers.go)
			c.MaxConn = provs[c.First].MaxConn
			if place != nil {
				chanRows[ch.ID] = place
			}
			info[ch.ID] = c
			list = append(list, ch)
		} else {
			delete(info, ch.ID)
		}
	}

	e.markChannels(list) // the fingerprint option (fingerprint.go)

	e.vodModes(lines) // the lines on "variant" (vod.go)
	e.vodFreeLines(lines)

	e.mu.Lock()
	e.applyPools(pools, provMax)
	chanSrc := make(map[string][]uplink.Source, len(list))
	for _, ch := range list {
		chanSrc[ch.ID] = ch.Sources
		if ch.DirectSource || ch.DirectStream { // its stream servers do not read it
			delete(pushes, ch.ID)
			delete(pushTo, ch.ID)
		}
	}
	e.pushes, e.pushTo = pushes, pushTo
	e.chans, e.chanInfo, e.confs, e.provMax, e.chanSrc, e.chanRows, e.chanFirst, e.provOff = list, info, confs, provMax, chanSrc, chanRows, chanFirst, provOff
	e.srcSet, e.srcVia, e.srcNeed = srcSet, viaChannels(list), nil
	e.stoppedRec, e.stoppedNow = stoppedRec, stoppedNow
	e.tcProfiles, e.tcLimits = tcProfiles, tcLimits
	denied := e.deniedSessions(now, byLine, &chanAccess{live: live, stopped: stoppedRec, adult: adult, bq: bq, sets: map[int]map[int64]bool{}})
	e.mu.Unlock()
	for id, list := range denied {
		if !e.hub.Send(id, uplink.Message{Type: uplink.MsgClose, Close: list}) {
			e.log.Warn("closes of sessions on channels their line lost not sent", "lb", id, "sessions", len(list))
		} else {
			e.log.Info("sessions on channels their line lost closed", "lb", id, "sessions", len(list))
		}
	}
	return nil
}

// loadRevoked takes the revocations of the last hour from before a restart
// (saveRevocations), before the control port takes the first stream.
func (e *Engine) loadRevoked(ctx context.Context) {
	rev, err := e.d.loadRevocations(ctx, revokeKeep)
	if err != nil {
		e.log.Warn("revocations from before the restart not loaded", "err", err)
		return
	}
	e.mu.Lock()
	for ln, at := range rev {
		if old, ok := e.revoked[ln]; !ok || at.After(old) {
			e.revoked[ln] = at
		}
	}
	e.mu.Unlock()
	if len(rev) > 0 {
		e.log.Info("revocations from before the restart loaded", "lines", len(rev))
	}
}

// revoke tells every connected server that lines are revoked at once: their
// sessions close and their tokens and cache entries from before are refused.
func (e *Engine) revoke(lines map[uint64]time.Time) {
	e.mu.Lock()
	keep := e.tokens[:0]
	for _, t := range e.tokens {
		if _, gone := lines[t.line]; !gone {
			keep = append(keep, t)
		}
	}
	e.tokens = keep
	now := time.Now()
	for ln, at := range lines {
		if old, ok := e.revoked[ln]; !ok || at.After(old) {
			e.revoked[ln] = at
		}
	}
	for ln, at := range e.revoked { // longer than any bridge (uplink.MaxBridge): no session from before is left
		if now.Sub(at) > revokeKeep {
			delete(e.revoked, ln)
		}
	}
	e.mu.Unlock()
	// kept in the database too: a server that reconnects after a restart of
	// the panel gets them first of all, as without the restart (K-251)
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := e.d.saveRevocations(sctx, lines, revokeKeep); err != nil {
		e.log.Warn("revocations not saved: a restart of the panel within the hour forgets them", "lines", len(lines), "err", err)
	}
	cancel()
	ids := e.hub.Connected()
	for _, id := range ids {
		if !e.hub.Send(id, uplink.Message{Type: uplink.MsgRevoke, Revoke: lines}) {
			e.log.Warn("revocation not sent (the server's queue is full)", "lb", id)
		}
	}
	e.log.Info("lines revoked on the stream servers", "lines", len(lines), "servers", len(ids))
}

// listenLines revokes a line at once when the database says it changed
// (trigger engine_line_changed: status, expiry, password, connections, delete).
func (e *Engine) listenLines(ctx context.Context) {
	for ctx.Err() == nil {
		err := e.listenOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		e.log.Warn("line changes not heard (the caches still catch them within 5 s)", "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (e *Engine) listenOnce(ctx context.Context) error {
	conn, err := e.o.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "LISTEN engine_lines"); err != nil {
		return err
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = conn.Exec(c, "UNLISTEN engine_lines")
	}()
	for {
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return err
		}
		id, err := strconv.ParseInt(n.Payload, 10, 64)
		if err != nil {
			continue
		}
		e.lineChanged(ctx, id)
	}
}

// lineChanged revokes line id when it may no longer watch or its password
// changed, and has the caches built on the next tick.
func (e *Engine) lineChanged(ctx context.Context, id int64) {
	var passHash, status string
	var exp *time.Time
	var owner *int64
	var maxConn int
	err := e.o.Pool.QueryRow(ctx, `SELECT password, status, exp_date, owner_id, CASE WHEN kind = 'restream' THEN 0 ELSE max_connections END
		FROM users WHERE id = $1`, id).Scan(&passHash, &status, &exp, &owner, &maxConn)
	gone := err != nil // deleted (or unreadable: revoking is the safe side)
	if !gone {
		gone = status == "disabled" || status == "banned" || (exp != nil && time.Now().After(*exp)) ||
			(owner != nil && e.o.Suspended != nil && e.o.Suspended(*owner))
	}
	e.mu.Lock()
	old, known := e.snapshot[id]
	changed := known && old.passHash != passHash
	if gone || changed {
		delete(e.snapshot, id) // the next build does not revoke it again
	}
	if known && !gone && maxConn > 0 && (old.maxConn <= 0 || maxConn < old.maxConn) {
		e.reconcileSoon(time.Now()) // a lower limit: the newest sessions over it close softly (after the next build)
	}
	e.dirty = true
	e.mu.Unlock()
	if known && (gone || changed) {
		e.revoke(map[uint64]time.Time{uint64(id): time.Now()})
	}
}

// ---- reconcile -----------------------------------------------------------

type titleOpen struct {
	sessionRef
	at   time.Time
	idle bool
}

// reconcile closes the newest sessions of lines over their limit, softly
// (after the panel or a server was away: overshares, shares by an old view).
func (e *Engine) reconcile(now time.Time) {
	e.mu.Lock()
	for id, l := range e.live {
		if !l.connected && now.Sub(l.repAt) <= reportFresh && e.servers[id].Status == StatusActive {
			e.reconcileSoon(now) // a server reports but its control stream is not back yet: wait for it
			e.mu.Unlock()
			return
		}
	}
	var open []access.OpenSession
	maxConn := map[uint64]int{}
	spare, ended := e.zapSpare(now)
	titles := map[screen][]titleOpen{}
	stale := map[uint64]time.Time{} // lines that lost their access while the panel was away
	type place struct {
		line uint64
		ip   string
	}
	chanAt := map[string]place{}      // the channels' sessions
	left := map[uint64][]sessionRef{} // the channels nobody plays any more
	for id, l := range e.live {
		if !l.connected || now.Sub(l.repAt) > reportFresh {
			continue
		}
		for _, s := range l.rep.Sessions {
			if s.Line == PreviewLine {
				continue // a staff preview: no line to limit or revoke
			}
			info, ok := e.snapshot[int64(s.Line)]
			if !ok && e.snapshot != nil {
				stale[s.Line] = now
				continue
			}
			if !ok || info.maxConn <= 0 {
				continue // no limit: nothing to close
			}
			if until, closing := e.closing[s.Session]; closing && now.Before(until) || e.ended(s.Session, now) {
				continue
			}
			maxConn[s.Line] = info.maxConn + spare[s.Line]
			if isTitle(s.Channel) {
				titles[screenOf(s)] = append(titles[screenOf(s)], titleOpen{sessionRef{lb: id, sid: s.Session}, s.Started, s.Idle})
				continue
			}
			if leftChannel(s) {
				left[s.Line] = append(left[s.Line], sessionRef{lb: id, sid: s.Session})
				continue
			}
			open = append(open, access.OpenSession{Session: s.Session, LB: id, Line: s.Line, Started: s.Started})
			chanAt[s.Session] = place{s.Line, s.IP}
		}
	}
	for sid, until := range e.closing {
		if now.After(until) {
			delete(e.closing, sid)
		}
	}
	// a title is one connection however often its player opened it, until more
	// of its sessions are read at once than one player opens: the newest are
	// what is watched
	with := map[string][]sessionRef{}
	type unit struct {
		open  access.OpenSession // Started: when it was first opened
		last  time.Time          // when it was opened last
		title bool
	}
	at := map[place][]unit{}
	for k, list := range titles {
		sort.Slice(list, func(i, j int) bool {
			if list[i].idle != list[j].idle {
				return list[i].idle // they go with the first connection
			}
			if !list[i].at.Equal(list[j].at) {
				return list[i].at.After(list[j].at)
			}
			return list[i].sid < list[j].sid
		})
		idle := 0
		for idle < len(list) && list[idle].idle {
			idle++
		}
		for from, to := 0, min(len(list), idle+titleSessions); from < len(list); from, to = to, min(len(list), to+titleSessions) {
			first := list[from]
			u := unit{last: first.at, title: true}
			for _, t := range list[from+1 : to] {
				with[first.sid] = append(with[first.sid], t.sessionRef)
				if t.at.Before(first.at) {
					first.at = t.at
				}
				if t.at.After(u.last) {
					u.last = t.at
				}
			}
			u.open = access.OpenSession{Session: first.sid, LB: first.lb, Line: k.line, Started: first.at}
			at[place{k.line, k.ip}] = append(at[place{k.line, k.ip}], u)
		}
	}
	// Prefer the most recent connection on reconnect, including across LBs.
	replacements := e.reconnections(now, maxConn)
	filtered := open[:0]
	for _, s := range open {
		if !replacements[s.LB][s.Session] {
			filtered = append(filtered, s)
		}
	}
	// The sessions over the limit are the newest, but at an address that
	// watches titles the viewer went on to the newest one: there the others
	// go first, in the turn of the newest.
	rest := filtered[:0]
	for _, s := range filtered {
		if w := chanAt[s.Session]; len(at[w]) > 0 {
			at[w] = append(at[w], unit{open: s, last: s.Started})
			continue
		}
		rest = append(rest, s)
	}
	filtered = rest
	for _, list := range at {
		list = slices.DeleteFunc(list, func(u unit) bool { return replacements[u.open.LB][u.open.Session] })
		sort.Slice(list, func(i, j int) bool { return list[i].last.Before(list[j].last) })
		var turn []int // the places in list that change turns
		for i, u := range list {
			if n := len(list) - 1; i == n || u.title || list[n].title {
				turn = append(turn, i)
			}
		}
		var starts []time.Time
		for _, i := range turn {
			starts = append(starts, list[i].open.Started)
		}
		slices.SortFunc(starts, func(a, b time.Time) int { return b.Compare(a) })
		for n, i := range turn {
			list[i].open.Started = starts[n]
		}
		for _, u := range list {
			filtered = append(filtered, u.open)
		}
	}
	conns := map[uint64]int{}
	for _, s := range filtered {
		conns[s.Line]++
	}
	for ln, list := range left { // what was left goes before what somebody watches
		if over := conns[ln] + len(list) - maxConn[ln]; over > 0 {
			e.replaceSessions(list[:min(over, len(list))], now)
		}
	}
	var closes []access.Closing
	for _, w := range ended { // nobody left a channel there: one device too many, and not another address's
		var own []access.OpenSession
		for _, s := range filtered {
			if p := chanAt[s.Session]; p.line == w.line && p.ip == w.ip.String() {
				own = append(own, s)
			}
		}
		sort.Slice(own, func(i, j int) bool { return own[i].Started.After(own[j].Started) })
		limit := e.snapshot[int64(w.line)].maxConn + e.zapsElsewhere(w.line, w.ip, now, true)
		for _, s := range own[:max(0, min(conns[w.line]-limit, len(own)-1))] {
			closes = append(closes, access.Closing{Session: s.Session, LB: s.LB, At: now})
			filtered = slices.DeleteFunc(filtered, func(o access.OpenSession) bool { return o.Session == s.Session })
			conns[w.line]--
			e.zaps[w].barred = now.Add(zapBar)
		}
	}
	if now.Before(e.closeFrom) {
		if e.reconcileAt.IsZero() || e.closeFrom.Before(e.reconcileAt) {
			e.reconcileAt = e.closeFrom
		}
	} else {
		closes = append(closes, access.Reconcile(filtered, maxConn, now)...)
	}
	byLB := map[uint32][]uplink.SessionClose{}
	for id, old := range replacements {
		for sid := range old {
			byLB[id] = append(byLB[id], uplink.SessionClose{Session: sid, At: now})
		}
	}
	for _, c := range closes {
		at := c.At
		if e.o.SoftClose != nil {
			at = e.o.SoftClose(at)
		}
		e.closing[c.Session] = at.Add(2 * time.Minute)
		byLB[c.LB] = append(byLB[c.LB], uplink.SessionClose{Session: c.Session, At: at})
		for _, r := range with[c.Session] {
			e.closing[r.sid] = at.Add(2 * time.Minute)
			byLB[r.lb] = append(byLB[r.lb], uplink.SessionClose{Session: r.sid, At: at})
		}
	}
	e.mu.Unlock()
	if len(stale) > 0 {
		e.revoke(stale)
	}
	for id, list := range byLB {
		if !e.hub.Send(id, uplink.Message{Type: uplink.MsgClose, Close: list}) {
			e.log.Warn("soft closes not sent", "lb", id, "sessions", len(list))
		}
	}
	if len(closes) > 0 {
		e.log.Info("sessions over their line's limit close softly", "sessions", len(closes))
	}
}

// ---- viewers ---------------------------------------------------------------

// Play errors.
var (
	ErrNoServer = errors.New("streamlink: no stream server can take the viewer")
	ErrBadIP    = errors.New("streamlink: the viewer's address is not an IP")
)

// PlayURL sends a viewer of line to channel: it checks the line's limit
// (maxConn, 0: none) against the servers' reports and the tokens of the
// last 30 s (sessions and tokens from the viewer's own address do not
// count: a player that reconnects), picks a server by the distribution and
// returns its play URL with a viewer token. limited is true when the line
// has no connection left.
func (e *Engine) PlayURL(ctx context.Context, lineID int64, maxConn int, ip string, ch int64, hls bool) (dest string, limited bool, err error) {
	if _, err := netip.ParseAddr(ip); err != nil {
		return "", false, ErrBadIP
	}
	var lb uint32
	e.untilFree(ctx, lineID, maxConn, ip, uint64(ch), func() bool {
		dest, lb, limited, err = e.playURL(ctx, lineID, maxConn, ip, ch, hls)
		return limited
	})
	if errors.Is(err, ErrProviderFull) {
		e.untilProvider(ctx, lineID, maxConn, ip, ch, func() {
			dest, lb, limited, err = e.playURL(ctx, lineID, maxConn, ip, ch, hls)
		})
	}
	if errors.Is(err, ErrNoServer) {
		e.untilPlace(ctx, lineID, ip, ch, func() bool {
			dest, lb, limited, err = e.playURL(ctx, lineID, maxConn, ip, ch, hls)
			return errors.Is(err, ErrNoServer)
		})
	}
	if err == nil && !limited && !hls && !playscheme.IsProbe(ctx) {
		dest += e.cardBefore(ctx, lb, lineID, ip, ch)
	}
	return dest, limited, err
}

func (e *Engine) playURL(ctx context.Context, lineID int64, maxConn int, ip string, ch int64, hls bool) (string, uint32, bool, error) {
	now := time.Now()
	others := e.panelConnections(ctx, lineID, maxConn, ip)
	e.mu.Lock()
	defer e.mu.Unlock()
	if maxConn > 0 && others >= maxConn { // titles the panel passes on, on other devices
		return "", 0, true, nil
	}
	free := maxConn - others
	// a delayed channel plays from its recording on the timeshift server
	only, refuse := e.delayTarget(chanID(ch), now)
	if refuse {
		return "", 0, false, ErrNoServer
	}
	lb, tok, _, limited, err := e.issue(lineID, free, ip, ch, only, now)
	if errors.Is(err, ErrNoServer) && only != 0 && e.chanInfo[chanID(ch)].Rec.Fallback != "stop" {
		// the timeshift server is full: live on another one, as when it is away
		lb, tok, _, limited, err = e.issue(lineID, free, ip, ch, 0, now)
	}
	if limited || err != nil {
		if limited && !playscheme.IsProbe(ctx) {
			e.zapRefused(lineAt{uint64(lineID), netip.MustParseAddr(ip).Unmap()}, uint64(ch), now)
		}
		return "", 0, limited, err
	}
	ext := ".ts"
	if hls {
		ext = ".m3u8"
	}
	base, ok := e.playBase(ctx, lb, e.viewerOf(lineID, netip.MustParseAddr(ip).Unmap(), hls), now)
	if !ok {
		e.notSent()
		return "", 0, false, ErrNoServer
	}
	if !playscheme.IsProbe(ctx) {
		e.takePlace(lineID, free, netip.MustParseAddr(ip).Unmap(), ch, playscheme.Agent(ctx), now)
	} else {
		e.notSent()
	}
	return base + "/live/" + strconv.FormatInt(ch, 10) + ext + "?t=" + url.QueryEscape(tok), lb, false, nil
}

// PreviewLine is the line of a staff preview's token: no line has id 0.
// Its sessions are no viewers of a line (connections, statistics, limits).
const PreviewLine = 0

// PreviewContext asks for an address a browser can play: HTTPS where the
// server has it (#192).
func PreviewContext(ctx context.Context) context.Context {
	if _, ok := playscheme.From(ctx); ok {
		return ctx
	}
	return playscheme.With(ctx, playscheme.Auto, playscheme.TLS)
}

// PreviewURL is a channel's HLS address on one of its stream servers for
// the panel's own preview (staff): a token of PreviewLine for the browser's
// address, no limit.
func (e *Engine) PreviewURL(ctx context.Context, ip string, ch int64) (string, error) {
	dest, _, err := e.PlayURL(PreviewContext(ctx), PreviewLine, 0, ip, ch, true)
	return dest, err
}

// issue checks the line's limit (old: the sessions the viewer takes the
// place of, replaceSessions), picks a server of the channel (only that
// one when only is not 0, whatever viewers it prefers) and signs a viewer
// token for it (e.mu held).
func (e *Engine) issue(lineID int64, maxConn int, ip string, ch int64, only uint32, now time.Time, archive ...bool) (lb uint32, tok string, old []sessionRef, limited bool, err error) {
	if e.moved() { // this panel moved to another server (#147): no viewers here
		return 0, "", nil, false, ErrMovedAway
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return 0, "", nil, false, ErrBadIP
	}
	addr = addr.Unmap()
	ln := uint64(lineID)
	e.pruneTokens(now)
	limited, old = e.overLimit(ln, addr, ch, maxConn, now)
	if limited {
		return 0, "", nil, true, nil
	}
	if e.providerFull(ln, addr, ch, now) { // a Direct Stream viewer is a provider connection (providers.go)
		return 0, "", nil, false, ErrProviderFull
	}
	if e.poolFull(ch, now) { // the channel would start, and no account of its providers has room (pool.go)
		return 0, "", nil, false, ErrProviderFull
	}
	// only the servers that carry the channel (its list, its plan), in the
	// channel's order
	chID := chanID(ch)
	country, who := e.viewerOf(lineID, addr, false).country, viewerFor(ln, addr, ch)
	from := e.placeOfViewer(lineID, country, addr)
	from.free = from.free || only != 0
	var targets, full []seed.Target
	for _, id := range e.orders[chID] {
		if (only != 0 && id != only) || !e.servable(id, chID, now) || !e.reachable(id, country, now) {
			continue
		}
		l, s := e.live[id], e.servers[id]
		// its bandwidth limit is reached (#145); a catch-up viewer who seeks
		// asks anew for each position
		if len(archive) > 0 && archive[0] {
			if e.busyFor(id, who) {
				continue
			}
		} else if overBandwidth(s, l.rep) {
			continue
		}
		capacity := s.Capacity
		if capacity <= 0 {
			capacity = 1 << 30
		}
		t := seed.Target{ID: lbID(id), Healthy: true, Capacity: capacity, Viewers: e.viewersBeside(id, who, old, now)}
		if (len(archive) == 0 || !archive[0]) && startsFull(l, chID) { // only when no other one takes the viewer
			full = append(full, t)
			continue
		}
		targets = append(targets, t)
	}
	dist := e.dists[chID]
	if dist == "" {
		dist = seed.Distribution(e.dist)
	}
	lb, ok := e.pickServer(dist, targets, uint64(ch), from)
	if !ok && len(full) > 0 {
		lb, ok = e.pickServer(dist, full, uint64(ch), from)
	}
	if !ok {
		return 0, "", nil, false, ErrNoServer
	}
	return lb, e.sign(ln, ch, lb, addr, now, archive...), old, false, nil
}

// pruneTokens forgets the tokens that have expired (e.mu held).
func (e *Engine) pruneTokens(now time.Time) {
	keep := e.tokens[:0]
	for _, t := range e.tokens {
		if now.Sub(t.at) < grantWindow {
			keep = append(keep, t)
		}
	}
	e.tokens = keep
}

// pending: a token still on its way: no session of its line from its
// address opened on its server since it was issued is in that server's
// last report (e.mu held).
func (e *Engine) pending(t issued) bool {
	if t.probe && time.Since(t.at) > probePending {
		return false
	}
	if t.nonce != 0 {
		return !t.spent && time.Since(t.at) < access.TokenTTL
	}
	l := e.live[t.lb]
	if l == nil {
		return true
	}
	ip := t.ip.String()
	for _, s := range l.rep.Sessions {
		if s.Line == t.line && s.IP == ip && !s.Started.Before(t.at.Add(-access.ClockSkew)) {
			return false
		}
	}
	return true
}

// sign issues a token for line ln on server lb and remembers it (e.mu held).
func (e *Engine) sign(ln uint64, ch int64, lb uint32, addr netip.Addr, now time.Time, archive ...bool) string {
	var nb [8]byte
	_, _ = rand.Read(nb[:])
	arch := len(archive) > 0 && archive[0] && e.live[lb] != nil && e.live[lb].rep.Protocol >= archiveProtocol
	tok := access.Sign(e.keys.Token, access.Claims{Archive: arch, Line: ln, Channel: uint64(ch), LB: lb, IP: addr,
		Expires: now.Add(access.TokenTTL).Truncate(time.Millisecond), Nonce: binary.BigEndian.Uint64(nb[:])})
	e.tokens = append(e.tokens, issued{nonce: binary.BigEndian.Uint64(nb[:]), line: ln, ch: uint64(ch), lb: lb, ip: addr, at: now, archive: arch})
	return tok
}

// notSent: the token just issued sends nobody anywhere: the request only
// asked, or there was no address for it (e.mu held). The arrivals leave it
// out (reach.go).
func (e *Engine) notSent() { e.tokens[len(e.tokens)-1].asked = true }

// screen is a use of a line's connection: a session, and for a movie or an
// episode the sessions of the title from one address (some players open a
// title anew for every range they read).
type screen struct {
	line, ch uint64
	ip, peer string
	sid      string
}

func isTitle(ch uint64) bool { return ch&uplink.VODChannel(0) != 0 }

func screenOf(s uplink.ReportSession) screen {
	k := screen{line: s.Line, ch: s.Channel, ip: s.IP, peer: s.Peer}
	if !isTitle(s.Channel) {
		k.sid = s.Session
	}
	return k
}

// idleProtocol is the first agent protocol that says which titles nobody
// reads.
const idleProtocol = 26

// idleByAge fills in Idle for a server that does not report it: a player
// that seeks opens the title anew, so only the newest session of a title
// from one address is read.
func idleByAge(list []uplink.ReportSession) {
	newest := map[screen]int{}
	for i, s := range list {
		if !isTitle(s.Channel) {
			continue
		}
		k := screenOf(s)
		j, ok := newest[k]
		if ok && !s.Started.After(list[j].Started) {
			list[i].Idle = true
			continue
		}
		if ok {
			list[j].Idle = true
		}
		newest[k] = i
	}
}

// titleSessions is how many sessions of a title are read at once as one
// connection.
const titleSessions = 3

// screenUse is what the reports say of a screen.
type screenUse struct {
	screen
	since  time.Time // of its newest session
	seen   time.Time // its last request, where the server tells (live HLS)
	quiet  bool      // and that was long ago when the server reported
	away   bool      // … long enough ago for a line's rule (linerule.go)
	panel  string    // not a screen: a connection the panel holds itself (PanelHeld.ID, linerule.go)
	active int       // sessions that are read
	refs   []sessionRef
	agent  string // the player of its newest session
}

func (u *screenUse) add(lb uint32, s uplink.ReportSession) {
	if s.Started.After(u.since) {
		u.since, u.agent = s.Started, s.UserAgent
	}
	if !s.Idle {
		u.active++
	}
	u.refs = append(u.refs, sessionRef{lb: lb, sid: s.Session})
}

// connections is how many connections of the line the screen takes.
func (u *screenUse) connections() int {
	return max(1, (u.active+titleSessions-1)/titleSessions)
}

// ended: Main closed the session; its server's next report leaves it out
// (e.mu held).
func (e *Engine) ended(sid string, now time.Time) bool {
	return now.Before(e.kicked[sid])
}

// sessionRef is a session, or (nonce) a token whose session no report shows
// yet.
type sessionRef struct {
	lb    uint32
	sid   string
	nonce uint64
	// out: a rule of the line ends it for another viewer; this is who loses
	// it, and what. held: not a session, but a connection the panel holds
	// itself for the line (PanelHeld.ID, linerule.go)
	out  loss
	held heldRef
}

// screens is what line ln plays by the servers' fresh reports (e.mu held).
func (e *Engine) screens(ln uint64, now time.Time) map[screen]*screenUse {
	out := map[screen]*screenUse{}
	for id, l := range e.live {
		if !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			continue
		}
		for _, s := range l.rep.Sessions {
			if s.Line != ln || e.ended(s.Session, now) {
				continue
			}
			k := screenOf(s)
			if out[k] == nil {
				out[k] = &screenUse{screen: k}
			}
			out[k].add(id, s)
			if s.QuietMS > 0 {
				out[k].seen, out[k].quiet = l.repAt.Add(-time.Duration(s.QuietMS)*time.Millisecond), leftChannel(s)
				out[k].away = s.Away
			}
		}
	}
	return out
}

// makeRoom orders what a viewer's new title or channel may take the place
// of: what nobody reads, the last started first (what the viewer just left,
// not what another device behind the address paused). one: the line has a
// single connection, so everything else at the address goes, the oldest
// first.
func makeRoom(list []*screenUse, one bool) []*screenUse {
	var idle, read []*screenUse
	for _, u := range list {
		if u.active == 0 {
			idle = append(idle, u)
		} else if one {
			read = append(read, u)
		}
	}
	sort.Slice(idle, func(i, j int) bool { return idle[i].since.After(idle[j].since) })
	sort.Slice(read, func(i, j int) bool { return read[i].since.Before(read[j].since) })
	return append(idle, read...)
}

// lineUse counts the connections line ln has next to a play of ch from addr:
// n stay, before is what the address played before, coming are the tokens of
// the other channels it asked for whose sessions no report shows yet
// (e.mu held).
func (e *Engine) lineUse(ln uint64, addr netip.Addr, ch int64, now time.Time) (n int, before []*screenUse, coming []issued) {
	return e.lineUseOf(e.screens(ln, now), ln, addr, ch, nil)
}

// lineUseOf is lineUse for what the line plays by the reports (all). mine:
// the other addresses that are the viewer himself (alsoMine); nil: none.
func (e *Engine) lineUseOf(all map[screen]*screenUse, ln uint64, addr netip.Addr, ch int64, mine func(ip string) bool) (n int, before []*screenUse, coming []issued) {
	self := addr.String()
	same, room := 0, false // the title itself, opened before
	titles := map[screen]bool{}
	for k, u := range all {
		switch {
		case k.ip == self && k.ch == uint64(ch):
			if isTitle(k.ch) && u.active > 0 {
				same += u.connections()
				room = room || u.active < titleSessions
			}
		case k.ip == self || mine != nil && mine(k.ip):
			before = append(before, u)
		default:
			n += u.connections()
			titles[screen{line: ln, ch: k.ch, ip: k.ip}] = isTitle(k.ch)
		}
	}
	if room {
		same-- // this request is one more of them
	}
	n += same
	for _, t := range e.tokens {
		if t.line != ln || (t.ip == addr && (t.ch == uint64(ch) || isTitle(t.ch) || isTitle(uint64(ch)))) || !e.pending(t) {
			continue
		}
		if t.ip == addr || mine != nil && mine(t.ip.String()) {
			coming = append(coming, t)
			continue
		}
		if k := (screen{line: t.line, ch: t.ch, ip: t.ip.String()}); !titles[k] {
			titles[k] = isTitle(t.ch)
			n++
		}
	}
	return n, before, coming
}

// mayFree: the line is full, but what the viewer's address played before is
// all that is in the way, and a server will say when nobody reads it any
// more. A viewer who asked at asked has left the channel before: the next
// report tells (e.mu held).
func (e *Engine) mayFree(ln uint64, addr netip.Addr, ch int64, maxConn int, asked, now time.Time) bool {
	n, before, coming := e.lineUse(ln, addr, ch, now)
	return n < maxConn && (len(coming) > 0 || slices.ContainsFunc(before, func(u *screenUse) bool {
		return u.active > 0 && slices.ContainsFunc(u.refs, func(r sessionRef) bool {
			return e.live[r.lb] != nil && e.live[r.lb].rep.Protocol >= idleProtocol && (isTitle(u.ch) || isTitle(uint64(ch)) || e.unsaid(r.lb, asked))
		})
	}))
}

// unsaid: no report of server id shows yet what a viewer who asked at asked
// had left by then (e.mu held).
func (e *Engine) unsaid(id uint32, asked time.Time) bool {
	return e.live[id].repAt.Before(asked.Add(time.Second))
}

// placeMayFree: a server of channel ch is full, but only with another
// channel that the viewer's address played there, and its next report may say
// that he left it (e.mu held).
func (e *Engine) placeMayFree(ln uint64, addr netip.Addr, ch int64, asked, now time.Time) bool {
	chID, ip := chanID(ch), addr.String()
	from := e.placeOfViewer(int64(ln), e.viewerOf(int64(ln), addr, false).country, addr)
	return slices.ContainsFunc(e.orders[chID], func(id uint32) bool {
		l, limit := e.live[id], e.servers[id].Capacity
		return limit > 0 && e.servable(id, chID, now) && e.takes(id, from) && l.rep.Protocol >= idleProtocol && e.unsaid(id, asked) &&
			slices.ContainsFunc(l.rep.Sessions, func(s uplink.ReportSession) bool {
				return s.Line == ln && s.IP == ip && !s.Idle && !isTitle(s.Channel) && !e.ended(s.Session, now)
			}) && e.viewersBeside(id, viewerFor(ln, addr, ch), nil, now) == limit
	})
}

const (
	// limitWait is how long a viewer's next title or channel waits for the report that
	// says that the last one ended: a server counts a file as left after 3 s,
	// and a report comes every 5 s.
	limitWait = 9 * time.Second
	// limitWaiters is how many requests of an address wait for a line at once.
	limitWaiters = 4
)

// lineAt is a line at a viewer's address.
type lineAt struct {
	line uint64
	ip   netip.Addr
}

// untilFree asks play again when the line's own last title or channel, which
// was in the way, has gone.
func (e *Engine) untilFree(ctx context.Context, line int64, maxConn int, ip string, ch uint64, play func() (limited bool)) {
	if !play() || maxConn <= 0 {
		return
	}
	free := maxConn - e.panelConnections(ctx, line, maxConn, ip)
	if free <= 0 {
		return
	}
	e.waitTurn(ctx, line, ip, play, func(w lineAt, asked, now time.Time) (try, wait bool) {
		e.pruneTokens(now)
		if limited, _ := e.overLimit(w.line, w.ip, int64(ch), free, now); !limited {
			return true, true
		}
		return false, e.mayFree(w.line, w.ip, int64(ch), free, asked, now)
	})
}

// untilPlace asks play again when the channel's server was full with the
// channel the viewer had before.
func (e *Engine) untilPlace(ctx context.Context, line int64, ip string, ch int64, play func() (full bool)) {
	if line == PreviewLine {
		return
	}
	waited := false
	e.waitTurn(ctx, line, ip, play, func(w lineAt, asked, now time.Time) (try, wait bool) {
		if e.placeMayFree(w.line, w.ip, ch, asked, now) {
			waited = true
			return false, true
		}
		try, waited = waited, false // once after the report
		return try, false
	})
}

// waitTurn waits until next says try, and then asks play; again when play
// still says no. It ends when next says that waiting does not help (next
// runs with e.mu held).
func (e *Engine) waitTurn(ctx context.Context, line int64, ip string, play func() bool, next func(w lineAt, asked, now time.Time) (try, wait bool)) {
	addr, err := netip.ParseAddr(ip)
	if err != nil || playscheme.WaitsNot(ctx) {
		return
	}
	w := lineAt{uint64(line), addr.Unmap()}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.waiting[w] >= limitWaiters {
		return
	}
	if e.waiting == nil {
		e.waiting = map[lineAt]int{}
	}
	e.waiting[w]++
	defer func() {
		if e.waiting[w]--; e.waiting[w] <= 0 {
			delete(e.waiting, w)
		}
	}()
	asked := time.Now()
	for deadline := asked.Add(limitWait); time.Now().Before(deadline); {
		try, wait := next(w, asked, time.Now())
		if !try && !wait {
			return
		}
		e.mu.Unlock()
		if try && !play() {
			e.mu.Lock()
			return
		}
		select {
		case <-ctx.Done():
			e.mu.Lock()
			return
		case <-time.After(500 * time.Millisecond):
		}
		e.mu.Lock()
	}
}

// replaceSessions ends the sessions a viewer's new one takes the place of
// (e.mu held).
func (e *Engine) replaceSessions(old []sessionRef, now time.Time) {
	if len(old) == 0 {
		return
	}
	for sid, until := range e.kicked {
		if now.After(until) {
			delete(e.kicked, sid)
		}
	}
	if e.kicked == nil {
		e.kicked = map[string]time.Time{}
	}
	byLB := map[uint32][]uplink.SessionClose{}
	for _, r := range old {
		if r.out.line != 0 {
			e.oust(r.out, now)
		}
		if r.held.id != "" { // the panel ends its own, not under the lock
			if e.panelEnd != nil {
				go e.panelEnd(context.Background(), int64(r.held.line), r.held.id)
			}
			continue
		}
		if r.sid == "" { // its server's next report shows a session without a grant, which ends
			e.tokens = slices.DeleteFunc(e.tokens, func(t issued) bool { return t.nonce == r.nonce && t.lb == r.lb })
			e.reach.forget(r.lb, r.nonce) // it did not fail to start: its viewer went on
			if l := e.live[r.lb]; l != nil && l.rep.Protocol >= zapProtocol {
				byLB[r.lb] = append(byLB[r.lb], uplink.SessionClose{Nonce: r.nonce, At: now})
			}
			continue
		}
		e.kicked[r.sid] = now.Add(kickHold)
		byLB[r.lb] = append(byLB[r.lb], uplink.SessionClose{Session: r.sid, At: now})
	}
	if e.hub == nil {
		return
	}
	for id, list := range byLB {
		if !e.hub.Send(id, uplink.Message{Type: uplink.MsgClose, Close: list}) {
			e.log.Warn("closes not sent", "lb", id, "sessions", len(list))
			for _, c := range list { // they go on: they count, and are closed later
				delete(e.kicked, c.Session)
			}
			e.reconcileSoon(now)
		}
	}
}

func lbNum(s string) uint64 {
	n, _ := strconv.ParseUint(s, 10, 32)
	return n
}

// ---- servers (the admin API) ------------------------------------------------

// NewCode returns a one-time enrollment code for server id (24 h).
func (e *Engine) NewCode(ctx context.Context, id uint32) (string, error) {
	s, err := e.d.server(ctx, id)
	if err != nil {
		return "", err
	}
	if s.Status == StatusCancelled || s.Role == RoleMain { // Main enrolls by itself (EnsureMain)
		return "", errCancelled
	}
	return e.enroll.NewCode(id), nil
}

var errCancelled = errors.New("streamlink: the server is cancelled")

// Cancel cancels a server: its certificate is refused from now on and it
// stops every channel and viewer at once ("cancel server").
func (e *Engine) Cancel(ctx context.Context, id uint32) error {
	if err := e.d.cancel(ctx, id); err != nil {
		return err
	}
	e.forget(id)
	e.cancelLink(id)
	return e.refresh(ctx)
}

// Remove deletes a server (cancelled first when it is still connected).
func (e *Engine) Remove(ctx context.Context, id uint32) error {
	if err := e.d.remove(ctx, id); err != nil {
		return err
	}
	e.dropIPCert(ctx, id)
	e.forget(id)
	e.cancelLink(id)
	return e.refresh(ctx)
}

// forget refuses a server's certificate at once, before the refresh.
func (e *Engine) forget(id uint32) {
	e.mu.Lock()
	if s, ok := e.servers[id]; ok {
		s.Status = StatusCancelled
		e.servers[id] = s
	}
	e.mu.Unlock()
}

func (e *Engine) cancelLink(id uint32) {
	if e.hub.Send(id, uplink.Message{Type: uplink.MsgCancel}) {
		time.AfterFunc(2*time.Second, func() { e.hub.Drop(id) }) // after the message went out
	} else {
		e.hub.Drop(id)
	}
}

// restartProtocol is the first protocol whose agents restart on Main's
// request (uplink.MsgAgentRestart).
const restartProtocol = 17

var errNotConnected = errors.New("streamlink: the server is not connected")

// RestartAgent asks a connected server's agent to restart itself (a new
// process takes over its viewers, as an update does). errNotConnected
// when it is away or its agent is older than protocol 17.
func (e *Engine) RestartAgent(id uint32) error {
	e.mu.Lock()
	s, ok := e.servers[id]
	up := false
	if l := e.live[id]; l != nil {
		up = l.connected && l.rep.Protocol >= restartProtocol
	}
	e.mu.Unlock()
	if !ok {
		return errNotFound
	}
	if s.Status == StatusCancelled {
		return errCancelled
	}
	if !up {
		return errNotConnected
	}
	if !e.hub.Send(id, uplink.Message{Type: uplink.MsgAgentRestart}) {
		return errNotConnected
	}
	e.log.Info("agent restart sent", "server", id)
	return nil
}

// ServerView is a server on the servers page.
type ServerView struct {
	Server
	Connected bool `json:"connected"`
	Enrolled  bool `json:"enrolled"`
	// PlayAt is the play address in use: Main's own, else the panel's
	// (withDefaults); a load balancer's play_url.
	PlayAt string `json:"play_at"`
	// Host is the server's load from its latest report (protocol 17, #143);
	// nil: an older agent or no report.
	Host *uplink.HostLoad `json:"host"`
	// #145 (serverpage.go): its addresses with their countries, the used
	// share of its fullest disk (nil: not reported, protocol 18), the live
	// data it sends to viewers (bit/s) and, on the server page, the details.
	IPs     []ServerIP    `json:"ips"`
	DiskPct *float64      `json:"disk_pct"`
	OutBps  int64         `json:"out_bps"`
	Detail  *ServerDetail `json:"detail,omitempty"`
	// #156: the round trip of the control stream's pings in milliseconds
	// (protocol 19; nil: not connected, an older agent or no answer yet),
	// and whether its agent is older than the panel (its protocol or its
	// version).
	PingMs *float64 `json:"ping_ms"`
	Behind bool     `json:"behind"`
	// #189: the network card speed in use (Mbit/s, 0: unknown) and where
	// it comes from (NICManual, NICDetected; NICVirtual, NICIgnored: one
	// was detected but is not used; "": unknown); the detected one is
	// Host.NICMbps
	NICEffective int    `json:"nic_effective_mbps"`
	NICSource    string `json:"nic_source"`
	// #183: every error the panel sees of the server (serverissues.go),
	// and on the server page its certificate (#182).
	Issues []ServerIssue `json:"issues"`
	Cert   *CertView     `json:"cert,omitempty"`
}

// Servers lists the servers with their link state.
func (e *Engine) Servers(ctx context.Context) ([]ServerView, error) {
	list, err := e.d.servers(ctx)
	if err != nil {
		return nil, err
	}
	pc := e.playSnap()
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]ServerView, 0, len(list))
	for _, s := range list {
		out = append(out, e.serverView(s, e.hub.Addr(s.ID), pc))
	}
	return out, nil
}

// Settings are the engine's settings.
type Settings struct {
	Distribution string `json:"distribution"` // weighted | strict_rr
	LinkURL      string `json:"link_url"`
	// BridgeMinutes (K-251): how long a server's running viewers play on
	// once the panel is gone (0–10, default 5; 0: they end at once). New
	// viewers are never admitted without the panel.
	BridgeMinutes int `json:"bridge_minutes"`
	// EarlyBackup: a channel whose main source sends nothing at its start
	// opens the first backup beside it, where a provider connection is free.
	EarlyBackup bool `json:"early_backup"`
	// LeavePoor: a channel whose picture stands still or whose sound is gone
	// changes to the next source that is better, under the same condition.
	LeavePoor bool `json:"leave_poor"`
	// LivePictures: small pictures of the running channels (pictures.go).
	LivePictures bool `json:"live_pictures"`
	// StartBuffer: what a new viewer of a running channel gets at once (one
	// of store.StartBuffers), for the channels that have no setting of their own.
	StartBuffer string `json:"start_buffer"`
	// VODPace: films and episodes go out at this multiple of their own
	// bitrate (vodpace.go); 0: as fast as the player reads.
	VODPace int `json:"vod_pace"`
}

// startBuffer is a channel's start buffer as the stream servers take it
// (uplink.Channel.StartBuffer): the channel's own setting, else the panel's.
func startBuffer(channel, panel string) int {
	if channel == "" {
		channel = panel
	}
	switch channel {
	case "off":
		return 0
	case "auto", "":
		return -1
	}
	n, _ := strconv.Atoi(channel)
	return n
}

// SettingsIn changes settings; nil fields stay as they are.
type SettingsIn struct {
	Distribution  *string `json:"distribution"`
	BridgeMinutes *int    `json:"bridge_minutes"`
	EarlyBackup   *bool   `json:"early_backup"`
	LeavePoor     *bool   `json:"leave_poor"`
	LivePictures  *bool   `json:"live_pictures"`
	StartBuffer   *string `json:"start_buffer"`
	VODPace       *int    `json:"vod_pace"`
}

// GetSettings returns the settings.
func (e *Engine) GetSettings() Settings {
	e.mu.Lock()
	defer e.mu.Unlock()
	return Settings{Distribution: e.dist, LinkURL: e.mainURL, BridgeMinutes: e.bridge, EarlyBackup: !e.noRace, LeavePoor: !e.noPoor,
		LivePictures: !e.pics.off, StartBuffer: e.startBuf, VODPace: int(e.vodPace.Load())}
}

// SetSettings changes the settings; a new bridge reaches every connected
// server on the next tick.
func (e *Engine) SetSettings(ctx context.Context, in SettingsIn) error {
	if in.Distribution != nil {
		switch seed.Distribution(*in.Distribution) {
		case seed.Weighted, seed.StrictRR:
		default:
			return errBadSetting
		}
	}
	if b := in.BridgeMinutes; b != nil && (*b < 0 || *b > int(uplink.MaxBridge/time.Minute)) {
		return errBadSetting
	}
	if in.StartBuffer != nil && !slices.Contains(store.StartBuffers, *in.StartBuffer) {
		return errBadSetting
	}
	if p := in.VODPace; p != nil && !validVODPace(*p) {
		return errBadSetting
	}
	if in.VODPace != nil {
		if err := e.d.setSetting(ctx, settingPace, strconv.Itoa(*in.VODPace)); err != nil {
			return err
		}
	}
	if in.Distribution != nil {
		if err := e.d.setSetting(ctx, settingDist, *in.Distribution); err != nil {
			return err
		}
	}
	if in.StartBuffer != nil {
		if err := e.d.setSetting(ctx, settingStart, *in.StartBuffer); err != nil {
			return err
		}
	}
	if in.BridgeMinutes != nil {
		if err := e.d.setSetting(ctx, settingBridge, strconv.Itoa(*in.BridgeMinutes)); err != nil {
			return err
		}
	}
	for key, on := range map[string]*bool{settingRace: in.EarlyBackup, settingPoor: in.LeavePoor, settingPics: in.LivePictures} {
		if on == nil {
			continue
		}
		v := "off"
		if *on {
			v = "on"
		}
		if err := e.d.setSetting(ctx, key, v); err != nil {
			return err
		}
	}
	return e.refresh(ctx)
}

var errBadSetting = errors.New("streamlink: bad setting")

// FromEnv starts the engine as the panel's environment sets it up:
// ENGINE_LINK_ADDR (the control port, default ":8444"; "off": no engine)
// and ENGINE_LINK_HOST (the name or IP the stream servers reach it at,
// default the host of the panel's public URL); ENGINE_ACME_DIRECTORY, when
// set, is the ACME CA of the play certificate instead of the one chosen in
// the settings. Nil without an error when it is off.
func FromEnv(ctx context.Context, o Options, publicURL string) (*Engine, error) {
	o.LinkAddr = strings.TrimSpace(os.Getenv("ENGINE_LINK_ADDR"))
	if o.LinkAddr == "off" {
		return nil, nil
	}
	o.LinkHost = strings.TrimSpace(os.Getenv("ENGINE_LINK_HOST"))
	o.ACMEDirectory = strings.TrimSpace(os.Getenv("ENGINE_ACME_DIRECTORY"))
	o.PanelHTTPSIP = strings.TrimSpace(os.Getenv("PANEL_HTTPS_IP"))
	o.CaddyCertDir = strings.TrimSpace(os.Getenv("CADDY_CERT_DIR"))
	o.PanelDomain = strings.ToLower(strings.TrimSpace(os.Getenv("DOMAIN")))
	o.PublicURL = publicURL
	if o.LinkHost == "" {
		if u, err := url.Parse(publicURL); err == nil {
			o.LinkHost = u.Hostname()
		}
	}
	e, err := New(o)
	if err != nil {
		return nil, err
	}
	if err := e.Start(ctx); err != nil {
		return nil, err
	}
	if err := e.EnsureMain(ctx); err != nil { // the panel's own server on the Servers page (#65)
		e.log.Warn("the panel's own server is not on the Servers page", "err", err)
	}
	return e, nil
}
