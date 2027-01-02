// Package agent is the stream agent's HTTP side: it starts channels on
// demand (after admission), serves their MPEG-TS output and exposes
// Prometheus metrics. Phase 1 has no viewer tokens and no Main connection;
// it listens on localhost unless configured otherwise.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/admission"
	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/hls"
	"github.com/IPTVOS/iptvos/internal/engine/ingest"
	"github.com/IPTVOS/iptvos/internal/engine/logring"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/internal/engine/worker"
)

// Config of an agent.
type Config struct {
	Listen         string            `json:"listen"`           // default 127.0.0.1:8090
	BufferBudgetMB int               `json:"buffer_budget_mb"` // default: half of the memory, at least 1024
	MaxChannels    int               `json:"max_channels"`     // 0: no limit
	Channels       []channel.Config  `json:"channels"`
	Workers        worker.Config     `json:"workers"` // processes that read TLS sources
	HLS            HLSConfig         `json:"hls"`
	Main           *MainConfig       `json:"main,omitempty"` // LB mode: viewers admitted by Main (lbmode.go)
	VOD            *vod.Config       `json:"vod,omitempty"`  // VOD files (vod.go)
	Record         RecordConfig      `json:"record"`         // recording, catch-up, Minute Delay (timeshift.go)
	FFmpeg         ffsrc.Config      `json:"ffmpeg"`         // RTMP, SRT, MP4/FLV over HTTP and playout lists (sources.go)
	Ingest         ingest.Config     `json:"ingest"`         // the ports own encoders send to (ingest.go)
	Fingerprint    FingerprintConfig `json:"fingerprint"`    // visible fingerprints (overlay.go)
	// AdminSocket is the Unix socket of the admin calls (drain, upgrade;
	// drain.go); default admin.sock in the workers' runtime directory.
	AdminSocket string `json:"admin_socket,omitempty"`
	// UpgradeKeepSeconds: after an update the old process stays at most this
	// long for the viewers whose connection cannot move (TLS, films,
	// recordings; kept.go). Default and most 3600; -1: they reconnect.
	UpgradeKeepSeconds int `json:"upgrade_keep_seconds,omitempty"`

	budgetUnset bool // buffer_budget_mb is not set
}

// UpgradeKeep is UpgradeKeepSeconds with its default.
func (c Config) UpgradeKeep() time.Duration {
	if c.UpgradeKeepSeconds == 0 {
		return UpgradeKeep
	}
	return max(0, min(time.Duration(c.UpgradeKeepSeconds)*time.Second, UpgradeKeep))
}

// AdminSocketPath is the admin socket: admin_socket, or admin.sock in the
// workers' runtime directory (the agent's own, 0700).
func (c Config) AdminSocketPath() string {
	if c.AdminSocket != "" {
		return c.AdminSocket
	}
	dir := c.Workers.RuntimeDir
	if dir == "" {
		dir = worker.DefaultRuntimeDir
	}
	return filepath.Join(dir, "admin.sock")
}

// ffmpegDir is where the FFmpeg processes are noted: own, else beside the
// workers' runtime directory (an installed agent may write nowhere else in
// /run), else the default.
func ffmpegDir(own, workers string) string {
	switch {
	case own != "":
		return own
	case workers != "":
		return filepath.Join(filepath.Dir(workers), "ffmpeg")
	}
	return ffsrc.DefaultRuntimeDir
}

// LoadConfig reads a JSON config file.
func LoadConfig(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	seen := map[string]bool{}
	nums := map[uint64]string{}
	for _, ch := range c.Channels {
		if ch.Num != 0 {
			if other, dup := nums[ch.Num]; dup {
				return c, fmt.Errorf("%s: channels %q and %q have num %d", path, other, ch.ID, ch.Num)
			}
			nums[ch.Num] = ch.ID
		}
		if ch.ID == "" || strings.ContainsAny(ch.ID, "/. ") {
			return c, fmt.Errorf("%s: bad channel id %q", path, ch.ID)
		}
		if seen[ch.ID] {
			return c, fmt.Errorf("%s: channel %q twice", path, ch.ID)
		}
		seen[ch.ID] = true
		if len(ch.Sources) == 0 || len(ch.Sources) > maxSources {
			return c, fmt.Errorf("%s: channel %q needs 1 to %d sources", path, ch.ID, maxSources)
		}
		for i, s := range ch.Sources {
			if err := s.Validate(); err != nil {
				return c, fmt.Errorf("%s: channel %q source %d: %w", path, ch.ID, i+1, err)
			}
		}
		if err := ch.Settings.Validate(); err != nil {
			return c, fmt.Errorf("%s: channel %q: %w", path, ch.ID, err)
		}
		if err := checkIngest(ch); err != nil {
			return c, fmt.Errorf("%s: channel %q: %w", path, ch.ID, err)
		}
	}
	for _, ch := range c.Channels { // a path id must name one channel
		if n, err := strconv.ParseUint(ch.ID, 10, 64); err == nil && nums[n] != "" && nums[n] != ch.ID {
			return c, fmt.Errorf("%s: channel id %q is the num of channel %q", path, ch.ID, nums[n])
		}
	}
	if v := c.VOD; v != nil {
		// the rest of the VOD block is checked when VOD starts: a VOD that
		// cannot start stays off and is reported, live goes on (#71)
		if v.Node && len(c.Channels) > 0 { // a VOD node never opens a live source
			return c, fmt.Errorf("%s: a VOD node (vod.node) has no channels", path)
		}
	}
	if c.Listen == "" {
		c.Listen = "127.0.0.1:8090"
	}
	if m := c.Main; m != nil {
		if m.ProxyListen != "" && !loopbackHost(m.ProxyListen) {
			return c, fmt.Errorf("%s: main.proxy_listen %q is not a loopback address (the proxy runs on this server)", path, m.ProxyListen)
		}
		if m.PlayListen == "" {
			m.PlayListen = ":443"
		}
		if m.HTTPListen == "" {
			m.HTTPListen = ":80"
		}
	}
	if c.BufferBudgetMB <= 0 {
		c.BufferBudgetMB, c.budgetUnset = int(admission.DefaultBudget()>>20), true
	}
	return c, nil
}

// Agent runs channels and serves viewers.
type Agent struct {
	peers     peerGate
	ctx       context.Context
	cancel    context.CancelFunc
	log       *slog.Logger
	rd        *source.Reader
	pool      *worker.Pool   // nil when workers are disabled
	ff        *ffsrc.Runner  // the sources FFmpeg reads (sources.go)
	ingest    *ingest.Server // own encoders (ingest.go)
	ingestCfg ingest.Config
	// proxies: the operator's proxies of the sources and their state
	proxies    *srcproxy.Pool
	srcProxies []uplink.SourceProxy // Main's table as last applied (mu)
	// transcodeSlow: the sessions of a channel this server converts too slowly
	transcodeSlow counts
	// profiles: Main's own transcoding profiles by name; tcs: the converters
	// of the channels started here, by channel (sources.go)
	profiles atomic.Pointer[map[string]ffsrc.Profile]
	// transcoding: what Main sent last, for the process that takes over
	transcoding atomic.Pointer[uplink.Transcoding]
	tcs         sync.Map
	profileGap  time.Duration
	adm         *admission.Controller
	timing      channel.Timing
	// failures: the sources that brought nothing, across the channels' runs
	failures channel.Failures
	// mainUp overrides whether Main is connected (tests of the relay's
	// fallback without an LB mode, #188); nil: the LB mode's decision
	mainUp func() bool

	// StartWait is how long a new viewer waits for the first keyframe.
	StartWait time.Duration
	// GapClose closes a viewer that got no data this long (a source gap).
	GapClose time.Duration
	// WriteTimeout ends a viewer that cannot take data this long.
	WriteTimeout time.Duration
	// HLSOptions is the template of every HLS output (Dir is set per output).
	HLSOptions hls.Options
	// HLSSession ends an HLS session after this long without a request.
	HLSSession time.Duration
	// HLSReadyWait is how long a playlist request waits for the first segment.
	HLSReadyWait time.Duration
	hls          *hlsServer
	relay        relayState                // seed tree: route per channel, LB-to-LB relay (relay.go)
	lb           *LB                       // nil: standalone (no Main)
	vod          *vodState                 // nil: no VOD (vod.go)
	vodConns     vodConns                  // the open VOD responses
	remote       remoteTitles              // titles of playlists passed on (vodremote.go)
	vodPace      vodPace                   // films at about watching speed (vodpace.go)
	vodErr       string                    // why the configured VOD did not start (reported, #71)
	ho           handover                  // agent upgrade: viewers and state handed to the new process (handover.go)
	kept         answers                   // the answers an upgrade leaves in the old process (kept.go)
	past         pasts                     // what the channels held at an upgrade (past.go)
	drain        drainState                // no new viewers before a restart (drain.go)
	chans        atomic.Pointer[chanTable] // the channels: from the config, in LB mode Main's list (channels.go)
	// RecordTuning is the recording's timing (StartRecording; tests shorten it).
	RecordTuning RecordTuning
	pushMin      time.Duration // a push's first pause; 0: pushPauseMin (tests shorten it)
	pushWant     atomic.Pointer[[]uplink.PushTarget]
	pushP        atomic.Pointer[pusher]   // nil before StartPushes: channels sent to other platforms (push.go)
	recP         atomic.Pointer[recorder] // the recording (timeshift.go); swapped after a failed upgrade
	keep         keeper                   // the channels that keep running (keep.go)
	meter        meter                    // the reports' channel detail (report_detail.go)
	prov         providerState            // provider connections and Main's shares (providers.go)
	slots        slotState                // provider connections from Main's account pool (slots.go)
	direct       directState              // Direct Stream viewers per channel (direct.go)
	ov           *overlayMgr              // visible fingerprints (overlay.go)
	pics         *pictures                // live pictures (pictures.go)
	cards        *cardMgr                 // cards over the picture (cards.go)
	fpMarks      atomic.Uint64            // invisible marks written (fingerprint.go)

	mu      sync.Mutex
	running map[string]*channel.Channel
	// mainChans is Main's channel list as last applied (LB mode); nil
	// before the first, then the agent serves the config file's channels
	mainChans []channel.Config
	// autoDone is each channel's last auto-restart (autorestart.go).
	autoDone map[string]time.Time
	refused  atomic.Uint64
	viewers  atomic.Int64
	// recViewers: those of them who play from the recording (catch-up, Minute Delay)
	recViewers atomic.Int64
	started    time.Time

	// logRing: the last log lines, for the panel's Logs page (viewquality.go)
	logRing atomic.Pointer[logring.Ring]
}

// New returns an agent for cfg.
func New(cfg Config, t channel.Timing, log *slog.Logger) *Agent {
	if log == nil {
		log = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	if t.Spare == nil { // a quarter of the buffers' budget for viewers that are behind
		mb := cfg.BufferBudgetMB
		if cfg.budgetUnset { // what the machine has room for is no reason to hold more for them
			mb = min(mb, 1024)
		}
		t.Spare = buffer.NewSpare(int64(mb) << 20 / 4)
	}
	a := &Agent{ctx: ctx, cancel: cancel, log: log, rd: source.NewReader(), timing: t,
		adm:       admission.New(admission.Budget{MaxChannels: cfg.MaxChannels, BufferBytes: int64(cfg.BufferBudgetMB) << 20}),
		StartWait: 8 * time.Second, GapClose: 30 * time.Second, WriteTimeout: 30 * time.Second,
		running: map[string]*channel.Channel{}, started: time.Now()}
	if !cfg.Workers.Disabled {
		a.pool = worker.NewPool(cfg.Workers, log)
		a.rd.HLSTLSInWorker = true // an HLS playlist over HTTP that leads to HTTPS: the workers read it
	}
	cfg.FFmpeg.RuntimeDir = ffmpegDir(cfg.FFmpeg.RuntimeDir, cfg.Workers.RuntimeDir)
	a.ff = ffsrc.New(cfg.FFmpeg, log)
	a.profileGap = profileGap
	a.ff.Library = a.libraryFile
	a.ff.Prepared = a.preparedFile
	a.proxies = a.newSourceProxies(log) // the operator's proxies the sources go out through (sourceproxies.go)
	a.rd.Proxies, a.ff.Proxies = a.proxies, a.proxies
	a.ingest, a.ingestCfg = ingest.New(cfg.Ingest, log), cfg.Ingest
	a.ingest.OnPublish = a.encoderArrived
	a.chans.Store(newChanTable(cfg.Channels, nil))
	a.syncIngest()
	if a.pool != nil {
		go a.renewWorkers(renewEvery, renewAfter)
	}
	a.HLSSession, a.HLSReadyWait = 60*time.Second, 20*time.Second
	a.hls = newHLSServer(a, cfg.HLS)
	a.ov = newOverlayMgr(a, cfg.Fingerprint)
	a.pics = newPictures(a)
	a.cards = newCardMgr(a)
	go a.autoRestartLoop()
	go a.ladderLoop()
	return a
}

// CheckWorkers reports a worker setup that cannot work when a channel has a
// source that a worker reads.
func (a *Agent) CheckWorkers() error {
	if a.pool == nil {
		return nil
	}
	for _, c := range a.tab().configs {
		for _, s := range c.Sources {
			if worker.Uses(s) {
				return a.pool.Check()
			}
		}
	}
	return nil
}

// Resume re-attaches the worker processes a previous agent left running
// and starts the channels that still have a source session in them, so an
// agent restart keeps those source connections. Workers and sessions that
// are not in the configuration are collected.
func (a *Agent) Resume() {
	if a.pool == nil {
		return
	}
	a.mu.Lock()
	known := map[string]bool{}
	for id, c := range a.tab().configs {
		for _, s := range c.Sources {
			known[id+"\x00"+worker.SpecHash(s)] = true
		}
		if len(c.Pools) > 0 { // opened with a slot's URL (slots.go): the channel asks for the same one again and claims it
			known[id+"\x00*"] = true
		}
	}
	a.mu.Unlock()
	ids := a.pool.Adopt(func(ch, hash string) bool { return known[ch+"\x00"+hash] || known[ch+"\x00*"] })
	for _, id := range ids {
		if a.tab().configs[id].DirectStream { // its sessions wait for the handed viewers (serveHandedDirect)
			continue
		}
		if _, err := a.channel(id); err != nil {
			a.log.Warn("channel not resumed", "channel", id, "err", err)
			continue
		}
		a.log.Info("channel resumed from its worker", "channel", id)
	}
}

// Workers lists the worker processes (none when workers are disabled).
func (a *Agent) Workers() []worker.WorkerInfo {
	if a.pool == nil {
		return nil
	}
	return a.pool.Workers()
}

// StopWorkers stops every worker process and its source connections. Close
// does not: it leaves them for the next agent.
func (a *Agent) StopWorkers() { a.pool.Shutdown() }

// Close stops every channel. Worker processes and their source connections
// stay up for the next agent (see Resume); StopWorkers ends them.
func (a *Agent) Close() {
	a.stopOlder()
	a.pool.Detach()
	a.pushP.Load().close()
	a.recr().close()
	a.cancel()
	a.mu.Lock()
	chs := make([]*channel.Channel, 0, len(a.running))
	for _, c := range a.running {
		chs = append(chs, c)
	}
	a.mu.Unlock()
	for _, c := range chs {
		c.Stop()
	}
	a.ingest.Close()
	a.ov.stopAll()
	a.cards.stopAll()
	a.hls.stopLadders()
	a.ff.StopAll() // a stopped channel ends its FFmpeg in the background: wait for them here
	a.hls.close()
	a.closeVOD()
}

// Handler returns the agent's HTTP routes.
func (a *Agent) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /live/{file}", a.serveLive)
	mux.HandleFunc("GET /live/{id}/{file}", a.serveHLS)
	mux.HandleFunc("GET /relay/v1/{file}", a.serveRelay) // refused without an LB's link certificate
	mux.HandleFunc("GET /live/{user}/{pass}/{file}", a.serveLineLogin)
	mux.HandleFunc("GET /vod/{file}", a.serveVODFile)
	mux.HandleFunc("GET /vod/remote/{file}", a.serveVODRemote)
	mux.HandleFunc("GET /vod/{id}/{name...}", a.serveVODPart)
	mux.HandleFunc("GET /movie/{user}/{pass}/{file}", a.serveVODLineLogin)
	mux.HandleFunc("GET /series/{user}/{pass}/{file}", a.serveVODLineLogin)
	mux.HandleFunc("GET /vod/queue.json", a.serveVODQueue)
	mux.HandleFunc("GET "+vodOriginPrefix+"{key...}", a.serveVODOrigin) // refused without an LB's link certificate
	a.timeshiftRoutes(mux)
	mux.HandleFunc("GET /metrics", a.serveMetrics)
	mux.HandleFunc("GET /status", a.serveStatusPage)
	mux.HandleFunc("GET /status.json", a.serveStatusJSON)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })
	mux.HandleFunc("GET "+proxyPrefix+"{lb}/{rest...}", a.serveProxy) // a proxy server (#191, proxyserver.go)
	return viewerCORS(a.peers.serve(a.viewerFromProxy(a.gate(mux))))  // drain and upgrade: AdminHandler, on the admin socket only (drain.go)
}

// PlayHandler returns only the viewer routes (the play domain's TLS
// listener): no status page and no metrics. The relays of the seed tree
// come on the same port (RelayTLSConfig picks the link certificate by the
// relay server name).
func (a *Agent) PlayHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /live/{file}", a.serveLive)
	mux.HandleFunc("GET /live/{id}/{file}", a.serveHLS)
	mux.HandleFunc("GET /relay/v1/{file}", a.serveRelay) // refused without an LB's link certificate
	mux.HandleFunc("GET /live/{user}/{pass}/{file}", a.serveLineLogin)
	mux.HandleFunc("GET /vod/{file}", a.serveVODFile)
	mux.HandleFunc("GET /vod/remote/{file}", a.serveVODRemote)
	mux.HandleFunc("GET /vod/{id}/{name...}", a.serveVODPart)
	mux.HandleFunc("GET /movie/{user}/{pass}/{file}", a.serveVODLineLogin)
	mux.HandleFunc("GET /series/{user}/{pass}/{file}", a.serveVODLineLogin)
	mux.HandleFunc("GET "+vodOriginPrefix+"{key...}", a.serveVODOrigin) // LBs only: their link certificate (relay server name)
	a.timeshiftRoutes(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })
	mux.HandleFunc("GET "+proxyPrefix+"{lb}/{rest...}", a.serveProxy) // a proxy server (#191, proxyserver.go)
	return viewerCORS(a.peers.serve(a.viewerFromProxy(a.gate(mux))))
}

// viewerCORS lets a web page on another origin (the panel's web player and
// channel preview, hls.js) read the viewer routes: their tokens and
// sessions are in the URL, no cookie is ever read, so any origin may. The
// relay, VOD origin, status and admin routes get no such header.
func viewerCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if corsPath(r.URL.Path) {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		next.ServeHTTP(w, r)
	})
}

func corsPath(p string) bool {
	if strings.HasPrefix(p, vodOriginPrefix) || p == "/vod/queue.json" {
		return false
	}
	for _, pre := range []string{"/live/", "/vod/", "/movie/", "/series/", "/timeshift/", "/streaming/timeshift.php", proxyPrefix} {
		if strings.HasPrefix(p, pre) {
			return true
		}
	}
	return false
}

// lookup maps a path id to a channel: its config id, or in LB mode also its
// num (Main's links name channels by number).
func (a *Agent) lookup(pathID string) (id string, num uint64, ok bool) {
	if c, ok := a.tab().configs[pathID]; ok {
		return pathID, c.Num, true
	}
	if a.lb == nil {
		return "", 0, false
	}
	if n, err := strconv.ParseUint(pathID, 10, 64); err == nil {
		if id, ok := a.tab().byNum[n]; ok {
			return id, n, true
		}
	}
	return "", 0, false
}

// errUnknown is a channel id the agent does not have.
var errUnknown = errors.New("unknown channel")

// errDirectStream: a Direct Stream channel never runs as a channel.
var errDirectStream = errors.New("a direct stream channel has no channel output")

// channel returns the running channel id, starting it when it is not
// running and admission allows it.
func (a *Agent) channel(id string) (*channel.Channel, error) { return a.channelFor(id, false) }

// channelFor is channel; kept: it starts without a viewer, and leaves room
// for those that have one (admission.KeptShare).
func (a *Agent) channelFor(id string, kept bool) (*channel.Channel, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cfg, ok := a.tab().configs[id]
	if !ok {
		return nil, errUnknown
	}
	if cfg.DirectStream { // its viewers read the source themselves (direct.go)
		return nil, errDirectStream
	}
	if a.ho.frozen() { // handing over: the new process starts it
		return nil, errUpgrading
	}
	if c := a.running[id]; c != nil {
		select {
		case <-c.Done():
		default:
			return c, nil
		}
	}
	var c *channel.Channel
	tl, from := a.ho.from(id)
	if tl == nil && from == nil {
		if err := a.adm.Admit(a.usage(false), kept); err != nil {
			a.refused.Add(1)
			return nil, err
		}
	}
	if tl != nil || from != nil { // the same channel before an agent upgrade: it has its room
		c = a.failures.StartAt(a.ctx, cfg, a.timing, a.relayRunner(cfg.ID, a.converted(cfg)), a.log, tl, from)
	} else {
		c = a.failures.Start(a.ctx, cfg, a.timing, a.relayRunner(cfg.ID, a.converted(cfg)), a.log)
	}
	a.running[id] = c
	a.tab().starts[id].Add(1)
	go func() { // its provider slots go back when it stops (slots.go)
		<-c.Done()
		a.mu.Lock()
		again := a.running[id] != nil && a.running[id] != c
		a.mu.Unlock()
		if !again {
			a.slotsChannelEnded(id)
		}
	}()
	return c, nil
}

// usage is what the running channels use of the server; settled: without what
// those that just started are still to grow (a.mu held).
func (a *Agent) usage(settled bool) admission.Usage {
	u, now := admission.Usage{}, time.Now()
	for _, c := range a.running {
		select {
		case <-c.Done():
			continue
		default:
		}
		u.Channels++
		// what is kept for viewers that are behind refuses no channel: it has
		// its own limit and is gone within seconds
		age := time.Hour
		if !settled {
			age = now.Sub(c.Started())
		}
		u.BufferBytes += a.adm.Size(int64(c.BufferBytes()-c.HeldBytes()), age)
	}
	return u
}

// full: the server has no room for one more channel, and not only because
// others start just now; kept: for one without a viewer.
func (a *Agent) full(kept bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.adm.Admit(a.usage(true), kept) != nil
}

// roomFor tells why channel id could not start now for want of room (nil: it
// runs, or there is room); kept as for channelFor.
func (a *Agent) roomFor(id string, kept bool) error {
	if a.runningChannel(id) != nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.adm.Admit(a.usage(false), kept)
}

var readBufs = sync.Pool{New: func() any { b := make([]byte, 348*ts.PacketSize); return &b }}

func (a *Agent) serveLive(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	id, master := strings.CutSuffix(file, ".m3u8")
	if !master {
		id = strings.TrimSuffix(file, ".ts")
	}
	sid := ""
	var pass playPass // LB mode: the session an upgrade hands over with the connection
	if a.lb != nil {  // LB mode: a token or an LB session first
		cid, num, ok := a.lookup(id)
		if !ok || num == 0 { // LB mode serves only channels Main numbered
			http.NotFound(w, r)
			return
		}
		kind := kindTS
		if master {
			kind = kindHLS
		}
		p, ok := a.lb.admit(w, r, num, kind)
		if !ok {
			return
		}
		if !master && p.fresh { // the token is spent: reconnects use the session
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, file+"?s="+p.sid+edgeQuery(r), http.StatusFound)
			return
		}
		id, sid, pass = cid, p.sid, p
		if !master {
			ctx, end := a.lb.hold(r.Context(), p)
			defer end()
			r = r.WithContext(ctx)
		}
	}
	if a.serveDelayed(w, r, id, pass, master) { // minute_delay: from the recording
		return
	}
	if master {
		a.serveMaster(w, r, id, sid)
		return
	}
	if cfg := a.tab().configs[id]; cfg.DirectStream { // every viewer reads the source itself (direct.go)
		a.serveDirect(w, r, cfg, pass)
		return
	}
	if err := a.slotCheck(r.Context(), id); err != nil { // the provider's account pool (slots.go)
		a.fail(w, r, id, err)
		return
	}
	ch, err := a.channel(id)
	var refusal *admission.Refusal
	switch {
	case errors.Is(err, errUnknown):
		http.NotFound(w, r)
		return
	case errors.As(err, &refusal):
		w.Header().Set("Retry-After", "10")
		http.Error(w, "server full", http.StatusServiceUnavailable)
		a.log.Warn("channel refused", "channel", id, "reason", refusal.Reason)
		return
	case err != nil:
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	behind := a.startBehind(id, r)
	rd, release, own, err := a.attachViewer(r.Context(), ch, id, pass.line, playerBehind(ch, behind))
	if errors.Is(err, channel.ErrStopped) { // it went idle just now: start it again
		if ch, err = a.channel(id); err == nil {
			rd, release, own, err = a.attachViewer(r.Context(), ch, id, pass.line, playerBehind(ch, behind))
		}
	}
	if err != nil {
		a.fail(w, r, id, err) // not ready, or its provider is full
		return
	}
	defer release()
	ctx := r.Context()
	var kept *keptAnswer
	if r.TLS != nil && own { // an agent upgrade leaves it here
		var end func()
		ctx, end = context.WithCancel(ctx)
		kept = a.keepAnswer(keptView{Kind: keptLive, Channel: id, SID: sid, Num: pass.num, IP: ipString(pass.ip)}, ch, end)
		defer kept.drop()
	}
	rc := http.NewResponseController(w)
	ctx, leave, ok := a.ho.enter(ctx, kept != nil, rc.SetWriteDeadline) // an agent upgrade takes any other connection over
	if !ok {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "upgrading", http.StatusServiceUnavailable)
		return
	}
	defer leave()
	a.viewers.Add(1)
	defer a.viewers.Add(-1)
	out := a.tab().bytesOut[id]

	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	var renew time.Time // the write deadline is set about once a second, not for every piece
	write := func(b []byte) error {
		if now := time.Now(); now.After(renew) {
			renew = now.Add(time.Second)
			_ = rc.SetWriteDeadline(renew.Add(a.WriteTimeout)) // WriteTimeout at least, a second more at most
		}
		if _, err := w.Write(b); err != nil {
			return err
		}
		_ = rc.Flush()
		out.Add(uint64(len(b)))
		kept.sent(len(b))
		if sid != "" {
			a.lb.addSent(sid, int64(len(b)))
		}
		return nil
	}
	mark := a.viewerMark(id, pass.line) // the fingerprint (fingerprint.go)
	if mark != nil {
		raw := write
		write = func(b []byte) error { return raw(mark.apply(b)) }
	}
	bp := readBufs.Get().(*[]byte)
	defer readBufs.Put(bp)
	if clip := a.cards.clipFor(id, r.URL.Query().Get(cardParam)); clip != nil { // a card before the channel (card_clips.go)
		if film := clip.Before(ch.Around(rd.Seq(), clipAround)); film != nil && write(film) != nil {
			return
		}
	}
	skips := -1                                // none reported yet: a new connection counts from 0
	cv := a.cards.view(id, sid, pass.line, rd) // a card over the picture, while one shows for its line (cards.go)
	defer cv.home()
	// the report asks the reader how far behind the viewer is (viewquality.go)
	defer a.lb.noteReader(sid, rd)()
	for {
		n, err := cv.read(ctx, *bp, a.GapClose)
		if err != nil {
			if errors.Is(err, buffer.ErrIdle) {
				a.log.Info("viewer closed after a gap", "channel", id)
			} else if a.ho.frozen() && r.Context().Err() == nil {
				cv.home() // out of a card, with all the channel has
				if drainOut(r.Context(), cv.read, *bp, write) {
					a.handOffTS(w, r, id, pass, cv.offsets())
				}
			}
			return
		}
		if s := cv.skips(); s != skips {
			skips = s
			a.lb.noteSkips(sid, skips)
			kept.skipped(skips)
		}
		if write((*bp)[:n]) != nil {
			return
		}
	}
}

func (a *Agent) serveMetrics(w http.ResponseWriter, _ *http.Request) {
	a.mu.Lock()
	ids := make([]string, 0, len(a.tab().configs))
	for id := range a.tab().configs {
		ids = append(ids, id)
	}
	running := make(map[string]*channel.Channel, len(a.running))
	for id, c := range a.running {
		running[id] = c
	}
	a.mu.Unlock()
	sort.Strings(ids)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	var sb strings.Builder
	var nrun int
	var bufTotal int
	type line struct {
		name, help, typ string
		val             func(channel.Status, string) float64
	}
	lines := []line{
		{"iptv_channel_up", "1 while the channel runs", "gauge", func(s channel.Status, _ string) float64 { return b2f(s.Running) }},
		{"iptv_channel_viewers", "viewers attached", "gauge", func(s channel.Status, _ string) float64 { return float64(s.Viewers) }},
		{"iptv_channel_active_source", "index of the playing source, -1 none", "gauge", func(s channel.Status, _ string) float64 { return float64(s.ActiveSource) }},
		{"iptv_channel_buffer_bytes", "memory of the channel buffer", "gauge", func(s channel.Status, _ string) float64 { return float64(s.BufferBytes) }},
		{"iptv_channel_in_bytes_total", "bytes read from sources", "counter", func(s channel.Status, _ string) float64 { return float64(s.BytesIn) }},
		{"iptv_channel_out_bytes_total", "bytes sent to viewers", "counter", func(_ channel.Status, id string) float64 { return float64(a.tab().bytesOut[id].Load()) }},
		{"iptv_channel_starts_total", "channel starts", "counter", func(_ channel.Status, id string) float64 { return float64(a.tab().starts[id].Load()) }},
		{"iptv_channel_source_switches_total", "changes of the playing source", "counter", func(s channel.Status, _ string) float64 { return float64(s.Switches) }},
		{"iptv_channel_source_failures_total", "source sessions that ended with an error", "counter", func(s channel.Status, _ string) float64 { return float64(s.Failures) }},
		{"iptv_channel_source_stalls_total", "source sessions ended by the stall detector", "counter", func(s channel.Status, _ string) float64 { return float64(s.Stalls) }},
		{"iptv_channel_joints_total", "source sessions joined to the output timeline", "counter", func(s channel.Status, _ string) float64 { return float64(s.Joints) }},
		{"iptv_channel_keyframes_total", "keyframes passed", "counter", func(s channel.Status, _ string) float64 { return float64(s.Keyframes) }},
		{"iptv_channel_quarantined", "1 while the channel's TLS sources run in a worker of their own", "gauge", func(s channel.Status, _ string) float64 { return b2f(s.Quarantined) }},
		{"iptv_channel_uptime_seconds", "seconds since the channel started", "gauge", func(s channel.Status, _ string) float64 {
			if !s.Running {
				return 0
			}
			return time.Since(s.Since).Seconds()
		}},
	}
	status := map[string]channel.Status{}
	for _, id := range ids {
		if c := running[id]; c != nil {
			st := c.Status()
			status[id] = st
			if st.Running {
				nrun++
				bufTotal += st.BufferBytes
			}
		} else {
			status[id] = channel.Status{ID: id, ActiveSource: -1}
		}
	}
	for _, l := range lines {
		fmt.Fprintf(&sb, "# HELP %s %s\n# TYPE %s %s\n", l.name, l.help, l.name, l.typ)
		for _, id := range ids {
			fmt.Fprintf(&sb, "%s{channel=%q} %g\n", l.name, id, l.val(status[id], id))
		}
	}
	fmt.Fprintf(&sb, "# HELP iptv_agent_channels_running channels running\n# TYPE iptv_agent_channels_running gauge\niptv_agent_channels_running %d\n", nrun)
	fmt.Fprintf(&sb, "# HELP iptv_agent_buffer_bytes memory of all channel buffers\n# TYPE iptv_agent_buffer_bytes gauge\niptv_agent_buffer_bytes %d\n", bufTotal)
	fmt.Fprintf(&sb, "# HELP iptv_agent_viewers viewers attached\n# TYPE iptv_agent_viewers gauge\niptv_agent_viewers %d\n", a.viewers.Load())
	fmt.Fprintf(&sb, "# HELP iptv_agent_admission_refused_total channels refused by admission\n# TYPE iptv_agent_admission_refused_total counter\niptv_agent_admission_refused_total %d\n", a.refused.Load())
	fmt.Fprintf(&sb, "# HELP iptv_agent_workers worker processes reading TLS sources\n# TYPE iptv_agent_workers gauge\niptv_agent_workers %d\n", len(a.Workers()))
	fmt.Fprintf(&sb, "# HELP iptv_agent_fingerprint_marks_total invisible fingerprint marks written to viewers\n# TYPE iptv_agent_fingerprint_marks_total counter\niptv_agent_fingerprint_marks_total %d\n", a.fpMarks.Load())
	fmt.Fprintf(&sb, "# HELP iptv_agent_fingerprint_overlays visible fingerprint encodes running\n# TYPE iptv_agent_fingerprint_overlays gauge\niptv_agent_fingerprint_overlays %d\n", a.ov.running())
	fmt.Fprintf(&sb, "# HELP iptv_agent_ffmpeg_processes FFmpeg processes reading RTMP, SRT, HTTP files and playout lists\n# TYPE iptv_agent_ffmpeg_processes gauge\niptv_agent_ffmpeg_processes %d\n", a.ff.Procs())
	a.hlsMetrics(&sb, ids)
	a.vodMetrics(&sb)
	a.drainMetrics(&sb)
	a.recordMetrics(&sb)
	io.WriteString(w, sb.String())
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
