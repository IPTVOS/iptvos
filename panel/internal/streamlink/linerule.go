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
// channel or title takes the place of what he played before with every rule,
// exactly as without one (zap.go); a rule only decides about what other
// viewers play:
//
//   - refuse: the new connection is refused (as it always was);
//   - newest: the connection that was opened first ends, the new one plays;
//   - longest: the same, and what ends is the address that has watched for
//     the longest time without a break;
//   - home: all connections come from one home at a time, a viewer from
//     another home is refused;
//   - home_move: … he plays, and what the first home played ends.
//
// A home is an IPv4 address, or the /64 network of an IPv6 address. A device
// with both kinds of address is one viewer in one home: which IPv4 address
// and which IPv6 network belong together is learned per line (pairs), from a
// session its stream server saw from the other kind than the panel did, and
// from an app that asks the player API from one and plays from the other
// within pairWindow. Until that is known an IPv4 and an IPv6 address are
// taken for one home as long as the line has a connection left, and nobody
// is ended for the other: in doubt nothing happens to a viewer. So "one
// home" cannot tell two homes apart that share one address (a provider's
// NAT, a VPN), and takes a phone on mobile data for another home.
//
// A player whose connection a rule ended opens it again by itself, and would
// end the one that took its place: two players would end each other for
// ever, however long they wait between two tries. So a home that lost a
// connection to a rule takes none from another viewer who is watching, until
// it has not tried for retakeAfter (a person who comes back to the device;
// a player that retries never gets there). It is told why (LimitReason). It
// still gets a connection that is free and one that nobody reads any more:
// when the other device stops, it plays at once.
//
// Nothing ends before the new connection has its place: a request that only
// looks (HEAD) or fails ends nobody.
//
// Restream lines have no limit and so no rule. While the panel is away the
// stream servers let lines in as before; what they let in is not judged by a
// rule afterwards (in doubt nothing ends).

import (
	"context"
	"net/netip"
	"slices"
	"sort"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	// retakeAfter: see above.
	retakeAfter = 15 * time.Minute
	// watchGap: an address that played nothing for this long starts its
	// watching time anew (the rule "longest").
	watchGap = 2 * time.Minute
	// whyFresh is how long the reason of a refusal is kept for the answer to
	// the request it refused.
	whyFresh = 15 * time.Second
	// goneQuiet: a live HLS player that asked for nothing for this long has
	// left, as far as a rule is concerned (a viewer who went from Wi-Fi to
	// mobile data is not kept out by his own last session).
	goneQuiet = 12 * time.Second
	// pairWindow, pairKeep, pairMax: the memory of which addresses are one
	// home. A pair is kept for pairKeep after it was last seen, pairMax of
	// them per line.
	pairWindow = 20 * time.Second
	pairKeep   = 24 * time.Hour
	pairMax    = 4
	// heldFresh is how long what the panel itself holds for a line is used
	// after it was read.
	heldFresh = 10 * time.Second
)

// Reasons a rule refuses a connection for (LimitReason).
const (
	LimitHome  = "home"  // the line is in use at another home
	LimitTaken = "taken" // another device took the line's connection, and is watching
)

type limitNote struct {
	why string
	at  time.Time
}

// watchSpan is how long a line has been watched at an address.
type watchSpan struct{ since, seen time.Time }

// homeAt is a line at a home.
type homeAt struct {
	line uint64
	home netip.Prefix
}

// homePair is an IPv4 address and an IPv6 network of one home.
type homePair struct {
	v4   netip.Addr
	v6   netip.Prefix
	seen time.Time
}

type addrAt struct {
	ip netip.Addr
	at time.Time
}

// PanelHeld is a connection of a line that the panel holds itself (a title it
// passes on).
type PanelHeld struct {
	IP    string
	Since time.Time
}

type heldNote struct {
	conns []PanelHeld
	at    time.Time
}

type dueNote struct {
	old []sessionRef
	at  time.Time
}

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

// ---- which addresses are one home --------------------------------------------

// pair remembers that a and b, one IPv4 and one IPv6, are one home of the
// line (e.mu held).
func (e *Engine) pair(ln uint64, a, b netip.Addr, now time.Time) {
	a, b = a.Unmap(), b.Unmap()
	if !a.IsValid() || !b.IsValid() || a.Is4() == b.Is4() {
		return
	}
	if b.Is4() {
		a, b = b, a
	}
	v6 := household(b)
	list := e.pairs[ln]
	oldest := 0
	for i := range list {
		if list[i].v4 == a && list[i].v6 == v6 {
			list[i].seen = now
			return
		}
		if list[i].seen.Before(list[oldest].seen) {
			oldest = i
		}
	}
	if e.pairs == nil {
		e.pairs = map[uint64][]homePair{}
	}
	if len(list) >= pairMax {
		list[oldest] = homePair{a, v6, now}
		return
	}
	e.pairs[ln] = append(list, homePair{a, v6, now})
}

// paired: a and b are known as one home of the line (e.mu held).
func (e *Engine) paired(ln uint64, a, b netip.Addr, now time.Time) bool {
	if a.Is4() == b.Is4() {
		return false
	}
	if b.Is4() {
		a, b = b, a
	}
	for _, p := range e.pairs[ln] {
		if p.v4 == a && p.v6.Contains(b) && now.Sub(p.seen) < pairKeep {
			return true
		}
	}
	return false
}

// homeKnown: the line has a pair with the home of a (e.mu held).
func (e *Engine) homeKnown(ln uint64, a netip.Addr, now time.Time) bool {
	for _, p := range e.pairs[ln] {
		if now.Sub(p.seen) < pairKeep && (p.v4 == a || p.v6.Contains(a)) {
			return true
		}
	}
	return false
}

// sameHome: a and b are one home of the line (e.mu held).
func (e *Engine) sameHome(ln uint64, a, b netip.Addr, now time.Time) bool {
	return household(a) == household(b) || e.paired(ln, a, b, now)
}

// alsoMine tells which other addresses are the viewer at addr himself: the
// other kind of address of his home, for a line with a rule that knows it.
// nil: none (e.mu held).
func (e *Engine) alsoMine(ln uint64, addr netip.Addr, now time.Time) func(ip string) bool {
	if len(e.pairs[ln]) == 0 || e.ruleOf(int64(ln)) == "" {
		return nil
	}
	return func(ip string) bool {
		a, err := netip.ParseAddr(ip)
		return err == nil && e.paired(ln, addr, a.Unmap(), now)
	}
}

// zapAt is where the viewer's changes of channel are kept (zap.go): a device
// that is known to come from both kinds of address is one viewer, at its
// IPv4 address (e.mu held).
func (e *Engine) zapAt(w lineAt, now time.Time) lineAt {
	for _, p := range e.pairs[w.line] {
		if p.v6.Contains(w.ip) && now.Sub(p.seen) < pairKeep {
			return lineAt{w.line, p.v4}
		}
	}
	return w
}

// SeenAt notes that an app of the line asked the panel from ip (the player
// API): a stream that starts from the other kind of address within
// pairWindow is the same device.
func (e *Engine) SeenAt(line int64, ip string) {
	if e.ruled.Load() == 0 {
		return
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ruleOf(line) == "" {
		return
	}
	if e.apiSeen == nil {
		e.apiSeen = map[uint64]addrAt{}
	}
	e.apiSeen[uint64(line)] = addrAt{a.Unmap(), time.Now()}
}

// pairByAPI: the viewer who starts something at addr asked the player API
// from the other kind of address a moment ago (e.mu held).
func (e *Engine) pairByAPI(ln uint64, addr netip.Addr, now time.Time) {
	s, ok := e.apiSeen[ln]
	if !ok || now.Sub(s.at) > pairWindow || s.ip.Is4() == addr.Is4() {
		return
	}
	if !e.homeKnown(ln, s.ip, now) && !e.homeKnown(ln, addr, now) { // a home has one pair
		e.pair(ln, s.ip, addr, now)
	}
}

// inHome: the screen is played in the home of addr.
func (e *Engine) inHome(u *screenUse, ln uint64, addr netip.Addr, now time.Time) bool {
	for _, s := range []string{u.ip, u.peer} {
		if a, err := netip.ParseAddr(s); err == nil && e.sameHome(ln, addr, a.Unmap(), now) {
			return true
		}
	}
	return false
}

// across: the screen is at the other kind of address than addr, and nothing
// says whose home either is.
func (e *Engine) across(u *screenUse, ln uint64, addr netip.Addr, now time.Time) bool {
	a, err := netip.ParseAddr(u.ip)
	if err != nil {
		return false
	}
	a = a.Unmap()
	return a.Is4() != addr.Is4() && !e.homeKnown(ln, a, now) && !e.homeKnown(ln, addr, now)
}

// gone: nobody watches the screen any more.
func (u *screenUse) gone() bool { return u.panel == 0 && (u.active == 0 || u.quiet || u.away) }

// ---- who lost a connection to a rule -------------------------------------------

// ruleOf is the rule of a line ("": refuse) (e.mu held).
func (e *Engine) ruleOf(line int64) string {
	if r := e.snapshot[line].rule; r != store.ConnRefuse {
		return r
	}
	return ""
}

// lostAt is the note of the home of addr, or of its other kind of address,
// that it lost a connection of the line to its rule (e.mu held).
func (e *Engine) lostAt(w lineAt, now time.Time) (homeAt, bool) {
	keys := []homeAt{{w.line, household(w.ip)}}
	for _, p := range e.pairs[w.line] {
		if p.v4 == w.ip {
			keys = append(keys, homeAt{w.line, p.v6})
		} else if p.v6.Contains(w.ip) {
			keys = append(keys, homeAt{w.line, household(p.v4)})
		}
	}
	for _, k := range keys {
		if tried, ok := e.lost[k]; ok && now.Sub(tried) < retakeAfter {
			return k, true
		}
	}
	return homeAt{}, false
}

// refuse notes why the rule refuses the address; a home that is kept from
// taking a connection back has tried again (e.mu held).
func (e *Engine) refuse(w lineAt, why string, now time.Time) {
	if e.limitWhy == nil {
		e.limitWhy = map[lineAt]limitNote{}
	}
	e.limitWhy[w] = limitNote{why, now}
	if k, ok := e.lostAt(w, now); ok && why == LimitTaken {
		e.lost[k] = now
	}
}

// oust: the address lost a connection of the line to its rule (e.mu held).
func (e *Engine) oust(w lineAt, now time.Time) {
	if e.lost == nil {
		e.lost = map[homeAt]time.Time{}
	}
	e.lost[homeAt{w.line, household(w.ip)}] = now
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

// ---- the rule ------------------------------------------------------------------

// otherScreens is what the line plays, or asked for a moment ago, for other
// viewers than the one at addr: from the servers' reports (all), the tokens
// on their way and what the panel holds itself. Each entry counts
// connections() of the line (e.mu held).
func (e *Engine) otherScreens(all map[screen]*screenUse, ln uint64, addr netip.Addr, now time.Time) []*screenUse {
	self, mine := addr.String(), e.alsoMine(ln, addr, now)
	own := func(ip string) bool { return ip == self || mine != nil && mine(ip) }
	var out []*screenUse
	at := map[screen]*screenUse{}
	for k, u := range all {
		if !own(k.ip) {
			out = append(out, u)
			at[screen{line: ln, ch: k.ch, ip: k.ip}] = u
		}
	}
	for _, t := range e.tokens {
		if t.line != ln || own(t.ip.String()) || !e.pending(t) {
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
	// what another viewer left when he changed channels, and no report says
	// so yet, is in nobody's way (zapsElsewhere took it off the count)
	for w, z := range e.zaps {
		if w.line != ln || !z.over(now) || z.extra <= 0 {
			continue
		}
		var his []*screenUse
		for _, u := range out {
			if a, err := netip.ParseAddr(u.ip); err == nil && !isTitle(u.ch) && e.zapAt(lineAt{ln, a.Unmap()}, now) == w {
				his = append(his, u)
			}
		}
		sort.Slice(his, func(i, j int) bool { return his[i].since.Before(his[j].since) })
		for _, u := range his[:max(0, min(z.extra, len(his)-1))] {
			out = slices.DeleteFunc(out, func(o *screenUse) bool { return o == u })
		}
	}
	return append(out, e.heldElsewhere(ln, addr, own, now)...)
}

// heldElsewhere is what the panel itself holds for the line for other
// viewers, as panelConnections read it a moment ago: one entry per address
// (e.mu held).
func (e *Engine) heldElsewhere(ln uint64, addr netip.Addr, own func(ip string) bool, now time.Time) []*screenUse {
	h, ok := e.held[lineAt{ln, addr}]
	if !ok || now.Sub(h.at) > heldFresh {
		return nil
	}
	var out []*screenUse
	at := map[string]*screenUse{}
	for _, c := range h.conns {
		if own(c.IP) {
			continue
		}
		u := at[c.IP]
		if u == nil {
			u = &screenUse{screen: screen{line: ln, ip: c.IP}, since: c.Since}
			at[c.IP] = u
			out = append(out, u)
		}
		u.panel++
		if c.Since.Before(u.since) {
			u.since = c.Since
		}
	}
	return out
}

// playsHere: the viewer at addr plays something of the line already, or
// asked for it before this request (e.mu held).
func (e *Engine) playsHere(all map[screen]*screenUse, ln uint64, addr netip.Addr, now time.Time) bool {
	self, mine := addr.String(), e.alsoMine(ln, addr, now)
	for k, u := range all {
		if (k.ip == self || mine != nil && mine(k.ip)) && !u.gone() {
			return true
		}
	}
	for _, t := range e.tokens {
		if t.line == ln && t.ip == addr && t.at.Before(now) && e.pending(t) {
			return true
		}
	}
	return false
}

// ruleRoom applies the line's rule for a viewer at addr who needs need
// connections that other viewers (others) hold: freed of them end with old.
// why is set when the rule refuses the viewer instead. here: he plays
// something already, so "one home" has nothing to say to his next channel
// (e.mu held; nothing ends here: replaceSessions does that with old, once
// the viewer has his place).
func (e *Engine) ruleRoom(rule string, others []*screenUse, ln uint64, addr netip.Addr, need int, here bool, now time.Time) (freed int, old []sessionRef, why string) {
	home := rule == store.ConnHome || rule == store.ConnHomeMove
	if rule == "" || need <= 0 && !home {
		return 0, nil, ""
	}
	_, kept := e.lostAt(lineAt{ln, addr}, now)
	take := func(u *screenUse) {
		a, err := netip.ParseAddr(u.ip)
		out := lineAt{} // a home that loses what somebody watches takes it back only later
		if err == nil && !u.gone() {
			out = lineAt{ln, a.Unmap()}
		}
		if u.panel > 0 && err == nil {
			old = append(old, sessionRef{held: lineAt{ln, a.Unmap()}, out: out})
		}
		for _, r := range u.refs {
			r.out = out
			old = append(old, r)
		}
		freed += u.connections()
		need -= u.connections()
	}
	if home {
		for _, u := range others {
			here = here || !u.gone() && e.inHome(u, ln, addr, now)
		}
		if here {
			return 0, nil, ""
		}
		for _, u := range others {
			switch {
			case e.inHome(u, ln, addr, now): // within the home: as without a rule
			case u.gone(): // the home before: nobody is there any more
				take(u)
			case e.across(u, ln, addr, now): // maybe the same home: in doubt nobody ends
			case rule == store.ConnHome:
				return 0, nil, LimitHome
			case kept:
				return 0, nil, LimitTaken
			default:
				take(u)
			}
		}
		return freed, old, ""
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
		if a.gone() != b.gone() {
			return a.gone() // what nobody watches goes first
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
		if kept && !u.gone() {
			return 0, nil, LimitTaken
		}
		take(u)
	}
	return freed, old, ""
}

// noteReport keeps what the rules learn from a server's report: which
// addresses are one home, and how long the lines with the rule "longest"
// have been watched at their addresses (e.mu held).
func (e *Engine) noteReport(lb uint32, now time.Time) {
	if e.ruled.Load() == 0 {
		return
	}
	for _, s := range e.live[lb].rep.Sessions {
		rule := e.snapshot[int64(s.Line)].rule
		if rule == "" || rule == store.ConnRefuse {
			continue
		}
		a, err := netip.ParseAddr(s.IP)
		if err != nil {
			continue
		}
		if s.Peer != "" {
			if p, err := netip.ParseAddr(s.Peer); err == nil {
				e.pair(s.Line, a, p, now)
			}
		}
		if s.Idle || rule != store.ConnLongest {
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
	for k, tried := range e.lost {
		if now.Sub(tried) >= retakeAfter {
			delete(e.lost, k)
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
	for ln, list := range e.pairs {
		list = slices.DeleteFunc(list, func(p homePair) bool { return now.Sub(p.seen) >= pairKeep })
		if len(list) == 0 || e.ruleOf(int64(ln)) == "" {
			delete(e.pairs, ln)
		} else {
			e.pairs[ln] = list
		}
	}
	for ln, s := range e.apiSeen {
		if now.Sub(s.at) > pairWindow {
			delete(e.apiSeen, ln)
		}
	}
	for w, h := range e.held {
		if now.Sub(h.at) > heldFresh {
			delete(e.held, w)
		}
	}
	for w, d := range e.due {
		if now.Sub(d.at) > heldFresh {
			delete(e.due, w)
		}
	}
}

// ---- the connections the panel holds itself ---------------------------------

// SetPanelSessions plugs in the connections the panel itself holds open for a
// line (titles it passes on), and how all of a line at an address end. A
// line's rule needs them; without a rule SetPanelConnections' count is
// enough.
func (e *Engine) SetPanelSessions(held func(ctx context.Context, line int64) []PanelHeld, end func(ctx context.Context, line int64, ip string)) {
	e.panelHeld, e.panelEnd = held, end
}

// holdForRule reads what the panel holds for a line with a rule, for the
// request of the viewer at ip that follows: the rule counts it with the
// servers' sessions (otherScreens). False: the line has no rule.
func (e *Engine) holdForRule(ctx context.Context, line int64, ip string) bool {
	if e.panelHeld == nil || e.panelEnd == nil || e.ruled.Load() == 0 {
		return false
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	e.mu.Lock()
	rule := e.ruleOf(line)
	e.mu.Unlock()
	if rule == "" {
		return false
	}
	var others []PanelHeld
	for _, c := range e.panelHeld(ctx, line) {
		if b, err := netip.ParseAddr(c.IP); err == nil && b.Unmap() != a.Unmap() {
			others = append(others, PanelHeld{IP: b.Unmap().String(), Since: c.Since})
		}
	}
	e.mu.Lock()
	if e.held == nil {
		e.held = map[lineAt]heldNote{}
	}
	e.held[lineAt{uint64(line), a.Unmap()}] = heldNote{others, time.Now()}
	e.mu.Unlock()
	return true
}

// PanelPlace makes room for a connection of the line that the panel is about
// to hold itself for the viewer at ip (a title it passes on). free is the
// limit for what the panel holds: the line's connections on the stream
// servers for other viewers are taken off. 0: no connection is left
// (LimitReason tells when a rule refused). What the line's rule ends for it
// ends with PanelPlaced, when the connection is there.
func (e *Engine) PanelPlace(ctx context.Context, line int64, maxConn int, ip string) (free int) {
	a, err := netip.ParseAddr(ip)
	if err != nil || line == PreviewLine || maxConn <= 0 {
		return maxConn
	}
	if others := e.panelConnections(ctx, line, maxConn, ip); others >= maxConn {
		return 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.panelPlace(ctx, line, maxConn, a.Unmap(), time.Now())
}

func (e *Engine) panelPlace(ctx context.Context, line int64, maxConn int, addr netip.Addr, now time.Time) (free int) {
	ln := uint64(line)
	w := lineAt{ln, addr}
	e.pruneTokens(now)
	delete(e.due, w)
	rule := e.ruleOf(line)
	if rule == "" {
		n := 0
		for k, u := range e.screens(ln, now) {
			if k.ip != addr.String() {
				n += u.connections()
			}
		}
		return max(0, maxConn-n)
	}
	e.pairByAPI(ln, addr, now)
	n, held := 0, 0
	all := e.screens(ln, now)
	others := e.otherScreens(all, ln, addr, now)
	for _, u := range others {
		n += u.connections()
		held += u.panel
	}
	freed, old, why := e.ruleRoom(rule, others, ln, addr, n-maxConn+1, e.playsHere(all, ln, addr, now), now)
	if why != "" {
		e.refuse(w, why, now)
		return 0
	}
	if n-freed >= maxConn {
		return 0
	}
	if len(old) > 0 && !playscheme.IsProbe(ctx) {
		if e.due == nil {
			e.due = map[lineAt]dueNote{}
		}
		e.due[w] = dueNote{old, now}
	}
	// the panel counts what it holds itself (held), also what is about to end
	return maxConn - (n - freed - held)
}

// PanelPlaced: the connection PanelPlace made room for is there; what the
// line's rule ends for it ends now.
func (e *Engine) PanelPlaced(line int64, ip string) {
	a, err := netip.ParseAddr(ip)
	if err != nil || e.ruled.Load() == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.panelPlaced(line, a.Unmap(), time.Now())
}

func (e *Engine) panelPlaced(line int64, addr netip.Addr, now time.Time) {
	w := lineAt{uint64(line), addr}
	d, ok := e.due[w]
	delete(e.due, w)
	if ok && now.Sub(d.at) <= heldFresh {
		e.replaceSessions(d.old, now)
	}
}
