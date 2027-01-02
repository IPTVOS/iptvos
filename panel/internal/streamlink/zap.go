package streamlink

// Changing channels on a line that has no connection left. The channel a
// viewer left stays in the reports for a while: MPEG-TS until the next one,
// HLS for 30 s, as its player pauses between two segments. The next channel
// does not wait for that:
//
//   - A line with one connection has one viewer: the new channel ends the one
//     before at once. Two devices behind one address that open their channels
//     again by themselves would end each other for ever, so a channel that
//     was ended zapBounces times within zapWindow waits like before.
//   - On a line with more connections the address may have been left by any of
//     its devices, and a channel somebody watches must not end. The new one
//     plays beside the others, up to zapOver sessions over the limit, until
//     the reports show what was left. When nobody left a channel (one device
//     too many), the newest ends after zapGrace, and the address gets no
//     such place for zapBar.

import (
	"context"
	"net/netip"
	"slices"
	"sort"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
)

const (
	// zapGrace is how long a line may be over its limit after the last change
	// of channels: by then every report shows what was left (an HLS session
	// without a request for 30 s, a report every 5 s).
	zapGrace = 40 * time.Second
	zapOver  = 2
	zapBar   = 2 * time.Minute
	// zapQuiet: a live HLS player asks for its playlist more often than this.
	zapQuiet = 20 * time.Second
	// zapProtocol is the first agent protocol that ends a session by its
	// token's nonce and knows ControlYield.
	zapProtocol = 27
	// yieldEvery is how often channels nobody watches are asked for their
	// connection while a viewer waits for it.
	yieldEvery = 400 * time.Millisecond

	zapBounces = 4
	zapWindow  = time.Minute
)

// zapState is a line at an address whose viewers change channels.
type zapState struct {
	until   time.Time // over the limit until then; zero: not
	extra   int       // how many sessions of the address are too many meanwhile
	barred  time.Time // no place over the limit until then
	ended   map[uint64][]time.Time
	refused map[uint64]time.Time // channels that wait, until then
}

// leftChannel: a channel's session whose player went on.
func leftChannel(s uplink.ReportSession) bool {
	return !isTitle(s.Channel) && (s.Idle || !s.Archive && s.QuietMS > zapQuiet.Milliseconds())
}

func (z *zapState) over(now time.Time) bool { return z != nil && now.Before(z.until) }

// bounces: channel ch is being ended and opened again in turns.
func (z *zapState) bounces(ch uint64, now time.Time) bool {
	if z == nil {
		return false
	}
	n := 0
	for _, t := range z.ended[ch] {
		if now.Sub(t) < zapWindow {
			n++
		}
	}
	return n >= zapBounces || now.Before(z.refused[ch])
}

// played is something a viewer's address plays, or asked for just now.
type played struct {
	*screenUse
	asked bool // only tokens: no session is reported yet
}

// room is the answer to a viewer who wants a connection.
type room struct {
	limited bool
	old     []sessionRef // what the new one takes the place of
	ended   []uint64     // the watched channels among them (a line with one connection)
	over    bool         // the line is over its limit until a report shows what was left
	total   int          // the line's connections beside the new one
}

// overLimit: line ln has maxConn connections other than this one (channel
// ch from addr), counting the servers' sessions and the tokens on their
// way (e.mu held; e.tokens already pruned).
//
// A viewer who goes to the next title or channel stays one viewer: the
// session of what the address played before is in the reports for a while
// after its last request. When it is in the way the new one takes its place
// (roomFor); old names the sessions to end then (replaceSessions).
func (e *Engine) overLimit(ln uint64, addr netip.Addr, ch int64, maxConn int, now time.Time) (limited bool, old []sessionRef) {
	r := e.roomFor(ln, addr, ch, maxConn, "", now)
	return r.limited, r.old
}

// agent: the player that asks; "": not known.
func (e *Engine) roomFor(ln uint64, addr netip.Addr, ch int64, maxConn int, agent string, now time.Time) room {
	if maxConn <= 0 {
		return room{}
	}
	all := e.screens(ln, now)
	rule := e.ruleOf(int64(ln))
	var mine func(ip string) bool
	if rule != "" {
		e.pairByAPI(ln, addr, now)
		mine = e.alsoMine(ln, addr, now)
	}
	n, before, coming := e.lineUseOf(all, ln, addr, ch, mine)
	n -= e.zapsElsewhere(ln, addr, now, false)
	var r room
	if rule != "" { // what other viewers play (linerule.go)
		others := e.otherScreens(all, ln, addr, now)
		for _, u := range others {
			if u.panel != "" { // the panel holds it itself
				n++
			}
		}
		freed, old, why := e.ruleRoom(rule, others, ln, addr, uint64(ch), n-maxConn+1, e.playsHere(all, ln, addr, now), now)
		if why != "" {
			e.refuse(lineAt{ln, addr}, why, now)
			return room{limited: true}
		}
		n, r.old = n-freed, old
	}
	if n >= maxConn {
		return room{limited: true}
	}
	list := withTokens(before, coming)
	total := n
	for _, p := range list {
		total += p.connections()
	}
	z := e.zaps[e.zapAt(lineAt{ln, addr}, now)]
	one, live := maxConn == 1 && e.snapshot[int64(ln)].maxConn <= 1, !isTitle(uint64(ch))
	take := func(p *played) {
		total -= p.connections()
		r.old = append(r.old, p.refs...)
		list = slices.DeleteFunc(list, func(o *played) bool { return o == p })
	}
	uses := make([]*screenUse, len(list))
	byUse := map[*screenUse]*played{}
	for i, p := range list {
		uses[i], byUse[p.screenUse] = p.screenUse, p
	}
	bounces := one && live && z.bounces(uint64(ch), now)
	for _, u := range makeRoom(uses, one) {
		if total < maxConn {
			break
		}
		if u.active > 0 && live && !isTitle(u.ch) {
			if bounces {
				continue
			}
			r.ended = append(r.ended, u.ch)
		}
		take(byUse[u])
	}
	if total < maxConn {
		return r
	}
	if one || !live {
		return room{limited: true}
	}
	// a line with several connections: what is quiet was left
	sort.Slice(list, func(i, j int) bool { return list[i].seen.Before(list[j].seen) })
	for _, p := range slices.Clone(list) {
		if total < maxConn {
			return r
		}
		if !isTitle(p.ch) && p.quiet {
			take(p)
		}
	}
	if total < maxConn {
		return r
	}
	r.over = true
	if total > maxConn && !z.over(now) || z != nil && now.Before(z.barred) {
		return room{limited: true}
	}
	for _, p := range list { // such a server does not say what was left
		for _, ref := range p.refs {
			if l := e.live[ref.lb]; l != nil && l.rep.Protocol < idleProtocol {
				return room{limited: true}
			}
		}
	}
	// a viewer who goes on and on: what was opened last is what was left, and
	// before that what this player opened last (another device behind the
	// address may be changing channels, too)
	own := func(p *played) bool { return agent != "" && p.agent == agent && now.Sub(p.since) < zapGrace }
	sort.Slice(list, func(i, j int) bool {
		if a, b := own(list[i]), own(list[j]); a != b {
			return a
		}
		return list[i].since.After(list[j].since)
	})
	for _, p := range slices.Clone(list) {
		if total < maxConn+zapOver {
			break
		}
		if !isTitle(p.ch) {
			take(p)
		}
	}
	if total >= maxConn+zapOver {
		return room{limited: true}
	}
	r.total = total
	return r
}

// withTokens adds what the address asked for and no report shows yet: each
// channel once, and with its session when there is one.
func withTokens(before []*screenUse, coming []issued) []*played {
	var out []*played
	for _, u := range before {
		out = append(out, &played{screenUse: u})
	}
	for _, t := range coming {
		var p *played
		for _, o := range out {
			if o.ch == t.ch && (p == nil || o.since.After(p.since)) {
				p = o
			}
		}
		if p == nil {
			p = &played{asked: true, screenUse: &screenUse{screen: screen{line: t.line, ch: t.ch, ip: t.ip.String()}}}
			out = append(out, p)
		}
		p.active = max(p.active, 1)
		if t.at.After(p.since) {
			p.since, p.agent = t.at, t.agent
		}
		if p.asked || !p.seen.IsZero() && t.at.After(p.seen) {
			p.seen = t.at
		}
		p.quiet = false
		p.refs = append(p.refs, sessionRef{lb: t.lb, nonce: t.nonce})
	}
	return out
}

// takePlace gives a viewer who got a token for channel ch the place roomFor
// found (e.mu held).
func (e *Engine) takePlace(line int64, maxConn int, addr netip.Addr, ch int64, agent string, now time.Time) {
	w := lineAt{uint64(line), addr}
	for i := len(e.tokens) - 1; i >= 0; i-- {
		if t := &e.tokens[i]; t.line == w.line && t.ch == uint64(ch) && t.ip == addr {
			t.agent = agent
			break
		}
	}
	r := e.roomFor(w.line, addr, ch, maxConn, agent, now)
	if !r.limited {
		e.placed(w, now)
	}
	e.replaceSessions(r.old, now)
	w = e.zapAt(w, now)
	if !r.over { // everything counted, the line is within its limit
		if z := e.zaps[w]; z != nil {
			z.until, z.extra = time.Time{}, 0
		}
		if len(r.ended) == 0 {
			return
		}
	}
	z := e.zaps[w]
	if z == nil {
		z = &zapState{ended: map[uint64][]time.Time{}, refused: map[uint64]time.Time{}}
		if e.zaps == nil {
			e.zaps = map[lineAt]*zapState{}
		}
		e.zaps[w] = z
	}
	for _, c := range r.ended {
		z.ended[c] = append(slices.DeleteFunc(z.ended[c], func(t time.Time) bool { return now.Sub(t) >= zapWindow }), now)
	}
	if !r.over {
		return
	}
	z.until, z.extra = now.Add(zapGrace), r.total+1-maxConn
}

// zapsElsewhere is how many of the line's connections at other addresses are
// there only until a report shows which one was left: they are in nobody's
// way. playing: only of what the reports show as played (e.mu held).
func (e *Engine) zapsElsewhere(ln uint64, addr netip.Addr, now time.Time, playing bool) int {
	n := 0
	self := e.zapAt(lineAt{ln, addr}, now)
	for w, z := range e.zaps {
		if w.line != ln || w == self || !z.over(now) {
			continue
		}
		seen := map[uint64]bool{} // the channels it plays or asked for
		for _, s := range e.sessionsOf(ln, w.ip, now) {
			if !playing || !leftChannel(s) {
				seen[s.Channel] = true
			}
		}
		for _, t := range e.tokens {
			if !playing && t.line == ln && t.ip == w.ip && e.pending(t) {
				seen[t.ch] = true
			}
		}
		n += max(0, min(z.extra, len(seen)-1))
	}
	return n
}

// sessionsOf is what the reports show of a line at an address (e.mu held).
func (e *Engine) sessionsOf(ln uint64, addr netip.Addr, now time.Time) []uplink.ReportSession {
	var out []uplink.ReportSession
	ip := addr.String()
	for _, l := range e.live {
		if !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			continue
		}
		for _, s := range l.rep.Sessions {
			if s.Line == ln && s.IP == ip && !e.ended(s.Session, now) {
				out = append(out, s)
			}
		}
	}
	return out
}

// zapRefused: a player that opens its ended channel again and again by
// itself waits as long as it does so (e.mu held).
func (e *Engine) zapRefused(w lineAt, ch uint64, now time.Time) {
	z := e.zaps[e.zapAt(w, now)]
	if z == nil {
		return
	}
	if z.bounces(ch, now) {
		z.refused[ch] = now.Add(zapWindow)
	}
	if now.Before(z.barred) {
		z.barred = now.Add(zapBar)
	}
}

// zapSpare is how many sessions lines may have over their limits now, and
// the lines at addresses whose time for that is over (e.mu held).
func (e *Engine) zapSpare(now time.Time) (spare map[uint64]int, ended []lineAt) {
	spare = map[uint64]int{}
	for w, z := range e.zaps {
		switch {
		case z.over(now):
			spare[w.line] += zapOver
		case !z.until.IsZero():
			z.until, z.extra = time.Time{}, 0
			ended = append(ended, w)
		}
	}
	return spare, ended
}

// zapsEnded tells whether a line's time over its limit has ended, and
// forgets what is of no use any more (e.mu held).
func (e *Engine) zapsEnded(now time.Time) bool {
	due := false
	for w, z := range e.zaps {
		if !z.until.IsZero() {
			due = due || !z.over(now)
			continue
		}
		for c, list := range z.ended {
			if now.Sub(list[len(list)-1]) >= zapWindow {
				delete(z.ended, c)
			}
		}
		for c, t := range z.refused {
			if now.After(t) {
				delete(z.refused, c)
			}
		}
		if len(z.ended) == 0 && len(z.refused) == 0 && now.After(z.barred) {
			delete(e.zaps, w)
		}
	}
	return due
}

// untilProvider asks play again when the provider had no connection left for
// channel ch, and one frees at once: the viewer's own last channel's, or that
// of a channel nobody watches, which would keep it until its idle time is
// over.
func (e *Engine) untilProvider(ctx context.Context, line int64, maxConn int, ip string, ch int64, play func()) {
	addr, err := netip.ParseAddr(ip)
	if err != nil || playscheme.WaitsNot(ctx) || playscheme.IsProbe(ctx) {
		return
	}
	free := maxConn
	if maxConn > 0 {
		if free -= e.panelConnections(ctx, line, maxConn, ip); free <= 0 {
			return
		}
	}
	w := lineAt{uint64(line), addr.Unmap()}
	e.mu.Lock()
	now := time.Now()
	old, ok := e.leaves(w, free, ch, playscheme.Agent(ctx), now)
	if !ok || len(e.freeable(ch, old, now)) == 0 && !old.direct || e.waiting[w] >= limitWaiters {
		e.mu.Unlock()
		return
	}
	e.takePlace(line, free, w.ip, ch, playscheme.Agent(ctx), now)
	if e.waiting == nil {
		e.waiting = map[lineAt]int{}
	}
	e.waiting[w]++
	if e.wanted == nil {
		e.wanted = map[string]int{}
	}
	e.wanted[chanID(ch)]++ // a Live channel leaves it the connection (keeprun.go)
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		if e.wanted[chanID(ch)]--; e.wanted[chanID(ch)] <= 0 {
			delete(e.wanted, chanID(ch))
		}
		if e.waiting[w]--; e.waiting[w] <= 0 {
			delete(e.waiting, w)
		}
		e.mu.Unlock()
	}()
	var asked time.Time
	for n, deadline := 0, time.Now().Add(limitWait); time.Now().Before(deadline); {
		if time.Since(asked) >= yieldEvery { // again: its last viewer may just be leaving, or another one came
			e.mu.Lock()
			list := e.freeable(ch, old, time.Now())
			e.mu.Unlock()
			if len(list) > 0 {
				c := list[n%len(list)]
				e.hub.Send(c.lb, uplink.Message{Type: uplink.MsgControl, Controls: []uplink.ChannelControl{{Channel: c.ch, Action: uplink.ControlYield}}})
			}
			n, asked = n+1, time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
		now := time.Now()
		e.mu.Lock()
		e.pruneTokens(now)
		full := e.providerFull(w.line, w.ip, ch, now) || e.poolFull(ch, now)
		e.mu.Unlock()
		if !full {
			play()
			return
		}
	}
}

// idleChannel is a channel that holds a provider's connection on a server.
type idleChannel struct {
	lb   uint32
	ch   string
	prov int64
	own  bool // the viewer leaves it
	at   time.Time
}

// channelAt is a channel on a server.
type channelAt struct {
	lb uint32
	ch string
}

// leaving is what a viewer leaves for another channel.
type leaving struct {
	reported map[channelAt]int  // its sessions in the reports
	asked    map[channelAt]bool // its tokens no report shows a session of
	idle     bool               // nor do sessions count that play nothing now (idleForLive)
	direct   bool               // a Direct Stream connection of the new channel's provider frees with a session
}

// leaves is what the viewer leaves for channel ch. False: the line has no
// place for it (e.mu held).
func (e *Engine) leaves(w lineAt, maxConn int, ch int64, agent string, now time.Time) (leaving, bool) {
	out := leaving{reported: map[channelAt]int{}, asked: map[channelAt]bool{}}
	r := e.roomFor(w.line, w.ip, ch, maxConn, agent, now)
	if r.limited || e.hub == nil {
		return out, false
	}
	to := e.chanInfo[chanID(ch)]
	for _, ref := range r.old {
		l := e.live[ref.lb]
		if l == nil || ref.sid == "" {
			continue
		}
		for _, s := range l.rep.Sessions {
			if s.Session != ref.sid || isTitle(s.Channel) {
				continue
			}
			id := chanID(int64(s.Channel))
			out.reported[channelAt{ref.lb, id}]++
			from := e.chanInfo[id]
			out.direct = out.direct || to.Opts.DirectStream && from.Opts.DirectStream && from.First == to.First
		}
	}
	for _, t := range e.tokens {
		if !isTitle(t.ch) && slices.Contains(r.old, sessionRef{lb: t.lb, nonce: t.nonce}) {
			out.asked[channelAt{t.lb, chanID(int64(t.ch))}] = true
		}
	}
	return out, true
}

// freeable is the channels whose provider connection channel ch can have,
// as nobody else watches, records or relays them: what the viewer leaves
// (old) first, then the one that began first (e.mu held).
func (e *Engine) freeable(ch int64, old leaving, now time.Time) []idleChannel {
	needs := map[int64]bool{}
	for _, s := range e.chanSrc[chanID(ch)] {
		needs[s.Provider] = needs[s.Provider] || s.Pool
	}
	out := e.unwatchedOn(needs, old, now)
	return slices.DeleteFunc(out, func(c idleChannel) bool { return c.ch == chanID(ch) })
}

// unwatchedOn is the channels on demand that hold a connection of the
// providers needs and that nobody but old's viewer watches. A channel that
// runs all the time (Live, catch-up) is none of them (e.mu held).
func (e *Engine) unwatchedOn(needs map[int64]bool, old leaving, now time.Time) []idleChannel {
	coming := map[channelAt]bool{}
	for _, t := range e.tokens {
		if c := (channelAt{t.lb, chanID(int64(t.ch))}); !isTitle(t.ch) && !old.asked[c] && e.pending(t) {
			coming[c] = true
		}
	}
	at := e.clockNow(now)
	watched := map[uint32]map[string]int{} // per server: the channels in question and who watches them
	var out []idleChannel
	for k, s := range e.slots {
		l, c, info := e.live[k.lb], channelAt{k.lb, s.ch}, e.chanInfo[s.ch]
		if !needs[s.prov] || s.title != nil || k.holder != stickyKey(s.ch, s.prov) || info.Opts.DirectStream || info.Opts.KeepsAt(at) ||
			l == nil || !l.connected || l.rep.Protocol < zapProtocol || coming[c] || timeshiftOf(nil, e.planView, s.ch) == k.lb && !info.yieldsPlan() {
			continue
		}
		if watched[k.lb] == nil {
			watched[k.lb] = map[string]int{}
		}
		watched[k.lb][s.ch] = 0
		out = append(out, idleChannel{lb: k.lb, ch: s.ch, prov: s.prov, own: old.reported[c] > 0 || old.asked[c], at: s.at})
	}
	for lb, chans := range watched {
		rep, sessions := &e.live[lb].rep, map[string]int{}
		for _, ss := range rep.Sessions { // of a channel that just starts: the states may not have it yet
			if !isTitle(ss.Channel) && !ss.Archive && !(old.idle && ss.Idle) {
				if id := chanID(int64(ss.Channel)); has(chans, id) {
					sessions[id]++
				}
			}
		}
		for _, st := range rep.ChannelStates { // relays to other servers are in it too
			if has(chans, st.ID) {
				chans[st.ID] = st.Viewers
			}
		}
		for id, n := range sessions {
			chans[id] = max(chans[id], n)
		}
	}
	out = slices.DeleteFunc(out, func(c idleChannel) bool {
		return watched[c.lb][c.ch] > old.reported[channelAt{c.lb, c.ch}]
	})
	sortIdle(out)
	return out
}

func has(m map[string]int, k string) bool { _, ok := m[k]; return ok }
