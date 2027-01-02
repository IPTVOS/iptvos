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
// A proxy's connection limit is split like a provider's (providers.go): a
// server may hold what it holds now plus its part of what is free; the
// panel's own requests count as one more holder. Each server sets a proxy
// aside by itself when it fails from there; its report says so, and the
// Proxies page shows it per server.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sort"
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
func viaChannels(list []uplink.Channel) map[string][]int64 {
	out := map[string][]int64{}
	for _, c := range list {
		var ids []int64
		for _, s := range c.Sources {
			if s.Via != nil {
				ids = append(ids, s.Via.Proxies...)
			}
		}
		if len(ids) > 0 {
			out[c.ID] = ids
		}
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
	for ch, ids := range e.srcVia {
		for _, server := range e.orders[ch] {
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
	defer e.mu.Unlock()
	if !e.knowsRoutes(lb) {
		src.Route = nil
		return src.Proxy != ""
	}
	src.Proxy = ""
	for _, id := range src.Route.Proxies {
		if !e.srcTitles[lb][id] {
			if e.srcTitles == nil {
				e.srcTitles = map[uint32]map[int64]bool{}
			}
			if e.srcTitles[lb] == nil {
				e.srcTitles[lb] = map[int64]bool{}
			}
			e.srcTitles[lb][id] = true
			e.srcNeed = nil
		}
	}
	return true
}

// ownHolder is the panel itself among the holders of a proxy's connections.
const ownHolder = uint32(0)

// sourceProxyTick sends every server that knows routes its table when it
// changed, and gives the panel's own pool its part of the limits (the main
// loop).
func (e *Engine) sourceProxyTick(now time.Time) {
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
	// what every holder has open now
	open := map[uint32]map[int64]int{ownHolder: {}}
	if e.o.OwnProxies != nil {
		for _, st := range e.o.OwnProxies.States() {
			open[ownHolder][st.ID] = st.Open
		}
	}
	var servers []uint32
	for id, l := range e.live {
		if !l.connected || e.servers[id].Status != StatusActive || !e.knowsRoutes(id) {
			continue
		}
		servers = append(servers, id)
		open[id] = map[int64]int{}
		if !l.repAt.IsZero() && now.Sub(l.repAt) <= reportFresh {
			for _, st := range l.rep.SourceProxies.States {
				open[id][st.ID] = st.Open
			}
		}
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i] < servers[j] })
	share := func(p int64, holder uint32) int { // holder's part of proxy p's limit
		holders := []uint32{ownHolder}
		total := open[ownHolder][p]
		for _, id := range servers {
			if need[id][p] {
				holders = append(holders, id)
				total += open[id][p]
			}
		}
		free := max(set.Proxies[p].Max-total, 0)
		part := free / len(holders)
		for i, h := range holders {
			if h == holder {
				if i < free%len(holders) {
					part++
				}
				return open[holder][p] + part
			}
		}
		return open[holder][p]
	}
	for _, id := range servers {
		ids := make([]int64, 0, len(need[id]))
		for p := range need[id] {
			if _, ok := set.Proxies[p]; ok {
				ids = append(ids, p)
			}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		list := make([]uplink.SourceProxy, 0, len(ids))
		for _, p := range ids {
			sp := uplink.SourceProxy{Proxy: set.Proxies[p].Proxy}
			if set.Proxies[p].Max > 0 {
				sp.Limited, sp.Conns = true, share(p, id)
			}
			list = append(list, sp)
		}
		b, _ := json.Marshal(list)
		if h := sha256.Sum256(b); h != e.live[id].srcProxyHash {
			sends = append(sends, send{id, list, h})
		}
	}
	var own map[int64]int
	if e.o.OwnProxies != nil {
		own = map[int64]int{}
		for p, x := range set.Proxies {
			if x.Max > 0 {
				own[p] = share(p, ownHolder)
			}
		}
	}
	e.mu.Unlock()
	if own != nil {
		e.o.OwnProxies.SetLimits(own)
	}
	for _, s := range sends {
		if !e.hub.Send(s.id, uplink.Message{Type: uplink.MsgSourceProxies, SourceProxies: &uplink.SourceProxies{List: s.list}}) {
			continue
		}
		e.mu.Lock()
		if l := e.live[s.id]; l != nil {
			l.srcProxyHash = s.h
		}
		e.mu.Unlock()
	}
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
}

// SourceProxyStates is every proxy's state on the servers that use it or
// set it aside, and on the panel itself, by proxy id.
func (e *Engine) SourceProxyStates() map[int64][]SourceProxyOn {
	out := map[int64][]SourceProxyOn{}
	add := func(server uint32, name string, states []srcproxy.State) {
		for _, st := range states {
			out[st.ID] = append(out[st.ID], SourceProxyOn{Server: server, Name: name, Open: st.Open, Aside: st.Aside, Since: st.Since, Why: st.Why, LastOK: st.LastOK})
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
		if !l.connected || l.rep.SourceProxies == nil || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			continue
		}
		add(id, e.servers[id].Name, l.rep.SourceProxies.States)
	}
	return out
}
