package agent

// The provider connection limit on a stream server (#114). Main sends each
// LB its share of every limited provider's max_connections (`providers`,
// uplink protocol 12); the agent counts the source connections it holds per
// provider (a channel reading its source here, every Direct Stream viewer)
// and reports them, so Main can split the limit by what each LB uses. A
// Direct Stream viewer that would need one more connection than the share
// is refused in plain words; a channel's own source connection is counted
// but never refused (one connection carries every viewer of the channel,
// on every LB of its seed tree). Standalone, or before Main's first list,
// nothing is limited.

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// providerWait is how long a Direct Stream viewer waits for a provider
// connection before it is refused: a player that reconnects gets the one
// its previous connection is just giving back.
const providerWait = 2 * time.Second

// errProviderFull is the refusal of a Direct Stream viewer, in plain words.
const errProviderFull = "All connections of this channel's provider are in use. Try again later."

type providerState struct {
	mu     sync.Mutex
	limits map[int64]int // Main's shares; a provider not in it has no limit here (nil: none received)
	open   map[int64]int // source connections open now, per provider
	direct map[int64]int // of them Direct Stream viewers
	freed  chan struct{} // closed when a connection is given back
}

// ApplyProviders takes Main's provider shares (the whole list).
func (a *Agent) ApplyProviders(list []uplink.ProviderShare) {
	p := &a.prov
	m := make(map[int64]int, len(list))
	for _, s := range list {
		if s.ID != 0 {
			m[s.ID] = max(s.Conns, 0)
		}
	}
	p.mu.Lock()
	p.limits = m
	p.wake()
	p.mu.Unlock()
}

// providerLimits is the shares last applied (the handover; nil: none).
func (a *Agent) providerLimits() []uplink.ProviderShare {
	p := &a.prov
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.limits == nil {
		return nil
	}
	out := make([]uplink.ProviderShare, 0, len(p.limits))
	for id, n := range p.limits {
		out = append(out, uplink.ProviderShare{ID: id, Conns: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// wake tells the waiting viewers that something changed (p.mu held).
func (p *providerState) wake() {
	if p.freed != nil {
		close(p.freed)
		p.freed = nil
	}
}

// take counts one connection of provider id; refuse: only when the share
// has room (a Direct Stream viewer), else always (a channel's source, a
// handed viewer that already held one). It returns the release (called
// once) and false when refused.
func (p *providerState) take(id int64, direct, refuse bool) (func(), bool) {
	rel, ok, _ := p.tryTake(id, direct, refuse)
	return rel, ok
}

// tryTake is take; refused, it also returns the channel closed when a
// connection comes back or the shares change (made under the same lock,
// so no release in between is missed).
func (p *providerState) tryTake(id int64, direct, refuse bool) (func(), bool, <-chan struct{}) {
	if id == 0 {
		return func() {}, true, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if limit, ok := p.limits[id]; refuse && ok && p.open[id] >= limit {
		if p.freed == nil {
			p.freed = make(chan struct{})
		}
		return nil, false, p.freed
	}
	if p.open == nil {
		p.open, p.direct = map[int64]int{}, map[int64]int{}
	}
	p.open[id]++
	if direct {
		p.direct[id]++
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.open[id]--; p.open[id] <= 0 {
				delete(p.open, id)
			}
			if direct {
				if p.direct[id]--; p.direct[id] <= 0 {
					delete(p.direct, id)
				}
			}
			p.wake()
		})
	}, true, nil
}

// takeDirect counts a Direct Stream viewer's connection to provider id,
// waiting up to providerWait for room. false: the provider is full here.
func (p *providerState) takeDirect(ctx context.Context, id int64) (func(), bool) {
	deadline := time.NewTimer(providerWait)
	defer deadline.Stop()
	for {
		rel, ok, freed := p.tryTake(id, true, true)
		if ok {
			return rel, true
		}
		select {
		case <-freed:
		case <-deadline.C:
			return p.take(id, true, true) // a last look
		case <-ctx.Done():
			return nil, false
		}
	}
}

// providerReport is the report's provider connections.
func (a *Agent) providerReport() []uplink.ProviderUse {
	p := &a.prov
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]uplink.ProviderUse, 0, len(p.open))
	for id, n := range p.open {
		out = append(out, uplink.ProviderUse{ID: id, Conns: n, Direct: p.direct[id]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// counts is provider id's open connections and Direct Stream viewers among them.
func (p *providerState) counts(id int64) (open, direct int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open[id], p.direct[id]
}
