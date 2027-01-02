package agent

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// directStall is how long a Direct Stream viewer's source may send
// nothing before the connection ends (the player reconnects).
const directStall = 5 * time.Second

// errDirectChanged: the channel's source changed while the viewer came in.
var errDirectChanged = errors.New("the direct stream channel changed")

// directState counts the Direct Stream viewers per channel: the report
// shows such a channel as running while one plays (#114).
type directState struct {
	mu    sync.Mutex
	chans map[string]*directChan
}

type directChan struct {
	end     chan struct{} // closed when Main's list changed the channel's source: its viewers end
	viewers int           // connected viewers (opening their source or playing)
	playing int           // of them getting the source's bytes
	since   time.Time     // when the first of the current players started
	in      atomic.Uint64
}

// enter counts a viewer of channel id; the returned functions mark it
// playing (once) and gone.
func (d *directState) enter(id string) (dc *directChan, playing func(), leave func()) {
	d.mu.Lock()
	if d.chans == nil {
		d.chans = map[string]*directChan{}
	}
	dc = d.chans[id]
	if dc == nil {
		dc = &directChan{end: make(chan struct{})}
		d.chans[id] = dc
	}
	dc.viewers++
	d.mu.Unlock()
	var played bool
	playing = func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if played {
			return
		}
		played = true
		if dc.playing == 0 {
			dc.since = time.Now()
		}
		dc.playing++
	}
	leave = sync.OnceFunc(func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		dc.viewers--
		if played {
			dc.playing--
		}
		if dc.viewers == 0 && d.chans[id] == dc {
			delete(d.chans, id)
		}
	})
	return dc, playing, leave
}

// endChannel ends the viewers of channel id (its source changed, or it is
// no Direct Stream channel any more): they reconnect and read the new one.
func (d *directState) endChannel(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	dc := d.chans[id]
	if dc == nil {
		return false
	}
	close(dc.end)
	delete(d.chans, id) // the viewers that come next count anew
	return true
}

// directView is a Direct Stream channel with viewers, for the report.
type directView struct {
	id               string
	viewers, playing int
	since            time.Time
	in               uint64
}

func (d *directState) snapshot() []directView {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]directView, 0, len(d.chans))
	for id, c := range d.chans {
		out = append(out, directView{id: id, viewers: c.viewers, playing: c.playing, since: c.since, in: c.in.Load()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// directReport adds the Direct Stream channels with viewers to a report's
// channel states (m.mu held): running while one of them plays, else
// starting. A channel that also runs as a channel here (it was changed to
// Direct Stream while running) is reported once, as that channel.
// prevIn and prevOut are the counters of the last report; in and out get
// this report's.
func (a *Agent) directReport(rep *uplink.Report, prevIn, prevOut, in, out map[string]uint64, now time.Time, dt time.Duration) {
	seen := map[string]bool{}
	for _, cs := range rep.ChannelStates {
		seen[cs.ID] = true
	}
	for _, v := range a.direct.snapshot() {
		if seen[v.id] {
			continue
		}
		cs := uplink.ChannelState{ID: v.id, State: uplink.ChannelStarting, Viewers: v.viewers, Source: -1, Sources: 1}
		if v.playing > 0 {
			cs.State, cs.Source = uplink.ChannelRunning, 0
			cs.UptimeSeconds = int64(now.Sub(v.since).Seconds())
		}
		var o uint64
		if p := a.tab().bytesOut[v.id]; p != nil {
			o = p.Load()
		}
		in[v.id], out[v.id] = v.in, o
		if dt > 0 {
			if p, ok := prevIn[v.id]; ok {
				cs.InBps = bps(p, v.in, dt)
			}
			if p, ok := prevOut[v.id]; ok {
				cs.OutBps = bps(p, o, dt)
			}
		}
		rep.InBps += cs.InBps
		rep.OutBps += cs.OutBps
		rep.ChannelStates = append(rep.ChannelStates, cs)
	}
}

// packetWriter writes whole TS packets only, keeping the rest of a batch
// for the next one, so an agent upgrade can hand the connection over
// between two packets. resync: the next bytes may start inside a packet (a
// source session the previous process left in a worker, a new stream):
// everything before three packets in a row is left out (aligned data
// syncs at its first byte).
type packetWriter struct {
	write  func([]byte) error
	pend   []byte
	resync bool
}

func (p *packetWriter) add(b []byte) error {
	if p.resync {
		p.pend = append(p.pend, b...)
		i := syncAt(p.pend)
		if i < 0 {
			if len(p.pend) > 64*ts.PacketSize { // no packets: keep looking in the newest bytes only
				p.pend = append(p.pend[:0], p.pend[len(p.pend)-3*ts.PacketSize:]...)
			}
			return nil
		}
		p.resync = false
		b = append([]byte(nil), p.pend[i:]...)
		p.pend = p.pend[:0]
	}
	if len(p.pend) > 0 { // complete the packet begun in the last batch
		k := min(ts.PacketSize-len(p.pend), len(b))
		p.pend = append(p.pend, b[:k]...)
		b = b[k:]
		if len(p.pend) < ts.PacketSize {
			return nil
		}
		if err := p.write(p.pend); err != nil {
			return err
		}
		p.pend = p.pend[:0]
	}
	n := len(b) / ts.PacketSize * ts.PacketSize
	if n > 0 {
		if err := p.write(b[:n]); err != nil {
			return err
		}
	}
	p.pend = append(p.pend, b[n:]...)
	return nil
}

// syncAt is the first offset where three TS packets follow each other
// (-1: none yet).
func syncAt(b []byte) int {
	for i := 0; i+2*ts.PacketSize < len(b); i++ {
		if b[i] == 0x47 && b[i+ts.PacketSize] == 0x47 && b[i+2*ts.PacketSize] == 0x47 {
			return i
		}
	}
	return -1
}

// serveDirect is Direct Stream (plan §8, 9.14): the viewer gets the
// channel's first source through the agent, byte for byte as the source
// sends it (only bytes before the first packet are left out): no channel,
// no buffer, no normalizer, no backup source, no seed tree. The viewer was
// admitted like any other (LB session, line limit) and counts as one.
// The source is the agent's own reader (a worker for HTTPS, FFmpeg for the
// sources only it reads, with the channel's settings); nothing goes out
// before its first data, so a source that fails at once is a 503.
//
// Each viewer is one connection to the provider: it counts against the
// provider's limit on this server (Main's share, providers.go) and is
// refused when there is no room. An agent upgrade hands the viewer's
// connection over between two packets (plain TCP, like a channel's
// viewer): the new process opens the source again, or takes over the
// worker session the old one left (HTTPS), and writes on; over TLS the
// player reconnects.
func (a *Agent) serveDirect(w http.ResponseWriter, r *http.Request, cfg channel.Config, pass playPass) {
	if a.ho.frozen() {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "upgrading", http.StatusServiceUnavailable)
		return
	}
	release, ok := a.prov.takeDirect(r.Context(), cfg.ProviderOf(cfg.SourceSpec(0)))
	if !ok {
		a.log.Warn("direct stream viewer refused: the provider has no free connection", "channel", cfg.ID)
		w.Header().Set("Retry-After", "10")
		http.Error(w, errProviderFull, http.StatusServiceUnavailable)
		return
	}
	defer release()
	ctx, leave, ok := a.ho.enter(r.Context(), false, http.NewResponseController(w).SetWriteDeadline) // an agent upgrade hands the connection over
	if !ok {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "upgrading", http.StatusServiceUnavailable)
		return
	}
	defer leave()
	a.viewers.Add(1)
	defer a.viewers.Add(-1)
	rc := http.NewResponseController(w)
	started := false
	// resync: the source session may be one a previous process left in a
	// worker, which goes on inside a packet (aligned data syncs at once)
	pw := &packetWriter{resync: true, write: func(b []byte) error {
		if !started {
			started = true
			w.Header().Set("Content-Type", "video/mp2t")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
		}
		_ = rc.SetWriteDeadline(time.Now().Add(a.WriteTimeout))
		if _, err := w.Write(b); err != nil {
			return err
		}
		_ = rc.Flush()
		return nil
	}}
	err := a.pumpDirect(ctx, cfg, pass.sid, pw)
	if !started {
		if errors.Is(err, errSlotFull) && r.Context().Err() == nil { // every account of the provider is full (slots.go)
			a.log.Warn("direct stream viewer refused: the provider's accounts are full", "channel", cfg.ID)
			w.Header().Set("Retry-After", "10")
			http.Error(w, errProviderFull, http.StatusServiceUnavailable)
			return
		}
		if r.Context().Err() == nil {
			a.log.Info("direct stream source failed", "channel", cfg.ID, "err", err)
			w.Header().Set("Retry-After", "2")
			http.Error(w, "channel not ready", http.StatusServiceUnavailable)
		}
		return
	}
	if a.ho.frozen() && r.Context().Err() == nil {
		release() // the new process counts it
		a.handOffTS(w, r, cfg.ID, pass, nil)
	}
}

// directSeq names a Direct Stream viewer without a session (its slot).
var directSeq atomic.Uint64

// pumpDirect reads cfg's first source for one viewer until ctx ends, the
// source fails or the viewer cannot take data, and writes it through pw.
func (a *Agent) pumpDirect(ctx context.Context, cfg channel.Config, sid string, pw *packetWriter) error {
	dc, playing, leave := a.direct.enter(cfg.ID)
	defer leave()
	// Main's list may have changed the channel since cfg was read (before
	// this viewer was counted, so endChannel did not reach it)
	if now, ok := a.tab().configs[cfg.ID]; !ok || !now.DirectStream || !sameDirect(now, cfg) {
		return errDirectChanged
	}
	out := a.tab().bytesOut[cfg.ID]
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { // Main changed the channel's source: the viewer ends
		select {
		case <-dc.end:
			cancel()
		case <-ctx.Done():
		}
	}()
	write := pw.write
	pw.write = func(b []byte) error {
		if err := write(b); err != nil {
			return err
		}
		playing()
		if out != nil {
			out.Add(uint64(len(b)))
		}
		if sid != "" && a.lb != nil {
			a.lb.addSent(sid, int64(len(b)))
		}
		return nil
	}
	// a slot of the provider's account pool for this viewer (#119): its own
	// provider connection, given back when it ends
	slotID := sid
	if slotID == "" {
		slotID = "v" + strconv.FormatUint(directSeq.Add(1), 10)
	}
	spec, freeSlot, err := a.openSlot(ctx, cfg.ID, cfg.SourceSpec(0), slotID)
	if err != nil {
		return err
	}
	defer freeSlot(true)
	return scrubSlot(a.sourceRunner(cfg.ID).Run(ctx, spec, func() time.Duration { return directStall }, func(b []byte) {
		defer source.PutBatch(b)
		if ctx.Err() != nil {
			return
		}
		if len(b) == 0 { // a new stream inside the session: a packet begun before it is dropped
			pw.pend, pw.resync = pw.pend[:0], true
			return
		}
		dc.in.Add(uint64(len(b)))
		if pw.add(b) != nil {
			cancel() // the viewer went away: the source connection ends too
		}
	}), spec.URL, cfg.SourceSpec(0).URL)
}

// serveHandedDirect writes on to a Direct Stream viewer's connection the
// old process handed over: its own source connection again (the worker
// session the old process left, when there is one), from the next whole
// packet. Its provider connection is counted, never refused: it held one.
func (a *Agent) serveHandedDirect(ctx context.Context, conn net.Conn, m viewerMeta, cfg channel.Config) (handed bool) {
	release, _ := a.prov.take(cfg.ProviderOf(cfg.SourceSpec(0)), true, false)
	defer release()
	vctx, leave, ok := a.ho.enter(ctx, false, conn.SetWriteDeadline)
	if !ok {
		return false
	}
	defer leave()
	a.viewers.Add(1)
	defer a.viewers.Add(-1)
	pw := &packetWriter{resync: true, write: func(b []byte) error {
		_ = conn.SetWriteDeadline(time.Now().Add(a.WriteTimeout))
		var err error
		if m.Chunked {
			hdr := append(strconv.AppendInt(nil, int64(len(b)), 16), '\r', '\n')
			bufs := net.Buffers{hdr, b, crlf}
			_, err = bufs.WriteTo(conn)
		} else {
			_, err = conn.Write(b)
		}
		return err
	}}
	_ = a.pumpDirect(vctx, cfg, m.SID, pw)
	if a.ho.frozen() && ctx.Err() == nil && !a.ho.late() {
		release()
		a.handOffConn(conn, m)
		return true
	}
	return false
}
