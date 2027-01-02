package uplink

import (
	"github.com/IPTVOS/iptvos/internal/engine/reachcheck"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
)
import "time"

// Message types on the control stream (Main → LB).
const (
	// MsgPing keeps the stream alive; every message counts as contact. From
	// protocol 19 (#156) a ping carries Seq and the agent answers it at once
	// with POST /lb/v1/pong: Main measures the round trip (the Servers
	// page's ping). Main of 18 sends no Seq, so a newer agent does not answer.
	MsgPing = "ping"
	// MsgCache carried a signed line cache for line logins while Main was
	// away (K-158). Retired with K-251 (protocol 21): Main sends none and an
	// agent of 21 ignores it; the name stays so the type is never reused.
	MsgCache  = "cache"
	MsgRevoke = "revoke" // Revoke: lines revoked at a time
	MsgClose  = "close"  // Close: sessions to end softly
	MsgCancel = "cancel" // "cancel server": stop everything at once
	MsgACME   = "acme"   // ACMEToken, ACMEKeyAuth (empty: remove): an HTTP-01 answer to serve
	MsgCert   = "cert"   // CertPEM, KeyPEM: the play domain's certificate
	MsgVOD    = "vod"    // VOD: the VOD files this LB serves, the lines' VOD modes, popular titles
	// MsgVODImport carries VODImports: files Main has this server (a VOD
	// home node) import into its library, and library files to delete.
	// An agent without a library ignores it; Main sends it only to servers
	// whose report has VOD.Library.
	MsgVODImport = "vod_import"
	// MsgVODWatch carries VODWatch: the Watch Folders the panel manages on
	// this server, a scan or a directory listing it asks for (protocol 28).
	// Main sends it only to servers whose report has VOD.Watch; an agent
	// before it ignores the message.
	MsgVODWatch = "vod_watch"
	// MsgVODCopies carries VODCopies: every prepared copy the 24/7 channels
	// need of this server's library files (protocol 28). The list is whole:
	// a copy that is not in it is deleted. Main sends it only to servers
	// whose report has VOD.Copies; an agent before that ignores the message.
	MsgVODCopies = "vod_copies"
	// MsgChannels carries Channels: the live channels this LB runs (protocol
	// 3). The list replaces the config file's channels; an agent that never
	// got one serves the config file's.
	MsgChannels = "channels"
	// MsgRoutes carries Routes: this LB's place in each channel's seed tree
	// (protocol 4). The list is whole: a channel that is not in it has no
	// route here any more. A route whose Token is lower than the highest
	// this LB has applied for the channel is stale and ignored.
	MsgRoutes = "routes"
	// MsgPushes carries Pushes: the channels this LB sends on to other
	// platforms (protocol 28). The list is whole, and is not kept over a
	// restart of the agent. An agent before it ignores the message.
	MsgPushes = "pushes"
	// MsgControl carries Controls: channels Main starts, stops or restarts
	// now (protocol 7, #82). An agent before it ignores the message.
	MsgControl = "control"
	// MsgFingerprint carries Fingerprint: this server's mark key and the
	// visible fingerprints in force (protocol 11, #108). The message is
	// whole: an overlay missing from it is over. An agent before it
	// ignores the message.
	MsgFingerprint = "fingerprint"
	// MsgProviders carries Providers: per provider the connections this LB
	// may hold (protocol 12, #114). The list is whole: a provider not in it
	// has no limit here. An agent before it ignores the message.
	MsgProviders = "providers"
	// MsgSourceProxies (protocol 28) carries SourceProxies: the operator's
	// proxies the sources of this server's channels go out through
	// (Source.Via, internal/engine/srcproxy), with their logins, and this
	// server's part of each one's connection limit. The list is whole, and
	// a server gets only the proxies it needs. Main sends it, and sources
	// that need it, to agents whose report has SourceProxies; another
	// agent keeps the single HTTP proxy (Source.Proxy).
	MsgSourceProxies = "source_proxies"
	// MsgAgentRestart (protocol 17, #143): the agent restarts itself now
	// the way an upgrade does (a new process takes over the listeners and
	// the viewers' connections; the binary on disk is started again). An
	// agent before it ignores the message; Main offers it only to agents
	// of protocol 17.
	MsgAgentRestart = "agent_restart"
	// MsgAgentUpdate (protocol 20, #181): the agent updates itself to
	// Message.Version. It only asks: it writes the version into its update
	// directory, and the updater the panel's installer set up on the server
	// (a root service, lbinstall.sh auto-update) downloads that signed
	// release, refuses an older one and anything that would make viewers
	// reconnect, and hands over to the new program as an update over SSH
	// does. The report's Update says how it went. An agent without the
	// updater (Report.Update nil) or before protocol 20 ignores the message.
	MsgAgentUpdate = "agent_update"
	// MsgPolicy (protocol 21, K-251) carries BridgeSeconds: how long this
	// server's running viewers keep playing once Main counts as gone (the
	// operator's setting, 0–600 s; 0: they end at once). Main sends it
	// right after the revocations on every new stream and when the setting
	// changes. An agent before it ignores the message (it never had a bridge:
	// its own K-158 rule applies).
	MsgPolicy = "policy"
	// MsgProxy (protocol 23, #191) carries Proxy: on a stream server the
	// proxy servers that may forward viewers to it (their link ids: only
	// over such a link does it take the viewer's address from the proxy's
	// ViewerHeader), on a proxy server the stream servers it forwards to.
	// The message is whole. An agent before it ignores the message: Main
	// sends viewers through a proxy only to servers of protocol 23.
	MsgProxy = "proxy"
	// MsgPictures carries Pictures: the running channels this server makes
	// live pictures of (POST /lb/v1/picture). The message is whole; nil or
	// without channels: none. Additive, no protocol version: Main sends it
	// only to agents whose report says Pictures, and an agent sends pictures
	// only once it was asked.
	MsgPictures = "pictures"
	// MsgCards carries Cards: cards (an announcement, a renewal reminder) to
	// draw over the picture of a channel for lines that watch it on this
	// server now. Additive, no protocol version: Main sends it only to agents
	// whose report has Cards, and an agent reports only shows it was asked for.
	MsgCards = "cards"
	// MsgReachCheck carries ReachCheck: Main asks this server to look at play
	// addresses of the other servers from where it stands (does the name
	// resolve, is the port open, is the certificate valid, does it answer);
	// the agent answers with POST /lb/v1/reach-check. Additive, no protocol
	// version: Main asks only agents whose report says ReachCheck, and an
	// agent before it ignores the message.
	MsgReachCheck = "reach_check"
	// MsgLogs carries Logs: Main asks for the last lines of the agent's log
	// (the panel's Logs page); the agent answers with POST /lb/v1/logs.
	// Additive, no protocol version: Main asks only agents whose report
	// says Logs, and an agent before it ignores the message.
	MsgLogs = "logs"
)

// LogsRequest asks an agent for the newest lines of its log (MsgLogs). The
// agent keeps them in memory only, a bounded number, and without access data
// (package logring).
type LogsRequest struct {
	Ref      string `json:"ref"`                // comes back in the answer
	Level    string `json:"level,omitempty"`    // the lowest level: debug, info, warn or error
	Contains string `json:"contains,omitempty"` // a part of the text
	Limit    int    `json:"limit,omitempty"`    // at most this many (the agent's own limit applies)
}

// LogsAnswer is the agent's answer (POST /lb/v1/logs), oldest line first.
type LogsAnswer struct {
	Ref   string    `json:"ref"`
	Lines []LogLine `json:"lines"`
}

// LogLine is one line of an agent's log.
type LogLine struct {
	At    time.Time `json:"at"`
	Level string    `json:"level"`
	Text  string    `json:"text"`
}

// MaxLogLines and MaxLogText bound a LogsAnswer; Main cuts what is more.
const (
	MaxLogLines = 500
	MaxLogText  = 2048
)

// ReachCheckRequest is what Main asks one server to look at (MsgReachCheck):
// at most reachcheck.MaxTargets play addresses.
type ReachCheckRequest struct {
	Ref     string              `json:"ref"` // comes back in the answer
	Targets []reachcheck.Target `json:"targets"`
	// Own are internal addresses Main knows as that server's (a panel in one
	// network); the agent connects to no other internal address.
	Own []string `json:"own,omitempty"`
}

// ReachCheckAnswer is the agent's answer (POST /lb/v1/reach-check): one
// result per target, in the request's order.
type ReachCheckAnswer struct {
	Ref     string              `json:"ref"`
	Results []reachcheck.Result `json:"results"`
}

// Pictures is what Main asks of one server (MsgPictures). A channel is in the
// list of one server only. The list starts nothing: a channel that does not
// run there, or has no frame to decode, gives no picture.
type Pictures struct {
	EverySeconds int      `json:"every_s"`  // the time between two pictures of a channel
	Channels     []string `json:"channels"` // the agent's channel ids
}

// ViewerHeader carries the viewer's address from a proxy server to the
// stream server behind it (#191). A stream server reads it only on a
// request that came over mutual TLS from a proxy Main named (MsgProxy);
// on any other request the header is refused, so a viewer cannot claim
// another address.
const ViewerHeader = "X-Iptvos-Viewer"

// Message is one line of the control stream.
type Message struct {
	Type   string               `json:"type"`
	At     time.Time            `json:"at"`
	Seq    uint64               `json:"seq,omitempty"` // a ping's number (protocol 19): the agent's pong names it
	Cache  []byte               `json:"cache,omitempty"`
	Revoke map[uint64]time.Time `json:"revoke,omitempty"`
	Close  []SessionClose       `json:"close,omitempty"`

	ACMEToken   string `json:"acme_token,omitempty"`
	ACMEKeyAuth string `json:"acme_key_auth,omitempty"`
	CertPEM     []byte `json:"cert_pem,omitempty"`
	KeyPEM      []byte `json:"key_pem,omitempty"` // only over the mutual-TLS link

	VOD        *VOD        `json:"vod,omitempty"`
	VODImports []VODImport `json:"vod_imports,omitempty"`

	VODWatch *VODWatchOrder `json:"vod_watch,omitempty"` // MsgVODWatch
	// VODCopies (MsgVODCopies, protocol 28): the prepared copies of library
	// files this server keeps for 24/7 channels.
	VODCopies *VODCopies `json:"vod_copies,omitempty"`

	Channels []Channel `json:"channels,omitempty"`
	// Transcoding (MsgChannels, protocol 28): the operator's own profiles the
	// channels name and the server's limits. Whole, as the channels are: nil
	// means no own profile and no limit but the agent's own.
	Transcoding *Transcoding `json:"transcoding,omitempty"`

	Routes []Route `json:"routes,omitempty"`

	Pushes []PushTarget `json:"pushes,omitempty"`

	Controls []ChannelControl `json:"controls,omitempty"`

	Fingerprint *Fingerprints   `json:"fingerprint,omitempty"`
	Providers   []ProviderShare `json:"providers,omitempty"`

	SourceProxies *SourceProxies `json:"source_proxies,omitempty"` // MsgSourceProxies

	Version string `json:"version,omitempty"` // MsgAgentUpdate: the release to update to (x.y.z)

	BridgeSeconds *int `json:"bridge_seconds,omitempty"` // MsgPolicy: the bridge (0 is a value: at once)
	// MainVersion (MsgPolicy, #186): the panel's release, so the operator's
	// `iptvos update` on a load balancer knows what to ask its updater for
	// ("": a development build). Optional: an agent that does not know the
	// field ignores it, no protocol version needed.
	MainVersion string `json:"main_version,omitempty"`
	// VODPace (MsgPolicy, protocol 28): films and episodes go out at about
	// watching speed (package pace). An agent that does not know the field
	// sends them as fast as they are read, as before.
	VODPace *VODPace `json:"vod_pace,omitempty"`

	// CertName (MsgCert, protocol 23, #190): the certificate is for this
	// one play address (a DNS name) and is served beside the play
	// certificate to viewers that ask for that name (TLS SNI); empty: the
	// play certificate as before. Main sends named certificates only to
	// agents of 23 (an older agent would take one as its play certificate).
	// A named certificate with empty CertPEM removes that name's.
	CertName string `json:"cert_name,omitempty"`

	Proxy *ProxyConfig `json:"proxy,omitempty"` // MsgProxy

	Pictures *Pictures `json:"pictures,omitempty"` // MsgPictures
	Cards    *Cards    `json:"cards,omitempty"`    // MsgCards

	ReachCheck *ReachCheckRequest `json:"reach_check,omitempty"` // MsgReachCheck
	Logs       *LogsRequest       `json:"logs,omitempty"`        // MsgLogs

	Moved *MainMoved `json:"moved,omitempty"` // MsgMainMoved (protocol 24, #147; moved.go)
}

// VODPace is how fast films go out to viewers (Message.VODPace).
type VODPace struct {
	// Multiple of a film's own bitrate; 0: as fast as the player reads.
	Multiple int `json:"multiple"`
	// Free are the lines that are never paced (restream lines: they are
	// sold to fetch films).
	Free []uint64 `json:"free,omitempty"`
}

// SourceProxies is the proxies a server's sources go out through.
type SourceProxies struct {
	List []SourceProxy `json:"list"`
}

// SourceProxy is one of them. Limited: the operator gave it a connection
// limit, and Conns is what this server may hold of it.
type SourceProxy struct {
	srcproxy.Proxy
	Limited bool `json:"limited,omitempty"`
	Conns   int  `json:"conns,omitempty"`
}

// SourceProxyRequest asks Main for one more connection of a proxy with a
// limit: a source starts here and this server's part is in use
// (POST /lb/v1/source-proxy). IDs is the proxies it may go through, the first
// choice first.
type SourceProxyRequest struct {
	IDs []int64 `json:"ids"`
}

// SourceProxyGrant is Main's answer: this server may hold Conns connections
// of proxy ID from now on. None free: SlotFull.
type SourceProxyGrant struct {
	ID    int64 `json:"id"`
	Conns int   `json:"conns"`
}

// SourceProxyReport is what a server knows about its source proxies: the
// ones sources read through now, and the ones it set aside because they
// failed from there.
type SourceProxyReport struct {
	States []srcproxy.State `json:"states,omitempty"`
}

// ProxyConfig is a server's part in the proxy servers (#191, protocol 23).
type ProxyConfig struct {
	PeerProtocol int               `json:"peer_protocol,omitempty"`
	Pins         map[uint32]string `json:"pins,omitempty"`
	// Peers (a stream server): the proxy servers that forward viewers to
	// it; their link certificates are trusted with ViewerHeader.
	Peers []uint32 `json:"peers,omitempty"`
	// Upstreams (a proxy server): the stream servers it forwards viewers
	// to, with their relay address (mutual TLS, as a relay).
	Upstreams []ProxyUpstream `json:"upstreams,omitempty"`
}

// ProxyUpstream is a stream server behind a proxy server.
type ProxyUpstream struct {
	LB   uint32 `json:"lb"`
	Addr string `json:"addr"` // host:port of its relay listener
}

// ProxyReport is what a proxy server forwarded (protocol 23): the requests
// since its start, those that failed to reach their stream server, and per
// stream server the failures in a row and the last error.
type ProxyReport struct {
	Forwarded uint64         `json:"forwarded"`
	Failed    uint64         `json:"failed"`
	Bytes     int64          `json:"bytes"` // sent to viewers since the start
	Upstreams []ProxyUpState `json:"upstreams,omitempty"`
}

// ProxyUpState is one stream server as its proxy sees it.
type ProxyUpState struct {
	LB        uint32    `json:"lb"`
	Failures  int       `json:"failures"` // forwards in a row that did not reach it
	LastError string    `json:"last_error,omitempty"`
	LastOK    time.Time `json:"last_ok,omitempty"`
}

// ProviderShare is a provider's connections one LB may hold (protocol 12):
// Main splits the provider's max_connections over its LBs by what each
// reports open (Report.Providers). The LB refuses a Direct Stream viewer
// that would need one more; a channel's own source connection is counted,
// not refused.
type ProviderShare struct {
	ID    int64 `json:"id"`
	Conns int   `json:"conns"`
}

// ProviderUse is what an LB holds of a provider (protocol 12): its open
// source connections, Direct of them for Direct Stream viewers.
type ProviderUse struct {
	ID     int64 `json:"id"`
	Conns  int   `json:"conns"`
	Direct int   `json:"direct,omitempty"`
}

// Fingerprints is Main's fingerprint state for one server (protocol 11).
type Fingerprints struct {
	// Key is this server's mark key (fpmark.LBKey of the panel's): it
	// signs the invisible marks of the channels with Channel.Fingerprint.
	// Only over the mutual-TLS link; empty: no marks.
	Key []byte `json:"key,omitempty"`
	// Overlays are the visible fingerprints: a line's viewers of a channel
	// get the channel with the text in the picture (one FFmpeg encode per
	// line and channel, only while the line watches it).
	Overlays []Overlay `json:"overlays,omitempty"`
}

// Overlay is one visible fingerprint (protocol 11).
type Overlay struct {
	Line    uint64 `json:"line"`
	Channel uint64 `json:"channel"`  // Main's channel number
	Text    string `json:"text"`     // at most 60 characters; the agent drops control characters
	Size    string `json:"size"`     // small, medium (default) or large
	Pos     string `json:"position"` // moving (default), top-left, top-right, bottom-left, bottom-right or center
	Opacity int    `json:"opacity"`  // percent, 20–100 (0: 80)
	Period  int    `json:"period"`   // seconds between two appearances, 10–600 (0: 12)
	Visible int    `json:"visible"`  // seconds the text stays in each period, 3–7 (0: 5)
}

// Channel controls (protocol 7).
const (
	// ControlStart starts the channel now as a viewer would; with nobody
	// watching it stops again after the idle time.
	ControlStart = "start"
	// ControlStop stops the channel now; its viewers' connections end. Main
	// also takes it out of the channel list so nobody starts it again.
	ControlStop = "stop"
	// ControlRestart connects to the channel's sources again (the primary
	// first, breakers closed) while its viewers stay; a channel that is not
	// running is started.
	ControlRestart = "restart"
	// ControlYield stops the channel when nobody watches or records it, before
	// its idle time is over: another channel needs its provider connection. An
	// agent before protocol 27 does nothing.
	ControlYield = "yield"
)

// ChannelControl is one of Main's channel controls (MsgControl).
type ChannelControl struct {
	Channel string `json:"channel"` // the agent's channel id
	Action  string `json:"action"`  // ControlStart, ControlStop, ControlRestart or ControlYield
}

// Route roles.
const (
	RoleSeed  = "seed"  // the LB reads the provider (the source node; in multi mode every LB of the channel)
	RoleRelay = "relay" // the LB reads the channel from its parent LB
)

// Route is a channel's place in the seed tree for one LB, as Main planned
// it (internal/engine/seed).
type Route struct {
	Channel string `json:"channel"` // the agent's channel id
	Role    string `json:"role"`    // RoleSeed or RoleRelay
	// ParentLB and ParentAddr name the LB a relay reads from: its link id
	// (checked against its certificate) and host:port of its relay listener.
	ParentLB   uint32 `json:"parent_lb,omitempty"`
	ParentAddr string `json:"parent_addr,omitempty"`
	// Token is the fencing token of the channel's source lease: it goes up
	// whenever another LB becomes the channel's source.
	Token uint64 `json:"token"`
	// Fallback (protocol 21, #188): a relay whose parent cannot be reached
	// may read the channel's provider sources itself until Main's next plan
	// for the channel, while Main is connected. Main sets it only when the
	// provider has a connection to spare for it. False: it waits for the
	// parent, as before.
	Fallback bool `json:"fallback,omitempty"`
}

// RelayHop is a relay connection to a parent LB as the child reports it
// (protocol 4): Main counts the hop's failures (seed.HopHealth).
type RelayHop struct {
	Channel   string `json:"channel"`
	ParentLB  uint32 `json:"parent_lb"`
	Connected bool   `json:"connected"`
	Failures  int    `json:"failures"` // relay attempts in a row that brought no data
	// Unreachable counts the attempts in a row that did not reach the
	// parent at all (TCP or TLS failed): the hop's own health, apart from
	// a parent that is reached but has nothing to send (its source is down).
	Unreachable int    `json:"unreachable,omitempty"`
	RTTMillis   int64  `json:"rtt_ms,omitempty"`
	LastError   string `json:"last_error,omitempty"`
	// Fallback (protocol 21, #188): the parent could not be reached and the
	// channel reads its provider sources here until Main's next plan.
	Fallback bool `json:"fallback,omitempty"`
}

// Channel is a live channel an LB runs, as Main configures it. Channels
// start on a viewer's demand as always; the list only says what exists.
type Channel struct {
	ID         string   `json:"id"`  // the agent's channel id: letters, digits, '-' and '_'
	Num        uint64   `json:"num"` // Main's channel number (tokens name it)
	Sources    []Source `json:"sources"`
	AllStreams bool     `json:"all_streams,omitempty"`

	// Recording (protocol 5): Main sets them only for the channel's
	// timeshift server; zero values: not recorded here.
	Record        bool   `json:"record,omitempty"`
	TimeshiftDays int    `json:"timeshift_days,omitempty"` // retention, 1–365
	MinuteDelay   int    `json:"minute_delay,omitempty"`   // live plays this many minutes behind (needs Record)
	DelayFallback string `json:"delay_fallback,omitempty"` // "live" (default) or "stop"
	// A planned recording on a channel without catch-up (protocol 28):
	// RecordMinutes is how long the recording is kept, instead of
	// TimeshiftDays (which Main still sets, to 1); RecordYields: the control
	// `yield` pauses the recording, so a viewer's channel gets its provider
	// connection.
	RecordMinutes int  `json:"record_minutes,omitempty"`
	RecordYields  bool `json:"record_yields,omitempty"`

	// The channel settings of the 2.0 plan §8 (protocol 10, #102). Zero
	// values do what an agent before them did; Main sends the panel's
	// defaults (Generate PTS on, FPS restart on at 85 %, probesize 512000).
	GenPTS        bool   `json:"gen_pts,omitempty"`         // FFmpeg sources: -fflags +genpts
	NativeFrames  bool   `json:"native_frames,omitempty"`   // FFmpeg sources: read at the native frame rate (-re)
	Probesize     int    `json:"probesize,omitempty"`       // FFmpeg sources: -probesize in bytes (0: FFmpeg's own)
	DirectSource  bool   `json:"direct_source,omitempty"`   // the first source's packets pass unchanged: no normalizer, no backups, MPEG-TS only
	DirectStream  bool   `json:"direct_stream,omitempty"`   // every viewer gets the first source's bytes through the LB: no channel, no backups, MPEG-TS only
	FPSRestart    bool   `json:"fps_restart,omitempty"`     // a source whose frame rate drops below FPSThreshold is reconnected
	FPSThreshold  int    `json:"fps_threshold,omitempty"`   // percent of the nominal frame rate (0: 85)
	AutoRestart   string `json:"auto_restart,omitempty"`    // "HH:MM" in the server's local time: the channel restarts daily ("": never)
	LLOD          string `json:"llod,omitempty"`            // low latency on demand: "" off, "v2" (FFmpeg sources) or "v3" (the Go readers)
	RestartOnEdit bool   `json:"restart_on_edit,omitempty"` // a running channel restarts at once on a change; off: at its next start

	// Transcode (protocol 28): the channel's picture becomes H.264 of at most
	// this height ("1080p", "720p", "480p") and its sound AAC on the server
	// that reads the source ("": passed as they are, as an older agent does).
	// Any other name is an own profile of the message's Transcoding.
	Transcode string `json:"transcode,omitempty"`

	// KeepRunning (protocol 28): the server starts the channel and keeps it
	// running without a viewer. Main sets it for the channel's source server
	// only, and only while the channel is to run. However the channel ends, the
	// server starts it again, and no yield stops it. An older agent starts it
	// on demand.
	KeepRunning bool `json:"keep_running,omitempty"`

	// Ingest (protocol 28): the channel's first source is the operator's own
	// encoder (URL "ingest:srt" or "ingest:rtmp"), and this is what the
	// encoder must show. Main sends it to the channel's home server only, and
	// only to an agent whose report has Ingest; on every other server the
	// source fails at once and the next one plays.
	Ingest *Ingest `json:"ingest,omitempty"`

	// Fingerprint (protocol 11, #108): every viewer's output carries the
	// invisible mark of its line (signed with Fingerprint.Key).
	Fingerprint bool `json:"fingerprint,omitempty"`

	// Race: when the main source sends nothing at a start, the first backup
	// is opened beside it. Main sets it only where a second connection
	// breaks no provider's limit; an older agent leaves it alone.
	Race bool `json:"race,omitempty"`
	// LeavePoor: a source whose picture stands still or whose sound is gone
	// is left for a better one. Main sets it under the same conditions, for
	// all of the channel's sources.
	LeavePoor bool `json:"leave_poor,omitempty"`
	// StartBuffer (protocol 28): a new viewer of the running channel begins
	// at a keyframe this many seconds behind live and gets them at once; -1:
	// automatic (the agent's value, by player). 0, and
	// an older agent: the newest keyframe as before.
	StartBuffer int `json:"start_buffer,omitempty"`
	// Qualities (protocol 28): the lower qualities its HLS output offers
	// beside the channel as it comes, by their profiles (built-in ones, or
	// own ones of Message.Transcoding). QualitiesReady: they run as long as
	// the channel does. An older agent offers the channel as it comes.
	Qualities      []string `json:"qualities,omitempty"`
	QualitiesReady bool     `json:"qualities_ready,omitempty"`
}

// Transcoding is what a server needs to convert channels beyond the
// built-in profiles (MsgChannels, protocol 28).
type Transcoding struct {
	Profiles []TranscodeProfile `json:"profiles,omitempty"` // those its channels name
	// MaxChannels: conversions at once (0: no limit of its own). MaxCPU: the
	// percent of the processor they may take together (0: the agent's 80).
	// Beyond them a channel is passed on as it is, and says so.
	MaxChannels int `json:"max_channels,omitempty"`
	MaxCPU      int `json:"max_cpu,omitempty"`
}

// TranscodeProfile is an own profile: numbers and words of short lists only
// (ffsrc.Profile checks them again), never an argument for FFmpeg.
type TranscodeProfile struct {
	ID            string         `json:"id"`                       // what Channel.Transcode names
	Codec         string         `json:"codec,omitempty"`          // "h264" ("" too) or "hevc"
	Height        int            `json:"height,omitempty"`         // at most; 0: the source's
	FPS           int            `json:"fps,omitempty"`            // 0: the source's
	Quality       int            `json:"quality,omitempty"`        // 16 (best) to 35; 0: 23
	MaxKbps       int            `json:"max_kbps"`                 // the picture's highest bit rate
	Keyframe      int            `json:"keyframe,omitempty"`       // seconds; 0: 2
	Deinterlace   bool           `json:"deinterlace,omitempty"`    // interlaced pictures become progressive
	AudioCodec    string         `json:"audio_codec,omitempty"`    // "aac" ("" too), "mp2", "ac3"
	AudioKbps     int            `json:"audio_kbps,omitempty"`     // 0: 160
	AudioChannels int            `json:"audio_channels,omitempty"` // 1, 2, 6; 0: 2
	Normalize     bool           `json:"normalize,omitempty"`      // even out the loudness
	Hardware      string         `json:"hardware,omitempty"`       // "" the card if there is one, "card" the same and told when not, "cpu"
	Logo          *TranscodeLogo `json:"logo,omitempty"`
}

// TranscodeLogo is a picture put on a converted channel's.
type TranscodeLogo struct {
	PNG     []byte `json:"png"`     // written by the panel's own encoder, at most 512 pixels a side
	Corner  string `json:"corner"`  // "tl", "tr", "bl", "br"
	Size    int    `json:"size"`    // percent of the picture's width
	Margin  int    `json:"margin"`  // percent of the picture's width
	Opacity int    `json:"opacity"` // percent
}

// Ingest is what a channel's own encoder must show (source.Ingest).
type Ingest struct {
	Key        string   `json:"key"`                  // SRT: the streamid; RTMP: the stream key
	Passphrase string   `json:"passphrase,omitempty"` // SRT: encrypts the stream ("": not encrypted)
	LatencyMS  int      `json:"latency_ms,omitempty"` // SRT: the receive latency (0: the server's default)
	Allow      []string `json:"allow,omitempty"`      // only senders from these addresses or networks (empty: all)
}

// IngestReport is a server's ingest (Report.Ingest).
type IngestReport struct {
	SRTPort  int `json:"srt_port,omitempty"`  // UDP: where encoders send SRT to
	RTMPPort int `json:"rtmp_port,omitempty"` // TCP: and RTMP
	// Errors: per protocol ("srt", "rtmp") why its port does not listen
	// though a channel needs it.
	Errors   map[string]string `json:"errors,omitempty"`
	Channels []IngestState     `json:"channels,omitempty"`
	// Refused: the last attempt with a key that is no channel's.
	Refused *IngestRefusal `json:"refused,omitempty"`
}

// IngestState is a channel's encoder as its home server sees it.
type IngestState struct {
	Channel   string     `json:"channel"`
	Receiving bool       `json:"receiving,omitempty"`
	Since     *time.Time `json:"since,omitempty"` // Receiving: since when
	Addr      string     `json:"addr,omitempty"`  // the encoder's IP address
	Bps       int64      `json:"bps,omitempty"`
	Tracks    *Tracks    `json:"tracks,omitempty"` // what it sends (nil: not known yet)
	// SRT: the round trip, the packets lost on the way and those of them
	// that did not come again in time.
	RTTMS   int    `json:"rtt_ms,omitempty"`
	Lost    uint64 `json:"lost,omitempty"`
	Dropped uint64 `json:"dropped,omitempty"`
	// Refused: the last refused attempt with this channel's key.
	Refused *IngestRefusal `json:"refused,omitempty"`
}

// IngestRefusal is a refused attempt of an encoder. Why: "key" (no channel
// has it), "passphrase", "address" (not among the allowed), "busy" (the
// channel's encoder is sending) or "stream" (not a live stream the server
// reads). The sender was not told.
type IngestRefusal struct {
	At    time.Time `json:"at"`
	Addr  string    `json:"addr"`
	Proto string    `json:"proto"`
	Why   string    `json:"why"`
}

// PushTarget is a place a channel is sent to.
type PushTarget struct {
	ID      int64  `json:"id"`
	Channel string `json:"channel"`
	URL     string `json:"url"` // rtmp or rtmps, with the stream key
}

// PushLinkless is how long an agent goes on with its pushes without a word
// from Main; then it ends them until Main names them again. Main gives them to
// another server only PushMove after it lost the one that had them: a
// platform takes one sender per stream key.
const (
	PushLinkless = 20 * time.Second
	PushMove     = 45 * time.Second
)

// States of a push (PushState.State).
const (
	PushStarting = "starting"
	PushSending  = "sending"
	PushFailed   = "failed" // Error says why; it is tried again
)

// PushState is how a push does.
type PushState struct {
	ID      int64     `json:"id"`
	Channel string    `json:"channel"`
	State   string    `json:"state"`
	Since   time.Time `json:"since"`
	Error   string    `json:"error,omitempty"` // without the stream key
	Bytes   int64     `json:"bytes,omitempty"` // sent since it was set up here
}

// Source is one of a channel's sources, in order (the first is the primary).
type Source struct {
	URL       string `json:"url"`
	UserAgent string `json:"user_agent,omitempty"`
	// Proxy (protocol 26): the HTTP proxy its provider is read through,
	// http://[user:pass@]host:port. For HTTP(S) sources only.
	Proxy string `json:"proxy,omitempty"`
	// Via (protocol 28): the proxies its provider is read through, by
	// their ids in MsgSourceProxies: one, or a group with failover. An
	// agent that knows it goes by it and not by Proxy; Proxy is sent
	// beside it when a single HTTP proxy says the same for an agent that
	// does not.
	Via     *srcproxy.Route   `json:"via,omitempty"`
	Cookie  string            `json:"cookie,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	// Playout (protocol 8) is the file list of a "playout:" source: a 24/7
	// channel made of files of the server's VOD library.
	Playout *Playout `json:"playout,omitempty"`
	// HLSMaxBandwidth (protocol 9) picks the variant of an HLS master
	// playlist: the highest at or below it (bits/s); 0: the highest.
	HLSMaxBandwidth int64 `json:"hls_max_bandwidth,omitempty"`
	// Provider (protocol 12) is the panel's provider the source belongs to
	// (0: none): its connections count against that provider's limit.
	Provider int64 `json:"provider,omitempty"`
	// Pool (protocol 14, #119): the provider's connections come from
	// Main's account pool. Before it opens the source the agent asks Main
	// for a slot (Client.Slot) and opens the URL of the account Main
	// gives; with no slot the source is not opened.
	Pool bool `json:"pool,omitempty"`
}

// VODSourceRequest asks Main where a remote title comes from (protocol 26,
// POST /lb/v1/vod-source), for a viewer whose session this LB holds.
type VODSourceRequest struct {
	Channel uint64 `json:"channel"` // VODChannel(num) of the viewer's token
	Nonce   uint64 `json:"nonce"`   // of the token the session was opened with
	Session string `json:"session"`
}

// VODSource is Main's answer: where the title comes from. When the title's
// provider has a connection limit the answer is a slot of its account pool
// too (Holder; Source.URL carries the account's login): the LB lists it in
// Report.Slots while it reads the title, and gives it back like a channel's.
type VODSource struct {
	vodremote.Source
	Holder   string `json:"holder,omitempty"`
	Provider int64  `json:"provider,omitempty"`
	Account  int64  `json:"account,omitempty"`
	// DurationMS (protocol 28): the title's length when Main knows it; the
	// server paces the title by it (Message.VODPace).
	DurationMS int64 `json:"duration_ms,omitempty"`
}

// SlotRequest asks Main for a provider connection (protocol 14, POST
// /lb/v1/slot). Holder names what holds it on this LB: a channel's source
// connection ("<channel>/<provider>") or a Direct Stream viewer
// ("<channel>/<provider>/<session>"). A request for a holder Main already
// counts gets the same account again. Release gives the holder's
// connection back.
type SlotRequest struct {
	Nonce    uint64 `json:"nonce,omitempty"`
	Holder   string `json:"holder"`
	Channel  string `json:"channel"`
	Provider int64  `json:"provider"`
	URL      string `json:"url,omitempty"` // the source as Main sent it (Source.URL)
	Release  bool   `json:"release,omitempty"`
}

// SlotGrant is Main's answer to a granted SlotRequest: the source's URL
// with the credentials of the account that holds the connection. It
// carries credentials: never logged, never in a report.
type SlotGrant struct {
	Account int64  `json:"account"` // 0: the provider's own line
	URL     string `json:"url"`
}

// SlotFull is the status of a refused slot request: every account of the
// provider is full (Main's body says so in plain words).
const SlotFull = 409

// SlotHeld is a provider connection an LB holds from Main's pool
// (protocol 14), in its report: Main frees the slots an LB no longer
// reports.
type SlotHeld struct {
	Holder   string `json:"holder"`
	Provider int64  `json:"provider"`
	Account  int64  `json:"account"`
	// Idle: a title's connection nobody reads now, kept for its player's
	// next request (protocol 26): Main may give it to the viewer's next film.
	// The server asks Main before it uses the connection again. Never set for
	// an HLS title: its player pauses between two segments.
	Idle bool `json:"idle,omitempty"`
}

// Playout is a 24/7 channel's file list (source.Playout).
type Playout struct {
	Epoch time.Time     `json:"epoch,omitzero"` // the loop's start: a start begins where the loop is now
	Files []PlayoutFile `json:"files"`
	// Zone (protocol 28): files have fixed times (At), in this time zone.
	Zone string `json:"zone,omitempty"`
	// Lead (protocol 28) is what was on air when the list changed: it plays
	// to its end, and the list begins after it. With fixed times the first
	// file without one is then number From. Main sets both only for agents
	// of protocol 28.
	Lead *PlayoutLead `json:"lead,omitempty"`
	From int          `json:"from,omitempty"`
}

// PlayoutLead is a file that plays once, from Start until Until.
type PlayoutLead struct {
	PlayoutFile
	Start time.Time `json:"start"`
	Until time.Time `json:"until"`
}

// PlayoutFile is one file of a playout list.
type PlayoutFile struct {
	VOD        string `json:"vod,omitempty"`  // the file id in the server's VOD library
	Path       string `json:"path,omitempty"` // under the agent's playout root (config-file channels)
	DurationMS int64  `json:"duration_ms,omitempty"`
	// At is its fixed time of day ("20:15") and Days the days of the week
	// (bit 0: Monday; 0: every day), package timetable.
	At   string `json:"at,omitempty"`
	Days uint8  `json:"days,omitempty"`
	// Next: of the files with this fixed time it is the first one's turn.
	Next bool `json:"next,omitempty"`
	// Copy (protocol 28): the file's prepared copy of this name plays, not
	// the file (VODCopy.Key). Audio (protocol 28): the audio tracks that
	// play, in this order (0: the file's first); empty: the first one. Main
	// sets them only for agents of protocol 28.
	Copy  string `json:"copy,omitempty"`
	Audio []int  `json:"audio,omitempty"`
}

// VOD tells an LB (or a VOD node) about VOD files. A VOD viewer token and
// its LB session name the file as the channel VODChannel(num), so a
// token for a channel never opens a file and the other way round; the
// sessions count against the line like live ones.
type VOD struct {
	Full    bool      `json:"full,omitempty"` // Files replaces the list; else they are added or updated
	Files   []VODFile `json:"files,omitempty"`
	Removed []string  `json:"removed,omitempty"`
	// Lines maps a line to its VOD mode, "direct" (also when absent) or
	// "variant" (old devices); LinesFull replaces the map.
	Lines     map[uint64]string `json:"lines,omitempty"`
	LinesFull bool              `json:"lines_full,omitempty"`
	// Popular lists file ids, most watched first: a home node makes the
	// variants of the first ones in advance.
	Popular []string `json:"popular,omitempty"`
}

// VODChannel is the channel number tokens and sessions use for VOD file
// num (the top bit set: never a live channel).
func VODChannel(num uint64) uint64 { return num | 1<<63 }

// VODFile is one ready file.
type VODFile struct {
	ID           string `json:"id"`
	Num          uint64 `json:"num"`
	Size         int64  `json:"size"`
	ETag         string `json:"etag"`
	NeedsVariant bool   `json:"needs_variant,omitempty"`
	Pinned       bool   `json:"pinned,omitempty"`
	HLS          bool   `json:"hls,omitempty"`
	// WantMedia (protocol 26): Main does not know the file's video, audio and
	// subtitles yet; its home node reports them (Report.VODMedia).
	WantMedia bool        `json:"want_media,omitempty"`
	Origins   []VODOrigin `json:"origins"` // home node first, then mirrors
	// SubsRev (protocol 28) names the set of subtitles Main added to the file
	// after its import ("": none); SubsURL is where its home node reads them
	// (VODSubs, Main's link port with the link certificate).
	SubsRev string `json:"subs_rev,omitempty"`
	SubsURL string `json:"subs_url,omitempty"`
	// SubsAsk: Main does not know that the home node has the set SubsRev
	// names; it says which one it has (Report.VODSubs).
	SubsAsk bool `json:"subs_ask,omitempty"`
	// DurationMS (protocol 28): the file's length; with Size its bitrate,
	// which it is paced by (Message.VODPace).
	DurationMS int64 `json:"duration_ms,omitempty"`
}

// VODSubs are the subtitles Main added to a file (VODFile.SubsURL).
type VODSubs struct {
	Rev       string   `json:"rev"`
	Subtitles []VODSub `json:"subtitles"`
}

// VODSub is one of them, as WebVTT. Key names its files on the servers.
type VODSub struct {
	Key      string `json:"key"`
	Language string `json:"language,omitempty"` // ISO 639-2
	Forced   bool   `json:"forced,omitempty"`
	VTT      string `json:"vtt"`
}

// VODSubsState is the set of added subtitles a home node has taken for one
// of its files ("": none), Report.VODSubs.
type VODSubsState struct {
	ID  string `json:"id"`
	Rev string `json:"rev,omitempty"`
}

// VODOrigin is a node that holds a file, reached over the LBs' mutual TLS.
type VODOrigin struct {
	LB   uint32 `json:"lb"`
	Addr string `json:"addr"` // host:port of its origin listener
}

// VODAlarm is a VOD request no node could serve.
type VODAlarm struct {
	Key     string    `json:"key"`
	At      time.Time `json:"at"`
	Error   string    `json:"error"`
	Origins int       `json:"origins"`
}

// VODReady is a file this node imported that Main has not listed yet.
type VODReady struct {
	ID           string  `json:"id"`
	Kind         string  `json:"kind,omitempty"`
	Name         string  `json:"name"`
	Size         int64   `json:"size"`
	ETag         string  `json:"etag"`
	Duration     float64 `json:"duration"`
	NeedsVariant bool    `json:"needs_variant,omitempty"`
	HLS          bool    `json:"hls,omitempty"`
	// Folder (protocol 28): the panel's Watch Folder that found the file
	// (VODWatchFolder.ID); 0: a folder of the server's config, or none.
	// FolderKey is that folder's key as the server had it when it found the
	// file: a folder of another key is another folder, whatever its number
	// (a panel restored from a backup, a server joined to another panel).
	// The server names a folder only while it still has it under this key
	// and the file's path is in it.
	Folder    int64  `json:"folder,omitempty"`
	FolderKey string `json:"folder_key,omitempty"`
	// FolderDir (protocol 28): the directory the file lies in below that
	// folder, '/'-separated; "": in the folder itself, or an agent that
	// does not say.
	FolderDir string `json:"folder_dir,omitempty"`
}

// VODMedia is what a home node found in one of its files (protocol 26): of
// the file as it is delivered, with the subtitles that were made for it.
type VODMedia struct {
	ID    string     `json:"id"`
	Probe *ffx.Probe `json:"probe"`
}

// VODImport is one request of Main to a VOD home node (MsgVODImport).
type VODImport struct {
	Ref  string `json:"ref"`            // Main's name for the import (also when it is retried or forgotten)
	Kind string `json:"kind,omitempty"` // "movie" or "series"
	// URL is where the file is downloaded from (http or https; Main's own
	// link address with the link certificates); Path a file on the server,
	// under one of its Watch Folders, or such a folder below them (a
	// movie's largest video file; of a series the first, the others listed
	// in VODImportState.Files).
	// Name is the file name to keep for a download ("" the URL's).
	URL  string `json:"url,omitempty"`
	Path string `json:"path,omitempty"`
	Name string `json:"name,omitempty"`
	// Origin: URL is another LB's origin address (/vod-origin/v1/<file id>
	// on its relay listener), fetched with the link certificate and only
	// that LB's certificate accepted: a new home node copies a file from a
	// node that has it (VODStatus.Moves says the node can).
	Origin uint32 `json:"origin,omitempty"`
	// Largest: a folder (Path) gives its largest video file only, also for
	// a series (one episode).
	Largest bool `json:"largest,omitempty"`
	// MaxBytes is the largest file Main takes (0: the node's own limit); a
	// larger download stops with VODErrTooBig.
	MaxBytes int64 `json:"max_bytes,omitempty"`
	// Retry imports a failed one again; Forget drops the request (a running
	// download stops; a downloaded source file is removed, the library's
	// file stays). Delete removes library file Ref (a file id) with its
	// derivatives.
	Retry  bool `json:"retry,omitempty"`
	Forget bool `json:"forget,omitempty"`
	Delete bool `json:"delete,omitempty"`
	// Check checks library file Ref again at once (VODStatus.Checks says
	// the node can).
	Check bool `json:"check,omitempty"`
	// Record (protocol 28): the file is a part of a channel's recording on
	// this server, instead of URL and Path.
	Record *VODRecord `json:"record,omitempty"`
}

// VODRecord is a part of a channel's recording that becomes a library file.
type VODRecord struct {
	Channel string `json:"channel"` // Channel.ID
	Num     uint64 `json:"num"`     // Channel.Num: finds the recording of a channel the server no longer carries
	From    int64  `json:"from"`    // unix ms
	To      int64  `json:"to"`
	// Partial (a planned recording): what there is of the time is kept, also
	// when its start or a part in between is missing.
	Partial bool `json:"partial,omitempty"`
}

// VODStatus is a server's VOD part in its report: what it can do, its
// library's disk, its import queue and Main's import requests.
type VODStatus struct {
	Library  bool  `json:"library,omitempty"`  // imports files (a home node)
	Cache    bool  `json:"cache,omitempty"`    // a pull-through cache (mirror, LB)
	Capacity int64 `json:"capacity,omitempty"` // bytes of the library's disk
	Free     int64 `json:"free,omitempty"`
	// Queue: the import's files that are not ready (waiting, running,
	// failed, duplicates), oldest first, at most 200.
	Queue   []VODJob         `json:"queue,omitempty"`
	Imports []VODImportState `json:"imports,omitempty"`
	// Error: VOD is configured but could not start (the config or its
	// directories); NoFFmpeg: the library's imports wait for FFmpeg;
	// PinsTooBig: pinned files larger than the cache, never fetched (#71).
	Error      string   `json:"error,omitempty"`
	NoFFmpeg   bool     `json:"no_ffmpeg,omitempty"`
	PinsTooBig []string `json:"pins_too_big,omitempty"`
	// Moves: the library takes imports from another LB (VODImport.Origin),
	// so Main may make it a file's new home.
	Moves bool `json:"moves,omitempty"`
	// Checks: the node checks its library's files (vod/check.go), so Faults
	// is every file with something wrong, at most 500 (FaultsMore: there
	// are others). LibraryGone: the library's disk is away (not mounted, or
	// it answers with errors): its files are then not reported as missing,
	// and nothing is imported or deleted until it is back.
	Checks      bool       `json:"checks,omitempty"`
	Faults      []VODFault `json:"faults,omitempty"`
	FaultsMore  bool       `json:"faults_more,omitempty"`
	LibraryGone bool       `json:"library_gone,omitempty"`
	// CatchupFirst: imports wait, because the catch-up recordings on the
	// same disk are being deleted for space already.
	CatchupFirst bool `json:"catchup_first,omitempty"`
	// Checked: the files checked because Main asked (VODImport.Check), the
	// newest last, at most 100 and since the node's start: Faults has the
	// result of their check. nil: an older agent, which does not say so.
	Checked []string `json:"checked"`
	// Watch (protocol 28): the server's Watch Folders. nil: an older agent,
	// or no library; Main then offers none of MsgVODWatch.
	Watch *VODWatch `json:"watch,omitempty"`
	// Copies (protocol 28): the prepared copies Main asked for that are not
	// ready, and the ready ones Main does not know yet. nil: an older agent,
	// or no library; Main then sends no MsgVODCopies and plays only files.
	Copies *VODCopyReport `json:"copies,omitempty"`
}

// VODCopies is the whole list of prepared copies a server keeps (MsgVODCopies).
type VODCopies struct {
	Copies []VODCopy `json:"copies"`
}

// VODCopy is a copy of a library file in a 24/7 channel's format, made once
// in the background and never while it plays. What is in it follows from its
// key alone, so the same key is the same copy for every channel.
type VODCopy struct {
	File string `json:"file"` // the library file's id
	Key  string `json:"key"`  // its name among the file's copies (source.CopyKey)
	// Video and Audio are the codecs it has ("h264", "aac" …): a stream
	// that has them already is copied, another one is encoded. Audio "":
	// no sound.
	Video string `json:"video"`
	Audio string `json:"audio,omitempty"`
	// Tracks are the file's audio tracks it carries, in this order.
	Tracks []int `json:"tracks,omitempty"`
	// Have: Main knows it as ready; the server reports it only when it is
	// not (VODCopyReport).
	Have bool `json:"have,omitempty"`
}

// VODCopyReport is the state of the copies Main asked for.
type VODCopyReport struct {
	// States: the copies that are not ready, those Main takes for ready
	// first, at most 200; and the ready ones Main does not have yet.
	States []VODCopyState `json:"states,omitempty"`
	// Used is what the copies take on the disk, Limit what they may; both 0
	// until the server has looked.
	Used  int64 `json:"used,omitempty"`
	Limit int64 `json:"limit,omitempty"`
}

// VODCopyState is one of them.
type VODCopyState struct {
	File  string `json:"file"`
	Key   string `json:"key"`
	State string `json:"state"` // queued | building | ready | failed | no_room (Limit is reached)
	// Percent of a copy being made; Size and DurationMS of a ready one;
	// Error of a failed one (it is tried again later).
	Percent    int    `json:"percent,omitempty"`
	Size       int64  `json:"size,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Error      string `json:"error,omitempty"`
}

// VODWatchOrder is what Main asks of a server's Watch Folders (MsgVODWatch).
type VODWatchOrder struct {
	// Set: Folders is every Watch Folder the panel manages on this server
	// and replaces the list before (the server keeps it over a restart).
	// The folders of the server's own config are not in it and go on.
	Set     bool             `json:"set,omitempty"`
	Folders []VODWatchFolder `json:"folders,omitempty"`
	// Scan: folders to scan now. List: the directories below a path.
	Scan []VODWatchScan `json:"scan,omitempty"`
	List *VODWatchList  `json:"list,omitempty"`
	// Names: Main does not have the file names of a result the server holds
	// back (VODWatchResult.Held): the next reports carry them again.
	Names bool `json:"names,omitempty"`
}

// VODWatchFolder is a Watch Folder the panel manages. The server checks Path
// itself (VODWatchState.Refused) and never creates, changes or deletes
// anything in it.
type VODWatchFolder struct {
	ID   int64  `json:"id"` // the panel's, > 0
	Path string `json:"path"`
	Kind string `json:"kind"` // "movie" or "series"
	Off  bool   `json:"off,omitempty"`
	// Key: a random name the panel gave the folder when it made it. The
	// server keeps it with what it found there (VODReady.FolderKey).
	Key string `json:"key,omitempty"`
}

// VODWatchScan asks for one scan of a folder now. Dry: nothing is imported,
// the result (VODWatchState.Dry) lists what would be. Ref comes back in the
// result.
type VODWatchScan struct {
	Folder int64  `json:"folder"` // VODWatchState.ID
	Dry    bool   `json:"dry,omitempty"`
	Ref    string `json:"ref,omitempty"`
}

// VODWatchList asks for the directories below Path ("": the allowed roots).
type VODWatchList struct {
	Ref  string `json:"ref"`
	Path string `json:"path,omitempty"`
}

// VODWatch is the Watch Folders of a server in its report.
type VODWatch struct {
	// Roots: the directories the panel may name Watch Folders in (the
	// server's config; none: the panel can add no folder here).
	Roots   []string        `json:"roots,omitempty"`
	Folders []VODWatchState `json:"folders,omitempty"`
	// Every: seconds between two scans.
	Every int `json:"every,omitempty"`
	// Listings: the answers to the last VODWatchList requests (each by its
	// Ref, for half a minute).
	Listings []VODWatchListing `json:"listings,omitempty"`
}

// VODWatchState is one Watch Folder as the server has it.
type VODWatchState struct {
	// ID: the panel's (VODWatchFolder.ID); below 0: a folder of the server's
	// config, which the panel does not manage.
	ID   int64  `json:"id"`
	Path string `json:"path"`
	Kind string `json:"kind"`
	Off  bool   `json:"off,omitempty"`
	Key  string `json:"key,omitempty"` // VODWatchFolder.Key
	// Refused: why the server does not scan a folder of the panel
	// (VODWatchErr*); Detail in the system's words.
	Refused  string `json:"refused,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Scanning bool   `json:"scanning,omitempty"`
	// Last: the last scan; Dry: the last dry run.
	Last *VODWatchResult `json:"last,omitempty"`
	Dry  *VODWatchResult `json:"dry,omitempty"`
}

// Why a Watch Folder is refused or a scan of it failed; Main words them.
const (
	VODWatchErrPath     = "path"    // not an absolute, clean path
	VODWatchErrOutside  = "outside" // not below an allowed root (also through a link)
	VODWatchErrSystem   = "system"  // a system directory, or one of the server's own
	VODWatchErrOverlap  = "overlap" // the same as, in or above another Watch Folder
	VODWatchErrMissing  = "missing" // not there (a drive that is not mounted)
	VODWatchErrDenied   = "denied"  // no permission to read it
	VODWatchErrNotDir   = "not_dir" // not a directory
	VODWatchErrLibrary  = "library" // the library's disk is away: nothing is taken in
	VODWatchErrUnread   = "unreadable"
	VODWatchErrCanceled = "stopped" // the server stopped before the scan was over
)

// Why a scan left a file out; Main words them.
const (
	VODWatchSkipWriting   = "writing" // still being written: new or changed since the look before, or a partial download
	VODWatchSkipUnread    = "unreadable"
	VODWatchSkipUnknown   = "unknown"   // not a video file the import knows
	VODWatchSkipDeleted   = "deleted"   // imported before and deleted in the panel
	VODWatchSkipDuplicate = "duplicate" // the same content as a file of the library
	VODWatchSkipFailed    = "failed"    // its import failed: tried again from the panel's list
	VODWatchSkipLink      = "link"      // a link or a special file: not followed
	VODWatchSkipLater     = "later"     // complete, and taken by the next pass: a scan takes so many at a time
)

// VODWatchResult is one scan of a Watch Folder. A scan never removes a file
// or a title: a folder that is empty or gone only finds nothing.
type VODWatchResult struct {
	Ref   string    `json:"ref,omitempty"`
	At    time.Time `json:"at"`
	Ms    int64     `json:"ms"`
	Found int       `json:"found"` // video files seen
	New   int       `json:"new"`   // taken in (a dry run: would be)
	Known int       `json:"known"` // imported before, or in the import now
	// Skipped: files left out, by reason (VODWatchSkip*).
	Skipped map[string]int `json:"skipped,omitempty"`
	// Files: the new files, then the skipped ones, at most 200 (More:
	// there are others), their paths below the folder.
	Files []VODWatchFile `json:"files,omitempty"`
	More  bool           `json:"more,omitempty"`
	// Held: the result has file names that are not in this report (they
	// were in the reports after the scan; Main keeps them, or asks with
	// VODWatchOrder.Names).
	Held bool `json:"held,omitempty"`
	// Error: the folder could not be scanned (VODWatchErr*).
	Error  string `json:"error,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Emptied: the folder had video files and has none now (said for a day).
	Emptied bool `json:"emptied,omitempty"`
}

// VODWatchFile is a file of a scan: new (Reason ""), or skipped.
type VODWatchFile struct {
	Name   string `json:"name"`
	Reason string `json:"reason,omitempty"`
}

// VODWatchListing is the directories below a path: names only, no files,
// no hidden ones, no links, at most 200.
type VODWatchListing struct {
	Ref   string   `json:"ref"`
	Path  string   `json:"path,omitempty"`
	Dirs  []string `json:"dirs,omitempty"`
	More  bool     `json:"more,omitempty"`
	Error string   `json:"error,omitempty"` // VODWatchErr*
}

// Reasons of a VODFault; Main words them.
const (
	VODFaultMissing    = "missing"    // the file is not there any more
	VODFaultUnreadable = "unreadable" // it cannot be read (Detail: the system's words)
	VODFaultChanged    = "changed"    // not what was imported: another size or content
	VODFaultShort      = "short"      // much shorter than its source said (Detail: "<seconds>/<seconds>")
	VODFaultNoVideo    = "no_video"   // no picture in it
	VODFaultDamaged    = "damaged"    // broken data inside (Detail: FFmpeg's words)
)

// VODFault is a file of a library with something wrong.
type VODFault struct {
	ID     string    `json:"id"`
	Reason string    `json:"reason"`
	Detail string    `json:"detail,omitempty"`
	Since  time.Time `json:"since"`
}

// Import errors Main words itself: a VODImportState's Error starts with
// one, then ": " and the detail (#71).
const (
	VODErrTooBig  = "too_big"      // larger than MaxBytes (or the node's own limit)
	VODErrNoSpace = "no_space"     // the node's disk has no room for it
	VODErrGone    = "library_gone" // the library's disk is away
)

// VODJob is a file in a node's import queue.
type VODJob struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind,omitempty"`
	Stage       string `json:"stage"`
	Running     bool   `json:"running,omitempty"`
	Error       string `json:"error,omitempty"`
	DuplicateOf string `json:"duplicate_of,omitempty"`
}

// VODImportState is how far one of Main's import requests is.
type VODImportState struct {
	Ref   string `json:"ref"`
	State string `json:"state"`           // "downloading", "queued" (in the import: Job), "failed"
	Job   string `json:"job,omitempty"`   // the import job (its file id once ready)
	Bytes int64  `json:"bytes,omitempty"` // downloaded so far
	Error string `json:"error,omitempty"`
	// Files: the video files of a folder import (Path a folder), their
	// paths below it; Job is the first's, Main imports the others with
	// requests of their own.
	Files []string `json:"files,omitempty"`
}

// SessionClose asks an LB to end a session at a time.
type SessionClose struct {
	Session string    `json:"session"`
	At      time.Time `json:"at"`
	// Nonce (protocol 27, Session is empty): the session opened with this
	// token; Main has not seen it in a report yet.
	Nonce uint64 `json:"nonce,omitempty"`
}

// ReportSession is an open session as an LB reports it.
type ReportSession struct {
	Nonce   uint64    `json:"nonce,omitempty"`
	Session string    `json:"session"`
	Line    uint64    `json:"line"`
	Channel uint64    `json:"channel"`
	Started time.Time `json:"started"`
	IP      string    `json:"ip,omitempty"` // the viewer's address (protocol 3): Main lets a reconnect from it in
	// Protocol 7 (#82): the panel's connection list.
	Bytes     int64  `json:"bytes,omitempty"`      // sent to the viewer so far
	UserAgent string `json:"user_agent,omitempty"` // of the request that opened or last continued it
	// Protocol 26. Idle: its player reads nothing now (more than the pause
	// between two segments). Peer: the address it plays from when that is
	// not IP (a viewer with both address families).
	Idle bool   `json:"idle,omitempty"`
	Peer string `json:"peer,omitempty"`
	// Archive: it plays the channel's recording (catch-up), which goes on
	// when the channel is stopped. Additive; Main also knows it from the token
	// it issued, so an agent that does not say it (2.0.4) works as well.
	Archive bool `json:"archive,omitempty"`
	// QuietMS (protocol 27): how long ago its player asked last (live HLS).
	// Main tells by it which channel of an address was left, before Idle does.
	QuietMS int64 `json:"quiet_ms,omitempty"`
	// Away (protocol 28): that is longer than a player that watches pauses
	// between two pieces of this channel (AwayAfter). An older agent does not
	// say it; Main goes by QuietMS then.
	Away bool `json:"away,omitempty"`
	// Skips: how often its connection was too slow for the channel, so that it
	// lost a piece (MPEG-TS, since the connection began). Additive.
	Skips int `json:"skips,omitempty"`
	// Size (protocol 28): the size of the title it plays when only the
	// server knows it (a title of a playlist, from its source's answer).
	// With Bytes, Main sees how much of a title a line fetched.
	Size int64 `json:"size,omitempty"`
	// Parts (protocol 28): which of the 64 equal parts of its title's file
	// went out to it, one bit each (FileParts). Bytes counts a part read
	// twice twice; this does not. 0 for HLS and from an older agent.
	Parts uint64 `json:"parts,omitempty"`
	// How well the viewer's connection keeps up, as the server sees it
	// (protocol 28, additive; an older agent sends none and the panel judges
	// by Skips alone). LagMS: how far behind the channel's newest data its
	// player reads (MPEG-TS: what waits for it in the channel's buffer; HLS:
	// the age of the segment it asked for last). StartMS (MPEG-TS): how far
	// behind its connection began, the seconds a new viewer gets at once;
	// that much is no fault of its line. NeedBytes (MPEG-TS): what the
	// channel's output had for it since its connection began, to compare
	// Bytes with: the output, not what the source sends, of which a part is
	// left out. Late and Missed (HLS, since the session began): segments it
	// asked for when newer ones were long there, and segments it left out or
	// asked for after they were gone.
	LagMS     int64 `json:"lag_ms,omitempty"`
	StartMS   int64 `json:"start_ms,omitempty"`
	NeedBytes int64 `json:"need_bytes,omitempty"`
	Late      int   `json:"late,omitempty"`
	Missed    int   `json:"missed,omitempty"`
	// Quality (protocol 28): the lower quality its player fetched last (a
	// profile's key); "": the channel as it comes.
	Quality string `json:"quality,omitempty"`
}

// AwayAfter is how long a live HLS player may ask for nothing while it
// watches a channel whose longest piece takes target seconds: it asks for the
// playlist once a piece, and a slow connection takes as long for the piece.
func AwayAfter(target int) time.Duration {
	return max(12*time.Second, 2*time.Duration(target)*time.Second)
}

// FileParts is the bits of the 64 equal parts of a file of size bytes that
// n bytes from offset off lie in (0: the size or the place is not known).
func FileParts(size, off, n int64) uint64 {
	if size <= 0 || off < 0 || n <= 0 || off >= size {
		return 0
	}
	if size > 1<<56 { // off*64 would not fit
		return 0
	}
	first, last := off*64/size, min(off+n-1, size-1)*64/size
	if last-first == 63 {
		return ^uint64(0)
	}
	return (uint64(1)<<(last-first+1) - 1) << first
}

// Overshare is a viewer admitted over the share while Main was away. Only
// agents before protocol 21 send it (K-251 removed line logins without Main).
type Overshare struct {
	Line    uint64 `json:"line"`
	Outage  uint64 `json:"outage"`
	Session string `json:"session"`
}

// Report is what an LB sends every few seconds (LB → Main).
type Report struct {
	LB              uint32          `json:"lb"`
	At              time.Time       `json:"at"`
	AgentVersion    string          `json:"agent_version"`
	Protocol        int             `json:"protocol,omitempty"` // ProtocolVersion of the agent (compat.go); absent: 1
	Draining        bool            `json:"draining,omitempty"` // the agent takes no new viewers (drain before a restart)
	ChannelsRunning int             `json:"channels_running"`
	Viewers         int             `json:"viewers"`
	Sessions        []ReportSession `json:"sessions"`
	Overshares      []Overshare     `json:"overshares,omitempty"`
	VODAlarms       []VODAlarm      `json:"vod_alarms,omitempty"`
	VODReady        []VODReady      `json:"vod_ready,omitempty"`
	VODMedia        []VODMedia      `json:"vod_media,omitempty"` // protocol 26
	VODSubs         []VODSubsState  `json:"vod_subs,omitempty"`  // protocol 28: added subtitles this home node has taken (VODFile.SubsAsk)
	Relays          []RelayHop      `json:"relays,omitempty"`    // protocol 4: this LB's hops to its parents
	VOD             *VODStatus      `json:"vod,omitempty"`       // nil: VOD is off on this server
	Record          *RecordReport   `json:"record,omitempty"`    // protocol 5: the recording disk and recorders (nil: nothing recorded here)
	Pushes          []PushState     `json:"pushes,omitempty"`    // protocol 28
	// Proxied: the agent serves viewers behind a reverse proxy on its
	// server (main.proxy_listen: Caddy on the panel's own server, #69), so
	// Main sends it viewers at the panel's address. Additive.
	Proxied bool `json:"proxied,omitempty"`

	// Protocol 6 (#73): the dashboard and the process view. An older agent
	// sends none of them; Main shows "–" for it (Protocol < 6).
	ChannelStates []ChannelState `json:"channel_states,omitempty"` // the started channels (a channel not in it is idle)
	// Protocol 28: the server has no room for a channel that does not run
	// there yet; KeptFull: for one without a viewer (Channel.KeepRunning).
	Full      bool           `json:"full,omitempty"`
	KeptFull  bool           `json:"kept_full,omitempty"`
	Processes []ProcessState `json:"processes,omitempty"` // the agent and its worker processes
	InBps     int64          `json:"in_bps,omitempty"`    // live sources read, bits per second (since the last report)
	OutBps    int64          `json:"out_bps,omitempty"`   // live data sent to viewers, bits per second

	// Protocol 12 (#114): the provider connections open on this LB (a
	// provider with none is left out).
	Providers []ProviderUse `json:"providers,omitempty"`
	// Protocol 14 (#119): the provider connections this LB holds from
	// Main's account pool.
	Slots []SlotHeld `json:"slots,omitempty"`
	// Protocol 11 (#108): the visible fingerprints that run or wait here.
	Overlays []OverlayState `json:"overlays,omitempty"`
	// Protocol 17 (#143): the server's own load (the Servers page's CPU,
	// RAM, network and uptime columns); nil: not measured (an older agent,
	// or a system without /proc).
	Host *HostLoad `json:"host,omitempty"`
	// Protocol 20 (#181, #182): the agent's own update (nil: no updater
	// on this server, so Main cannot update it by itself) and the
	// certificate it serves on its TLS port (nil: none).
	Update *UpdateStatus `json:"update,omitempty"`
	Cert   *CertInfo     `json:"cert,omitempty"`
	// Protocol 23 (#190, #191): the certificates it serves for single play
	// addresses (CertName), and what it forwarded as a proxy server (nil:
	// not a proxy).
	NamedCerts []CertInfo   `json:"named_certs,omitempty"`
	Proxy      *ProxyReport `json:"proxy,omitempty"`
	// Pictures: the agent can make live pictures (MsgPictures): it knows the
	// message and its FFmpeg is there. Additive.
	Pictures bool `json:"pictures,omitempty"`
	// Cards: the agent knows MsgCards; what it made of the shows it was asked
	// for (nil: an agent before it). Additive.
	Cards *CardReport `json:"cards,omitempty"`
	// SourceProxies (protocol 28): the agent reads sources through the
	// operator's proxies (MsgSourceProxies, Source.Via), and what it knows
	// about them. nil: it does not, and gets neither.
	SourceProxies *SourceProxyReport `json:"source_proxies,omitempty"`
	// ReachCheck: the agent answers MsgReachCheck. Additive.
	ReachCheck bool `json:"reach_check,omitempty"`
	// Arrivals: the viewer tokens that were shown to the server in the last
	// seconds (the same one in several reports), so that Main sees which of
	// the viewers it sent never came. TellsArrivals: the agent reports them;
	// of an older one Main cannot tell. Additive.
	TellsArrivals bool      `json:"tells_arrivals,omitempty"`
	Arrivals      []Arrival `json:"arrivals,omitempty"`
	// Logs: the agent keeps its last log lines and answers MsgLogs. Additive.
	Logs bool `json:"logs,omitempty"`
	// Ingest (protocol 28): the agent takes own encoders (Channel.Ingest):
	// its ports and what the encoders do. nil: it does not know them.
	Ingest *IngestReport `json:"ingest,omitempty"`
	// Transcode (protocol 28): what the server can convert with and what its
	// conversions take (nil: an agent before it).
	Transcode *TranscodeReport `json:"transcode,omitempty"`
}

// Cards is what Main asks of one server now (MsgCards): each show once. The
// card is a picture Main drew; no text of it reaches the server.
type Cards struct {
	// Max: variants of channels that may be encoded at once on this server
	// (0: the agent's own 2).
	Max int `json:"max,omitempty"`
	// Pictures: the PNGs the shows name, by name.
	Pictures map[string][]byte `json:"pictures,omitempty"`
	Shows    []CardShow        `json:"shows,omitempty"`
	// Clips: cards to have ready as short films for channels no variant can be
	// made of; the address of a viewer that starts the channel names the
	// picture (card=<name>) and it is played before the channel.
	Clips []CardClip `json:"clips,omitempty"`
	// Stop: shows to end now (their ids); their viewers go back to the channel.
	Stop []uint64 `json:"stop,omitempty"`
}

// CardClip is a card as a film in a channel's format.
type CardClip struct {
	Channel uint64 `json:"channel"`
	Picture string `json:"picture"` // a name in Cards.Pictures: lower-case letters and digits
}

// CardShow is one card on one channel for the lines named, all at the same
// time: one variant of the channel serves them all.
type CardShow struct {
	ID       uint64   `json:"id"`      // Main's number of the show: its result names it
	Channel  uint64   `json:"channel"` // the channel's number
	Lines    []uint64 `json:"lines"`
	Picture  string   `json:"picture"`  // a name in Cards.Pictures
	Position string   `json:"position"` // card.Positions
	Seconds  int      `json:"seconds"`  // 5–30
}

// States of a show (CardResult.State).
const (
	CardShown  = "shown"  // Lines saw it
	CardBusy   = "busy"   // the server has no room for a variant now: try later
	CardUnfit  = "unfit"  // the channel cannot have a variant here (Reason: card.Unfit…)
	CardFailed = "failed" // the variant failed (Reason: FFmpeg's last line)
	CardNobody = "nobody" // none of the lines watched the channel when it was ready
)

// CardReport is a server's cards (Report.Cards).
type CardReport struct {
	Can     bool         `json:"can,omitempty"`     // its FFmpeg is there
	Running int          `json:"running,omitempty"` // variants being encoded now
	Results []CardResult `json:"results,omitempty"` // of the shows that ended in the last minute
	Clips   []CardClip   `json:"clips,omitempty"`   // the films that are ready
}

// CardResult is what became of a show.
type CardResult struct {
	ID     uint64   `json:"id"`
	State  string   `json:"state"`
	Reason string   `json:"reason,omitempty"`
	Lines  []uint64 `json:"lines,omitempty"`   // those that saw the card
	CPUMs  int64    `json:"cpu_ms,omitempty"`  // processor time of the variant
	LateMs int64    `json:"late_ms,omitempty"` // how far the variant was behind the channel
}

// TranscodeReport is a server's conversion of channels (protocol 28).
type TranscodeReport struct {
	Detected bool            `json:"detected,omitempty"` // the cards were looked for (false: the look is still running)
	Cards    []TranscodeCard `json:"cards,omitempty"`    // none: the server has no graphics card
	Running  int             `json:"running,omitempty"`  // channels being converted now
	// Qualities: lower qualities made beside channels now (ChannelState.Qualities)
	Qualities int     `json:"qualities,omitempty"`
	PassedOn  int     `json:"passed_on,omitempty"`
	CPUPct    float64 `json:"cpu_pct,omitempty"` // 0–100 of all cores: what the conversions take
}

// TranscodeCard is one way of encoding on the server's graphics card, found
// by a short real encode when the agent started.
type TranscodeCard struct {
	Kind   string   `json:"kind"`             // "nvenc", "qsv" or "vaapi"
	Name   string   `json:"name,omitempty"`   // the card
	Driver string   `json:"driver,omitempty"` // its driver
	Codecs []string `json:"codecs,omitempty"` // "h264", "hevc": what it encoded
	Why    string   `json:"why,omitempty"`    // it cannot be used, because …
	// MaxSessions: encodes the driver takes at once (0: no limit found).
	// InUse: this agent's now. Sessions, LoadPct: the driver's count of all
	// programs' and the card's load (nil: the driver does not say).
	MaxSessions int  `json:"max_sessions,omitempty"`
	InUse       int  `json:"in_use,omitempty"`
	Sessions    *int `json:"sessions,omitempty"`
	LoadPct     *int `json:"load_pct,omitempty"`
}

// Notes of a channel's conversion (ChannelTranscode.Note).
const (
	TranscodeNoCard     = "no_card"     // its profile wants a card, the server has none that can: the processor converts
	TranscodeCardFull   = "card_full"   // every session of the card is taken: the processor converts
	TranscodeCardFailed = "card_failed" // the card's encoder failed: the processor converts
	TranscodeLimit      = "limit"       // the server's limit is reached: passed on as it is
	TranscodeFailed     = "failed"      // the conversion failed: passed on as it is
)

// ChannelTranscode is a running channel's conversion (protocol 28).
type ChannelTranscode struct {
	Encoder string  `json:"encoder,omitempty"` // "cpu", a card's kind, "": passed on as it is
	Note    string  `json:"note,omitempty"`    // why it does not run as its profile says
	Detail  string  `json:"detail,omitempty"`  // FFmpeg's last line (card_failed, failed)
	CPUPct  float64 `json:"cpu_pct,omitempty"` // 0–100 of all cores
}

// Why a lower quality is not offered, beside TranscodeLimit and
// TranscodeFailed (ChannelRendition.Note).
const (
	QualitySlow       = "slow"        // the server makes it more slowly than it plays
	QualityNotSmaller = "not_smaller" // the channel's own picture is not larger
	QualityNoPicture  = "no_picture"  // the channel has no picture
	QualityKeyframes  = "keyframes"   // the channel's picture has no point where a quality's segments can begin
	QualitySpace      = "space"       // the segments' directory has no room beside the channel's own ones
)

// ChannelRendition is a lower quality of a running channel (protocol 28).
type ChannelRendition struct {
	Key     string  `json:"key"`          // its profile's
	On      bool    `json:"on,omitempty"` // it is offered
	Width   int     `json:"width,omitempty"`
	Height  int     `json:"height,omitempty"`
	Kbps    int     `json:"kbps,omitempty"`    // with the sound, as measured (0: not yet)
	Encoder string  `json:"encoder,omitempty"` // "cpu" or a card's kind
	Note    string  `json:"note,omitempty"`    // why it is not offered, or runs on the processor
	Detail  string  `json:"detail,omitempty"`  // FFmpeg's last line
	CPUPct  float64 `json:"cpu_pct,omitempty"` // 0–100 of all cores
}

// Arrival is a viewer token that came to the server.
type Arrival struct {
	Nonce uint64 `json:"n"`
	MS    int64  `json:"ms,omitempty"` // since Main issued it, by the server's clock (0: not known)
}

// Update states of an agent (UpdateStatus.State).
const (
	UpdateIdle      = "idle"      // nothing asked, or the result was read
	UpdateRequested = "requested" // the request waits for the updater
	UpdateRunning   = "running"   // the updater downloads and installs
	UpdateDone      = "done"      // the version is installed (or was already)
	UpdateFailed    = "failed"    // see Code and Error
)

// UpdateRestartCode is the updater's exit code when the update would make
// viewers reconnect (the agent's service must restart: new storage or a new
// group); the operator updates it by hand then (Servers › Update agent).
const UpdateRestartCode = 50

// UpdateStatus is the agent's self update (protocol 20, MsgAgentUpdate).
type UpdateStatus struct {
	State   string    `json:"state"`
	Version string    `json:"version,omitempty"` // the version asked for
	Code    int       `json:"code,omitempty"`    // the updater's exit code (lbinstall.sh)
	Error   string    `json:"error,omitempty"`   // its last line, at most 300 characters
	At      time.Time `json:"at,omitempty"`      // when the updater wrote its result
}

// CertInfo is the certificate an agent serves on its TLS port (protocol 20).
type CertInfo struct {
	Names     []string  `json:"names,omitempty"` // DNS names and IP addresses it names (at most 20)
	Issuer    string    `json:"issuer,omitempty"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
}

// HostLoad is the load of the server an agent runs on (protocol 17): the
// whole machine, not the agent alone.
type HostLoad struct {
	CPUPct    float64 `json:"cpu_pct"`     // 0–100 of all cores, since the last report
	Cores     int     `json:"cores"`       // CPU cores
	MemUsed   uint64  `json:"mem_used"`    // bytes in use (total minus available)
	MemTotal  uint64  `json:"mem_total"`   // bytes
	UptimeS   int64   `json:"uptime_s"`    // seconds since the server booted
	NetInBps  int64   `json:"net_in_bps"`  // bits per second received on its network interfaces (loopback left out)
	NetOutBps int64   `json:"net_out_bps"` // bits per second sent
	// Protocol 18 (#145): the server page's disks and addresses. An older
	// agent sends none: the panel shows "–".
	Disks []HostDisk `json:"disks,omitempty"` // its local disks (one per device), at most MaxHostDisks
	Addrs []string   `json:"addrs,omitempty"` // its network interfaces' addresses (loopback and link-local left out), at most MaxHostAddrs
	// Protocol 22 (#189): the link speed in Mbit/s of the network card its
	// default route leaves through (a bond: its own speed, else its members' sum); 0:
	// unknown (a virtual card that names none, or an older agent).
	NICMbps int `json:"nic_mbps,omitempty"`
	// Still protocol 22, additive (#189 review): the interface the card's
	// bytes are counted on (a bond itself, a bridge's physical port, a
	// VLAN's parent; "": unknown, an older agent) and its rates in bit/s.
	// NetIn/OutBps sum every interface, so a bond and its members, a
	// bridge and its port count twice: the 95 % gate and the network bar
	// use these. NICVirtual: the speed is a virtual card's (a VM's virtio,
	// vmxnet3, emulated e1000, a veth or tap), not the uplink's.
	NICIf      string `json:"nic_if,omitempty"`
	NICInBps   int64  `json:"nic_in_bps,omitempty"`
	NICOutBps  int64  `json:"nic_out_bps,omitempty"`
	NICVirtual bool   `json:"nic_virtual,omitempty"`
}

// HostDisk is one disk (file system) of the server (protocol 18).
type HostDisk struct {
	Mount string `json:"mount"` // where it is mounted ("/", "/srv" …)
	Total uint64 `json:"total"` // bytes
	Used  uint64 `json:"used"`  // bytes not available (total minus what an ordinary process may still use)
}

// The most disks and addresses a report carries.
const (
	MaxHostDisks = 16
	MaxHostAddrs = 16
)

// Overlay states in a report (protocol 11).
const (
	OverlayRunning = "running" // the encode runs: the line's viewers see the text
	OverlayRefused = "refused" // the line watches, but the server's limit of encodes is reached
	OverlayFailed  = "failed"  // FFmpeg failed (Error); the line's viewers got the channel without the text
)

// OverlayState is a visible fingerprint whose line watches its channel on
// this server.
type OverlayState struct {
	Line    uint64 `json:"line"`
	Channel uint64 `json:"channel"`
	State   string `json:"state"`
	Viewers int    `json:"viewers"`
	Error   string `json:"error,omitempty"`
}

// Channel states in a report (protocol 6).
const (
	ChannelRunning  = "running"  // a source plays
	ChannelStarting = "starting" // started, no source plays yet and none failed
	ChannelDown     = "down"     // started, no source plays and they failed
)

// Reasons of a down channel (protocol 6).
const (
	ReasonSourceFailed = "source_failed" // its sources fail (refused, no data, stalled)
	ReasonBreakerOpen  = "breaker_open"  // every source's breaker is open: the agent waits before it tries again
	ReasonServerFull   = "server_full"   // protocol 28: to be kept running (Channel.KeepRunning), and the server has no room to start it
)

// ChannelState is a started channel in a report (protocol 6).
type ChannelState struct {
	ID            string `json:"id"`
	State         string `json:"state"`            // ChannelRunning, ChannelStarting or ChannelDown
	Reason        string `json:"reason,omitempty"` // ChannelDown: Reason…
	Viewers       int    `json:"viewers"`
	Source        int    `json:"source"`  // the source that plays (0 the primary, n the n-th backup); -1 none
	Sources       int    `json:"sources"` // how many it has
	UptimeSeconds int64  `json:"uptime_s"`
	Restarts24h   int    `json:"restarts_24h"` // source failures (the channel reconnected or switched) in the last 24 h
	InBps         int64  `json:"in_bps"`
	OutBps        int64  `json:"out_bps"`
	WorkerPID     int    `json:"worker_pid,omitempty"` // the worker process reading its source (0: the agent itself)
	LastFailure   string `json:"last_failure,omitempty"`

	// Protocol 7 (#82): the panel's start history, stream health and
	// channel editor.
	Failures     uint64  `json:"failures,omitempty"`      // source failures since the channel started (with UptimeSeconds a new start shows)
	FailedSource int     `json:"failed_source,omitempty"` // the source of LastFailure (0 the primary)
	Tracks       *Tracks `json:"tracks,omitempty"`        // its output's streams as the agent probed them (nil: not yet)

	// Protocol 16 (#131): what the output's bitstream shows (nil: no
	// problem, or an agent before 16).
	Quality *ChannelQuality `json:"quality,omitempty"`

	// Protocol 28: the server converts the channel (Channel.Transcode) more
	// slowly than it plays.
	TranscodeSlow bool `json:"transcode_slow,omitempty"`
	// Transcode: how it is converted here (nil: it is not, or another server
	// converts it).
	Transcode *ChannelTranscode `json:"transcode,omitempty"`
	// Qualities: its lower qualities here (Channel.Qualities), while somebody
	// watches it over HLS or they are to be always ready.
	Qualities []ChannelRendition `json:"qualities,omitempty"`

	// Protocol 28: the playing source's packets were damaged often enough in
	// the last minute to tell (nil: they were not, or an older agent).
	Input *ChannelInput `json:"input,omitempty"`

	// Protocol 27: how long the first picture took when the channel was
	// started (0: none yet, a Direct Source, or an older agent).
	FirstPictureMS int64 `json:"first_picture_ms,omitempty"`
}

// ChannelQuality is a running channel's quality problems (protocol 16),
// read from its output without decoding (internal/engine/channel/quality.go).
type ChannelQuality struct {
	Frozen  bool `json:"frozen,omitempty"`   // the picture does not change
	NoAudio bool `json:"no_audio,omitempty"` // no audio stream, or the audio stopped
	Silent  bool `json:"silent,omitempty"`   // AAC audio that carries silence
	Loops   int  `json:"loops,omitempty"`    // loops (timestamp jumps, repeated content) in the last 10 min
}

// ChannelInput is what was wrong with the packets of a channel's playing
// source in the last minute, as its reader counted them before they were
// passed on (internal/engine/channel/input.go). It is sent from three errored
// seconds on: a healthy source never has one.
type ChannelInput struct {
	Seconds   int    `json:"seconds"`             // seconds of the last 60 in which a packet was damaged or missing
	Lost      uint64 `json:"lost,omitempty"`      // gaps in the continuity counters: packets that never came
	Dropped   uint64 `json:"dropped,omitempty"`   // packets left out because they were damaged
	Flagged   uint64 `json:"flagged,omitempty"`   // packets the source itself marked as broken
	Realigned uint64 `json:"realigned,omitempty"` // times the packet grid was lost and found again
}

// Tracks are the streams of a channel's output (protocol 7): codecs by
// FFmpeg's names, the video's size and frame rate, audio channels and
// languages (internal/engine/probe).
type Tracks struct {
	Video     *VideoTrack     `json:"video,omitempty"`
	Audio     []AudioTrack    `json:"audio,omitempty"`
	Subtitles []SubtitleTrack `json:"subtitles,omitempty"`
}

// VideoTrack is a channel's video.
type VideoTrack struct {
	Codec   string  `json:"codec"`
	Width   int     `json:"width,omitempty"`
	Height  int     `json:"height,omitempty"`
	FPS     float64 `json:"fps,omitempty"`
	Profile string  `json:"profile,omitempty"`
}

// AudioTrack is one of a channel's audio streams.
type AudioTrack struct {
	Codec      string `json:"codec"`
	Language   string `json:"language,omitempty"`
	Channels   int    `json:"channels,omitempty"`
	SampleRate int    `json:"sample_rate,omitempty"`
}

// SubtitleTrack is a subtitle or teletext stream the output carries.
type SubtitleTrack struct {
	Codec    string `json:"codec"`
	Language string `json:"language,omitempty"`
}

// ProcessState is a process of the agent in a report (protocol 6).
type ProcessState struct {
	PID      int    `json:"pid"`
	Kind     string `json:"kind"`                // "agent" or "worker"
	RSSBytes int64  `json:"rss_bytes,omitempty"` // resident memory (0: not measurable on this system)
	Channels int    `json:"channels"`            // a worker: the channels it reads; the agent: those it reads itself
	Sessions int    `json:"sessions,omitempty"`  // a worker's source connections
}

// RecordReport is an LB's recording as Main needs it for alarms (protocol 5).
type RecordReport struct {
	// Disk is the recording disk's level: "ok", "warn" (85 %), "prune"
	// (92 %: the oldest catch-up is deleted), "stop" (97 % or below the
	// floor: recording stopped); "" without a recording directory.
	Disk     string          `json:"disk,omitempty"`
	UsedPct  float64         `json:"used_pct,omitempty"`
	Free     uint64          `json:"free_bytes,omitempty"`
	DiskErr  string          `json:"disk_error,omitempty"`
	Channels []RecordChannel `json:"channels,omitempty"`
	// Archives (#31, additive) is every archive on the LB that holds
	// recordings, also of channels no longer recorded there (the recording
	// moved): Main sends catch-up of a range to the server that holds it.
	// An agent without it serves only the channels it records.
	Archives []RecordArchive `json:"archives,omitempty"`
}

// RecordArchive is the span one archive holds (unix ms).
type RecordArchive struct {
	Channel   string `json:"channel"`
	First     int64  `json:"first"`
	Last      int64  `json:"last"`
	Recording bool   `json:"recording,omitempty"` // the channel is recorded there now
}

// RecordChannel is one channel this LB records or delays.
type RecordChannel struct {
	Channel string    `json:"channel"`
	State   string    `json:"state"` // "recording", "starting", "waiting: …", "stopped: …", "error: …"
	Since   time.Time `json:"since"` // when the state began
	// DelayFallbacks counts delayed requests the recording could not serve
	// (they played live or were refused) since the agent started.
	DelayFallbacks uint64 `json:"delay_fallbacks,omitempty"`
}

// Pong answers a ping (protocol 19, #156): POST /lb/v1/pong.
type Pong struct {
	Seq uint64 `json:"seq"`
}
