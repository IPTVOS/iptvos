package agent

// Agent upgrade without dropping viewers (#32). The old process freezes
// (Freeze): it stops taking new requests, takes the open MPEG-TS viewer
// connections out of its HTTP server (they are plain TCP: their descriptors
// go to the new process), keeps its HLS segment files, lets go of the
// worker processes without closing their sessions and stops its channels,
// keeping each channel's output timeline and the connection of a source read
// in the agent (handover_state.go). The new process (ResumeFrom) re-attaches
// the workers and reads the handed sources on (so no source connection
// drops), starts the channels on the old timelines (continuity counters and
// timestamps go on), adopts the HLS windows and sessions, and writes on to
// the handed connections from the channel's first packet. The transport and the process handshake are in
// internal/engine/upgrade; cmd/iptv-agent wires the listeners.
//
// What cannot move stays in the old process, which goes on serving it for a
// while: connections over TLS (the play domain in LB mode, relay pulls),
// delayed and catch-up viewers and films (kept.go). The limits are in
// docs/stream-engine.md, Phase 4.

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/hls"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/worker"
)

// HandoverProto is the version of the state format; fields are only added.
const HandoverProto = 1

// timelineTTL: a handed timeline is used only by a channel that starts this
// soon in the new process (later starts keep the source's own clock).
const timelineTTL = 30 * time.Second

// errUpgrading: the agent is handing over and starts nothing.
var errUpgrading = errors.New("agent upgrade in progress")

// handover is the agent's side of an upgrade.
type handover struct {
	mu       sync.Mutex
	isFrozen bool
	taken    bool    // the handed connections went into the handoff: later ones are not handed
	moving   leavers // TS viewers that may hand off
	staying  leavers // the ones that stay when they can
	handed   []upgrade.HandedConn
	tls      int // TS viewers over TLS that could not be handed
	tl       map[string]norm.Timeline
	carried  map[string]*channel.Carried // what the old process left of the channels' sources
	tlUntil  time.Time
	out      []*source.Handed         // the sources that went to the next process
	stopped  map[string]norm.Timeline // the timelines of the channels the freeze stopped
	keptDirs []string                 // HLS directories kept by the last freeze
}

// leavers are the viewers that end at a freeze: their contexts do.
type leavers struct {
	ctx    context.Context
	cancel context.CancelFunc
	all    map[*leaver]struct{}
}

type leaver struct {
	expire func() // ends a write that is blocked
}

// enter registers a TS viewer; its context ends at a freeze, unless it stays
// (kept.go) and the next process can stand in for it. deadline sets its
// connection's write deadline. ok is false while frozen.
func (h *handover) enter(parent context.Context, stays bool, deadline func(time.Time) error) (context.Context, func(), bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.isFrozen {
		return nil, nil, false
	}
	l := &h.moving
	if stays {
		l = &h.staying
	}
	if l.ctx == nil {
		l.ctx, l.cancel = context.WithCancel(context.Background())
	}
	if l.all == nil {
		l.all = map[*leaver]struct{}{}
	}
	v := &leaver{expire: func() { _ = deadline(time.Now()) }}
	l.all[v] = struct{}{}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(l.ctx, cancel)
	return ctx, sync.OnceFunc(func() {
		stop()
		cancel()
		h.mu.Lock()
		delete(l.all, v)
		h.mu.Unlock()
	}), true
}

func (h *handover) frozen() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.isFrozen
}

// block refuses new TS viewers and channel starts.
func (h *handover) block() {
	h.mu.Lock()
	h.isFrozen = true
	h.mu.Unlock()
}

// wake ends the TS viewers' loops (they read their channel's halted buffer
// to its end and hand off) and waits up to d for them. Nobody waits for a
// viewer whose player does not read, a paused one: its connection ends after
// stalledWait. keep: not those of the viewers that stay.
func (h *handover) wake(d time.Duration, keep bool) (conns []upgrade.HandedConn, tlsLeft int) {
	h.mu.Lock()
	groups := []*leavers{&h.moving}
	if !keep {
		groups = append(groups, &h.staying)
	}
	for _, l := range groups {
		if l.cancel != nil {
			l.cancel()
		}
	}
	h.mu.Unlock()
	stalled, deadline := time.Now().Add(stalledWait), time.Now().Add(d)
	for {
		h.mu.Lock()
		n, expire := 0, time.Now().After(stalled)
		for _, l := range groups {
			n += len(l.all)
			for v := range l.all {
				if expire {
					v.expire()
				}
			}
		}
		h.mu.Unlock()
		if n == 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	conns, h.handed = h.handed, nil
	tlsLeft, h.tls = h.tls, 0
	h.taken = true
	return conns, tlsLeft
}

// drainWait bounds how long a TS viewer reads its halted channel's buffer
// to the end before it is handed over (a slow viewer then skips the rest).
const drainWait = 300 * time.Millisecond

// stalledWait is how long a write to a viewer may block at a handover: every
// other viewer waits for it. More than drainWait.
const stalledWait = 500 * time.Millisecond

// drainOut sends a TS viewer what its halted channel still holds for it, so
// the new process continues right after the channel's last packet. false:
// the viewer went away.
func drainOut(ctx context.Context, read func(context.Context, []byte, time.Duration) (int, error), buf []byte, write func([]byte) error) bool {
	deadline := time.Now().Add(drainWait)
	for time.Now().Before(deadline) {
		n, err := read(ctx, buf, 20*time.Millisecond)
		if err != nil {
			return ctx.Err() == nil
		}
		if write(buf[:n]) != nil {
			return false
		}
	}
	return true
}

func (h *handover) thaw(pasts map[string]func(<-chan struct{}) *buffer.Past) {
	h.mu.Lock()
	h.isFrozen, h.taken = false, false
	for _, l := range []*leavers{&h.moving, &h.staying} {
		if l.ctx != nil && l.ctx.Err() != nil {
			l.ctx, l.cancel = nil, nil
		}
	}
	for _, c := range h.handed { // handed after the freeze gave up waiting
		c.File.Close()
	}
	h.handed = nil
	h.tl, h.carried, h.tlUntil, h.stopped = h.stopped, map[string]*channel.Carried{}, time.Now().Add(timelineTTL), nil
	for id := range h.tl { // no source left, but the output goes on from its first packet
		h.carried[id] = &channel.Carried{Past: pasts[id]}
	}
	dirs := h.keptDirs
	h.keptDirs = nil
	h.mu.Unlock()
	for _, d := range dirs {
		_ = os.RemoveAll(d)
	}
}

// late reports a viewer too slow for the handoff: it ends instead (its
// response ends cleanly and the player reconnects to the new process).
func (h *handover) late() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.taken
}

func (h *handover) add(c upgrade.HandedConn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.taken {
		return false
	}
	h.handed = append(h.handed, c)
	return true
}

// connMeta tells what a handed connection is when it is no viewer's. A
// process that knows only viewers gets none of them (Freezing).
type connMeta struct {
	Source string `json:"source,omitempty"` // the channel whose source it is
	Feed   string `json:"feed,omitempty"`   // the channel whose output the old process wants on it
	Link   bool   `json:"link,omitempty"`   // the old process's link (keptLink)
	Past   bool   `json:"past,omitempty"`   // what its channels' buffers held (past.go)
	Ingest string `json:"ingest,omitempty"` // the protocol whose port for own encoders it is
	Addr   string `json:"addr,omitempty"`   // … and its address in the settings
}

func (m connMeta) json() json.RawMessage {
	b, _ := json.Marshal(m)
	return b
}

// viewerMeta travels with a handed TS connection.
type viewerMeta struct {
	Channel string `json:"channel"`
	Chunked bool   `json:"chunked"` // HTTP/1.1 chunked body: the new process goes on framing chunks
	SID     string `json:"sid,omitempty"`
	Num     uint64 `json:"num,omitempty"`
	IP      string `json:"ip,omitempty"`
	CC      ccOff  `json:"cc,omitempty"` // added to the channel's continuity counters, after a card (card_view.go)
}

// handOffTS takes a TS viewer's connection out of the HTTP server for the
// new process. Over TLS it cannot: the viewer reconnects.
func (a *Agent) handOffTS(w http.ResponseWriter, r *http.Request, id string, p playPass, cc ccOff) {
	if a.ho.late() {
		return
	}
	if r.TLS != nil {
		a.ho.mu.Lock()
		a.ho.tls++
		a.ho.mu.Unlock()
		return
	}
	conn, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer conn.Close() // the copy in the handoff keeps the socket open
	if brw.Writer.Buffered() > 0 {
		if err := brw.Flush(); err != nil {
			return
		}
	}
	a.handOffConn(conn, viewerMeta{Channel: id, Chunked: r.ProtoAtLeast(1, 1), SID: p.sid, Num: p.num, IP: ipString(p.ip), CC: cc})
}

func ipString(ip netip.Addr) string {
	if !ip.IsValid() {
		return ""
	}
	return ip.String()
}

func (a *Agent) handOffConn(conn net.Conn, m viewerMeta) {
	f, err := upgrade.File(conn)
	if err != nil {
		a.log.Warn("upgrade: viewer connection not handed over", "channel", m.Channel, "err", err)
		return
	}
	meta, _ := json.Marshal(m)
	if !a.ho.add(upgrade.HandedConn{Meta: meta, File: f}) {
		f.Close() // too late: the viewer reconnects
	}
}

var crlf = []byte("\r\n")

// serveHanded writes on to a connection handed over by the old process:
// from the channel's next start point, as chunks when the response was
// chunked. A later upgrade hands it on again.
func (a *Agent) serveHanded(conn net.Conn, m viewerMeta) {
	handed := false
	defer func() {
		if !handed && m.Chunked { // the end of the response (a handed one goes on elsewhere)
			_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
			_, _ = conn.Write([]byte("0\r\n\r\n"))
		}
		conn.Close() // a handed connection lives on in its copy
	}()
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	go func() { // the viewer goes away: its read ends
		var b [512]byte
		for {
			if _, err := conn.Read(b[:]); err != nil {
				cancel()
				return
			}
		}
	}()
	if a.lb != nil && m.SID != "" {
		ip, _ := netip.ParseAddr(m.IP)
		var end func()
		ctx, end = a.lb.hold(ctx, playPass{sid: m.SID, num: m.Num, ip: ip})
		defer end()
	}
	if cfg := a.tab().configs[m.Channel]; cfg.DirectStream { // its own source connection again (direct.go)
		handed = a.serveHandedDirect(ctx, conn, m, cfg)
		return
	}
	ch, err := a.channel(m.Channel)
	if err != nil {
		a.log.Warn("upgrade: handed viewer's channel not started", "channel", m.Channel, "err", err)
		return
	}
	line := a.sessionLine(m.SID)
	rd, release, _, err := a.attachViewer(ctx, ch, m.Channel, line, ch.AttachFirst) // it goes on with the next packet
	if err != nil {
		return
	}
	defer release()
	vctx, leave, ok := a.ho.enter(ctx, false, conn.SetWriteDeadline)
	if !ok {
		return
	}
	defer leave()
	a.viewers.Add(1)
	defer a.viewers.Add(-1)
	out := a.tab().bytesOut[m.Channel]
	write := func(b []byte) error {
		_ = conn.SetWriteDeadline(time.Now().Add(a.WriteTimeout))
		var err error
		if m.Chunked {
			hdr := append(strconv.AppendInt(nil, int64(len(b)), 16), '\r', '\n')
			bufs := net.Buffers{hdr, b, crlf}
			_, err = bufs.WriteTo(conn)
		} else {
			_, err = conn.Write(b)
		}
		if err == nil && out != nil {
			out.Add(uint64(len(b)))
		}
		if err == nil && a.lb != nil {
			a.lb.addSent(m.SID, int64(len(b)))
		}
		return err
	}
	if len(m.CC) > 0 {
		raw := write
		write = func(b []byte) error {
			for p := b; len(p) >= ts.PacketSize; p = p[ts.PacketSize:] {
				m.CC.add(p[:ts.PacketSize])
			}
			return raw(b)
		}
	}
	if v := a.viewerMark(m.Channel, line); v != nil { // the fingerprint (its continuity counters start over here)
		raw := write
		write = func(b []byte) error { return raw(v.apply(b)) }
	}
	bp := readBufs.Get().(*[]byte)
	defer readBufs.Put(bp)
	defer a.lb.noteReader(m.SID, rd)()
	// what it lost before counts on; what it did not get of the handover is not
	// its connection's fault
	before, skips := rd.Skips-a.lb.skipsOf(m.SID), -1
	for {
		n, err := rd.Read(vctx, *bp, a.GapClose)
		if err != nil {
			if !errors.Is(err, buffer.ErrIdle) && a.ho.frozen() && ctx.Err() == nil && drainOut(ctx, rd.Read, *bp, write) && !a.ho.late() {
				a.handOffConn(conn, m)
				handed = true
			}
			return
		}
		if n := rd.Skips - before; n != skips {
			skips = n
			a.lb.noteSkips(m.SID, skips)
		}
		if write((*bp)[:n]) != nil {
			return
		}
	}
}

// handoverState is what the new process needs besides the descriptors.
type handoverState struct {
	Proto     int                      `json:"proto"`
	Timelines map[string]norm.Timeline `json:"timelines,omitempty"`
	HLS       hlsHandover              `json:"hls"`
	LB        *lbHandover              `json:"lb,omitempty"`
	Draining  bool                     `json:"draining,omitempty"`
	// Channels is Main's channel list (LB mode; absent: the config file's)
	Channels []channel.Config `json:"channels"` // null: none; [] (Main sent an empty list) differs from none
	// Providers is Main's provider shares (#114; null: none received)
	Providers []uplink.ProviderShare `json:"providers,omitempty"`
	// Sources is where each channel's source stands (handover_state.go)
	Sources map[string]carriedSource `json:"sources,omitempty"`
	Slots   map[string]slotHandover  `json:"slots,omitempty"`
	Routes  map[string]routeHandover `json:"routes,omitempty"`
	// Kept are the answers that stay in the old process (kept.go)
	Kept *keptStay `json:"kept,omitempty"`
	// SourceProxies is Main's table of the sources' proxies (null: none
	// received). It holds their logins, like the channels' addresses do.
	SourceProxies []uplink.SourceProxy `json:"source_proxies,omitempty"`
	// ProxiesAside: the ones that failed from here and are set aside.
	ProxiesAside []srcproxy.Kept `json:"proxies_aside,omitempty"`
	// Transcoding is Main's own profiles and limits: the channels of the
	// list start with them (null: none, or an older agent hands over)
	Transcoding *uplink.Transcoding `json:"transcoding,omitempty"`
}

type hlsHandover struct {
	Windows  map[string]hls.Window `json:"windows,omitempty"`
	Resume   map[string][2]uint64  `json:"resume,omitempty"`
	Sessions []hlsSessionHandover  `json:"sessions,omitempty"`
}

type hlsSessionHandover struct {
	Key    string `json:"key"` // channel id "/" session
	IdleMS int64  `json:"idle_ms"`
}

type lbHandover struct {
	Sessions    []access.Session     `json:"sessions,omitempty"`
	Kinds       map[string]byte      `json:"kinds,omitempty"`
	LastContact time.Time            `json:"last_contact"`
	Verifier    access.VerifierState `json:"verifier"`
	// Bridge is Main's bridge in force (K-251), so the new process ends the
	// viewers at the same moment; nil (an older process): the default.
	Bridge *time.Duration `json:"bridge,omitempty"`
	// what the reports say of the sessions
	Agents map[string]string `json:"agents,omitempty"`
	Sent   map[string]int64  `json:"sent,omitempty"`
	Skips  map[string]int    `json:"skips,omitempty"`
	Size   map[string]int64  `json:"size,omitempty"`
	Parts  map[string]uint64 `json:"parts,omitempty"`
}

// FreezeResult is what Freeze hands over.
type FreezeResult struct {
	Conns    []upgrade.HandedConn
	State    json.RawMessage
	Viewers  int // how many of Conns are viewers
	TLSLeft  int // TS viewers over TLS that will reconnect
	Kept     int // answers that stay with this process
	Channels int // channels stopped
}

// Freezing says what the next process can take over (upgrade.Hello.Caps).
type Freezing struct {
	// StopWorkers ends the worker processes (a worker update)
	StopWorkers bool
	// Sources: it goes on with the sources read in the agent (CapSources)
	Sources bool
	// Keep: it stands in for the viewers this process keeps, at most so long
	// (CapViewers); 0: they have to reconnect
	Keep time.Duration
	// Past: it fetches what the channels' buffers held (CapPast)
	Past bool
	// Ingest: it goes on with the ports of the own encoders (CapIngest)
	Ingest bool
	// Workers: it goes on with the sessions the workers read (CapWorkers)
	Workers bool
}

// CapWorkers is the capability to go on with a worker's session where the
// process before was.
const CapWorkers = "workers"

// CapSources is the capability to go on with a source another process read.
const CapSources = "sources"

// Freeze stops this agent's serving for an upgrade: TS viewers' connections
// are taken out (plain TCP), HLS files kept, workers detached (StopWorkers:
// stopped), recording, VOD and channels stopped. The
// caller has stopped accepting connections. Thaw undoes it when the new
// process fails.
func (a *Agent) Freeze(f Freezing) (FreezeResult, error) {
	a.ho.block()
	var stay *keptStay
	if f.Keep > 0 {
		stay = a.leave(f.Keep)
	}
	a.hls.mu.Lock()
	outs := make(map[string]*hlsOutput, len(a.hls.outs))
	for id, o := range a.hls.outs {
		if !outputDone(o.out) {
			o.out.KeepFiles()
			outs[id] = o
		}
	}
	a.hls.mu.Unlock()
	st := handoverState{Proto: HandoverProto, Timelines: map[string]norm.Timeline{},
		HLS:      hlsHandover{Windows: map[string]hls.Window{}, Resume: map[string][2]uint64{}},
		Draining: a.drain.on.Load() && !f.StopWorkers, // a drain before a restart ends with it
		Channels: a.mainChannels(), Providers: a.providerLimits(), Transcoding: a.transcoding.Load(),
		SourceProxies: a.sourceProxyTable(), ProxiesAside: a.proxies.Keep(), Kept: stay}
	if a.lb != nil {
		st.LB = a.lb.export()
	}
	if f.Sources {
		st.Slots, st.Routes = a.slots.export(), a.relay.export()
	}
	a.pushP.Load().close()
	a.recr().end(f.Past)
	a.closeVOD()
	chs := a.runningChannels()
	for _, c := range chs { // a channel whose worker is let go ends by itself: its viewers still read to its end
		c.KeepBuffer()
	}
	switch {
	case f.StopWorkers:
		a.pool.Shutdown()
	case f.Workers: // their sessions are handed over first
		a.pool.LetGo()
	default:
		a.pool.Detach()
	}
	// the sources stop; the buffers stay for the viewers to finish
	var srcs []upgrade.HandedConn
	st.Sources, srcs = a.halt(chs, f.Sources)
	if !f.StopWorkers {
		a.pool.Detach()
	}
	srcs = append(srcs, a.past.hold(chs, f.Past)...)
	srcs = append(srcs, a.pauseIngest(f.Ingest)...) // an encoder connects again at once
	for _, o := range outs {
		o.out.End()
	}
	a.mu.Lock()
	for id, c := range a.running {
		if tl, ok := c.Timeline(); ok {
			st.Timelines[id] = tl
		}
	}
	a.mu.Unlock()
	var kept []string
	for id, o := range outs {
		select {
		case <-o.out.Done():
		case <-time.After(5 * time.Second):
			a.log.Warn("upgrade: HLS output did not end", "channel", id)
			continue
		}
		if w, ok := o.out.Kept(); ok {
			st.HLS.Windows[id] = w
			kept = append(kept, w.Dir)
		}
	}
	conns, tlsLeft := a.ho.wake(3*time.Second, f.Keep > 0)
	nviewers := len(conns)
	conns = append(conns, srcs...)
	if f.Keep > 0 {
		conns = append(conns, a.stayConns(stay, chs)...)
	} else {
		for _, c := range chs {
			c.CloseBuffer()
		}
	}
	now := time.Now()
	a.hls.mu.Lock()
	for id, o := range a.hls.outs {
		seq, disc := o.out.Resume()
		st.HLS.Resume[id] = [2]uint64{seq, disc}
	}
	for id, r := range a.hls.resume {
		if _, ok := st.HLS.Resume[id]; !ok {
			st.HLS.Resume[id] = r
		}
	}
	for k, s := range a.hls.sess {
		st.HLS.Sessions = append(st.HLS.Sessions, hlsSessionHandover{Key: k, IdleMS: now.Sub(s.seen).Milliseconds()})
	}
	a.hls.mu.Unlock()
	a.ho.mu.Lock()
	a.ho.keptDirs = kept
	a.ho.stopped = st.Timelines
	a.ho.mu.Unlock()
	b, err := json.Marshal(st)
	if err != nil {
		for _, c := range conns {
			c.File.Close()
		}
		return FreezeResult{}, err
	}
	return FreezeResult{Conns: conns, State: b, Viewers: nviewers, TLSLeft: tlsLeft, Kept: stay.count(), Channels: len(chs)}, nil
}

// Thaw makes a frozen agent serve again (the new process failed): workers
// are re-attached by a new pool, channels start on demand and go on with
// their timelines; those somebody still reads start at once. The caller
// starts recording and VOD again and listens again. Viewer connections
// handed in the meantime are lost.
func (a *Agent) Thaw() {
	a.ho.takeBack()
	if a.pool != nil {
		p := worker.NewPool(a.pool.Config(), a.log)
		a.mu.Lock()
		a.pool = p
		a.mu.Unlock()
	}
	a.ingest.Resume()
	a.ho.thaw(a.past.back())
	a.Resume()
	a.goBack()
}

// ResumeFrom starts this agent from an old process's handoff: timelines and
// LB state first, then the workers (Resume), the HLS windows and sessions,
// and the handed viewer connections. Call it instead of Resume. conns are
// the agent's from then on: it closes what it does not use.
func (a *Agent) ResumeFrom(state json.RawMessage, conns []upgrade.HandedConn) error {
	var st handoverState
	if err := json.Unmarshal(state, &st); err != nil || st.Proto < 1 {
		for _, c := range conns {
			c.File.Close()
		}
		a.Resume()
		if err == nil {
			err = errors.New("no handover state")
		}
		return err
	}
	viewers, files := conns[:0:0], map[string]*os.File{}
	var link, past *os.File
	var feeds []upgrade.HandedConn
	for _, c := range conns {
		var m connMeta
		switch _ = json.Unmarshal(c.Meta, &m); {
		case m.Source != "" && files[m.Source] == nil:
			files[m.Source] = c.File
		case m.Feed != "":
			feeds = append(feeds, c)
		case m.Link && link == nil:
			link = c.File
		case m.Past && past == nil:
			past = c.File
		case m.Ingest != "":
			a.ingest.Adopt(m.Ingest, m.Addr, c.File) // before the channels: they open the ports
		default:
			viewers = append(viewers, c)
		}
	}
	conns = viewers
	defer a.ingest.Settle()
	a.ho.mu.Lock()
	a.ho.tl, a.ho.tlUntil = st.Timelines, time.Now().Add(timelineTTL)
	a.ho.mu.Unlock()
	var pasts *pastLoader
	if past != nil {
		pasts = loadPasts(a.ctx, past, len(st.Sources))
	}
	soon := a.ho.carryOn(st.Sources, files, pasts)
	if st.Draining {
		a.SetDraining(true)
	}
	if a.lb != nil && st.SourceProxies != nil {
		a.ApplySourceProxies(st.SourceProxies) // before a channel starts through one
		a.proxies.Restore(st.ProxiesAside)
	}
	if a.lb != nil && st.Transcoding != nil {
		a.ApplyTranscoding(st.Transcoding)
	}
	if a.lb != nil && st.Channels != nil {
		a.ApplyChannels(st.Channels) // before the handed viewers look their channels up
	}
	if a.lb != nil && st.LB != nil {
		a.lb.importState(*st.LB)
	}
	if a.lb != nil && st.Providers != nil {
		a.ApplyProviders(st.Providers)
	}
	a.importSlots(st.Slots)
	a.relay.restore(st.Routes)
	a.hls.mu.Lock()
	for id, r := range st.HLS.Resume {
		a.hls.resume[id] = r
	}
	a.hls.mu.Unlock()
	a.Resume()
	for _, id := range soon { // a provider sends already, and a viewer may change to it now
		if _, err := a.channel(id); err != nil {
			a.log.Warn("channel not resumed with its source", "channel", id, "err", err)
			a.ho.dropCarried(id)
		}
	}
	for id, w := range st.HLS.Windows {
		if _, known := a.tab().configs[id]; !known || !a.hls.adopt(id, w) {
			_ = os.RemoveAll(w.Dir)
		}
	}
	a.takeKept(st.Kept, link, feeds)
	now := time.Now()
	for _, s := range st.HLS.Sessions {
		id, _, ok := strings.Cut(s.Key, "/")
		if !ok {
			continue
		}
		if _, known := a.tab().configs[id]; !known {
			continue
		}
		ch, err := a.channel(id)
		if err != nil {
			continue
		}
		a.hls.importSession(s.Key, ch, now.Add(-time.Duration(s.IdleMS)*time.Millisecond))
	}
	for _, c := range conns {
		var m viewerMeta
		err := json.Unmarshal(c.Meta, &m)
		nc, ferr := net.FileConn(c.File)
		c.File.Close()
		if ferr != nil {
			continue
		}
		if _, known := a.tab().configs[m.Channel]; err != nil || !known {
			nc.Close()
			continue
		}
		go a.serveHanded(nc, m)
	}
	return nil
}

// adopt starts channel id's HLS output on a handed window.
func (h *hlsServer) adopt(id string, w hls.Window) bool {
	ch, err := h.a.channel(id)
	if err != nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if o := h.outs[id]; o != nil && !outputDone(o.out) {
		return false
	}
	opt := h.a.HLSOptions
	opt.Dir = filepath.Join(h.dir, hlsDirName(id))
	opt.Log = h.a.log.With("channel", id)
	opt.FirstSeq = w.NextSeq
	opt.Carry = &w
	h.outs[id] = &hlsOutput{ch: ch, out: hls.Start(h.a.ctx, opt, func(ctx context.Context) (*buffer.Reader, error) {
		return ch.TapFirst(ctx, h.a.StartWait)
	})}
	return true
}

// importSession adds a handed HLS session.
func (h *hlsServer) importSession(key string, ch *channel.Channel, seen time.Time) {
	h.once.Do(func() {
		h.wg.Add(1)
		go h.janitor()
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.sess[key]; ok || len(h.sess) >= maxHLSSessions {
		return
	}
	h.sess[key] = &hlsSession{ch: ch, release: ch.AddViewer(), seen: seen}
}

// export is the LB state an upgrade hands over.
func (l *LB) export() *lbHandover {
	b := l.Bridge()
	st := &lbHandover{Sessions: append(l.sess.Snapshot(), l.sess.Parked()...), Kinds: map[string]byte{}, LastContact: l.client.LastContact(),
		Verifier: l.verify.Export(), Bridge: &b}
	l.mu.Lock()
	for k, v := range l.kinds {
		st.Kinds[k] = v
	}
	l.mu.Unlock()
	st.Agents = taken(&l.ua, func(s string) string { return s })
	st.Sent = taken(&l.sent, (*atomic.Int64).Load)
	st.Skips = taken(&l.skips, func(n int) int { return n })
	st.Size = taken(&l.size, func(n int64) int64 { return n })
	st.Parts = taken(&l.parts, (*atomic.Uint64).Load)
	return st
}

// taken is m (session → V) as values.
func taken[V, T any](m *sync.Map, value func(V) T) map[string]T {
	out := map[string]T{}
	m.Range(func(k, v any) bool {
		out[k.(string)] = value(v.(V))
		return true
	})
	return out
}

// importState takes the old process's LB state; call it before serving.
func (l *LB) importState(st lbHandover) {
	for sid, ua := range st.Agents {
		l.ua.Store(sid, ua)
	}
	for sid, n := range st.Sent {
		l.addSent(sid, n)
	}
	for sid, n := range st.Skips {
		l.skips.Store(sid, n)
	}
	for sid, n := range st.Size {
		l.size.Store(sid, n)
	}
	for sid, bits := range st.Parts {
		p := new(atomic.Uint64)
		p.Store(bits)
		l.parts.Store(sid, p)
	}
	l.verify.Import(st.Verifier)
	l.sess.Restore(st.Sessions)
	l.client.SetLastContact(st.LastContact)
	if st.Bridge != nil {
		l.setBridge(*st.Bridge)
	}
	l.mu.Lock()
	for k, v := range st.Kinds {
		l.kinds[k] = v
	}
	l.mu.Unlock()
}

// HLS output directories carry the agent's pid, so a new process during an
// upgrade neither reuses nor deletes the old one's: <id>.p<pid>.<n>.hls.
func hlsDirName(id string) string {
	return id + ".p" + strconv.Itoa(os.Getpid()) + "." + strconv.FormatUint(hlsDirs.Add(1), 10) + ".hls"
}

var hlsDirs atomic.Uint64 // per process, not per agent: tests run two agents in one

// hlsDirOfLiveAgent reports a directory of another agent process that still
// runs (the one handing over); anything else left behind is removed.
// Directories of the old naming (<id>-<n>.hls) are removed.
func hlsDirOfLiveAgent(dir string) bool {
	parts := strings.Split(filepath.Base(dir), ".")
	if len(parts) < 4 || !strings.HasPrefix(parts[len(parts)-3], "p") {
		return false
	}
	pid, err := strconv.Atoi(parts[len(parts)-3][1:])
	if err != nil || pid <= 0 {
		return false
	}
	if pid == os.Getpid() { // another agent in this process (tests)
		return true
	}
	err = syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
