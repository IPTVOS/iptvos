package streamlink

// The operator's source proxies on the stream servers (migration 0334;
// internal/engine/srcproxy). A provider's sources name their proxies by id
// (uplink.Source.Via); Main sends each server the table of the proxies its
// channels need, with their logins (MsgSourceProxies), and nothing of the
// others. A server whose agent does not know routes (its report has no
// SourceProxies) keeps the single HTTP proxy (Source.Proxy) when the
// provider's first proxy is one, and does not get the source otherwise: a
// source is never read past its proxies.
//
// A proxy's connection limit is counted here. Every server that may need the
// proxy holds what it uses and, of a limit with plenty left, a few more; a
// start that needs one beyond that asks for it (POST /lb/v1/source-proxy), so
// the connections go where they are needed and not to who might need them.
// The panel's own requests ask the same way. A server that lost its
// connection to Main keeps what it held for slotGone; of a server whose agent
// knows no routes the running channels are counted. Each server sets a proxy
// aside by itself when it fails from there; its report says so, and the
// Proxies page shows it per server.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/proxyset"
)

// viaProtocol is the agent protocol that reads sources through routes.
const viaProtocol = 28

// srcProto is the protocol a server's sources are chosen by: an agent of
// protocol 28 that does not say it knows routes counts as the one before,
// so a source that needs them is not sent to it.
func srcProto(rep *uplink.Report) int {
	if rep.Protocol >= viaProtocol && rep.SourceProxies == nil {
		return viaProtocol - 1
	}
	return rep.Protocol
}

// knowsRoutes: server id's agent reads sources through routes (e.mu held).
func (e *Engine) knowsRoutes(id uint32) bool {
	l := e.live[id]
	return l != nil && l.rep.Protocol >= viaProtocol && l.rep.SourceProxies != nil
}

// routeProviders gives every provider with a proxy or a group its route.
// A provider whose proxies cannot be read is off: never past them.
func (e *Engine) routeProviders(ctx context.Context, provs map[int64]sourceProvider) (*proxyset.Set, error) {
	var set *proxyset.Set
	for id, p := range provs {
		if p.proxyID == nil && p.groupID == nil {
			continue
		}
		if set == nil {
			if e.o.SourceProxies == nil {
				p.Off = true
				provs[id] = p
				continue
			}
			var err error
			if set, err = e.o.SourceProxies(ctx); err != nil {
				return nil, err
			}
		}
		p.Via = set.Route(p.proxyID, p.groupID)
		p.Proxy = set.Single(p.Via)
		provs[id] = p
	}
	return set, nil
}

// viaChannels maps the channels with a routed source to their proxies.
// Channels with the same ones share one list (sourceProxyNeed).
func viaChannels(list []uplink.Channel) map[string][]int64 {
	out := map[string][]int64{}
	lists := map[string][]int64{}
	var key []byte
	for _, c := range list {
		var ids []int64
		for _, s := range c.Sources {
			if s.Via == nil {
				continue
			}
			for _, id := range s.Via.Proxies {
				if !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
		if len(ids) == 0 {
			continue
		}
		key = key[:0]
		for _, id := range ids {
			key = append(strconv.AppendInt(key, id, 10), ' ')
		}
		if _, ok := lists[string(key)]; !ok {
			lists[string(key)] = ids
		}
		out[c.ID] = lists[string(key)]
	}
	return out
}

// sourceProxyNeed is which server needs which proxies: those of the
// channels it may carry, and those of the titles it asked a source for
// (e.mu held). It is worked out anew only when the channels or their
// servers changed.
func (e *Engine) sourceProxyNeed() map[uint32]map[int64]bool {
	if e.srcNeed != nil {
		return e.srcNeed
	}
	need := map[uint32]map[int64]bool{}
	add := func(server uint32, id int64) {
		if need[server] == nil {
			need[server] = map[int64]bool{}
		}
		need[server][id] = true
	}
	type part struct {
		first  *int64
		n      int
		server uint32
	}
	seen := map[part]bool{} // tens of thousands of channels have a handful of lists
	for ch, ids := range e.srcVia {
		for _, server := range e.orders[ch] {
			k := part{&ids[0], len(ids), server}
			if seen[k] {
				continue
			}
			seen[k] = true
			for _, id := range ids {
				add(server, id)
			}
		}
	}
	for server, ids := range e.srcTitles {
		for id := range ids {
			add(server, id)
		}
	}
	e.srcNeed = need
	return need
}

// titleRoute fits a title's source to the server that asked for it: a
// server that knows routes gets the route and is given its proxies' limits
// from now on; another one keeps the single HTTP proxy when there is one.
// false: that server cannot read the title through its proxies.
func (e *Engine) titleRoute(lb uint32, src *vodremote.Source) bool {
	if src.Route == nil {
		return true
	}
	e.mu.Lock()
	if !e.knowsRoutes(lb) {
		e.mu.Unlock()
		src.Route = nil
		return src.Proxy != ""
	}
	src.Proxy = ""
	fresh := false
	for _, id := range src.Route.Proxies {
		if !e.srcTitles[lb][id] {
			if e.srcTitles == nil {
				e.srcTitles = map[uint32]map[int64]bool{}
			}
			if e.srcTitles[lb] == nil {
				e.srcTitles[lb] = map[int64]bool{}
			}
			e.srcTitles[lb][id] = true
			e.srcNeed, fresh = nil, true
		}
	}
	e.mu.Unlock()
	if fresh {
		e.sourceProxyTick(time.Now()) // their limits, before the title is read
	}
	return true
}

// ownHolder is the panel itself among the holders of a proxy's connections.
const ownHolder = uint32(0)

// srcCap is a server's part of a proxy's connection limit: n as last sent or
// granted at at, hi the most it may still go by until a report from after that.
type srcCap struct {
	n, hi int
	at    time.Time
}

// maxSpare is the most connections of a proxy a server holds in reserve.
const maxSpare = 4

// settled: a report of the server from after the part was sent is here.
func (c srcCap) settled(l *lbLive) bool { return l.repAt.After(c.at.Add(reportLag)) }

// counts: the server's last report counts for the proxies' limits. A server
// that is cut off reads on, so it counts for a while.
func (l *lbLive) counts(now time.Time) bool { return !l.repAt.IsZero() && now.Sub(l.repAt) <= slotGone }

// openOn is how many connections of each proxy a server had open at its last
// report (e.mu held).
func (e *Engine) openOn(l *lbLive) map[int64]int {
	out := map[int64]int{}
	if l.rep.SourceProxies != nil {
		for _, st := range l.rep.SourceProxies.States {
			out[st.ID] = st.Open
		}
		return out
	}
	// an agent that knows no routes reads through the single HTTP proxy it
	// was sent, the first of the route
	for _, cs := range l.rep.ChannelStates {
		if rt := l.routes[cs.ID]; cs.State == uplink.ChannelDown || (rt.Role == uplink.RoleRelay && !rt.Fallback) {
			continue
		}
		src := e.sourcesFor(cs.ID, l.rep.Protocol)
		for i, s := range src.list {
			if i < len(src.rows) && src.rows[i] == cs.Source && s.Proxy != "" && s.Via != nil && len(s.Via.Proxies) > 0 {
				out[s.Via.Proxies[0]]++
			}
		}
	}
	return out
}

// partOf is the part of proxy p's limit the server went by at its last
// report. Main may not know it: it was given before Main's last start.
func (l *lbLive) partOf(p int64) int {
	if l.rep.SourceProxies != nil {
		for _, st := range l.rep.SourceProxies.States {
			if st.ID == p {
				return st.Conns
			}
		}
	}
	return 0
}

// proxyHolders is what each server has open and may have open, by proxy.
type proxyHolders struct{ open, held map[uint32]map[int64]int }

// total is what all but one holder may have open of proxy p.
func (h proxyHolders) total(p int64, but uint32) int {
	n := 0
	for id, m := range h.held {
		if id != but {
			n += m[p]
		}
	}
	return n
}

// sourceProxyHolders counts them, the panel itself too (e.mu held).
func (e *Engine) sourceProxyHolders(now time.Time) proxyHolders {
	h := proxyHolders{map[uint32]map[int64]int{}, map[uint32]map[int64]int{}}
	add := func(id uint32, open map[int64]int) map[int64]int {
		held := make(map[int64]int, len(open))
		for p, n := range open {
			held[p] = n
		}
		h.open[id], h.held[id] = open, held
		return held
	}
	if e.o.OwnProxies != nil {
		open := map[int64]int{}
		for _, st := range e.o.OwnProxies.States() {
			open[st.ID] = st.Open
		}
		held := add(ownHolder, open)
		for p, n := range e.srcOwn {
			held[p] = max(held[p], n)
		}
	}
	for id, l := range e.live {
		if !l.counts(now) || e.servers[id].Status != StatusActive {
			continue
		}
		held := add(id, e.openOn(l))
		if l.rep.SourceProxies != nil {
			for _, st := range l.rep.SourceProxies.States {
				held[st.ID] = max(held[st.ID], st.Conns)
			}
		}
		for p, c := range l.srcCaps {
			if n := c.n; c.settled(l) {
				held[p] = max(held[p], n)
			} else {
				held[p] = max(held[p], c.hi)
			}
		}
	}
	return h
}

// sourceProxyTick sends every server that knows routes its table when it
// changed, and takes back from the panel's own pool what it does not use
// (route, before the channel lists: a server never gets a channel before the
// proxies it goes through).
func (e *Engine) sourceProxyTick(now time.Time) {
	e.srcTick.Lock() // a list sent late would stay: its server counts as up to date
	defer e.srcTick.Unlock()
	type send struct {
		id   uint32
		list []uplink.SourceProxy
		h    [32]byte
	}
	var sends []send
	e.mu.Lock()
	set := e.srcSet
	if set == nil {
		set = &proxyset.Set{}
	}
	need := e.sourceProxyNeed()
	if own := e.o.OwnProxies; own != nil {
		e.srcOwn = map[int64]int{}
		for _, st := range own.States() {
			if set.Proxies[st.ID].Max > 0 {
				e.srcOwn[st.ID] = st.Open
			}
		}
		limits := map[int64]int{}
		for p, x := range set.Proxies {
			if x.Max > 0 {
				limits[p] = e.srcOwn[p]
			}
		}
		own.SetLimits(limits)
	}
	hold, ready := e.sourceProxyHolders(now), e.holdersKnown(now)
	var servers []uint32
	for id, l := range e.live {
		if l.connected && e.servers[id].Status == StatusActive && e.knowsRoutes(id) {
			servers = append(servers, id)
		}
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i] < servers[j] })
	needed := map[int64]int{} // by how many servers
	for _, id := range servers {
		for p := range need[id] {
			needed[p]++
		}
	}
	share := func(id uint32, p int64) int {
		l, top := e.live[id], set.Proxies[p].Max
		open := hold.open[id][p]
		total := 0
		for _, m := range hold.open {
			total += m[p]
		}
		n := open
		if ready {
			n += min(max(top-total, 0)/(2*needed[p]), maxSpare)
		}
		c, had := l.srcCaps[p]
		if had && !c.settled(l) {
			n = max(n, c.n) // perhaps just granted, and not in a report yet
		}
		n = min(n, max(top-hold.total(p, id), open))
		if had && n == c.n {
			return n
		}
		hi := max(n, c.n, l.partOf(p))
		if had && !c.settled(l) {
			hi = max(hi, c.hi)
		}
		if l.srcCaps == nil {
			l.srcCaps = map[int64]srcCap{}
		}
		l.srcCaps[p] = srcCap{n: n, hi: hi, at: now}
		if hold.held[id] == nil {
			hold.held[id] = map[int64]int{}
		}
		hold.held[id][p] = max(open, hi)
		return n
	}
	for _, id := range servers {
		ids := make([]int64, 0, len(need[id]))
		for p := range need[id] {
			if set.Proxies[p].Usable {
				ids = append(ids, p)
			}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		list := make([]uplink.SourceProxy, 0, len(ids))
		for _, p := range ids {
			sp := uplink.SourceProxy{Proxy: set.Proxies[p].Proxy}
			if set.Proxies[p].Max > 0 {
				sp.Limited, sp.Conns = true, share(id, p)
			}
			list = append(list, sp)
		}
		for p := range e.live[id].srcCaps {
			if !need[id][p] || set.Proxies[p].Max == 0 {
				delete(e.live[id].srcCaps, p)
			}
		}
		b, _ := json.Marshal(list)
		if h := sha256.Sum256(b); h != e.live[id].srcProxyHash {
			sends = append(sends, send{id, list, h})
		}
	}
	e.mu.Unlock()
	for _, s := range sends {
		if !e.hub.Send(s.id, uplink.Message{Type: uplink.MsgSourceProxies, SourceProxies: &uplink.SourceProxies{List: s.list}}) {
			e.mu.Lock()
			if l := e.live[s.id]; l != nil { // it goes by its old parts
				for p, c := range l.srcCaps {
					c.at = time.Now()
					l.srcCaps[p] = c
				}
			}
			e.mu.Unlock()
			continue
		}
		e.mu.Lock()
		if l := e.live[s.id]; l != nil {
			l.srcProxyHash = s.h
		}
		e.mu.Unlock()
	}
}

// holdersKnown: every server that may hold connections has said so since
// Main started; one that stays away is waited for a short while (e.mu held).
func (e *Engine) holdersKnown(now time.Time) bool {
	if !e.poolReady() {
		return false
	}
	if now.Sub(e.poolSince) > reportFresh {
		return true
	}
	for id, s := range e.servers {
		if l := e.live[id]; takesPart(s) && s.CertFP != "" && (l == nil || l.repAt.Before(e.poolSince)) {
			return false
		}
	}
	return true
}

// onSourceProxy answers a server that wants one more connection of a proxy
// with a limit (the hub).
func (e *Engine) onSourceProxy(lb uint32, req uplink.SourceProxyRequest) (uplink.SourceProxyGrant, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.grantSourceProxy(lb, req)
}

// grantSourceProxy gives a server (ownHolder: the panel itself) a connection
// of the first of the proxies that has one free (e.mu held).
func (e *Engine) grantSourceProxy(lb uint32, req uplink.SourceProxyRequest) (uplink.SourceProxyGrant, error) {
	now := time.Now()
	l := e.live[lb]
	if lb != ownHolder && (l == nil || !l.connected || e.servers[lb].Status != StatusActive || !e.knowsRoutes(lb)) {
		return uplink.SourceProxyGrant{}, uplink.ErrSlotFull
	}
	if len(req.IDs) > srcproxy.MaxGroup || e.srcSet == nil || !e.holdersKnown(now) { // not every server has said what it holds
		return uplink.SourceProxyGrant{}, uplink.ErrSlotFull
	}
	need, hold := e.sourceProxyNeed(), e.sourceProxyHolders(now)
	for _, p := range req.IDs {
		x := e.srcSet.Proxies[p]
		if !x.Usable || (lb != ownHolder && !need[lb][p]) || (x.Max > 0 && hold.total(p, lb)+hold.held[lb][p] >= x.Max) {
			continue
		}
		if lb == ownHolder {
			e.srcOwn[p]++
			return uplink.SourceProxyGrant{ID: p, Conns: e.srcOwn[p]}, nil
		}
		c := l.srcCaps[p]
		if c.settled(l) {
			c.hi = c.n
		}
		c.n = max(c.n, hold.held[lb][p]) + 1 // what it holds may be more than the part on its way to it
		c.hi, c.at = max(c.hi, c.n), now
		if l.srcCaps == nil {
			l.srcCaps = map[int64]srcCap{}
		}
		l.srcCaps[p] = c
		return uplink.SourceProxyGrant{ID: p, Conns: c.n}, nil
	}
	return uplink.SourceProxyGrant{}, uplink.ErrSlotFull
}

// shareOwnProxies makes the panel's own pool ask like a server does.
func (e *Engine) shareOwnProxies() {
	own := e.o.OwnProxies
	if own == nil {
		return
	}
	e.srcOwn = map[int64]int{}
	own.SetMore(func(_ context.Context, ids []int64) bool {
		e.mu.Lock()
		defer e.mu.Unlock() // until the pool has it: the next tick takes back what it does not use
		g, err := e.grantSourceProxy(ownHolder, uplink.SourceProxyRequest{IDs: ids})
		if err == nil {
			own.Raise(g.ID, g.Conns)
		}
		return err == nil
	})
}

// SourceProxyOn is what one server (0: the panel itself) sees of a proxy.
type SourceProxyOn struct {
	Server uint32    `json:"server_id"`
	Name   string    `json:"server_name"`
	Open   int       `json:"open"`
	Aside  bool      `json:"aside"`
	Since  time.Time `json:"since,omitzero"`
	Why    string    `json:"why,omitempty"`
	LastOK time.Time `json:"last_ok,omitzero"`
	// Refused is how many source addresses it is passed over for there.
	Refused int `json:"refused,omitempty"`
}

// SourceProxyStates is every proxy's state on the servers that use it or
// set it aside, and on the panel itself, by proxy id. Of a server that is cut
// off or knows no routes it has the connections alone, as they are counted.
func (e *Engine) SourceProxyStates() map[int64][]SourceProxyOn {
	out := map[int64][]SourceProxyOn{}
	add := func(server uint32, name string, states []srcproxy.State) {
		for _, st := range states {
			if st.Plain() {
				continue
			}
			out[st.ID] = append(out[st.ID], SourceProxyOn{Server: server, Name: name, Open: st.Open, Aside: st.Aside, Since: st.Since, Why: st.Why, LastOK: st.LastOK, Refused: st.Refused})
		}
	}
	if e.o.OwnProxies != nil {
		add(ownHolder, "", e.o.OwnProxies.States())
	}
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	ids := make([]uint32, 0, len(e.live))
	for id := range e.live {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		l := e.live[id]
		if !l.counts(now) {
			continue
		}
		if !l.connected || l.rep.SourceProxies == nil || now.Sub(l.repAt) > reportFresh {
			for p, n := range e.openOn(l) {
				if n > 0 {
					out[p] = append(out[p], SourceProxyOn{Server: id, Name: e.servers[id].Name, Open: n})
				}
			}
			continue
		}
		add(id, e.servers[id].Name, l.rep.SourceProxies.States)
	}
	return out
}
