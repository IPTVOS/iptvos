package streamlink

// Proxy servers (#191, K-252): against blocks of a stream server's address
// that hit it by mistake, viewers can reach chosen stream servers through
// proxy servers instead (as in XUI). A proxy server has the role "proxy":
// it is installed and enrolled like a load balancer (the same agent, the
// same install paths, its release from Main) and carries no channels. Per
// stream server the operator lists its proxies in order, each for every
// viewer or for some countries (engine_server_proxies, migration 0218);
// a viewer's redirect then names the proxy's play address (its own list,
// addresses.go) with /x/<server>, and the proxy forwards to the server over
// mutual TLS (the agent's proxyserver.go). The viewer's address travels
// inside that link, so the token bound to it, the limits, GeoIP and bans
// work as for a direct viewer.
//
// Which proxy: those for the viewer's country first, then those for every
// viewer, each in the operator's order; the first that can take viewers
// now (active, its control stream up, a fresh report, protocol 23, not
// draining, its play port reachable from the panel, a usable play address
// of its own, and it reaches the stream server: a proxy that failed to
// reach it is skipped only until it reports it reached again). When the
// list has proxies for the viewer but none can take it, the viewer goes to
// the server directly only when the operator allows it (proxy_direct, off
// by default: K-252, viewers never learn a stream server's address); else
// the server takes no new viewer then. The same holds for a stream server
// whose agent is before protocol 23 (it cannot take proxied viewers; an
// update_needed issue). A viewer no proxy is meant for goes directly.
// Nothing rotates by itself.
//
// Main tells each server its part with the `proxy` message (protocol 23):
// a stream server the proxies it trusts with the viewer's address, a proxy
// the stream servers it forwards to (their relay addresses).

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// RoleProxy is a proxy server's role (#191).
const RoleProxy = "proxy"

// ProxyProtocol is the agent protocol proxy servers and the stream servers
// behind them need (the `proxy` message, ViewerHeader).
const ProxyProtocol = 23

// proxyUpFailures: a proxy whose forwards to a stream server failed this
// many times in a row is not used for that server.
const proxyUpFailures = 3

// ServerProxy is one proxy server of a stream server.
type ServerProxy struct {
	Proxy     uint32   `json:"proxy_id"`
	Countries []string `json:"countries"` // ISO codes; empty: every viewer
}

// serverProxies is every stream server's proxies, in order.
func (d db) serverProxies(ctx context.Context) (map[uint32][]ServerProxy, error) {
	rows, err := d.pool.Query(ctx, `SELECT server_id, proxy_id, countries FROM engine_server_proxies ORDER BY server_id, position, proxy_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint32][]ServerProxy{}
	for rows.Next() {
		var sid, pid int32
		var c []string
		if err := rows.Scan(&sid, &pid, &c); err != nil {
			return nil, err
		}
		if c == nil {
			c = []string{}
		}
		out[uint32(sid)] = append(out[uint32(sid)], ServerProxy{Proxy: uint32(pid), Countries: c})
	}
	return out, rows.Err()
}

var errBadProxy = errors.New("streamlink: bad proxy list")

// setServerProxies replaces a stream server's proxies (in order) and
// whether its viewers may come directly when none can take them. Every
// proxy must be a server of the role proxy; a proxy has no proxies.
func (d db) setServerProxies(ctx context.Context, server uint32, direct bool, list []ServerProxy) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var role string
		if err := tx.QueryRow(ctx, `SELECT role FROM engine_servers WHERE id = $1`, int32(server)).Scan(&role); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errNotFound
			}
			return err
		}
		if role == RoleProxy {
			return errBadProxy
		}
		if _, err := tx.Exec(ctx, `UPDATE engine_servers SET proxy_direct = $2 WHERE id = $1`, int32(server), direct); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM engine_server_proxies WHERE server_id = $1`, int32(server)); err != nil {
			return err
		}
		for i, p := range list {
			tag, err := tx.Exec(ctx, `INSERT INTO engine_server_proxies (server_id, proxy_id, position, countries)
				SELECT $1, id, $3, $4 FROM engine_servers WHERE id = $2 AND role = 'proxy'`, int32(server), int32(p.Proxy), i+1, p.Countries)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return errBadProxy
			}
		}
		return nil
	})
}

// proxyUsable: proxy p can take viewers for stream server lb now (e.mu held).
func (e *Engine) proxyUsable(p, lb uint32, now time.Time) bool {
	s, ok := e.servers[p]
	l := e.live[p]
	if !ok || s.Role != RoleProxy || s.Status != StatusActive || s.Drain || l == nil || !l.connected || l.repAt.IsZero() ||
		now.Sub(l.repAt) > reportFresh || l.rep.Draining || l.rep.Protocol < ProxyProtocol {
		return false
	}
	e.ports.mu.Lock()
	st := e.ports.by[p]
	portDown := st != nil && st.fails >= portFailures
	e.ports.mu.Unlock()
	if portDown || !e.hasUsableAddress(p) {
		return false
	}
	if pr := l.rep.Proxy; pr != nil {
		for _, u := range pr.Upstreams {
			if u.LB == lb && u.Failures >= proxyUpFailures {
				return false
			}
		}
	}
	return true
}

// proxiesFor are the proxies of stream server lb meant for a viewer from
// country: those for the country first, then those for everyone.
func (e *Engine) proxiesFor(lb uint32, country string) []uint32 {
	var byCountry, all []uint32
	for _, p := range e.proxies[lb] {
		switch {
		case len(p.Countries) == 0:
			all = append(all, p.Proxy)
		case country != "" && slices.Contains(p.Countries, country):
			byCountry = append(byCountry, p.Proxy)
		}
	}
	return append(byCountry, all...)
}

// proxyReady: stream server lb's agent takes proxied viewers (protocol 23;
// e.mu held).
func (e *Engine) proxyReady(lb uint32) bool {
	l := e.live[lb]
	return l != nil && l.rep.Protocol >= ProxyProtocol
}

// proxyFor is the proxy a viewer from country reaches stream server lb
// through (e.mu held); false: none (none meant for the viewer, none can
// take it, or the server's agent cannot take proxied viewers yet).
func (e *Engine) proxyFor(lb uint32, country string, now time.Time) (uint32, bool) {
	if !e.proxyReady(lb) {
		return 0, false
	}
	for _, p := range e.proxiesFor(lb, country) {
		if e.proxyUsable(p, lb, now) {
			return p, true
		}
	}
	return 0, false
}

// mayGoDirect: a viewer from country may reach stream server lb directly
// (e.mu held): no proxy is meant for the viewer, or the operator allows it
// (proxy_direct) when none of them can take the viewer. Never otherwise:
// not for an agent too old for proxies either (K-252).
func (e *Engine) mayGoDirect(lb uint32, country string) bool {
	return len(e.proxiesFor(lb, country)) == 0 || e.servers[lb].ProxyDirect
}

// reachable: a viewer from country can be sent to stream server lb now,
// through a proxy or directly (e.mu held).
func (e *Engine) reachable(lb uint32, country string, now time.Time) bool {
	if _, ok := e.proxyFor(lb, country, now); ok {
		return true
	}
	return e.mayGoDirect(lb, country)
}

// proxyConfig is server id's part in the proxies (e.mu held).
func (e *Engine) proxyConfig(id uint32) uplink.ProxyConfig {
	c := uplink.ProxyConfig{PeerProtocol: uplink.ProtocolVersion}
	for peer, s := range e.servers {
		if peer != id && s.Status == StatusActive && s.CertFP != "" {
			if c.Pins == nil {
				c.Pins = map[uint32]string{}
			}
			c.Pins[peer] = s.CertFP
		}
	}
	for _, p := range e.proxies[id] {
		if ps, ok := e.servers[p.Proxy]; ok && ps.Role == RoleProxy && ps.Status == StatusActive && !slices.Contains(c.Peers, p.Proxy) {
			c.Peers = append(c.Peers, p.Proxy)
		}
	}
	if e.servers[id].Role == RoleProxy {
		for sid, list := range e.proxies {
			s, ok := e.servers[sid]
			if !ok || s.Status != StatusActive || s.Role == RoleProxy {
				continue
			}
			for _, p := range list {
				if p.Proxy == id {
					if a := relayAddr(s); a != "" {
						c.Upstreams = append(c.Upstreams, uplink.ProxyUpstream{LB: sid, Addr: a})
					}
					break
				}
			}
		}
		sort.Slice(c.Upstreams, func(i, j int) bool { return c.Upstreams[i].LB < c.Upstreams[j].LB })
	}
	return c
}

// proxyTick sends every connected server of protocol 23 its part in the
// proxies when it changed (the main loop).
func (e *Engine) proxyTick() {
	type send struct {
		id uint32
		c  uplink.ProxyConfig
		h  [32]byte
	}
	var sends []send
	e.mu.Lock()
	for id, l := range e.live {
		if !l.connected || l.rep.Protocol < ProxyProtocol || e.servers[id].Status != StatusActive {
			continue
		}
		c := e.proxyConfig(id)
		b, _ := json.Marshal(c)
		if h := sha256.Sum256(b); h != l.proxyHash {
			sends = append(sends, send{id, c, h})
		}
	}
	e.mu.Unlock()
	for _, s := range sends {
		c := s.c
		if !e.hub.Send(s.id, uplink.Message{Type: uplink.MsgProxy, Proxy: &c}) {
			continue
		}
		e.mu.Lock()
		if l := e.live[s.id]; l != nil {
			l.proxyHash = s.h
		}
		e.mu.Unlock()
	}
}

// ProxyView is a stream server's proxies as the server page shows them.
type ProxyView struct {
	ServerProxy
	Name   string `json:"name"`
	Usable bool   `json:"usable"` // it can take viewers for this server now
}

// proxyViews are stream server id's proxies with their state (e.mu held).
func (e *Engine) proxyViews(id uint32, now time.Time) []ProxyView {
	out := []ProxyView{}
	for _, p := range e.proxies[id] {
		out = append(out, ProxyView{ServerProxy: p, Name: e.servers[p.Proxy].Name, Usable: e.proxyUsable(p.Proxy, id, now)})
	}
	return out
}

// fronted are the stream servers proxy id stands in front of (e.mu held).
func (e *Engine) fronted(id uint32) []uint32 {
	var out []uint32
	for sid, list := range e.proxies {
		for _, p := range list {
			if p.Proxy == id {
				out = append(out, sid)
				break
			}
		}
	}
	slices.Sort(out)
	return out
}
