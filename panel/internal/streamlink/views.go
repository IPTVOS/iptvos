package streamlink

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The admin views on 2.0 (#82): the connection list and kick, the channel's
// live state and tracks, start / stop / restart, the lines' connection
// counts. Everything comes from the servers' last reports (fresh ones only)
// and goes out over their control streams; the admin package keeps its
// pages and only takes its data from here while the engine is active.

// adminProtocol is the first protocol whose reports carry what these views
// need beyond the dashboard (session bytes, failures, tracks) and whose
// agents take the control message. An older agent's sessions are listed
// without bytes; its channels have no tracks and no start history.
const adminProtocol = 7

// qualitiesProtocol is the protocol version whose agents make a channel's
// lower qualities; an older one offers the channel as it comes.
const qualitiesProtocol = 28

// LiveSession is a viewer's session on a stream server.
type LiveSession struct {
	Server     uint32
	ServerName string
	Session    string
	Line       int64
	Channel    int64 // a live channel's stream id (0: a VOD file)
	ItemID     int64 // a VOD title: the movie, or the episode's series
	EpisodeID  int64 // an episode (VOD)
	IP         string
	Started    time.Time
	Bytes      int64
	UserAgent  string
	Skips      int    // pieces its connection was too slow for (MPEG-TS)
	Picture    string // the lower quality its player gets, by its height ("480p"); "": the channel as it comes
	Preview    bool   // a staff preview (PreviewLine), not a line's viewer
	// Quality: how well its connection keeps up (viewquality.go; no verdict: not judged).
	Quality ViewQuality
	// NotPreferred: the line prefers another server (linerule.go), and why the
	// viewer is not there, as far as the panel sees it now: away (that server
	// is away or takes no viewers), channel (it does not carry the channel),
	// room (it had no room for him), other (a title or a recording it could
	// not give him). "": the line prefers none, or he is there.
	NotPreferred string

	vod  uint64 // the VOD title number (0: live)
	peer string
	idle bool
	arch bool // it plays the channel's recording
}

// kickHold is how long a kicked session stays out of the list while its
// server's next reports may still carry it.
const kickHold = 15 * time.Second

// Sessions lists the sessions of the servers' fresh reports, newest first;
// kicked ones are left out.
func (e *Engine) Sessions() []LiveSession {
	out := e.sessions(time.Now())
	// a VOD title's file names its movie, or its episode and series
	e.vod.mu.Lock()
	for i := range out {
		if n := out[i].vod; n != 0 {
			if f, ok := e.vod.byNum[n]; ok && f.ItemID != nil {
				out[i].ItemID = *f.ItemID
			}
		}
	}
	e.vod.mu.Unlock()
	for i := range out {
		if out[i].ItemID == 0 && out[i].EpisodeID != 0 {
			out[i].ItemID = e.seriesOf(out[i].vod)
		}
	}
	return out
}

func (e *Engine) sessions(now time.Time) []LiveSession {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []LiveSession
	for id, l := range e.live {
		if !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			continue
		}
		name := e.servers[id].Name
		heights := map[uint64]map[string]int{} // of the lower qualities, by channel and key
		for _, cs := range l.rep.ChannelStates {
			if sid, ok := streamOf(cs.ID); ok && len(cs.Qualities) > 0 {
				m := map[string]int{}
				for _, q := range cs.Qualities {
					m[q.Key] = q.Height
				}
				heights[uint64(sid)] = m
			}
		}
		for _, s := range l.rep.Sessions {
			if until, ok := e.kicked[s.Session]; ok && now.Before(until) {
				continue
			}
			ls := LiveSession{Server: id, ServerName: name, Session: s.Session, Line: int64(s.Line), IP: s.IP, Started: s.Started,
				Bytes: s.Bytes, Skips: s.Skips, UserAgent: s.UserAgent, Preview: s.Line == PreviewLine, peer: s.Peer, idle: s.Idle, arch: s.Archive}
			ls.Quality = e.quality(id, s.Session, now)
			if s.Channel&uplink.VODChannel(0) != 0 {
				ls.vod = s.Channel &^ uplink.VODChannel(0)
				switch n := int64(ls.vod); {
				case n >= vodEpisodeOffset:
					ls.EpisodeID = n - vodEpisodeOffset
				case n >= vodMovieOffset:
					ls.ItemID = n - vodMovieOffset
				}
			} else {
				ls.Channel = int64(s.Channel)
				if h := heights[s.Channel][s.Quality]; h > 0 {
					ls.Picture = strconv.Itoa(h) + "p"
				}
			}
			if want := e.snapshot[ls.Line].prefer; want != 0 && want != id && !ls.Preview {
				switch {
				case !e.usable(want, now):
					ls.NotPreferred = "away"
				case ls.Channel == 0 || ls.arch:
					ls.NotPreferred = "other"
				case !e.servable(want, chanID(ls.Channel), now):
					ls.NotPreferred = "channel"
				default:
					ls.NotPreferred = "room"
				}
			}
			out = append(out, ls)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Started.Equal(out[j].Started) {
			return out[i].Started.After(out[j].Started)
		}
		return out[i].Session < out[j].Session
	})
	return out
}

// ErrNoSession: the session is not in its server's report (it ended).
var ErrNoSession = errors.New("streamlink: no such session")

// ErrNotSent: the server's control stream did not take the message.
var ErrNotSent = errors.New("streamlink: the stream server did not take the message")

// Kick ends a session on its server at once (a close at now); its viewer's
// connection ends there and the session counts no more.
func (e *Engine) Kick(server uint32, session string) error {
	now := time.Now()
	e.mu.Lock()
	l, found := e.live[server], false
	if l != nil && l.connected {
		for _, s := range l.rep.Sessions {
			found = found || s.Session == session
		}
	}
	e.mu.Unlock()
	if !found {
		return ErrNoSession
	}
	if !e.hub.Send(server, uplink.Message{Type: uplink.MsgClose, Close: []uplink.SessionClose{{Session: session, At: now}}}) {
		return ErrNotSent
	}
	e.mu.Lock()
	for sid, until := range e.kicked {
		if now.After(until) {
			delete(e.kicked, sid)
		}
	}
	e.kicked[session] = now.Add(kickHold)
	e.mu.Unlock()
	e.log.Info("session kicked", "lb", server, "session", session)
	return nil
}

// EndLine ends a line's sessions on every server now; it may play again with
// a new token.
func (e *Engine) EndLine(line int64) {
	e.revoke(map[uint64]time.Time{uint64(line): time.Now()})
}

// LineConnections counts each line's sessions on the servers (live and
// VOD): what the line uses of its connections.
func (e *Engine) LineConnections() map[int64]int {
	out := map[int64]int{}
	titles := map[screen]*screenUse{}
	for _, s := range e.sessions(time.Now()) {
		if s.Preview {
			continue
		}
		if s.vod == 0 {
			out[s.Line]++
			continue
		}
		k := screen{line: uint64(s.Line), ch: s.vod, ip: s.IP, peer: s.peer} // one connection however often its player opened it
		if titles[k] == nil {
			titles[k] = &screenUse{screen: k}
		}
		if !s.idle {
			titles[k].active++
		}
	}
	for k, u := range titles {
		out[int64(k.line)] += u.connections()
	}
	return out
}

// ChannelLive is a channel's state over the servers that run it.
type ChannelLive struct {
	Online  bool       // a source plays on a server
	Since   *time.Time // the longest running server's start
	State   string     // running | starting | down (the dashboard's rule)
	Viewers int
	Source  int // the playing source where it is read from the provider (0 the primary)
	Sources int
	InKbps  int // the source's rate (the server that reads the provider)
	OutKbps int // sent to viewers, all servers
	// Tracks: the output's streams as a server probed them (the one that
	// reads the provider first), nil before a protocol 7 agent probed it.
	Tracks       *uplink.Tracks
	TracksServer uint32
	TracksName   string
	TracksAt     time.Time
	LastFailure  string
	// Quality: what the servers' meters see in its output (protocol 16,
	// #131), merged: a problem one server sees counts.
	Quality uplink.ChannelQuality
	// TranscodeSlow: a server converts it more slowly than it plays.
	TranscodeSlow bool
	// Transcode: how the server that reads its source converts it (nil: it
	// is not converted, or an agent that does not say), and that server.
	Transcode       *uplink.ChannelTranscode
	TranscodeServer string
	// Qualities: its lower qualities on every server that runs it.
	Qualities []ServerQuality
	// Input: the playing source's packets were damaged in the last minute
	// (nil: not worth telling), as the server that reads the provider counts
	// them; without its word, the worst another server reports.
	Input *uplink.ChannelInput
}

// ServerQuality is a lower quality of a channel on one server. A server whose
// agent does not make them has one without a key and with the note
// QualityOldAgent: there the channel is offered as it comes.
type ServerQuality struct {
	uplink.ChannelRendition
	Server string `json:"server"`
}

// QualityOldAgent is the panel's own note beside the agent's (uplink.Quality…).
const QualityOldAgent = "old_agent"

// ServersUp tells whether a stream server is connected and reports.
func (e *Engine) ServersUp() bool {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, l := range e.live {
		if l.connected && !l.repAt.IsZero() && now.Sub(l.repAt) <= reportFresh {
			return true
		}
	}
	return false
}

// LiveChannels is every channel some fresh report shows started, by its
// stream id.
func (e *Engine) LiveChannels() map[int64]ChannelLive {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[int64]ChannelLive{}
	type pick struct {
		seed bool
		at   time.Time
	}
	tracksBy := map[int64]pick{}
	inBy := map[int64]bool{} // the source rate came from the source node
	// the damaged input came from the source node
	inputBy := map[int64]bool{}
	ids := make([]uint32, 0, len(e.live))
	for id := range e.live {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		l := e.live[id]
		if !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh || l.rep.Protocol < detailProtocol {
			continue
		}
		for _, cs := range l.rep.ChannelStates {
			sid, ok := streamOf(cs.ID)
			if !ok {
				continue
			}
			c, seen := out[sid]
			seed := e.sources[cs.ID] == id
			c.OutKbps += int(cs.OutBps / 1000)
			if !seen || cs.Sources > c.Sources {
				c.Sources = cs.Sources
			}
			if cs.State == uplink.ChannelRunning {
				if since := l.repAt.Add(-time.Duration(cs.UptimeSeconds) * time.Second); c.Since == nil || since.Before(*c.Since) {
					c.Since = &since
				}
				if !c.Online || seed {
					c.Source = cs.Source
				}
				c.Online = true
			}
			if in := int(cs.InBps / 1000); seed || (!inBy[sid] && in > c.InKbps) {
				c.InKbps = in
				inBy[sid] = inBy[sid] || seed
			}
			if q := cs.Quality; q != nil && cs.State == uplink.ChannelRunning {
				c.Quality.Frozen = c.Quality.Frozen || q.Frozen
				c.Quality.NoAudio = c.Quality.NoAudio || q.NoAudio
				c.Quality.Silent = c.Quality.Silent || q.Silent
				c.Quality.Loops = max(c.Quality.Loops, q.Loops)
			}
			c.TranscodeSlow = c.TranscodeSlow || cs.TranscodeSlow
			if cs.Transcode != nil && (c.Transcode == nil || seed) {
				c.Transcode, c.TranscodeServer = cs.Transcode, e.servers[id].Name
			}
			for _, q := range cs.Qualities {
				c.Qualities = append(c.Qualities, ServerQuality{q, e.servers[id].Name})
			}
			if l.rep.Protocol < qualitiesProtocol && len(e.chanInfo[cs.ID].Opts.Qualities) > 0 {
				c.Qualities = append(c.Qualities, ServerQuality{uplink.ChannelRendition{Note: QualityOldAgent}, e.servers[id].Name})
			}
			if in := cs.Input; in != nil && cs.State == uplink.ChannelRunning && (seed || !inputBy[sid] && (c.Input == nil || in.Seconds > c.Input.Seconds)) {
				c.Input = in
				inputBy[sid] = inputBy[sid] || seed
			}
			if cs.LastFailure != "" && (c.LastFailure == "" || seed) {
				c.LastFailure = cs.LastFailure
			}
			switch {
			case cs.State == uplink.ChannelRunning || c.State == uplink.ChannelRunning:
				c.State = uplink.ChannelRunning
			case cs.State == uplink.ChannelStarting || c.State == uplink.ChannelStarting:
				c.State = uplink.ChannelStarting
			default:
				c.State = uplink.ChannelDown
			}
			if cs.Tracks != nil {
				p, had := tracksBy[sid]
				if !had || (seed && !p.seed) {
					c.Tracks, c.TracksServer, c.TracksName, c.TracksAt = cs.Tracks, id, e.servers[id].Name, l.repAt
					tracksBy[sid] = pick{seed: seed, at: l.repAt}
				}
			}
			out[sid] = c
		}
	}
	// the viewers are the sessions: a channel's own count on a server also
	// holds the relays that read it from there
	for _, l := range e.live {
		if !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			continue
		}
		for _, s := range l.rep.Sessions {
			if c, ok := out[int64(s.Channel)]; ok && s.Channel&uplink.VODChannel(0) == 0 && s.Line != PreviewLine && !s.Idle {
				c.Viewers++
				out[int64(s.Channel)] = c
			}
		}
	}
	return out
}

// RunningChannels maps every channel a source plays on to the source that
// plays (on its source node, else on the first server that reported it; 0
// the primary).
func (e *Engine) RunningChannels() map[int64]int {
	out := map[int64]int{}
	for id, c := range e.LiveChannels() {
		if c.Online {
			out[id] = c.Source
		}
	}
	return out
}

// streamOf is the stream id of an agent channel id ("c<id>").
func streamOf(key string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimPrefix(key, "c"), 10, 64)
	return n, err == nil && strings.HasPrefix(key, "c") && n > 0
}

// ---- start, stop, restart ---------------------------------------------------

// startWait is how long a start with wait waits for the channel to play;
// carryWait how long a start waits for a server to carry a channel that was
// just added to the list.
const (
	startWait = 30 * time.Second
	carryWait = 5 * time.Second
)

// ControlFailure is a server that did not take a control.
type ControlFailure struct {
	Server uint32 `json:"server"`
	Name   string `json:"name"`
	Error  string `json:"error"`
}

// carriers are the servers that run channel key now (by their fresh
// reports) and the server a start goes to: its source node, else the first
// of its servers that can take viewers (e.mu held).
func (e *Engine) carriers(key string, now time.Time) (running []uint32, target uint32) {
	for id, l := range e.live {
		if !l.connected || now.Sub(l.repAt) > reportFresh {
			continue
		}
		for _, cs := range l.rep.ChannelStates {
			if cs.ID == key {
				running = append(running, id)
			}
		}
	}
	sort.Slice(running, func(i, j int) bool { return running[i] < running[j] })
	if src := e.sources[key]; src != 0 && e.servable(src, key, now) {
		return running, src
	}
	for _, id := range e.orders[key] {
		if e.servable(id, key, now) {
			return running, id
		}
	}
	return running, 0
}

// control sends a channel control to server id; false when the server's
// agent is too old for it or its stream did not take it (e.mu not held).
func (e *Engine) control(id uint32, key, action string) error {
	e.mu.Lock()
	l := e.live[id]
	old := l == nil || l.rep.Protocol < adminProtocol
	e.mu.Unlock()
	if old {
		return errOldAgent
	}
	if !e.hub.Send(id, uplink.Message{Type: uplink.MsgControl, Controls: []uplink.ChannelControl{{Channel: key, Action: action}}}) {
		return ErrNotSent
	}
	return nil
}

var errOldAgent = errors.New("streamlink: the server's agent is older than protocol 7 (update it)")

// StartChannel starts channel id where its viewers would watch it (its
// source node), like a viewer would; with nobody watching it stops again
// after the agent's idle time. With wait it returns how the start went
// (at most startWait): the start history's entry for that server.
// Without a server that can take it the attempt says no_server.
func (e *Engine) StartChannel(ctx context.Context, id int64, wait bool) store.StartAttempt {
	key := chanID(id)
	now := time.Now()
	e.mu.Lock()
	_, target := e.carriers(key, now)
	off := e.providerOff(id)
	e.mu.Unlock()
	if target == 0 || off { // not in the servers' list yet (a new channel, just un-stopped, its provider enabled): send it now
		e.mu.Lock()
		e.dirty = true
		e.mu.Unlock()
		e.rebuild(ctx)
		deadline := time.Now().Add(carryWait)
		for target == 0 && time.Now().Before(deadline) && ctx.Err() == nil {
			time.Sleep(100 * time.Millisecond)
			e.mu.Lock()
			if e.providerOff(id) { // no server will ever carry it
				e.mu.Unlock()
				break
			}
			_, target = e.carriers(key, time.Now())
			e.mu.Unlock()
		}
	}
	e.mu.Lock()
	if off = e.providerOff(id); off {
		target = 0
	}
	name := e.servers[target].Name
	e.mu.Unlock()
	a := store.StartAttempt{StreamID: id, Server: int(target), ServerName: name, At: now, Since: now}
	if target == 0 {
		a.Reason = store.StartNoServer
		if off {
			a.Reason = store.StartProviderOff
		}
		e.noteStart(startEvent{stream: id, reason: a.Reason, at: now})
		return a
	}
	if err := e.control(target, key, uplink.ControlStart); err != nil {
		a.Reason, a.Detail = store.StartUnreachable, err.Error()
		e.noteStart(startEvent{stream: id, server: target, reason: a.Reason, detail: a.Detail, at: now})
		return a
	}
	if !wait {
		return a
	}
	return e.waitStart(ctx, id, target, now, a)
}

// providerOff: every source of channel id is a disabled provider's
// (e.mu held).
func (e *Engine) providerOff(id int64) bool {
	return slices.ContainsFunc(e.provOff, func(c ChannelRef) bool { return c.ID == id })
}

// waitStart waits for the outcome of a start the report tracker sees on
// server target after sent.
func (e *Engine) waitStart(ctx context.Context, id int64, target uint32, sent time.Time, a store.StartAttempt) store.StartAttempt {
	ctx, cancel := context.WithTimeout(ctx, startWait)
	defer cancel()
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	k := trackKey{target, chanID(id)}
	for {
		e.mu.Lock()
		o, ok := e.outcomes[k]
		if !ok || o.at.Before(sent) { // a channel that already ran (or was down) has no new outcome: its state now
			o, ok = e.stateNow(target, k.key, sent)
		}
		e.mu.Unlock()
		if ok {
			a.At, a.OK, a.Reason, a.Detail = o.at, o.ok, o.reason, o.detail
			return a
		}
		select {
		case <-ctx.Done():
			a.At, a.Reason = time.Now(), store.StartWarmTimeout
			return a
		case <-t.C:
		}
	}
}

// stateNow is channel key's state on server id in a report received after
// t, as an outcome: running or down (false: neither, or no such report)
// (e.mu held).
func (e *Engine) stateNow(id uint32, key string, t time.Time) (startEvent, bool) {
	l := e.live[id]
	if l == nil || !l.repAt.After(t) {
		return startEvent{}, false
	}
	for _, cs := range l.rep.ChannelStates {
		if cs.ID != key {
			continue
		}
		switch cs.State {
		case uplink.ChannelRunning:
			return startEvent{ok: true, at: l.repAt}, true
		case uplink.ChannelDown:
			return startEvent{reason: failureReason(cs.LastFailure), detail: cs.LastFailure, at: l.repAt}, true
		}
	}
	return startEvent{}, false
}

// RestartChannel has every server that runs channel id read its sources
// again, the viewers staying; restarted: at least one took it. A channel
// that runs nowhere is not restarted (the caller starts it).
func (e *Engine) RestartChannel(ctx context.Context, id int64) (restarted bool, failed []ControlFailure) {
	key := chanID(id)
	e.mu.Lock()
	running, _ := e.carriers(key, time.Now())
	names := map[uint32]string{}
	for _, s := range running {
		names[s] = e.servers[s].Name
	}
	e.mu.Unlock()
	for _, s := range running {
		if err := e.control(s, key, uplink.ControlRestart); err != nil {
			failed = append(failed, ControlFailure{Server: s, Name: names[s], Error: err.Error()})
			e.noteStart(startEvent{stream: id, server: s, reason: store.StartRestartFailed, detail: err.Error(), at: time.Now()})
			continue
		}
		restarted = true
	}
	if restarted {
		e.log.Info("channel restarted on its servers", "channel", key, "servers", len(running)-len(failed))
	}
	return restarted, failed
}

// StopChannels ends channels ids now (call it after marking them stopped):
// the channel list without them goes out at once, their servers stop them,
// and their sessions close, but those that play what was recorded. It
// returns the sessions that were open on them.
func (e *Engine) StopChannels(ctx context.Context, ids []int64) int {
	want := map[int64]bool{}
	for _, id := range ids {
		want[id] = true
	}
	open := e.Sessions()
	running := map[int64][]uint32{}
	e.mu.Lock()
	for _, id := range ids {
		running[id], _ = e.carriers(chanID(id), time.Now())
	}
	e.dirty = true
	e.mu.Unlock()
	e.rebuild(ctx) // the channels leave the list; their sessions close (deniedSessions)
	n := 0
	e.mu.Lock()
	for _, s := range open {
		if want[s.Channel] && !(s.arch && e.stoppedRec[s.Channel]) {
			n++
		}
	}
	e.mu.Unlock()
	for id, servers := range running {
		for _, s := range servers {
			if err := e.control(s, chanID(id), uplink.ControlStop); err != nil && !errors.Is(err, errOldAgent) {
				e.log.Warn("channel stop not sent", "lb", s, "channel", chanID(id), "err", err)
			}
		}
	}
	return n
}

// Refresh sends the servers the channels as the database has them now, not
// on the next tick.
func (e *Engine) Refresh(ctx context.Context) { e.rebuild(ctx) }

// rebuild builds the channel list and sends the routes now
// (a stop or a start after one: not on the next tick).
func (e *Engine) rebuild(ctx context.Context) {
	if err := e.Build(ctx); err != nil {
		e.log.Warn("lines and channels not read", "err", err)
	}
	e.route(ctx)
}
