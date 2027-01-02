package streamlink

// How a line is served (store/linedelivery.go), as the stream engine applies
// it. Nothing here costs a line without such a setting more than one lookup
// in the lines of the last build.
//
// The preferred stream server: a viewer of the line goes to it when it is
// among the servers that can take him now (pickServer); else the server is
// chosen as for any line.
//
// The rule when all connections of the line are in use. A viewer's own next
// channel or title takes the place of what his address played before with
// every rule, exactly as without one (zap.go); a rule only decides about
// what other addresses play:
//
//   - refuse: the new connection is refused (as it always was);
//   - newest: the connection that was opened first ends, the new one plays;
//   - longest: the same, and what ends is the address that has watched for
//     the longest time without a break;
//   - home: all connections come from one home at a time, a viewer from
//     another home is refused;
//   - home_move: … he plays, and what the first home played ends.
//
// A home is an IPv4 address, or the /64 network of an IPv6 address. A
// session that a stream server saw from the other family than the panel did
// (Peer) belongs to both.
//
// A player whose connection a rule ended opens it again by itself, and would
// end the one that took its place: two players would end each other for
// ever. So an address that lost a connection to a rule cannot take one from
// another address for oustHold, and every try in that time starts the time
// again: a player that keeps asking stays out until it has been quiet for
// that long, and is told why (LimitReason). It still gets a connection that
// is free, and one that nobody reads any more.
//
// Restream lines have no limit and so no rule. While the panel is away the
// stream servers let lines in as before; what they let in is not judged by a
// rule afterwards (in doubt nothing ends).

import (
	"context"
	"net/netip"
	"sort"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	// oustHold: see above.
	oustHold = 30 * time.Second
	// watchGap: an address that played nothing for this long starts its
	// watching time anew (the rule "longest").
	watchGap = 2 * time.Minute
	// whyFresh is how long the reason of a refusal is kept for the answer to
	// the request it refused.
	whyFresh = 15 * time.Second
)

// Reasons a rule refuses a connection for (LimitReason).
const (
	LimitHome  = "home"  // the line is in use at another home
	LimitTaken = "taken" // another device took the line's connection a moment ago
)

type limitNote struct {
	why string
	at  time.Time
}

// watchSpan is how long a line has been watched at an address.
type watchSpan struct{ since, seen time.Time }

// household is the home of an address.
func household(a netip.Addr) netip.Prefix {
	a = a.Unmap()
	bits := 32
	if a.Is6() {
		bits = 64
	}
	p, _ := a.Prefix(bits)
	return p
}

// inHome: the screen is played in the home.
func (u *screenUse) inHome(home netip.Prefix) bool {
	for _, s := range []string{u.ip, u.peer} {
		if a, err := netip.ParseAddr(s); err == nil && household(a) == home {
			return true
		}
	}
	return false
}

// left: nobody watches the screen any more.
func (u *screenUse) left() bool { return u.active == 0 || u.quiet }

// ruleOf is the rule of a line ("": refuse) (e.mu held).
func (e *Engine) ruleOf(line int64) string {
	if r := e.snapshot[line].rule; r != store.ConnRefuse {
		return r
	}
	return ""
}

// held: the address lost a connection of the line to its rule a moment ago
// (e.mu held).
func (e *Engine) held(w lineAt, now time.Time) bool { return now.Before(e.ousted[w]) }

// refuse notes why the rule refuses the address, and starts the time of an
// address that is held again (e.mu held).
func (e *Engine) refuse(w lineAt, why string, now time.Time) {
	if e.limitWhy == nil {
		e.limitWhy = map[lineAt]limitNote{}
	}
	e.limitWhy[w] = limitNote{why, now}
	if why == LimitTaken {
		e.oust(w, now)
	}
}

// oust: the address lost a connection of the line to its rule (e.mu held).
func (e *Engine) oust(w lineAt, now time.Time) {
	if e.ousted == nil {
		e.ousted = map[lineAt]time.Time{}
	}
	e.ousted[w] = now.Add(oustHold)
}

// LimitReason tells why the line's last request from ip was refused, when a
// rule of the line did it (LimitHome, LimitTaken); "": every connection is
// in use.
func (e *Engine) LimitReason(line int64, ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	n, ok := e.limitWhy[lineAt{uint64(line), a.Unmap()}]
	if !ok || time.Since(n.at) > whyFresh {
		return ""
	}
	return n.why
}

// otherScreens is what the line plays, or asked for a moment ago, at other
// addresses than addr: from the servers' reports (all) and the tokens on
// their way. Each entry counts connections() of the line (e.mu held).
func (e *Engine) otherScreens(all map[screen]*screenUse, ln uint64, addr netip.Addr) []*screenUse {
	self := addr.String()
	var out []*screenUse
	at := map[screen]*screenUse{}
	for k, u := range all {
		if k.ip != self {
			out = append(out, u)
			at[screen{line: ln, ch: k.ch, ip: k.ip}] = u
		}
	}
	for _, t := range e.tokens {
		if t.line != ln || t.ip == addr || !e.pending(t) {
			continue
		}
		k := screen{line: ln, ch: t.ch, ip: t.ip.String()}
		u := at[k]
		if u == nil { // no session yet: it counts as one connection (lineUse)
			u = &screenUse{screen: k, since: t.at, active: 1}
			at[k] = u
			out = append(out, u)
		}
		u.refs = append(u.refs, sessionRef{lb: t.lb, nonce: t.nonce})
	}
	return out
}

// ruleRoom applies the line's rule for a viewer at addr who needs need
// connections that other addresses hold: freed of them end with the
// sessions old. why is set when the rule refuses the viewer instead. all is
// what the line plays by the reports (e.mu held; nothing ends here:
// replaceSessions does that with old).
func (e *Engine) ruleRoom(rule string, all map[screen]*screenUse, ln uint64, addr netip.Addr, need int, now time.Time) (freed int, old []sessionRef, why string) {
	home := rule == store.ConnHome || rule == store.ConnHomeMove
	if rule == "" || need <= 0 && !home {
		return 0, nil, ""
	}
	w := lineAt{ln, addr}
	held := e.held(w, now)
	others := e.otherScreens(all, ln, addr)
	take := func(u *screenUse) {
		out := lineAt{} // an address that loses what somebody watches waits before it takes it back
		if a, err := netip.ParseAddr(u.ip); err == nil && !u.left() {
			out = lineAt{ln, a.Unmap()}
		}
		for _, r := range u.refs {
			r.out = out
			old = append(old, r)
		}
		freed += u.connections()
		need -= u.connections()
	}
	if home {
		mine := household(addr)
		var rest []*screenUse
		for _, u := range others {
			switch {
			case u.inHome(mine):
				rest = append(rest, u)
			case u.left(): // the home before: nobody is there any more
				take(u)
			case rule == store.ConnHome:
				return 0, nil, LimitHome
			case held:
				return 0, nil, LimitTaken
			default:
				take(u)
			}
		}
		return freed, old, "" // within the home: as without a rule
	}
	since := func(u *screenUse) time.Time {
		if rule == store.ConnLongest {
			if a, err := netip.ParseAddr(u.ip); err == nil {
				if sp, ok := e.watching[lineAt{ln, a.Unmap()}]; ok && sp.since.Before(u.since) {
					return sp.since
				}
			}
		}
		return u.since
	}
	sort.SliceStable(others, func(i, j int) bool {
		a, b := others[i], others[j]
		if a.left() != b.left() {
			return a.left() // what nobody watches goes first
		}
		if x, y := since(a), since(b); !x.Equal(y) {
			return x.Before(y)
		}
		if !a.since.Equal(b.since) {
			return a.since.Before(b.since)
		}
		return a.ip+a.sid < b.ip+b.sid
	})
	for _, u := range others {
		if need <= 0 {
			break
		}
		if held && !u.left() {
			return 0, nil, LimitTaken
		}
		take(u)
	}
	return freed, old, ""
}

// noteWatching keeps how long the lines with the rule "longest" have been
// watched at their addresses (e.mu held).
func (e *Engine) noteWatching(lb uint32, now time.Time) {
	if e.longest == 0 {
		return
	}
	for _, s := range e.live[lb].rep.Sessions {
		if s.Idle || e.snapshot[int64(s.Line)].rule != store.ConnLongest {
			continue
		}
		a, err := netip.ParseAddr(s.IP)
		if err != nil {
			continue
		}
		w := lineAt{s.Line, a.Unmap()}
		sp, ok := e.watching[w]
		if !ok || now.Sub(sp.seen) > watchGap || s.Started.Before(sp.since) {
			sp.since = s.Started
		}
		sp.seen = now
		if e.watching == nil {
			e.watching = map[lineAt]watchSpan{}
		}
		e.watching[w] = sp
	}
}

// pruneRules forgets what the rules keep and is of no use any more (e.mu
// held).
func (e *Engine) pruneRules(now time.Time) {
	for w, until := range e.ousted {
		if now.After(until) {
			delete(e.ousted, w)
		}
	}
	for w, n := range e.limitWhy {
		if now.Sub(n.at) > whyFresh {
			delete(e.limitWhy, w)
		}
	}
	for w, sp := range e.watching {
		if now.Sub(sp.seen) > watchGap || e.snapshot[int64(w.line)].rule != store.ConnLongest {
			delete(e.watching, w)
		}
	}
}

// ---- the connections the panel holds itself ---------------------------------

// SetPanelSessions plugs in the connections the panel itself holds open for a
// line (titles it passes on): the addresses of them, one per connection, the
// one used longest ago first; and how all of a line at an address end. A
// line's rule needs them; without a rule SetPanelConnections' count is
// enough.
func (e *Engine) SetPanelSessions(addrs func(ctx context.Context, line int64) []string, end func(ctx context.Context, line int64, ip string)) {
	e.panelAddrs, e.panelEnd = addrs, end
}

// panelByRule is panelConnections for a line with a rule: the connections
// the panel holds for the line at other addresses than addr, after the rule
// ended those it ends. maxConn: the rule refuses the viewer.
func (e *Engine) panelByRule(ctx context.Context, rule string, line int64, maxConn int, addr netip.Addr) int {
	w := lineAt{uint64(line), addr}
	var others []netip.Addr
	for _, s := range e.panelAddrs(ctx, line) {
		if a, err := netip.ParseAddr(s); err == nil && a.Unmap() != addr {
			others = append(others, a.Unmap())
		}
	}
	var end []netip.Addr
	switch rule {
	case store.ConnHome, store.ConnHomeMove:
		for _, a := range others {
			if household(a) != household(addr) {
				end = append(end, a)
			}
		}
	default: // the panel's connections alone fill the line
		if n := len(others) - maxConn + 1; n > 0 {
			end = others[:n]
		}
	}
	if len(end) == 0 {
		return len(others)
	}
	now := time.Now()
	e.mu.Lock()
	why := ""
	switch {
	case rule == store.ConnHome:
		why = LimitHome
	case e.held(w, now):
		why = LimitTaken
	}
	if why != "" {
		e.refuse(w, why, now)
		e.mu.Unlock()
		return maxConn
	}
	for _, a := range end {
		e.oust(lineAt{uint64(line), a}, now)
	}
	e.mu.Unlock()
	gone := map[netip.Addr]bool{}
	for _, a := range end {
		if !gone[a] {
			gone[a] = true
			e.panelEnd(ctx, line, a.String())
		}
	}
	n := 0
	for _, a := range others {
		if !gone[a] {
			n++
		}
	}
	return n
}

// PanelPlace makes room for a connection of the line that the panel is about
// to hold itself for the viewer at ip (a title it passes on). free is how
// many of the line's maxConn connections are left for what the panel holds:
// the line's connections on the stream servers at other addresses are taken
// off, after the line's rule ended those it ends. 0: no connection is left
// (LimitReason tells when a rule refused).
func (e *Engine) PanelPlace(ctx context.Context, line int64, maxConn int, ip string) (free int) {
	a, err := netip.ParseAddr(ip)
	if err != nil || line == PreviewLine || maxConn <= 0 {
		return maxConn
	}
	addr := a.Unmap()
	others := e.panelConnections(ctx, line, maxConn, ip)
	if others >= maxConn {
		return 0
	}
	now := time.Now()
	ln := uint64(line)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pruneTokens(now)
	all := e.screens(ln, now)
	n := 0
	for k, u := range all {
		if k.ip != addr.String() {
			n += u.connections()
		}
	}
	if rule := e.ruleOf(line); rule != "" {
		freed, old, why := e.ruleRoom(rule, all, ln, addr, others+n-maxConn+1, now)
		if why != "" {
			e.refuse(lineAt{ln, addr}, why, now)
			return 0
		}
		e.replaceSessions(old, now)
		n -= freed
	}
	return max(0, maxConn-n)
}
