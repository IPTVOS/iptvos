package agent

// The operator's proxies the sources go out through (internal/engine/
// srcproxy). Main sends the table of the proxies this server's channels
// need (MsgSourceProxies) and this server's part of their connection
// limits; a source names its proxies by id (uplink.Source.Via). The pool
// here keeps what this server sees of them: which one failed from here and
// is set aside, which one a channel used last, how many sources read through
// each. The report tells Main, which shows it and shares out the limits: a
// start that finds its part in use asks Main for one more connection.
// Standalone, a source's route carries its own table (config file).

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

func (a *Agent) newSourceProxies(log *slog.Logger) *srcproxy.Pool {
	p := srcproxy.NewPool()
	p.Check = a.rd.AliveProxy
	p.SetMore(func(ctx context.Context, ids []int64) bool {
		if a.lb == nil || a.lb.client == nil {
			return false
		}
		g, err := a.lb.client.SourceProxy(ctx, ids)
		if err == nil {
			p.Raise(g.ID, g.Conns)
		}
		return err == nil
	})
	var told atomic.Bool
	p.OnFree = func() { // another server may be waiting for it: the report tells, once a second at most
		if a.lb != nil && a.lb.client != nil && told.CompareAndSwap(false, true) {
			time.AfterFunc(time.Second, func() {
				told.Store(false)
				a.lb.client.ReportSoon()
			})
		}
	}
	p.OnAside = func(x srcproxy.Proxy, why string) {
		log.Warn("a source proxy failed and is set aside", "proxy", x, "why", why, "for", srcproxy.AsideFor)
	}
	return p
}

// ApplySourceProxies takes Main's table (the whole list).
func (a *Agent) ApplySourceProxies(list []uplink.SourceProxy) {
	table := make([]srcproxy.Proxy, 0, len(list))
	limits := map[int64]int{}
	for _, p := range list {
		if p.Validate() != nil {
			continue // not usable: its sources do not start, they never go past it
		}
		table = append(table, p.Proxy)
		if p.Limited {
			limits[p.ID] = p.Conns
		}
	}
	a.proxies.SetTable(table, limits)
	a.mu.Lock()
	a.srcProxies = list
	if a.srcProxies == nil {
		a.srcProxies = []uplink.SourceProxy{}
	}
	a.mu.Unlock()
}

// sourceProxyTable is the table last applied (the handover; nil: none).
func (a *Agent) sourceProxyTable() []uplink.SourceProxy {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.srcProxies
}
