package streamlink

// The provider connection limit on the stream servers (#114). Every source
// in the channels message names its provider (uplink protocol 12); each
// server reports the provider connections it holds (a channel reading its
// source there, every Direct Stream viewer). Main splits each limited
// provider's max_connections over the servers: a server may hold what it
// holds now plus its part of what is free, the free connections going to
// the servers that carry a Direct Stream channel of the provider (the
// remainder to those with the most Direct Stream viewers of it, then the
// lowest id). The server refuses a Direct Stream viewer over its share;
// Main already refuses one when the provider is full everywhere, so the
// player gets the panel's own words. A channel's source connection is
// counted, never refused (one connection serves every viewer of the
// channel). Servers before protocol 12 report nothing and get no shares:
// they open what they open, as before.

import (
	"crypto/sha256"
	"encoding/json"
	"net/netip"
	"sort"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// providersProtocol is the first agent protocol with the provider limit (#114).
const providersProtocol = 12

// providerFullError: every connection of a Direct Stream channel's provider
// is in use. ProviderBusy marks it for the Xtream handler (as the 1.x
// ingest's BusyError).
type providerFullError struct{}

func (providerFullError) Error() string {
	return "streamlink: every connection of the channel's provider is in use"
}
func (providerFullError) ProviderBusy() {}

// ErrProviderFull is PlayURL's refusal of a Direct Stream viewer when the
// channel's provider has no free connection.
var ErrProviderFull error = providerFullError{}

// providerServers are the connected servers with a fresh report of
// protocol 12 or later, by id (e.mu held).
func (e *Engine) providerServers(now time.Time) []uint32 {
	var out []uint32
	for id, l := range e.live {
		if l.connected && !l.repAt.IsZero() && now.Sub(l.repAt) <= reportFresh && l.rep.Protocol >= providersProtocol {
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// providerShares computes every eligible server's shares (e.mu held).
func (e *Engine) providerShares(now time.Time) map[uint32][]uplink.ProviderShare {
	servers := e.providerServers(now)
	if len(servers) == 0 {
		return nil
	}
	used := map[uint32]map[int64]uplink.ProviderUse{}
	for _, id := range servers {
		m := map[int64]uplink.ProviderUse{}
		for _, u := range e.live[id].rep.Providers {
			m[u.ID] = u
		}
		used[id] = m
	}
	// the servers that carry a Direct Stream channel of each provider
	carriers := map[int64]map[uint32]bool{}
	for key, c := range e.chanInfo {
		if !c.Opts.DirectStream || c.First == 0 || e.provMax[c.First] <= 0 {
			continue
		}
		if carriers[c.First] == nil {
			carriers[c.First] = map[uint32]bool{}
		}
		for _, id := range e.orders[key] {
			carriers[c.First][id] = true
		}
	}
	out := make(map[uint32][]uplink.ProviderShare, len(servers))
	for _, id := range servers {
		out[id] = []uplink.ProviderShare{}
	}
	pids := make([]int64, 0, len(e.provMax))
	for p := range e.provMax {
		pids = append(pids, p)
	}
	sort.Slice(pids, func(i, j int) bool { return pids[i] < pids[j] })
	for _, p := range pids {
		total := e.titlesOn(p) // the servers do not report titles as provider connections
		var takers []uint32
		for _, id := range servers {
			total += used[id][p].Conns
			if carriers[p][id] {
				takers = append(takers, id)
			}
		}
		free := max(e.provMax[p]-total, 0)
		sort.SliceStable(takers, func(i, j int) bool { return used[takers[i]][p].Direct > used[takers[j]][p].Direct })
		part := map[uint32]int{}
		if n := len(takers); n > 0 {
			for i, id := range takers {
				part[id] = free / n
				if i < free%n {
					part[id]++
				}
			}
		}
		for _, id := range servers {
			out[id] = append(out[id], uplink.ProviderShare{ID: p, Conns: used[id][p].Conns + part[id]})
		}
	}
	return out
}

// providerTick sends every eligible server its provider shares when they
// changed (the main loop, every tick).
func (e *Engine) providerTick(now time.Time) {
	type send struct {
		id   uint32
		list []uplink.ProviderShare
		h    [32]byte
	}
	var sends []send
	e.mu.Lock()
	e.slotTick(now) // the provider pool (pool.go)
	for id, list := range e.providerShares(now) {
		b, _ := json.Marshal(list)
		h := sha256.Sum256(b)
		if e.live[id].provHash != h {
			sends = append(sends, send{id, list, h})
		}
	}
	e.mu.Unlock()
	for _, s := range sends {
		if !e.hub.Send(s.id, uplink.Message{Type: uplink.MsgProviders, Providers: s.list}) {
			continue
		}
		e.mu.Lock()
		if l := e.live[s.id]; l != nil {
			l.provHash = s.h
		}
		e.mu.Unlock()
	}
}

// providerFull: channel ch is a Direct Stream channel whose provider has
// no free connection on any server, counting the servers' reports and the
// viewer tokens on their way to a Direct Stream channel of the provider.
// A viewer that reconnects (a session of its line from its address on the
// channel) is left to the server, which gives it the connection its
// previous one frees (e.mu held; e.tokens pruned).
func (e *Engine) providerFull(ln uint64, addr netip.Addr, ch int64, now time.Time) bool {
	c, ok := e.chanInfo[chanID(ch)]
	if !ok || !c.Opts.DirectStream || c.First == 0 || e.provMax[c.First] <= 0 {
		return false
	}
	used := e.titlesOn(c.First)
	for _, l := range e.live {
		if !l.connected || now.Sub(l.repAt) > reportFresh {
			continue
		}
		for _, s := range l.rep.Sessions {
			if s.Line == ln && s.Channel == uint64(ch) && s.IP == addr.String() {
				return false
			}
		}
		for _, u := range l.rep.Providers {
			if u.ID == c.First {
				used += u.Conns
			}
		}
	}
	for _, t := range e.tokens {
		if t.line == ln && t.ip == addr && t.ch == uint64(ch) {
			continue
		}
		if o, ok := e.chanInfo[chanID(int64(t.ch))]; ok && o.Opts.DirectStream && o.First == c.First && e.pending(t) {
			used++
		}
	}
	return used >= e.provMax[c.First]
}
