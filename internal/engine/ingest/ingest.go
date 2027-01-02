// Package ingest receives channels from the operator's own encoders: an
// encoder (OBS, a hardware encoder, FFmpeg) sends its stream to this server
// over SRT (srt.go) or RTMP (rtmp.go), and the stream is the source of a
// channel (source.IsIngest).
//
// Each protocol has one listening port for all channels, open only while a
// channel uses it. The channels are told apart by their key (SRT: the
// streamid, RTMP: the stream key). A sender with a wrong key, a wrong
// passphrase or from an address the channel does not allow is refused with
// the same answer whatever was wrong, and what was wrong is kept for the
// operator (Status). A channel has one encoder at a time.
//
// What an encoder sends is read as far as somebody needs it: until its
// streams are known, and while a reader is attached (Run). Nothing is kept
// for a channel nobody plays.
package ingest

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Protocols.
const (
	SRT  = "srt"
	RTMP = "rtmp"
)

// The default ports.
const (
	DefaultSRTListen  = ":8890"
	DefaultRTMPListen = ":1935"
)

// Limits that hold before a sender has shown a key.
// handshakeTime is how long a connection has from its first byte to the
// accepted key (a variable for tests).
var handshakeTime = 10 * time.Second

const (
	maxPending   = 256 // senders without an accepted key, per protocol; when full the oldest goes
	maxPerAddr   = 8   // of them from one address; when full its oldest goes
	maxRefused   = 20  // refused attempts of an address in refuseWindow; the rest is refused unseen
	refuseWindow = time.Minute
	maxAddrs     = 8192 // addresses remembered for the limits; when full one of the least bad goes
	// An address whose key was accepted in the last goodFor has places of
	// its own among the pending, which strangers cannot take.
	goodFor     = time.Hour
	goodPending = 32
	// refusals written to the log in a refuseWindow; the rest is counted
	maxRefusedLogged = 30
)

// quietTakeover: an encoder that has sent nothing for this long gives way to
// a new one with the channel's key (a connection that died without a word);
// one that sends keeps the channel.
const quietTakeover = 2 * time.Second

// nothingOut: a reader that gets nothing for this long is told so although
// the encoder sends: what comes cannot be written (a codec this server does
// not take, pictures without a keyframe), and the backups must have their
// turn. Longer than the ten seconds encoders leave between keyframes (a
// variable for tests).
var nothingOut = 15 * time.Second

// Config is the agent's "ingest" block.
type Config struct {
	SRTListen  string `json:"srt_listen"`  // UDP; default ":8890"
	RTMPListen string `json:"rtmp_listen"` // TCP; default ":1935"
}

// Entry is a channel that takes an encoder.
type Entry struct {
	Channel string
	Proto   string // SRT or RTMP
	source.Ingest
}

// Why a sender was refused (Refusal.Why). The sender is not told.
const (
	WhyKey        = "key"        // no channel has this key
	WhyPassphrase = "passphrase" // SRT: wrong or missing passphrase, or an encryption this server does not read
	WhyAddress    = "address"    // not in the channel's allowed addresses
	WhyBusy       = "busy"       // the channel's encoder is sending
	WhyStream     = "stream"     // not a live stream this server reads
)

// Refusal is a refused attempt.
type Refusal struct {
	At    time.Time
	Addr  string // the sender's IP address
	Proto string
	Why   string
}

// State is a channel's encoder as it is now.
type State struct {
	Channel   string
	Proto     string
	Receiving bool
	Since     time.Time // Receiving: since when
	Addr      string    // the encoder's IP address
	Bps       int64
	Tracks    probe.Result
	// SRT: the round trip, and packets that were lost on the way and those
	// of them that did not come again in time.
	RTTMS   int
	Lost    uint64
	Dropped uint64
	Refused *Refusal // the last refused attempt for this channel (a known key)
}

// Status is what the server's ingest does.
type Status struct {
	Listen   map[string]string // per protocol in use: the listening address
	Errors   map[string]string // per protocol in use: why it does not listen
	Channels []State
	Refused  *Refusal // the last attempt with a key no channel has
}

// Server is a server's ingest.
type Server struct {
	cfg Config
	log *slog.Logger
	// OnPublish is called when a channel's encoder was let in. Set it before
	// Set.
	OnPublish func(channel string)

	mu      sync.Mutex
	byKey   map[string]*chanState // proto + " " + key
	byChan  map[string]*chanState
	refused *Refusal
	logFrom time.Time // the log's window of refusals, and how many it has
	logged  int
	lis     map[string]listener
	errs    map[string]string
	closed  bool
	paused  bool                // Pause: no port is opened
	ports   map[string]*os.File // open ports to go on with (handoff.go)
	settled bool                // what is left of ports is not needed
	wake    chan struct{}
	done    chan struct{}

	lim limiter
}

type listener interface {
	addr() string
	file() (*os.File, error) // a copy of the port
	close()
}

type chanState struct {
	Entry
	allow   []netip.Prefix
	pub     *publisher
	refused *Refusal
}

// New returns a server's ingest; it listens once Set names a channel.
func New(cfg Config, log *slog.Logger) *Server {
	if cfg.SRTListen == "" {
		cfg.SRTListen = DefaultSRTListen
	}
	if cfg.RTMPListen == "" {
		cfg.RTMPListen = DefaultRTMPListen
	}
	s := &Server{cfg: cfg, log: log, byKey: map[string]*chanState{}, byChan: map[string]*chanState{},
		lis: map[string]listener{}, errs: map[string]string{}, wake: make(chan struct{}, 1), done: make(chan struct{})}
	go s.listenLoop()
	return s
}

// Set replaces the channels that take an encoder. An encoder whose channel
// is gone or has another key, passphrase, protocol or address list is cut
// off at once; a port no channel uses is closed.
func (s *Server) Set(list []Entry) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	byKey, byChan := map[string]*chanState{}, map[string]*chanState{}
	var cut []*publisher
	for _, e := range list {
		if e.Proto != SRT && e.Proto != RTMP || e.Validate() != nil || byKey[e.Proto+" "+e.Key] != nil || byChan[e.Channel] != nil {
			s.log.Warn("ingest: channel left out (bad settings, or its key is another channel's)", "channel", e.Channel)
			continue
		}
		c := &chanState{Entry: e}
		for _, a := range e.Allow {
			p, _ := source.ParseAllow(a)
			c.allow = append(c.allow, p)
		}
		if old := s.byChan[e.Channel]; old != nil {
			c.refused = old.refused
			if old.pub != nil && sameAccess(old.Entry, e) && old.pub.allowed(c.allow) {
				c.pub = old.pub
			}
		}
		byKey[e.Proto+" "+e.Key], byChan[e.Channel] = c, c
	}
	for id, old := range s.byChan {
		if c := byChan[id]; old.pub != nil && (c == nil || c.pub != old.pub) {
			cut = append(cut, old.pub)
		}
	}
	s.byKey, s.byChan = byKey, byChan
	s.mu.Unlock()
	for _, p := range cut {
		s.log.Info("ingest: the encoder was cut off (the channel or its key changed)", "channel", p.channel)
		p.end()
	}
	s.kick()
}

// sameAccess: an encoder let in by a may stay under b (the latency is the
// connection's own until it connects again).
func sameAccess(a, b Entry) bool {
	return a.Proto == b.Proto && a.Key == b.Key && a.Passphrase == b.Passphrase
}

func (s *Server) kick() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// listenLoop opens the ports the channels use and closes the others. A port
// that cannot be opened (in use: an agent that is being replaced still has
// it) is tried again.
func (s *Server) listenLoop() {
	defer close(s.done)
	retry := time.NewTimer(time.Hour)
	defer retry.Stop()
	for {
		s.mu.Lock()
		if s.closed {
			old := s.lis
			s.lis = map[string]listener{}
			s.dropPorts()
			s.mu.Unlock()
			for _, l := range old {
				l.close()
			}
			return
		}
		if s.paused {
			s.mu.Unlock()
			<-s.wake
			continue
		}
		var shut []listener
		want := map[string]bool{}
		for _, c := range s.byChan {
			want[c.Proto] = true
		}
		again := false
		for _, proto := range []string{SRT, RTMP} {
			l := s.lis[proto]
			switch {
			case !want[proto]:
				if l != nil {
					shut = append(shut, l)
					delete(s.lis, proto)
					s.log.Info("ingest: port closed, no channel uses it", "protocol", proto)
				}
				delete(s.errs, proto)
			case l == nil:
				l, err := s.listen(proto)
				if err != nil {
					if s.errs[proto] == "" {
						s.log.Warn("ingest: the port cannot be opened, trying again", "protocol", proto, "err", err)
					}
					s.errs[proto], again = err.Error(), true
					continue
				}
				s.lis[proto] = l
				delete(s.errs, proto)
				s.log.Info("ingest: listening", "protocol", proto, "addr", l.addr())
			}
		}
		if s.settled {
			s.dropPorts()
		}
		s.mu.Unlock()
		for _, l := range shut {
			l.close()
		}
		if again {
			retry.Reset(2 * time.Second)
		}
		select {
		case <-s.wake:
		case <-retry.C:
		}
	}
}

// Close ends every encoder and closes the ports.
func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	var pubs []*publisher
	for _, c := range s.byChan {
		if c.pub != nil {
			pubs = append(pubs, c.pub)
		}
	}
	s.byKey, s.byChan = map[string]*chanState{}, map[string]*chanState{}
	s.mu.Unlock()
	for _, p := range pubs {
		p.end()
	}
	s.kick()
	<-s.done
}

// Addr is the address a protocol listens on ("": it does not).
func (s *Server) Addr(proto string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.lis[proto]; l != nil {
		return l.addr()
	}
	return ""
}

// claim is a sender's key being checked.
type claim struct {
	proto string
	key   string
	addr  netip.Addr
	// check looks at what only the channel's settings can judge (SRT: the
	// passphrase); nil: nothing.
	check func(Entry) bool
	// end cuts the sender off.
	end func()
	// why: it is refused already, for this reason (its key only names the
	// channel the operator is told about).
	why string
}

var errRefused = errors.New("refused")

// admit lets a sender in as its channel's encoder, or refuses it: a key no
// channel has, a failed check, an address the channel does not allow, or a
// channel whose encoder is sending. The caller answers every refusal alike.
func (s *Server) admit(cl claim) (*publisher, error) {
	why := ""
	s.mu.Lock()
	c := s.byKey[cl.proto+" "+cl.key]
	switch {
	case s.closed || s.paused:
		s.mu.Unlock()
		return nil, errRefused
	case c == nil || subtle.ConstantTimeCompare([]byte(c.Key), []byte(cl.key)) != 1:
		c, why = nil, WhyKey
	case cl.why != "":
		why = cl.why
	case !allowed(c.allow, cl.addr):
		why = WhyAddress
	case cl.check != nil && !cl.check(c.Entry):
		why = WhyPassphrase
	case c.pub != nil && !c.pub.quiet(quietTakeover):
		why = WhyBusy
	}
	if why != "" {
		r := &Refusal{At: time.Now(), Addr: cl.addr.String(), Proto: cl.proto, Why: why}
		if c != nil {
			c.refused = r
		} else {
			s.refused = r
		}
		// the log takes a few of them a minute, whoever sends how many
		if r.At.Sub(s.logFrom) >= refuseWindow {
			if more := s.logged - maxRefusedLogged; more > 0 {
				s.log.Info("ingest: more senders were refused than the log takes", "not_logged", more)
			}
			s.logFrom, s.logged = r.At, 0
		}
		s.logged++
		say := s.logged <= maxRefusedLogged
		s.mu.Unlock()
		if why != WhyBusy { // it has the channel's key: a second encoder, or the first one coming back too early
			s.lim.refused(cl.addr)
		}
		switch {
		case !say:
		case c != nil: // never the key: the log is read by more people than the editor
			s.log.Info("ingest: a sender was refused", "channel", c.Channel, "protocol", cl.proto, "addr", r.Addr, "why", why)
		default:
			s.log.Info("ingest: a sender was refused", "protocol", cl.proto, "addr", r.Addr, "why", why)
		}
		return nil, errRefused
	}
	old := c.pub
	p := &publisher{s: s, channel: c.Channel, proto: cl.proto, addr: cl.addr, since: time.Now(), closeConn: cl.end, gone: make(chan struct{})}
	p.heard.Store(time.Now().UnixNano())
	c.pub = p
	s.mu.Unlock()
	s.lim.good(cl.addr)
	if old != nil {
		s.log.Info("ingest: a silent encoder gave way to a new one", "channel", p.channel)
		old.end()
	}
	s.log.Info("ingest: encoder connected", "channel", p.channel, "protocol", p.proto, "addr", p.addr.String())
	if s.OnPublish != nil {
		go s.OnPublish(p.channel)
	}
	return p, nil
}

// entry is the channel of a key, for a check before admit (SRT reads the
// passphrase's settings from it); false: no such key.
func (s *Server) entry(proto, key string) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.byKey[proto+" "+key]; c != nil {
		return c.Entry, true
	}
	return Entry{}, false
}

func allowed(list []netip.Prefix, a netip.Addr) bool {
	if len(list) == 0 {
		return true
	}
	a = a.Unmap()
	for _, p := range list {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// left takes a publisher that ended out of its channel.
func (s *Server) left(p *publisher) {
	s.mu.Lock()
	if c := s.byChan[p.channel]; c != nil && c.pub == p {
		c.pub = nil
	}
	s.mu.Unlock()
	s.log.Info("ingest: encoder gone", "channel", p.channel, "protocol", p.proto)
}

// Status tells what the ingest does now.
func (s *Server) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{Listen: map[string]string{}, Errors: map[string]string{}}
	for proto, l := range s.lis {
		st.Listen[proto] = l.addr()
	}
	for proto, e := range s.errs {
		st.Errors[proto] = e
	}
	if s.refused != nil {
		r := *s.refused
		st.Refused = &r
	}
	for _, c := range s.byChan {
		cs := State{Channel: c.Channel, Proto: c.Proto}
		if c.refused != nil {
			r := *c.refused
			cs.Refused = &r
		}
		if p := c.pub; p != nil {
			cs.Receiving, cs.Since, cs.Addr = true, p.since, p.addr.String()
			cs.Bps, cs.Tracks = p.bps(), p.tracksNow()
			cs.RTTMS, cs.Lost, cs.Dropped = int(p.rttUS.Load()/1000), p.lost.Load(), p.dropped.Load()
		}
		st.Channels = append(st.Channels, cs)
	}
	return st
}

// Errors of Run.
var (
	ErrWaiting = errors.New("waiting for the encoder")
	ErrGone    = errors.New("the encoder stopped sending")
	ErrNotHere = errors.New("the encoder sends to another server")
	// ErrNothingOut: it sends, and nothing of it can be played.
	ErrNothingOut = errors.New("the encoder sends nothing this server can play (RTMP: H.264 or HEVC with AAC, and a keyframe at least every 10 seconds)")
)

// Run reads channel's encoder until ctx ends, the encoder goes or it sends
// nothing for the stall time (channel.Runner's contract: batches of whole
// MPEG-TS packets, a *source.Error). Without an encoder it returns at once
// (ErrWaiting): the channel plays its next source, and OnPublish tells when
// to come back.
func (s *Server) Run(ctx context.Context, channel string, stall func() time.Duration, sink func([]byte)) error {
	s.mu.Lock()
	c := s.byChan[channel]
	var p *publisher
	if c != nil {
		p = c.pub
	}
	s.mu.Unlock()
	if c == nil {
		return &source.Error{Kind: source.KindDead, Err: ErrNotHere}
	}
	if p == nil {
		return &source.Error{Kind: source.KindTransient, Err: ErrWaiting}
	}
	r := &reader{sink: sink, counters: source.CountersOf(ctx)}
	r.got.Store(time.Now().UnixNano())
	p.attach(r)
	defer p.detach(r)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	start := time.Now()
	for {
		select {
		case <-ctx.Done():
			return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
		case <-p.gone:
			return &source.Error{Kind: source.KindTransient, Err: ErrGone}
		case <-tick.C:
			if p.reader.Load() != r {
				return &source.Error{Kind: source.KindTransient, Err: errors.New("the encoder's streams changed, or a newer session reads it")}
			}
			last := time.Unix(0, p.data.Load())
			if last.Before(start) {
				last = start
			}
			if time.Since(last) > stall() {
				return &source.Error{Kind: source.KindStall}
			}
			if got := time.Unix(0, r.got.Load()); time.Since(got) > max(nothingOut, stall()) {
				return &source.Error{Kind: source.KindTransient, Err: ErrNothingOut}
			}
		}
	}
}

// reader is a Run that is attached to a publisher.
type reader struct {
	sink     func([]byte)
	counters *source.Counters
	got      atomic.Int64 // when the sink last got something, or the reader came
}

// publisher is an encoder that was let in. Its connection's goroutine feeds
// it; everything it keeps is bounded.
type publisher struct {
	s         *Server
	channel   string
	proto     string
	addr      netip.Addr
	since     time.Time
	closeConn func()
	gone      chan struct{}
	endOnce   sync.Once

	reader  atomic.Pointer[reader]
	deliver sync.Mutex   // held while a reader's sink runs
	heard   atomic.Int64 // when the connection last sent anything (UnixNano)
	data    atomic.Int64 // when MPEG-TS last came out of it
	bytes   atomic.Uint64
	rttUS   atomic.Int64
	lost    atomic.Uint64
	dropped atomic.Uint64

	// the feeding goroutine's
	al    ts.Aligner
	told  ts.Faults
	raw   []byte
	batch []byte
	mux   *flvMux // what makes the MPEG-TS (RTMP); nil: it came as it is

	mu       sync.Mutex
	probe    []byte // the first packets, until the streams are known
	probed   bool
	tracks   probe.Result
	rateAt   time.Time
	rateFrom uint64
	rate     int64
}

const (
	probeMax  = 3 << 20 // the most that is kept to find the streams
	probeStep = 256 << 10
	batchN    = 64
)

// end cuts the encoder off.
func (p *publisher) end() {
	p.endOnce.Do(func() {
		close(p.gone)
		if p.closeConn != nil {
			p.closeConn()
		}
		p.s.left(p)
	})
}

func (p *publisher) allowed(list []netip.Prefix) bool { return allowed(list, p.addr) }

// quiet: nothing came from the encoder for d.
func (p *publisher) quiet(d time.Duration) bool {
	return time.Since(time.Unix(0, p.heard.Load())) > d
}

func (p *publisher) attach(r *reader) { p.reader.Store(r) }

// detach ends r's reading; when it returns r's sink is not running and is
// not called again.
func (p *publisher) detach(r *reader) {
	p.reader.CompareAndSwap(r, nil)
	p.deliver.Lock()
	p.deliver.Unlock() //nolint:staticcheck // waits for a sink call in flight
}

// retune: the encoder's streams are others now. They are looked for anew,
// and the reader's session ends (Run), so that the channel reads the source
// from its start again.
func (p *publisher) retune() {
	p.dropBatch()
	p.reader.Store(nil)
	p.mu.Lock()
	p.probed, p.probe = false, nil
	p.mu.Unlock()
}

// wanted tells whether anybody needs the encoder's stream now: a reader, or
// the probe for its streams.
func (p *publisher) wanted() bool {
	if p.reader.Load() != nil {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.probed
}

// count notes n bytes of stream that nobody needed.
func (p *publisher) count(n int) {
	p.bytes.Add(uint64(n))
	p.data.Store(time.Now().UnixNano())
}

// writeRaw takes MPEG-TS bytes as they came (SRT's payload): they are
// aligned and checked like every MPEG-TS source.
func (p *publisher) writeRaw(b []byte) {
	p.raw = append(p.raw, b...)
	pkts, used := p.al.Align(p.raw)
	if f := p.al.Faults; f != p.told {
		if r := p.reader.Load(); r != nil && r.counters != nil {
			r.counters.Tell(f.Sub(p.told))
		}
		p.told = f
	}
	if len(pkts) > 0 {
		p.writeTS(pkts)
	}
	p.raw = p.raw[:copy(p.raw, p.raw[used:])]
	if len(p.raw) > 32*1024 { // never grows without packets
		p.raw = p.raw[:0]
	}
}

// taker is the reader that may have what is written now. A reader that came
// while the muxer was writing a picture is not the one the muxer writes for:
// it gets nothing until the muxer has seen it and starts for it at a
// keyframe.
func (p *publisher) taker() *reader {
	r := p.reader.Load()
	if p.mux != nil && r != p.mux.reader {
		return nil
	}
	return r
}

// writeTS takes whole MPEG-TS packets.
func (p *publisher) writeTS(b []byte) {
	p.count(len(b))
	p.mu.Lock()
	if !p.probed {
		before := len(p.probe) / probeStep
		p.probe = append(p.probe, b...)
		if len(p.probe)/probeStep != before || len(p.probe) >= probeMax {
			res := probe.Probe(p.probe)
			if res.Video != nil || len(res.Audio) > 0 {
				p.tracks = res
			}
			if res.Complete || len(p.probe) >= probeMax {
				p.probed, p.probe = true, nil
			}
		}
	}
	p.mu.Unlock()
	if p.taker() == nil {
		p.dropBatch()
		return
	}
	for len(b) > 0 {
		if p.batch == nil {
			p.batch = source.GetBatch(batchN)
		}
		k := min(len(b), batchN*ts.PacketSize-len(p.batch))
		p.batch = append(p.batch, b[:k]...)
		b = b[k:]
		if len(p.batch) >= batchN*ts.PacketSize {
			p.flush()
		}
	}
}

func (p *publisher) dropBatch() {
	if p.batch != nil {
		source.PutBatch(p.batch)
		p.batch = nil
	}
}

// flush hands the collected packets to the reader.
func (p *publisher) flush() {
	if len(p.batch) == 0 {
		return
	}
	p.deliver.Lock()
	if r := p.taker(); r != nil {
		r.got.Store(time.Now().UnixNano())
		r.sink(p.batch)
		p.batch = nil
	}
	p.deliver.Unlock()
	p.dropBatch()
}

func (p *publisher) tracksNow() probe.Result {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tracks
}

// bps is the bit rate over the last seconds.
func (p *publisher) bps() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	now, n := time.Now(), p.bytes.Load()
	if p.rateAt.IsZero() {
		p.rateAt, p.rateFrom = p.since, 0
	}
	if d := now.Sub(p.rateAt); d >= 2*time.Second {
		p.rate = int64(float64(n-p.rateFrom) * 8 / d.Seconds())
		p.rateAt, p.rateFrom = now, n
	}
	return p.rate
}

// limiter holds the limits per sender address.
type limiter struct {
	mu sync.Mutex
	m  map[netip.Addr]*addrState
}

type addrState struct {
	pending int
	refused int
	from    time.Time // the start of the refusals' window
	goodAt  time.Time // when a key of this address was last accepted
}

// guard keeps a connection's fault from ending the program: what an encoder
// sends is never worth more than its own connection.
func (s *Server) guard(what string) {
	if r := recover(); r != nil {
		s.log.Error("ingest: a connection ended on a fault of this program", "in", what, "fault", fmt.Sprint(r), "stack", string(debug.Stack()))
	}
}

// key is the address the limits count by: an IPv6 sender's /64.
func limKey(a netip.Addr) netip.Addr {
	a = a.Unmap()
	if a.Is6() {
		p, _ := a.Prefix(64)
		return p.Addr()
	}
	return a
}

func (l *limiter) state(a netip.Addr, now time.Time) *addrState {
	if l.m == nil {
		l.m = map[netip.Addr]*addrState{}
	}
	st := l.m[a]
	if st == nil {
		if len(l.m) >= maxAddrs && !l.evict(now) {
			return nil
		}
		st = &addrState{}
		l.m[a] = st
	}
	if now.Sub(st.from) >= refuseWindow {
		st.refused, st.from = 0, now
	}
	return st
}

// evict makes room in a full table: of a handful of addresses the least bad
// one without a pending sender goes (no accepted key lately, the fewest
// refusals, the oldest window). A table full of other addresses never shuts
// a new one out.
func (l *limiter) evict(now time.Time) bool {
	var pick netip.Addr
	var best *addrState
	n := 0
	for k, v := range l.m { // the map's order is random enough
		if n++; n > 64 {
			break
		}
		if v.pending > 0 {
			continue
		}
		if now.Sub(v.from) >= refuseWindow && now.Sub(v.goodAt) >= goodFor {
			pick, best = k, v
			break
		}
		if best == nil || worse(best, v, now) {
			pick, best = k, v
		}
	}
	if best == nil {
		return false
	}
	delete(l.m, pick)
	return true
}

// worse: a is worth keeping more than b (so b goes first).
func worse(a, b *addrState, now time.Time) bool {
	ag, bg := now.Sub(a.goodAt) < goodFor, now.Sub(b.goodAt) < goodFor
	if ag != bg {
		return ag
	}
	if a.refused != b.refused {
		return a.refused > b.refused
	}
	return a.from.After(b.from)
}

// good notes an accepted key.
func (l *limiter) good(a netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if st := l.state(limKey(a), time.Now()); st != nil {
		st.goodAt = time.Now()
	}
}

// isGood: a key of the address was accepted lately.
func (l *limiter) isGood(a netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := l.m[limKey(a)]
	return st != nil && time.Since(st.goodAt) < goodFor
}

// blocked: the address was refused too often; its attempts are not looked at.
func (l *limiter) blocked(a netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := l.m[limKey(a)]
	return st != nil && time.Since(st.from) < refuseWindow && st.refused >= maxRefused
}

// open counts a sender that has not shown its key yet; false: the address
// has too many of them (the caller ends its oldest and asks again), or was
// refused too often.
func (l *limiter) open(a netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := l.state(limKey(a), time.Now())
	if st == nil || st.refused >= maxRefused || st.pending >= maxPerAddr {
		return false
	}
	st.pending++
	return true
}

// shut ends what open counted.
func (l *limiter) shut(a netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if st := l.m[limKey(a)]; st != nil && st.pending > 0 {
		st.pending--
	}
}

func (l *limiter) refused(a netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if st := l.state(limKey(a), time.Now()); st != nil {
		st.refused++
	}
}
