// Package seed decides, per channel, which stream server pulls the source
// (the source node) and from which server every other server of the
// channel pulls (the seed tree). It is pure and deterministic: the same
// Input always gives the same Plan; it never reads a clock, the network or
// a random source.
//
// Rules (owner decision, issue #24; no score in v1):
//   - Every channel has an ordered list of assigned servers; the order is
//     the priority. A server flagged is_source comes before the order.
//     Nothing is ever placed outside the list.
//   - The source node is the first online server in that priority. When it
//     goes offline the next one takes over, and when an earlier one comes
//     back the source moves back to it: no score, no hysteresis, no region
//     logic (Region is for display and filters only), no NIC penalty, no
//     borrowing. Nobody online: the channel does not start (Plan.Seed is
//     empty).
//   - source_mode single: only the source node pulls the provider, one
//     provider connection per channel however many servers deliver it.
//     Lease makes sure that two servers are never the source of one channel
//     at the same time. source_mode multi: every server in the plan pulls
//     the provider itself; the plan warns about the provider's max_conn.
//   - Tree (single mode): without a parent pin every server pulls from the
//     source node (level 2). Levels 3 and 4 come only from operator pins;
//     depth at most 4, no cycles, no server pulls from itself. Every hop has
//     its own health counter (HopHealth); a broken hop is not used, so the
//     subtree under it is rebuilt, and a server whose hop to the source
//     node is broken is detached.
//   - A source node above 90 % NIC gives a hint (Plan.SourceNICHigh); it
//     never changes the decision.
//
// Viewer distribution (Pick) and the region hint (SuggestRegion) are
// separate helpers.
package seed

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// SourceMode tells who pulls the provider.
type SourceMode string

// Source modes.
const (
	Single SourceMode = "single" // only the source node (the default)
	Multi  SourceMode = "multi"  // every server of the channel
)

// Params holds the rules' numbers; zero fields take the defaults.
type Params struct {
	MaxDepth int     // 4 levels, the source node included
	NICHint  float64 // 0.90: a source node above this NIC use gives a hint
}

func (p Params) withDefaults() Params {
	if p.MaxDepth <= 0 {
		p.MaxDepth = 4
	}
	if p.NICHint <= 0 {
		p.NICHint = 0.90
	}
	return p
}

// Node is one stream server as the planner sees it for one channel.
type Node struct {
	ID      string
	Region  string  // display and filters only; never used in a decision
	Up      bool    // online and healthy (reports reach Main)
	NIC     float64 // share of the NIC's capacity in use, 0..1 (only for the hint)
	Viewers int     // viewers of this channel on the server (pending ones included)
}

// Hop is one pull: Child reads the channel from Parent.
type Hop struct{ Child, Parent string }

// Input is everything one decision depends on.
type Input struct {
	Channel string
	// Order lists the channel's assigned servers; the order is the
	// priority (the first one holds the source). A repeated id counts once.
	Order []string
	// Source is the server flagged is_source ("" none): it comes before
	// Order. It must be one of Order.
	Source string
	Mode   SourceMode // "" is Single
	// MaxConn is the provider's connection limit (0 unknown); multi mode
	// warns when the plan opens more.
	MaxConn int
	Nodes   []Node // known servers; servers outside Order are ignored

	ParentPins    map[string][]string // per server: the servers it should pull from, in order
	Timeshift     bool                // the channel records
	Thumbnail     bool                // the channel has previews
	TimeshiftPins []string
	ThumbnailPins []string

	// Broken hops (HopHealth.Broken) are not used.
	Broken map[Hop]bool
}

// Reason tells why the source node is the source node.
type Reason string

// Reasons.
const (
	ByFlag     Reason = "is-source"  // the server flagged is_source
	ByOrder    Reason = "order"      // the first server in the order
	ByTakeover Reason = "takeover"   // every server before it in the priority is offline
	ByNone     Reason = "empty-pool" // nobody in the list is online: the channel does not start
)

// Plan is the decision for one channel.
type Plan struct {
	Channel string
	Mode    SourceMode
	Seed    string // the source node; empty: the channel does not start
	SeedBy  Reason
	// Parent maps every server in the plan to the server it pulls from; ""
	// means it pulls the provider (the source node; in multi mode everybody).
	Parent map[string]string
	// Depth maps every server in the plan to its level (a provider puller
	// is 1).
	Depth     map[string]int
	Timeshift string
	Thumbnail string
	// Detached servers need the channel but have no usable hop.
	Detached []string
	// ProviderConns is the number of provider connections the plan opens.
	ProviderConns int
	// SourceNICHigh: the source node is above Params.NICHint (a hint for
	// the panel; it does not block anything).
	SourceNICHigh bool
	Warnings      []string
}

// Hops lists the plan's hops sorted by depth and child.
func (p *Plan) Hops() []Hop {
	var out []Hop
	for c, par := range p.Parent {
		if par != "" {
			out = append(out, Hop{c, par})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		di, dj := p.Depth[out[i].Child], p.Depth[out[j].Child]
		if di != dj {
			return di < dj
		}
		return out[i].Child < out[j].Child
	})
	return out
}

// Changed lists the servers of next whose parent differs from prev (a new
// server, a new parent, or the source node changed), sorted: the servers
// that must be told. Servers that left the plan are not listed.
func Changed(prev, next *Plan) []string {
	var out []string
	for c, par := range next.Parent {
		old, ok := "", false
		if prev != nil {
			old, ok = prev.Parent[c]
		}
		if !ok || old != par {
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

type planner struct {
	in    Input
	p     Params
	nodes map[string]Node // listed servers only
	prio  []string        // listed servers in priority order
	plan  *Plan
}

func (pl *planner) warn(format string, args ...any) {
	pl.plan.Warnings = append(pl.plan.Warnings, fmt.Sprintf(format, args...))
}

func (pl *planner) up(id string) bool {
	n, ok := pl.nodes[id]
	return ok && n.Up
}

// Compute decides the source node, the tree and the roles of one channel.
func Compute(in Input, params Params) *Plan {
	mode := in.Mode
	if mode == "" {
		mode = Single
	}
	pl := &planner{in: in, p: params.withDefaults(), nodes: map[string]Node{},
		plan: &Plan{Channel: in.Channel, Mode: mode, Parent: map[string]string{}, Depth: map[string]int{}}}
	if mode != Single && mode != Multi {
		pl.warn("unknown source mode %q: single is used", mode)
		pl.plan.Mode = Single
	}
	listed := map[string]bool{}
	for _, id := range in.Order {
		listed[id] = true
	}
	for _, n := range in.Nodes {
		if listed[n.ID] {
			if _, dup := pl.nodes[n.ID]; !dup {
				pl.nodes[n.ID] = n
			}
		}
	}
	if in.Source != "" {
		if listed[in.Source] {
			pl.prio = append(pl.prio, in.Source)
		} else {
			pl.warn("is_source %s is not assigned to the channel: ignored", in.Source)
		}
	}
	for _, id := range in.Order {
		if !slices.Contains(pl.prio, id) {
			pl.prio = append(pl.prio, id)
		}
	}
	pl.roles()
	pl.chooseSource()
	if pl.plan.Seed == "" {
		return pl.plan
	}
	if pl.plan.Mode == Multi {
		pl.multi()
	} else {
		pl.tree()
		pl.plan.ProviderConns = 1
	}
	pl.conflicts()
	return pl.plan
}

// chooseSource takes the first online server in the priority.
func (pl *planner) chooseSource() {
	plan := pl.plan
	for i, id := range pl.prio {
		if !pl.up(id) {
			continue
		}
		switch {
		case i > 0:
			plan.SeedBy = ByTakeover
			pl.warn("takeover: %s holds the source (%s offline or unknown)", id, strings.Join(pl.prio[:i], ", "))
		case id == pl.in.Source:
			plan.SeedBy = ByFlag
		default:
			plan.SeedBy = ByOrder
		}
		plan.Seed = id
		if n := pl.nodes[id]; n.NIC > pl.p.NICHint {
			plan.SourceNICHigh = true
			pl.warn("hint: source node %s is at %.0f %% NIC (over %.0f %%)", id, n.NIC*100, pl.p.NICHint*100)
		}
		return
	}
	plan.SeedBy = ByNone
	pl.warn("empty pool: the channel does not start")
}

// pinned returns the first usable pin of a list (listed and online) and
// warns about the others.
func (pl *planner) pinned(what string, pins []string) string {
	for _, id := range pins {
		if _, ok := pl.nodes[id]; !ok {
			pl.warn("%s pin %s is not assigned to the channel: ignored", what, id)
			continue
		}
		if !pl.up(id) {
			pl.warn("%s pin %s is offline", what, id)
			continue
		}
		return id
	}
	return ""
}

func (pl *planner) sortedUp() []string {
	var ids []string
	for id, n := range pl.nodes {
		if n.Up {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// roles places timeshift and thumbnail: the first usable pin, else the
// online listed server with the least NIC use. They do not depend on the
// source node.
func (pl *planner) roles() {
	pick := func(want bool, what string, pins []string) string {
		if !want {
			return ""
		}
		if id := pl.pinned(what, pins); id != "" {
			return id
		}
		best := ""
		for _, id := range pl.sortedUp() {
			if best == "" || pl.nodes[id].NIC < pl.nodes[best].NIC {
				best = id
			}
		}
		if best == "" {
			pl.warn("%s: nobody assigned to the channel is online", what)
		}
		return best
	}
	pl.plan.Timeshift = pick(pl.in.Timeshift, "timeshift", pl.in.TimeshiftPins)
	pl.plan.Thumbnail = pick(pl.in.Thumbnail, "thumbnail", pl.in.ThumbnailPins)
}

// demand lists the online listed servers other than the source node that
// need the channel: viewers or a role.
func (pl *planner) demand() []string {
	var out []string
	for _, id := range pl.sortedUp() {
		if id != pl.plan.Seed && (pl.nodes[id].Viewers > 0 || id == pl.plan.Timeshift || id == pl.plan.Thumbnail) {
			out = append(out, id)
		}
	}
	return out
}

// multi: the source node and every server that needs the channel pull the
// provider; there is no tree.
func (pl *planner) multi() {
	plan := pl.plan
	ids := append([]string{plan.Seed}, pl.demand()...)
	for _, id := range ids {
		plan.Parent[id], plan.Depth[id] = "", 1
	}
	plan.ProviderConns = len(ids)
	for _, pins := range pl.in.ParentPins {
		if len(pins) > 0 {
			pl.warn("multi mode: parent pins are ignored")
			break
		}
	}
	online := len(pl.sortedUp())
	if pl.in.MaxConn > 0 {
		if online > pl.in.MaxConn {
			pl.warn("max_conn: multi mode opens up to %d provider connections (one per online server; %d now), the provider allows %d", online, plan.ProviderConns, pl.in.MaxConn)
		}
		return
	}
	pl.warn("max_conn: multi mode opens up to %d provider connections (one per online server; %d now); check the provider's limit", online, plan.ProviderConns)
}

// tree attaches every server that needs the channel. Pinned parents come
// first, in pin order; a pin that cannot be used (offline, not assigned,
// the server itself, a broken hop, too deep, detached) is skipped; without
// a usable pin the server pulls from the source node (level 2). A server
// whose pinned parent is not attached yet waits for it; servers still
// waiting when nothing moves form a pin cycle, and the first of them (by
// id) falls back to the source node.
func (pl *planner) tree() {
	plan := pl.plan
	seed := plan.Seed
	plan.Parent[seed], plan.Depth[seed] = "", 1
	members := map[string]bool{}
	for _, id := range pl.demand() {
		members[id] = true
	}
	detached := map[string]bool{}
	forced := map[string]bool{} // pin cycle broken: use the source node
	warned := map[string]bool{}
	warnOnce := func(format string, args ...any) {
		s := fmt.Sprintf(format, args...)
		if !warned[s] {
			warned[s] = true
			plan.Warnings = append(plan.Warnings, s)
		}
	}
	attached := func(id string) bool { _, ok := plan.Depth[id]; return ok }

	// choose returns the parent of m, or wait (a pinned parent is not
	// attached yet), or "" with wait false (detached).
	choose := func(m string) (parent string, wait bool) {
		if !forced[m] {
			for _, p := range pl.in.ParentPins[m] {
				switch {
				case p == m:
					warnOnce("%s: pinned to itself: ignored", m)
				case pl.nodes[p].ID == "":
					warnOnce("%s: parent pin %s is not assigned to the channel: ignored", m, p)
				case !pl.up(p):
					warnOnce("%s: parent pin %s is offline", m, p)
				case pl.in.Broken[Hop{m, p}]:
					warnOnce("%s: hop to %s is broken", m, p)
				case detached[p]:
				case !attached(p):
					members[p] = true // a relay that is only there for the pin
					return "", true
				case plan.Depth[p] >= pl.p.MaxDepth:
					warnOnce("%s: pinned parent %s is at level %d: the tree may not go deeper", m, p, plan.Depth[p])
				default:
					return p, false
				}
			}
		}
		if pl.in.Broken[Hop{m, seed}] {
			return "", false
		}
		return seed, false
	}

	for {
		var pending []string
		for id := range members {
			if !attached(id) && !detached[id] {
				pending = append(pending, id)
			}
		}
		if len(pending) == 0 {
			break
		}
		sort.Strings(pending)
		before := len(members)
		moved := false
		for _, m := range pending {
			p, wait := choose(m)
			switch {
			case wait:
				continue
			case p == "":
				detached[m] = true
				warnOnce("%s: no usable hop (the hop to the source node is broken): detached", m)
			default:
				plan.Parent[m], plan.Depth[m] = p, plan.Depth[p]+1
			}
			moved = true
		}
		if !moved && len(members) == before { // a new relay joined: that is progress
			forced[pending[0]] = true
			warnOnce("%s: pin cycle: it pulls from the source node", pending[0])
		}
	}
	for id := range detached {
		plan.Detached = append(plan.Detached, id)
	}
	sort.Strings(plan.Detached)
}

// conflicts warns when two roles are pinned to one server (the is_source
// flag counts as the source node's pin).
func (pl *planner) conflicts() {
	in, plan := pl.in, pl.plan
	type role struct {
		name string
		id   string
		pins []string
	}
	var seedPins []string
	if in.Source != "" {
		seedPins = []string{in.Source}
	}
	roles := []role{{"source", plan.Seed, seedPins}, {"timeshift", plan.Timeshift, in.TimeshiftPins}, {"thumbnail", plan.Thumbnail, in.ThumbnailPins}}
	for i := range roles {
		for j := i + 1; j < len(roles); j++ {
			a, b := roles[i], roles[j]
			if a.id != "" && a.id == b.id && slices.Contains(a.pins, a.id) && slices.Contains(b.pins, b.id) {
				pl.warn("bandwidth conflict: %s and %s are both pinned to %s", a.name, b.name, a.id)
			}
		}
	}
}
