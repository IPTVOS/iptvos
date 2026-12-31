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
	// zapGrace is how long a line may be over its limit after a change of
	// channels: an HLS session counts as left after 30 s, a report comes
	// every 5 s.
	zapGrace = 45 * time.Second
	// zapStreak ends the grace of an address that goes on changing channels
	// with all its sessions watched.
	zapStreak = 3 * time.Minute
	zapOver   = 2
	zapBar    = 2 * time.Minute
	// zapQuiet: a live HLS player asks for its playlist more often than this.
	zapQuiet = 15 * time.Second

	zapBounces = 4
	zapWindow  = time.Minute
)

// zapState is a line at an address whose viewers change channels.
type zapState struct {
	since, until time.Time // over the limit; zero: not
	barred       time.Time // no place over the limit until then
	ended        map[uint64][]time.Time
	refused      map[uint64]time.Time // channels that wait, until then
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
	first   bool         // it was not before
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
	r := e.roomFor(ln, addr, ch, maxConn, now)
	return r.limited, r.old
}

func (e *Engine) roomFor(ln uint64, addr netip.Addr, ch int64, maxConn int, now time.Time) room {
	if maxConn <= 0 {
		return room{}
	}
	n, before, coming := e.lineUse(ln, addr, ch, now)
	if n >= maxConn {
		return room{limited: true}
	}
	list := withTokens(before, coming)
	total := n
	for _, p := range list {
		total += p.connections()
	}
	z := e.zaps[lineAt{ln, addr}]
	one, live := maxConn == 1 && e.snapshot[int64(ln)].maxConn <= 1, !isTitle(uint64(ch))
	var r room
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
		if !isTitle(p.ch) && !p.seen.IsZero() && now.Sub(p.seen) > zapQuiet {
			take(p)
		}
	}
	if total < maxConn {
		return r
	}
	r.over, r.first = true, total == maxConn
	if !r.first && !z.over(now) || r.first && z != nil && now.Before(z.barred) {
		return room{limited: true}
	}
	for _, p := range list { // such a server does not say what was left
		for _, ref := range p.refs {
			if l := e.live[ref.lb]; l != nil && l.rep.Protocol < idleProtocol {
				return room{limited: true}
			}
		}
	}
	// a viewer who goes on and on: what was opened last is what was left
	sort.Slice(list, func(i, j int) bool { return list[i].since.After(list[j].since) })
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
			p.since = t.at
		}
		if p.asked || !p.seen.IsZero() && t.at.After(p.seen) {
			p.seen = t.at
		}
		p.refs = append(p.refs, sessionRef{lb: t.lb, nonce: t.nonce})
	}
	return out
}

// takePlace gives a viewer who got a token for channel ch the place roomFor
// found (e.mu held).
func (e *Engine) takePlace(line int64, maxConn int, addr netip.Addr, ch int64, now time.Time) {
	w := lineAt{uint64(line), addr}
	r := e.roomFor(w.line, addr, ch, maxConn, now)
	e.replaceSessions(r.old, now)
	if !r.over && len(r.ended) == 0 {
		return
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
	if r.first {
		z.since = now
	}
	if until := now.Add(zapGrace); until.Before(z.since.Add(zapStreak)) {
		z.until = until
	}
}

// zapRefused: a player that opens its ended channel again and again by
// itself waits as long as it does so (e.mu held).
func (e *Engine) zapRefused(w lineAt, ch uint64, now time.Time) {
	z := e.zaps[w]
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
// the lines whose time for that is over (e.mu held).
func (e *Engine) zapSpare(now time.Time) (spare map[uint64]int, ended map[uint64]*zapState) {
	spare, ended = map[uint64]int{}, map[uint64]*zapState{}
	for w, z := range e.zaps {
		switch {
		case z.over(now):
			spare[w.line] += zapOver
		case !z.until.IsZero():
			z.since, z.until = time.Time{}, time.Time{}
			ended[w.line] = z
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
	if e.waiting[w] >= limitWaiters || !e.freeConnection(w, free, ch, time.Now()) {
		e.mu.Unlock()
		return
	}
	if e.waiting == nil {
		e.waiting = map[lineAt]int{}
	}
	e.waiting[w]++
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		if e.waiting[w]--; e.waiting[w] <= 0 {
			delete(e.waiting, w)
		}
		e.mu.Unlock()
	}()
	for deadline := time.Now().Add(limitWait); time.Now().Before(deadline); {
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

// freeConnection ends what the viewer's address played before, when channel
// ch takes its place, and asks for the connection of a channel nobody watches
// (e.mu held). False: none will free.
func (e *Engine) freeConnection(w lineAt, maxConn int, ch int64, now time.Time) bool {
	r := e.roomFor(w.line, w.ip, ch, maxConn, now)
	if r.limited {
		return false
	}
	own := map[string]bool{} // the channels the viewer leaves
	for _, ref := range r.old {
		if l := e.live[ref.lb]; l != nil {
			for _, s := range l.rep.Sessions {
				if s.Session == ref.sid {
					own[chanID(int64(s.Channel))] = true
				}
			}
		}
		for _, t := range e.tokens {
			if ref.sid == "" && t.nonce == ref.nonce {
				own[chanID(int64(t.ch))] = true
			}
		}
	}
	e.takePlace(int64(w.line), maxConn, w.ip, ch, now)
	watched := map[string]bool{} // "<server>/<channel>"
	for id, l := range e.live {
		for _, s := range l.rep.Sessions {
			if !s.Idle && !e.ended(s.Session, now) {
				watched[lbID(id)+"/"+chanID(int64(s.Channel))] = true
			}
		}
	}
	for _, t := range e.tokens {
		if e.pending(t) {
			watched[lbID(t.lb)+"/"+chanID(int64(t.ch))] = true
		}
	}
	needs := map[int64]bool{}
	for _, s := range e.chanSrc[chanID(ch)] {
		needs[s.Provider] = s.Pool
	}
	var best slotKey
	var held *poolSlot
	for k, s := range e.slots {
		if !needs[s.prov] || s.title != nil || s.ch == chanID(ch) || e.chanInfo[s.ch].Opts.DirectStream || returnHolder(k.holder, stickyKey(s.ch, s.prov)) ||
			watched[lbID(k.lb)+"/"+s.ch] || e.live[k.lb] == nil || !e.live[k.lb].connected {
			continue
		}
		if held == nil || own[s.ch] && !own[held.ch] || own[s.ch] == own[held.ch] && s.at.Before(held.at) {
			best, held = k, s
		}
	}
	if held != nil && e.hub != nil && e.hub.Send(best.lb, uplink.Message{Type: uplink.MsgControl,
		Controls: []uplink.ChannelControl{{Channel: held.ch, Action: uplink.ControlYield}}}) {
		return true
	}
	return len(own) > 0 && e.chanInfo[chanID(ch)].Opts.DirectStream
}
