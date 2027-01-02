package streamlink

// The seed plan of every channel (#52, K-219/K-220, docs/stream-engine.md):
// the panel runs seed.Compute per channel on every tick (server state from
// the control streams and the reports, hop health from the reports, the
// channel's settings), holds the source lease per channel (seed.Lease:
// Redis, 30 s, fencing token), sends each server its routes (`routes`
// message) and then its channel list: only the channels it carries. A
// server that is connected but not usable (no fresh report, draining) gets
// nothing new until it is usable again, so its running viewers keep their
// channels.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// routesProtocol is the first agent protocol that takes routes. An older
// agent reads every channel it carries from the provider itself.
const routesProtocol = 4

// hopRetry is how long a broken hop stays out of the plans before it is
// tried again.
const hopRetry = time.Minute

// chanPlan is one channel's plan in force.
type chanPlan struct {
	plan    *seed.Plan // nil: none yet (the lease is held by someone else)
	grant   seed.Grant
	held    bool
	renewed time.Time
	warned  string // the warnings last logged
}

// hopKey names a channel's hop.
type hopKey struct {
	lb, parent uint32
	ch         string
}

func chanID(id int64) string { return "c" + strconv.FormatInt(id, 10) }

func lbID(id uint32) string { return strconv.FormatUint(uint64(id), 10) }

// relayAddr is where the other servers reach s's relay listener: its relay
// address, else the host and port of its play address.
func relayAddr(s Server) string {
	if s.RelayAddr != "" {
		return s.RelayAddr
	}
	u, err := url.Parse(s.PlayURL)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "http" {
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// usable tells whether a server takes part in the plans: active, its
// control stream up, a fresh report, not draining (its agent, or the
// operator: Server.Drain, #145; a drained server keeps carrying its
// channels for its viewers but is no source node) (e.mu held).
func (e *Engine) usable(id uint32, now time.Time) bool {
	s, ok := e.servers[id]
	l := e.live[id]
	return ok && takesPart(s) && l != nil && l.connected && !l.repAt.IsZero() && now.Sub(l.repAt) <= reportFresh &&
		!l.rep.Draining && !s.Drain && l.rep.Protocol >= ViewerProtocol
}

// ViewerProtocol is the oldest agent protocol that gets channels and viewers
// (K-251): an older agent still checks lines itself from the line cache while
// the panel is away and has no bridge, so the panel sends it nothing to serve
// until it is updated; its server shows "Update needed" (serverissues.go).
const ViewerProtocol = 21

// hopReport feeds a report's relay hops into the channels' hop health
// (e.mu held): only attempts that did not reach the parent count.
func (e *Engine) hopReport(lb uint32, hops []uplink.RelayHop) {
	l := e.live[lb]
	if l == nil {
		return
	}
	for _, h := range hops {
		route, ok := l.routes[h.Channel]
		if !ok || route.Role != uplink.RoleRelay || route.ParentLB != h.ParentLB || h.Unreachable < 0 {
			continue
		}
		k := hopKey{lb, h.ParentLB, h.Channel}
		hh := e.hops[h.Channel]
		if hh == nil {
			hh = &seed.HopHealth{}
			e.hops[h.Channel] = hh
		}
		hop := seed.Hop{Child: lbID(lb), Parent: lbID(h.ParentLB)}
		last := e.hopSeen[k]
		switch {
		case h.Connected:
			hh.Record(hop, true)
		case h.Unreachable != last:
			if h.Unreachable < last { // the agent started counting again (a new route)
				last = 0
			}
			for range min(3, h.Unreachable-last) { // HopHealth breaks after three misses
				if hh.Record(hop, false) {
					e.log.Warn("relay hop broken: the server pulls from the source node or is detached", "channel", h.Channel,
						"lb", lb, "parent", h.ParentLB, "err", h.LastError)
				}
			}
		}
		e.hopSeen[k] = h.Unreachable
	}
}

// route plans every channel and sends the routes and channel lists that
// changed. The main loop calls it every tick; a change of a channel's
// servers calls it at once.
func (e *Engine) route(ctx context.Context) {
	e.routeMu.Lock()
	defer e.routeMu.Unlock()
	now := time.Now()

	e.mu.Lock()
	if e.chanInfo == nil { // no channel list built yet
		e.mu.Unlock()
		return
	}
	chans, list, confs, chanFirst := e.chanInfo, e.chans, e.confs, e.chanFirst
	var active []uint32
	up, legacy := map[uint32]bool{}, map[uint32]bool{}
	records := map[uint32]bool{} // usable, routes and recording (protocol 5)
	protos := map[uint32]int{}   // the servers' agent protocols
	held := map[uint32]bool{}    // connected, routes, but not usable: only its routes follow the plans
	off := map[uint32]bool{}     // connected, but takes no part (takesPart): nothing
	roles := map[uint32]string{}
	addr := map[uint32]string{}
	oldCarry := map[uint32]map[string]bool{}
	oldRoutes := map[uint32]map[string]uplink.Route{}
	for id, s := range e.servers {
		if s.Status != StatusActive {
			continue
		}
		if !takesPart(s) {
			if l := e.live[id]; l != nil && l.connected {
				off[id] = true
				oldCarry[id], oldRoutes[id] = maps.Clone(l.carry), maps.Clone(l.routes)
			}
			continue
		}
		roles[id] = s.Role
		active = append(active, id)
		addr[id] = relayAddr(s)
		l := e.live[id]
		if l != nil {
			oldCarry[id], oldRoutes[id] = maps.Clone(l.carry), maps.Clone(l.routes)
			protos[id] = srcProto(&l.rep)
		}
		switch {
		case e.usable(id, now) && l.rep.Protocol >= routesProtocol:
			up[id] = true
			records[id] = l.rep.Protocol >= recordProtocol
		case e.usable(id, now):
			legacy[id] = true
		case l != nil && l.connected && l.rep.Protocol >= routesProtocol && len(l.carry) > 0:
			held[id] = true
		}
		if s.Drain || l != nil && l.rep.Draining { // meant to stop: nobody waits for it
			delete(e.seen, id)
		} else if st, ok := e.seen[id]; !ok || st.up != (up[id] || legacy[id]) {
			e.seen[id] = serverSeen{up: up[id] || legacy[id], since: now}
		}
	}
	for id := range e.seen {
		if !takesPart(e.servers[id]) {
			delete(e.seen, id)
		}
	}
	full := e.fullServers(now) // (room.go)
	broken := map[string]map[seed.Hop]bool{}
	for k := range e.hopSeen {
		if _, ok := chans[k.ch]; !ok || e.servers[k.lb].Status != StatusActive {
			delete(e.hopSeen, k)
		}
	}
	for ch, hh := range e.hops {
		if _, ok := chans[ch]; !ok {
			delete(e.hops, ch)
			continue
		}
		b := hh.Broken()
		for h := range b {
			k := hopAt{ch, h}
			at, seen := e.brokenAt[k]
			switch {
			case !seen:
				e.brokenAt[k] = now
			case now.Sub(at) >= hopRetry: // try it again
				hh.Record(h, true)
				delete(e.brokenAt, k)
				delete(b, h)
			}
		}
		broken[ch] = b
	}
	for k := range e.brokenAt {
		if !broken[k.ch][k.hop] {
			delete(e.brokenAt, k)
		}
	}
	e.mu.Unlock()
	sort.Slice(active, func(i, j int) bool { return active[i] < active[j] })
	var noList []uint32 // a channel without a server is "No server": it does not run (#188)
	if e.o.ListlessEverywhere {
		noList = listless(active, roles)
	}
	var noServer []int64

	routes := map[uint32][]uplink.Route{}
	carry := map[uint32]map[string]bool{}
	for id := range up {
		carry[id] = map[string]bool{}
	}
	for id := range legacy {
		carry[id] = map[string]bool{}
	}
	for id := range off { // an empty list and no routes: its channels stop
		carry[id] = map[string]bool{}
	}
	orders := map[string][]uint32{}
	dists := map[string]seed.Distribution{}
	sources := map[string]uint32{}
	plans := map[string]*seed.Plan{}
	fellBack := map[string][]uint32{} // per channel: detached servers that read the provider (#188)
	wants := make([]wantPlan, 0, len(list))
	clock := e.clockNow(now)
	for _, lc := range list {
		ch := lc.ID
		info := chans[ch]
		conf := confs[info.ID]
		in := seed.Input{Channel: ch, Mode: conf.Mode, MaxConn: info.MaxConn, Broken: broken[ch],
			Timeshift: info.Timeshift || conf.Timeshift != 0 || info.Plan.on(), ParentPins: map[string][]string{}}
		// only servers of these protocols can carry it (sources.go)
		need, needFirst := needProtocol(lc), needProtocol(asFirst(lc, chanFirst))
		var order []uint32
		if len(conf.Servers) > 0 {
			for _, s := range conf.Servers {
				order = append(order, s.ID)
				if s.Source {
					in.Source = lbID(s.ID)
				}
				if s.Parent != 0 {
					in.ParentPins[lbID(s.ID)] = []string{lbID(s.Parent)}
				}
			}
		} else {
			order = noList
			if !e.o.ListlessEverywhere && len(lc.Sources) > 0 {
				noServer = append(noServer, info.ID)
			}
		}
		if isIngest(info.Source) { // the encoder sends to one server: that one is the source node
			in.Mode = seed.Single
			if home := ingestHome(conf); home != 0 {
				in.Source = lbID(home)
			}
		}
		waitsFor := uint32(0)
		if isPlayout(info.Source) { // a custom channel plays its files where they are
			chosen := uint32(0)
			if in.Source != "" {
				chosen = uint32(lbNum(in.Source))
			}
			cur := uint32(0)
			if cp := e.plans[ch]; cp != nil && cp.plan != nil && cp.plan.Seed != "" {
				cur = uint32(lbNum(cp.plan.Seed))
			}
			src, waits := info.Playout.source(cur, chosen, order, func(id uint32) bool { return up[id] && protos[id] >= need }, e.seen, now)
			if src != 0 {
				in.Source = lbID(src)
			}
			if waits {
				waitsFor = src
			}
		}
		if conf.Timeshift != 0 {
			in.TimeshiftPins = []string{lbID(conf.Timeshift)}
		}
		canCarry := func(id uint32) bool {
			if protos[id] < backupsProtocol {
				return protos[id] >= needFirst
			}
			return protos[id] >= need
		}
		var away map[uint32]bool // full servers; what has its own place (an encoder, files, a recording) stays there
		if !isIngest(info.Source) && !isPlayout(info.Source) && !in.Timeshift {
			away = roomless(full, ch, info.Opts.KeepsAt(clock), order, func(id uint32) bool { return up[id] && canCarry(id) })
		}
		for _, id := range order {
			in.Order = append(in.Order, lbID(id))
			// every usable server of the list carries the channel and gets
			// its route before a viewer comes: a channel starts on demand,
			// so a route opens nothing by itself
			ok := canCarry(id)
			in.Nodes = append(in.Nodes, seed.Node{ID: lbID(id), Up: up[id] && ok && !away[id] || id == waitsFor, Viewers: 1})
			if legacy[id] && ok {
				carry[id][ch] = true
			}
		}
		prio := order
		if in.Source != "" {
			src := uint32(lbNum(in.Source))
			prio = append([]uint32{src}, slices.DeleteFunc(slices.Clone(order), func(v uint32) bool { return v == src })...)
		}
		orders[ch] = prio
		dists[ch] = conf.Dist
		if conf.Timeshift == 0 && (info.Rec.Days > 0 || info.Plan.on()) {
			preferred := uint32(0) // the source server: is_source, else the first of the list
			if len(conf.Servers) > 0 {
				preferred = prio[0]
			}
			if pin := defaultTimeshift(preferred, timeshiftOf(nil, e.planView, ch), prio, records); pin != 0 {
				in.TimeshiftPins = []string{lbID(pin)}
			}
		}

		wants = append(wants, wantPlan{ch, info, seed.Compute(in, seed.Params{})})
	}
	e.takeLeases(ctx, wants, now)
	kept := e.keptNow(list, chans, now) // the channels to keep running now (keeprun.go)
	for _, w := range wants {
		ch, info, plan := w.ch, w.info, e.lead(w)
		if plan == nil {
			// no plan in force (the lease is someone else's, or Redis is
			// away): the servers keep the channel and their routes as they are
			for id := range up {
				if oldCarry[id][ch] {
					carry[id][ch] = true
					if rt, ok := oldRoutes[id][ch]; ok {
						routes[id] = append(routes[id], rt)
					}
				}
			}
			continue
		}
		plans[ch] = plan
		if plan.Seed != "" {
			sources[ch] = uint32(lbNum(plan.Seed))
			if isPlayout(info.Source) {
				e.notePlaying(ctx, info.ID, sources[ch])
			}
		}
		tok := e.plans[ch].grant.Token
		// a relay whose parent cannot be reached may read the provider itself
		// until the next plan (#188), when the provider has a connection to
		// spare for it (a pooled provider: its slot grant decides). A Live
		// channel's servers do so whatever the limit says
		maxConn := info.MaxConn
		if kept[ch] {
			maxConn = 0
		}
		fallback := plan.Mode == seed.Single && (maxConn <= 0 || plan.ProviderConns < maxConn)
		for child, parent := range plan.Parent {
			id := uint32(lbNum(child))
			if !up[id] { // a previous plan in force may name a server that is no longer usable
				continue
			}
			rt := uplink.Route{Channel: ch, Role: uplink.RoleSeed, Token: tok}
			if parent != "" {
				p := uint32(lbNum(parent))
				if addr[p] == "" {
					continue // no relay address: it cannot be reached
				}
				rt.Role, rt.ParentLB, rt.ParentAddr, rt.Fallback = uplink.RoleRelay, p, addr[p], fallback
			}
			routes[id] = append(routes[id], rt)
			carry[id][ch] = true
		}
		// a server cut off from the tree (its hop to the source node broken)
		// reads the provider itself while the provider has a connection to
		// spare, instead of losing the channel and its viewers (#188); the
		// hop is tried again after hopRetry as before
		spare := maxConn - plan.ProviderConns
		for _, d := range plan.Detached {
			id := uint32(lbNum(d))
			if !fallback || !up[id] {
				continue
			}
			if maxConn > 0 {
				if spare <= 0 {
					continue
				}
				spare--
			}
			routes[id] = append(routes[id], uplink.Route{Channel: ch, Role: uplink.RoleSeed, Token: tok})
			carry[id][ch] = true
			fellBack[ch] = append(fellBack[ch], id)
		}
	}
	// a server that is connected but not usable (draining, no fresh
	// report) keeps its channels, but its routes follow the plans: a source
	// node that lost the source relays from the new one instead of reading
	// the provider a second time
	heldRoutes := map[uint32][]uplink.Route{}
	for id := range held {
		for ch := range oldCarry[id] {
			rt, had := oldRoutes[id][ch]
			if p := plans[ch]; p != nil && p.Mode == seed.Single && p.Seed != "" && p.Seed != lbID(id) {
				if seedID := uint32(lbNum(p.Seed)); addr[seedID] != "" {
					rt = uplink.Route{Channel: ch, Role: uplink.RoleRelay, ParentLB: seedID, ParentAddr: addr[seedID],
						Token: e.plans[ch].grant.Token}
					had = true
				}
			}
			if had {
				heldRoutes[id] = append(heldRoutes[id], rt)
			}
		}
	}
	var gone []seed.Grant
	for ch, cp := range e.plans { // channels that are gone
		if _, ok := chans[ch]; !ok {
			if cp.held {
				gone = append(gone, cp.grant)
			}
			delete(e.plans, ch)
		}
	}
	batchOf(e.lease).ReleaseMany(ctx, gone)

	// send: routes first, then the channel list, so a server never has a
	// channel without its route (it would read the provider itself). A
	// channel that leaves a server keeps its route until the list without
	// it was sent; then the final routes go.
	type send struct {
		id     uint32
		l      *lbLive
		first  []uplink.Route // the routes with those of the channels that leave
		final  []uplink.Route
		chans  []uplink.Channel
		tc     *uplink.Transcoding // the own profiles of chans and the server's limits
		ch     [32]byte
		carry  map[string]bool
		legacy bool
		held   bool
	}
	hash := func(v any) [32]byte { b, _ := json.Marshal(v); return sha256.Sum256(b) }
	sortRoutes := func(rs []uplink.Route) []uplink.Route {
		sort.Slice(rs, func(i, j int) bool { return rs[i].Channel < rs[j].Channel })
		return rs
	}
	var sends []send
	e.mu.Lock()
	pushes := e.planPushes(plans, orders, carry, up, now)
	keeping := map[string]bool{}       // of kept: those a server gets the order for
	keeper := func(ch string) uint32 { // the source server, while no plan is in force the one before
		if id, ok := sources[ch]; ok {
			return id
		}
		return e.sources[ch]
	}
	for id, c := range carry {
		l := e.live[id]
		if l == nil || e.hmac[id] == nil {
			continue
		}
		final := sortRoutes(routes[id])
		first := slices.Clone(final)
		for ch := range oldCarry[id] {
			if rt, ok := oldRoutes[id][ch]; ok && !c[ch] {
				first = append(first, rt)
			}
		}
		var cl []uplink.Channel
		for _, lc := range list {
			if c[lc.ID] {
				if l.rep.Protocol < backupsProtocol {
					lc = asFirst(lc, chanFirst)
				}
				var ok bool
				if lc, ok = forProtocol(lc, srcProto(&l.rep)); !ok {
					continue // no source this agent reads (sources.go)
				}
				info := chans[lc.ID]
				if lc, ok = forIngest(lc, info.Ingest, l.rep.Ingest != nil, ingestHome(confs[info.ID]) == id); !ok {
					continue
				}
				if pl := chans[lc.ID].Playout.list(id); pl != nil { // a custom channel: the titles this server has
					lc.Sources = []uplink.Source{{URL: playoutPrefix, Playout: pl}}
				}
				if timeshiftOf(plans, e.planView, lc.ID) == id { // only the timeshift server records (recording.go)
					lc = withRecording(lc, chans[lc.ID].Rec)
					if l.rep.Protocol >= planProtocol { // a planned recording (planned.go)
						lc = withPlan(lc, chans[lc.ID].Plan)
					}
				}
				// only the source server keeps it running (keeprun.go)
				if lc.KeepRunning = kept[lc.ID] && keeper(lc.ID) == id && keepsOn(l); lc.KeepRunning {
					keeping[lc.ID] = true
				}
				cl = append(cl, lc)
			}
		}
		tc := transcodingFor(cl, e.tcProfiles, e.tcLimits[id])
		sends = append(sends, send{id: id, l: l, first: sortRoutes(first), final: final, chans: cl, tc: tc, ch: chansHash(cl, tc), carry: c, legacy: legacy[id]})
	}
	for id, rs := range heldRoutes {
		if l := e.live[id]; l != nil {
			sends = append(sends, send{id: id, l: l, final: sortRoutes(rs), held: true})
		}
	}
	e.orders, e.dists, e.sources, e.planView, e.fellBack = orders, dists, sources, plans, fellBack
	e.srcNeed = nil // the source proxies each server needs follow the servers of the channels (sourceproxies.go)
	e.kept = keeping
	e.noServer = noServer
	e.mu.Unlock()
	e.sourceProxyTick(now) // ahead of the channels that go through them
	sort.Slice(sends, func(i, j int) bool { return sends[i].id < sends[j].id })
	sendRoutes := func(s send, rs []uplink.Route) bool {
		h := hash(rs)
		e.mu.Lock()
		same := s.l.routeHash == h
		e.mu.Unlock()
		if same {
			return true
		}
		if !e.hub.Send(s.id, uplink.Message{Type: uplink.MsgRoutes, Routes: rs}) {
			return false
		}
		m := make(map[string]uplink.Route, len(rs))
		for _, rt := range rs {
			m[rt.Channel] = rt
		}
		e.mu.Lock()
		s.l.routeHash, s.l.routes = h, m
		e.mu.Unlock()
		return true
	}
	for _, s := range sends {
		if s.held {
			sendRoutes(s, s.final)
			continue
		}
		if !s.legacy && !sendRoutes(s, s.first) {
			continue
		}
		e.mu.Lock()
		chansSent := s.l.chanHash == s.ch
		e.mu.Unlock()
		if !chansSent && !e.hub.Send(s.id, uplink.Message{Type: uplink.MsgChannels, Channels: s.chans, Transcoding: s.tc}) {
			continue
		}
		e.mu.Lock()
		s.l.chanHash, s.l.carry = s.ch, s.carry
		e.mu.Unlock()
		if !s.legacy {
			sendRoutes(s, s.final)
		}
	}
	for id, list := range pushes { // after the channels; also to a server that is being emptied
		e.mu.Lock()
		l, h := e.live[id], hash(list)
		send := l != nil && l.connected && l.pushHash != h && (len(list) > 0 || l.pushHash != [32]byte{} || len(l.rep.Pushes) > 0)
		e.mu.Unlock()
		if send && e.hub.Send(id, uplink.Message{Type: uplink.MsgPushes, Pushes: list}) {
			e.mu.Lock()
			l.pushHash = h
			e.mu.Unlock()
		}
	}
}

// notePlaying stores the server that plays a custom channel's files, for its
// guide (store.PlayoutPlans).
func (e *Engine) notePlaying(ctx context.Context, id int64, server uint32) {
	if e.playing[id] == server {
		return
	}
	if err := store.SetPlayingOn(ctx, e.d.pool, id, server); err != nil {
		e.log.Warn("the source server of a custom channel not noted: its guide follows later", "channel", id, "err", err)
		return
	}
	if e.playing == nil {
		e.playing = map[int64]uint32{}
	}
	e.playing[id] = server
}

// Replan reads the channels' settings again and plans at once (a
// channel's servers changed).
func (e *Engine) Replan(ctx context.Context) {
	ctx = context.WithoutCancel(ctx) // the request may end; a lease must not be left half moved
	if err := e.Build(ctx); err != nil {
		e.log.Warn("channels not read again", "err", err)
		return
	}
	e.route(ctx)
}

// hopAt names a broken hop of a channel.
type hopAt struct {
	ch  string
	hop seed.Hop
}

// wantPlan is a channel's newly computed plan before its lease is settled.
type wantPlan struct {
	ch   string
	info liveChannel
	plan *seed.Plan
}

// takeLeases settles the source leases of the plans, in batches: it releases
// those whose source node changed, renews those that are due and takes the
// missing ones. The source moves at once (K-220): the grant of the previous
// source node is released first; only a grant this panel does not know
// (another Main, or this one before a restart) is waited out (its TTL).
func (e *Engine) takeLeases(ctx context.Context, wants []wantPlan, now time.Time) {
	b := batchOf(e.lease)
	var gs []seed.Grant
	var cps []*chanPlan
	add := func(cp *chanPlan, g seed.Grant) { cps, gs = append(cps, cp), append(gs, g) }
	next := func() { cps, gs = nil, nil }

	for _, w := range wants {
		cp := e.plans[w.ch]
		if cp == nil {
			cp = &chanPlan{}
			e.plans[w.ch] = cp
		}
		if n := strings.Join(w.plan.Warnings, "; "); n != cp.warned {
			cp.warned = n
			if n != "" {
				e.log.Info("channel plan", "channel", w.ch, "source", w.plan.Seed, "by", w.plan.SeedBy, "notes", n)
			}
		}
		if cp.held && cp.grant.Holder != w.plan.Seed {
			add(cp, cp.grant)
		}
	}
	errs := b.ReleaseMany(ctx, gs)
	for i, cp := range cps {
		cp.held = errs[i] != nil // tried again on the next tick
	}
	e.leaseFailed("released", gs, errs)

	next()
	for _, w := range wants {
		if cp := e.plans[w.ch]; cp.held && cp.grant.Holder == w.plan.Seed && now.Sub(cp.renewed) >= e.leaseTTL/3 {
			add(cp, cp.grant)
		}
	}
	// leases taken together are due together: a fifth of them each time
	// spreads them over the next seconds, the ones due for long always go
	if most := max(leaseChunk, (len(wants)+4)/5); len(gs) > most {
		sort.SliceStable(cps, func(i, j int) bool { return cps[i].renewed.Before(cps[j].renewed) })
		n := most
		for n < len(cps) && now.Sub(cps[n].renewed) >= e.leaseTTL/2 {
			n++
		}
		cps, gs = cps[:n], gs[:n]
		for i, cp := range cps {
			gs[i] = cp.grant
		}
	}
	renewed, errs := b.RenewMany(ctx, gs)
	for i, cp := range cps {
		switch {
		case errs[i] == nil:
			cp.grant, cp.renewed = renewed[i], now
		case errors.Is(errs[i], seed.ErrLost):
			cp.held = false
		}
	}
	e.leaseFailed("renewed", gs, errs)

	next()
	for _, w := range wants {
		if cp := e.plans[w.ch]; !cp.held && w.plan.Seed != "" {
			add(cp, seed.Grant{Channel: w.ch, Holder: w.plan.Seed})
		}
	}
	taken, errs := b.AcquireMany(ctx, gs)
	for i, cp := range cps {
		if errs[i] == nil {
			cp.grant, cp.held, cp.renewed = taken[i], true, now
		}
	}
	e.leaseFailed("taken", gs, errs)
}

// leaseFailed logs the failures of a batch in one line.
func (e *Engine) leaseFailed(what string, gs []seed.Grant, errs []error) {
	n, first := 0, -1
	for i, err := range errs {
		if err != nil && !errors.Is(err, seed.ErrHeld) && !errors.Is(err, seed.ErrLost) {
			if n++; first < 0 {
				first = i
			}
		}
	}
	if n > 0 {
		e.log.Warn("source leases not "+what, "channels", n, "first", gs[first].Channel, "err", errs[first])
	}
}

// lead returns the plan in force after takeLeases: the new one when the
// lease is held for its source node (or it has none), else the previous one.
func (e *Engine) lead(w wantPlan) *seed.Plan {
	cp := e.plans[w.ch]
	if held := cp.held && cp.grant.Holder == w.plan.Seed; held || (!cp.held && w.plan.Seed == "") {
		cp.plan = w.plan
	}
	return cp.plan
}

// ChannelPlan is a channel's servers as the panel planned them.
type ChannelPlan struct {
	Channel  int64             `json:"channel"`
	Mode     seed.SourceMode   `json:"source_mode"`
	Source   uint32            `json:"source"` // 0: none (nobody in the list is online)
	SourceBy seed.Reason       `json:"source_by"`
	Token    uint64            `json:"token"`
	Parents  map[uint32]uint32 `json:"parents"` // server → the server it pulls from (0: the provider)
	Levels   map[uint32]int    `json:"levels"`
	Detached []uint32          `json:"detached"`
	Roles    struct {
		Timeshift uint32 `json:"timeshift"`
		Thumbnail uint32 `json:"thumbnail"` // makes its live picture now (0: none; pictures.go)
	} `json:"roles"`
	ProviderConns int `json:"provider_conns"`
	// Fallback: servers cut off from the tree that read the provider
	// themselves (#188)
	Fallback      []uint32 `json:"fallback"`
	SourceNICHigh bool     `json:"source_nic_high"`
	Warnings      []string `json:"warnings"`
}

// Plans returns the plans in force, by channel.
func (e *Engine) Plans() map[int64]ChannelPlan {
	e.routeMu.Lock()
	tokens := map[string]uint64{}
	for ch, cp := range e.plans {
		if cp.held {
			tokens[ch] = cp.grant.Token
		}
	}
	e.routeMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make(map[int64]ChannelPlan, len(e.planView))
	for ch, p := range e.planView {
		id, err := strconv.ParseInt(strings.TrimPrefix(ch, "c"), 10, 64)
		if err != nil {
			continue
		}
		v := ChannelPlan{Channel: id, Mode: p.Mode, Source: uint32(lbNum(p.Seed)), SourceBy: p.SeedBy, Token: tokens[ch],
			Parents: map[uint32]uint32{}, Levels: map[uint32]int{}, Detached: []uint32{}, ProviderConns: p.ProviderConns,
			SourceNICHigh: p.SourceNICHigh, Warnings: p.Warnings, Fallback: append([]uint32{}, e.fellBack[ch]...)}
		for c, par := range p.Parent {
			v.Parents[uint32(lbNum(c))] = uint32(lbNum(par))
			v.Levels[uint32(lbNum(c))] = p.Depth[c]
		}
		for _, d := range p.Detached {
			v.Detached = append(v.Detached, uint32(lbNum(d)))
		}
		v.Roles.Timeshift, v.Roles.Thumbnail = uint32(lbNum(p.Timeshift)), e.pics.assigned[ch]
		if v.Warnings == nil {
			v.Warnings = []string{}
		}
		out[id] = v
	}
	return out
}
