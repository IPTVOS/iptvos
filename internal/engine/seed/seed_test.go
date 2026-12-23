package seed

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

func node(id string, viewers int) Node {
	return Node{ID: id, Region: "eu", Up: true, Viewers: viewers}
}

func ids(ns []Node) []string {
	var out []string
	for _, n := range ns {
		out = append(out, n.ID)
	}
	return out
}

// check asserts the invariants every plan must keep.
func check(t *testing.T, in Input, p *Plan) {
	t.Helper()
	listed := map[string]Node{}
	for _, n := range in.Nodes {
		if slices.Contains(in.Order, n.ID) {
			if _, dup := listed[n.ID]; !dup {
				listed[n.ID] = n
			}
		}
	}
	// the source node is the first online server in the priority
	prio := []string{}
	if slices.Contains(in.Order, in.Source) {
		prio = append(prio, in.Source)
	}
	prio = append(prio, in.Order...)
	want := ""
	for _, id := range prio {
		if n, ok := listed[id]; ok && n.Up {
			want = id
			break
		}
	}
	if p.Seed != want {
		t.Fatalf("source node %q, want %q (priority %v)", p.Seed, want, prio)
	}
	if p.Seed == "" {
		if len(p.Parent) != 0 || p.ProviderConns != 0 {
			t.Fatalf("no source node but a plan: %v", p.Parent)
		}
		return
	}
	if p.Parent[p.Seed] != "" || p.Depth[p.Seed] != 1 {
		t.Fatalf("source %s: parent %q depth %d", p.Seed, p.Parent[p.Seed], p.Depth[p.Seed])
	}
	pullers := 0
	for c, par := range p.Parent {
		if n, ok := listed[c]; !ok || !n.Up {
			t.Fatalf("%s is in the plan but not an online assigned server", c)
		}
		if par == "" {
			pullers++
			if p.Mode == Single && c != p.Seed {
				t.Fatalf("single mode: %s pulls the provider too", c)
			}
			continue
		}
		if p.Mode == Multi {
			t.Fatalf("multi mode: %s pulls from %s", c, par)
		}
		if par == c {
			t.Fatalf("%s pulls from itself", c)
		}
		if _, ok := p.Parent[par]; !ok {
			t.Fatalf("%s pulls from %s, which is not in the plan", c, par)
		}
		if p.Depth[c] != p.Depth[par]+1 {
			t.Fatalf("%s depth %d, parent %s depth %d", c, p.Depth[c], par, p.Depth[par])
		}
		if p.Depth[c] > 4 {
			t.Fatalf("%s at depth %d", c, p.Depth[c])
		}
		if par != p.Seed && !slices.Contains(in.ParentPins[c], par) {
			t.Fatalf("%s pulls from %s without a pin", c, par)
		}
		if in.Broken[Hop{c, par}] {
			t.Fatalf("%s uses the broken hop to %s", c, par)
		}
		// acyclic: walking up reaches the source node within 4 steps
		x, steps := c, 0
		for x != p.Seed {
			x = p.Parent[x]
			if steps++; steps > 4 {
				t.Fatalf("cycle through %s", c)
			}
		}
	}
	if pullers != p.ProviderConns {
		t.Fatalf("%d provider pullers, ProviderConns %d", pullers, p.ProviderConns)
	}
	for _, n := range listed {
		if n.Up && (n.Viewers > 0 || n.ID == p.Timeshift || n.ID == p.Thumbnail) {
			if _, ok := p.Parent[n.ID]; !ok && !slices.Contains(p.Detached, n.ID) {
				t.Fatalf("%s needs the channel but is neither in the plan nor detached", n.ID)
			}
		}
	}
}

func compute(t *testing.T, in Input) *Plan {
	t.Helper()
	if in.Channel == "" {
		in.Channel = "ch"
	}
	p := Compute(in, Params{})
	check(t, in, p)
	return p
}

func hasWarning(p *Plan, sub string) bool {
	for _, w := range p.Warnings {
		if strings.Contains(w, sub) {
			return true
		}
	}
	return false
}

func TestOrderIsPriority(t *testing.T) {
	// viewers, NIC and region play no part: the first in the order holds the source
	nodes := []Node{node("a", 0), node("b", 100), node("c", 5)}
	nodes[0].NIC, nodes[0].Region = 0.85, "us"
	p := compute(t, Input{Order: []string{"a", "b", "c"}, Nodes: nodes})
	if p.Seed != "a" || p.SeedBy != ByOrder || p.Mode != Single || p.ProviderConns != 1 {
		t.Fatalf("seed %s by %s mode %s conns %d", p.Seed, p.SeedBy, p.Mode, p.ProviderConns)
	}
	if p.Parent["b"] != "a" || p.Parent["c"] != "a" || p.Depth["b"] != 2 {
		t.Fatalf("parents %v", p.Parent)
	}
	p = compute(t, Input{Order: []string{"c", "a", "b"}, Nodes: nodes})
	if p.Seed != "c" || p.SeedBy != ByOrder {
		t.Fatalf("seed %s by %s", p.Seed, p.SeedBy)
	}
}

func TestIsSourceComesFirst(t *testing.T) {
	nodes := []Node{node("a", 1), node("b", 1), node("c", 1)}
	p := compute(t, Input{Order: []string{"a", "b", "c"}, Source: "c", Nodes: nodes})
	if p.Seed != "c" || p.SeedBy != ByFlag {
		t.Fatalf("seed %s by %s", p.Seed, p.SeedBy)
	}
	// the flagged server offline: the order decides
	nodes[2].Up = false
	p = compute(t, Input{Order: []string{"a", "b", "c"}, Source: "c", Nodes: nodes})
	if p.Seed != "a" || p.SeedBy != ByTakeover || !hasWarning(p, "takeover: a holds the source (c offline or unknown)") {
		t.Fatalf("seed %s by %s %v", p.Seed, p.SeedBy, p.Warnings)
	}
	// a flag on a server that is not assigned is ignored
	nodes = append(nodes, node("x", 9))
	p = compute(t, Input{Order: []string{"a", "b"}, Source: "x", Nodes: nodes})
	if p.Seed != "a" || p.SeedBy != ByOrder || !hasWarning(p, "is_source x is not assigned") {
		t.Fatalf("seed %s by %s %v", p.Seed, p.SeedBy, p.Warnings)
	}
	if _, in := p.Parent["x"]; in {
		t.Fatal("a server outside the list is in the plan")
	}
}

func TestTakeoverInPriorityOrder(t *testing.T) {
	nodes := []Node{node("a", 1), node("b", 1), node("c", 1), node("d", 1)}
	order := []string{"a", "b", "c", "d"}
	cases := []struct {
		down []string
		want string
	}{
		{nil, "a"},
		{[]string{"a"}, "b"},
		{[]string{"a", "b"}, "c"},
		{[]string{"b"}, "a"},
		{[]string{"a", "c"}, "b"},
		{[]string{"a", "b", "c"}, "d"},
		{[]string{"a", "b", "c", "d"}, ""},
	}
	for _, tc := range cases {
		ns := slices.Clone(nodes)
		for i := range ns {
			ns[i].Up = !slices.Contains(tc.down, ns[i].ID)
		}
		// the same input gives the same choice, every time
		for range 3 {
			p := compute(t, Input{Order: order, Nodes: ns})
			if p.Seed != tc.want {
				t.Fatalf("down %v: seed %q, want %q", tc.down, p.Seed, tc.want)
			}
			wantBy := ByTakeover
			switch {
			case tc.want == "":
				wantBy = ByNone
			case tc.want == "a":
				wantBy = ByOrder
			}
			if p.SeedBy != wantBy {
				t.Fatalf("down %v: by %s, want %s", tc.down, p.SeedBy, wantBy)
			}
		}
	}
	// the first server back: the source moves back at once (no hysteresis)
	ns := slices.Clone(nodes)
	ns[0].Up = false
	before := compute(t, Input{Order: order, Nodes: ns})
	ns[0].Up = true
	after := compute(t, Input{Order: order, Nodes: ns})
	if before.Seed != "b" || after.Seed != "a" {
		t.Fatalf("before %s after %s", before.Seed, after.Seed)
	}
	if got := Changed(before, after); !reflect.DeepEqual(got, []string{"a", "b", "c", "d"}) {
		t.Fatalf("changed %v", got)
	}
}

func TestEmptyPoolDoesNotStart(t *testing.T) {
	down := node("a", 5)
	down.Up = false
	for name, in := range map[string]Input{
		"no list":      {Nodes: []Node{node("a", 5)}},
		"list offline": {Order: []string{"a"}, Nodes: []Node{down}},
		"list unknown": {Order: []string{"zz"}, Nodes: []Node{node("a", 5)}},
		"flag offline": {Order: []string{"a"}, Source: "a", Nodes: []Node{down}},
	} {
		p := compute(t, in)
		if p.Seed != "" || p.SeedBy != ByNone || !hasWarning(p, "empty pool") {
			t.Errorf("%s: seed %q by %s %v", name, p.Seed, p.SeedBy, p.Warnings)
		}
	}
}

func TestSourceNICHint(t *testing.T) {
	nodes := []Node{node("a", 1), node("b", 1)}
	nodes[0].NIC, nodes[1].NIC = 0.90, 0.99
	p := compute(t, Input{Order: []string{"a", "b"}, Nodes: nodes})
	if p.Seed != "a" || p.SourceNICHigh || hasWarning(p, "hint") {
		t.Fatalf("exactly 90 %%: seed %s hint %v %v", p.Seed, p.SourceNICHigh, p.Warnings)
	}
	nodes[0].NIC = 0.91
	p = compute(t, Input{Order: []string{"a", "b"}, Nodes: nodes})
	if p.Seed != "a" || !p.SourceNICHigh || !hasWarning(p, "hint: source node a is at 91 % NIC") {
		t.Fatalf("over 90 %%: seed %s hint %v %v", p.Seed, p.SourceNICHigh, p.Warnings)
	}
}

func TestMultiMode(t *testing.T) {
	nodes := []Node{node("a", 0), node("b", 3), node("c", 1), node("d", 0), node("e", 2)}
	nodes[4].Up = false
	in := Input{Order: ids(nodes), Mode: Multi, Nodes: nodes, ParentPins: map[string][]string{"c": {"b"}}}
	p := compute(t, in)
	if p.Seed != "a" || p.Mode != Multi || p.ProviderConns != 3 {
		t.Fatalf("seed %s mode %s conns %d", p.Seed, p.Mode, p.ProviderConns)
	}
	for _, id := range []string{"a", "b", "c"} {
		if par, ok := p.Parent[id]; !ok || par != "" || p.Depth[id] != 1 {
			t.Fatalf("%s: parent %q depth %d", id, par, p.Depth[id])
		}
	}
	if _, in := p.Parent["d"]; in {
		t.Fatal("a server without viewers or role pulls the provider")
	}
	if len(p.Hops()) != 0 || !hasWarning(p, "parent pins are ignored") {
		t.Fatalf("hops %v %v", p.Hops(), p.Warnings)
	}
	in.ParentPins = map[string][]string{"c": nil}
	if p = compute(t, in); hasWarning(p, "parent pins are ignored") {
		t.Fatalf("empty pins warned: %v", p.Warnings)
	}
	in.ParentPins = nil
	if !hasWarning(p, "max_conn: multi mode opens up to 4 provider connections (one per online server; 3 now)") {
		t.Fatalf("no max_conn warning: %v", p.Warnings)
	}
	// a known limit: warned only when the plan can exceed it
	in.MaxConn = 4
	if p = compute(t, in); hasWarning(p, "max_conn") {
		t.Fatalf("within the limit: %v", p.Warnings)
	}
	in.MaxConn = 3
	if p = compute(t, in); !hasWarning(p, "the provider allows 3") {
		t.Fatalf("over the limit: %v", p.Warnings)
	}
	// single mode keeps one provider connection for the same servers
	in.Mode = Single
	if p = compute(t, in); p.ProviderConns != 1 || hasWarning(p, "max_conn") {
		t.Fatalf("single: conns %d %v", p.ProviderConns, p.Warnings)
	}
	in.Mode = "both"
	if p = compute(t, in); p.Mode != Single || !hasWarning(p, "unknown source mode") {
		t.Fatalf("unknown mode: %s %v", p.Mode, p.Warnings)
	}
}

func TestEverybodyPullsFromTheSourceWithoutPins(t *testing.T) {
	var nodes []Node
	for i := range 8 {
		nodes = append(nodes, node(fmt.Sprintf("n%d", i), i))
	}
	p := compute(t, Input{Order: ids(nodes), Nodes: nodes})
	if p.Seed != "n0" {
		t.Fatalf("seed %s", p.Seed)
	}
	for i := 1; i < 8; i++ {
		id := fmt.Sprintf("n%d", i)
		if p.Parent[id] != "n0" || p.Depth[id] != 2 {
			t.Fatalf("%s: parent %s depth %d", id, p.Parent[id], p.Depth[id])
		}
	}
	// the source node pulls even without viewers; others only on demand
	nodes[3].Viewers = 0
	p = compute(t, Input{Order: ids(nodes), Nodes: nodes})
	if _, in := p.Parent["n3"]; in {
		t.Fatal("n3 has no viewers but is in the tree")
	}
	if _, in := p.Parent["n0"]; !in {
		t.Fatal("the source node is not in the tree")
	}
}

// chain: a (source) ← b ← c ← d by pins.
func chain() ([]Node, map[string][]string) {
	nodes := []Node{node("a", 1), node("b", 1), node("c", 1), node("d", 1), node("e", 1)}
	return nodes, map[string][]string{"b": {"a"}, "c": {"b"}, "d": {"c"}}
}

func TestPinsBuildDepthFourNotFive(t *testing.T) {
	nodes, pins := chain()
	pins["e"] = []string{"d"}
	p := compute(t, Input{Order: ids(nodes), Nodes: nodes, ParentPins: pins})
	want := map[string]int{"a": 1, "b": 2, "c": 3, "d": 4, "e": 2}
	if !reflect.DeepEqual(p.Depth, want) {
		t.Fatalf("depth %v", p.Depth)
	}
	if p.Parent["e"] != "a" || !hasWarning(p, "may not go deeper") {
		t.Fatalf("e: parent %s %v", p.Parent["e"], p.Warnings)
	}
	hops := p.Hops()
	if len(hops) != 4 || hops[0] != (Hop{"b", "a"}) || hops[3] != (Hop{"d", "c"}) {
		t.Fatalf("hops %v", hops)
	}
}

func TestPinnedRelayWithoutViewersJoins(t *testing.T) {
	nodes, pins := chain()
	nodes[1].Viewers, nodes[2].Viewers = 0, 0 // b and c only relay for d
	nodes = nodes[:4]
	p := compute(t, Input{Order: ids(nodes), Nodes: nodes, ParentPins: pins})
	if p.Depth["d"] != 4 || p.Parent["c"] != "b" || p.Parent["b"] != "a" {
		t.Fatalf("parents %v", p.Parent)
	}
}

func TestMiddleNodeDownRebuildsSubtree(t *testing.T) {
	nodes, pins := chain()
	in := Input{Order: ids(nodes), Nodes: nodes, ParentPins: pins}
	before := compute(t, in)
	nodes[1].Up = false // b
	after := compute(t, in)
	if _, in := after.Parent["b"]; in {
		t.Fatal("an offline server is in the tree")
	}
	if after.Parent["c"] != "a" || after.Depth["c"] != 2 || after.Parent["d"] != "c" || after.Depth["d"] != 3 {
		t.Fatalf("parents %v depth %v", after.Parent, after.Depth)
	}
	if got := Changed(before, after); !reflect.DeepEqual(got, []string{"c"}) {
		t.Fatalf("changed %v", got)
	}
}

func TestSourceDownWithPins(t *testing.T) {
	// a holds the source, b pulls from a by pin; a dies: b takes over and
	// its own pin to a is no longer usable
	nodes, pins := chain()
	nodes[0].Up = false
	p := compute(t, Input{Order: ids(nodes), Nodes: nodes, ParentPins: pins})
	if p.Seed != "b" || p.SeedBy != ByTakeover || p.Parent["b"] != "" || p.Parent["c"] != "b" || p.Parent["d"] != "c" || p.Parent["e"] != "b" {
		t.Fatalf("seed %s parents %v", p.Seed, p.Parent)
	}
}

func TestNextParentPin(t *testing.T) {
	nodes := []Node{node("a", 1), node("b", 1), node("c", 1), node("d", 1)}
	nodes[1].Up = false
	pins := map[string][]string{"d": {"b", "c"}}
	p := compute(t, Input{Order: ids(nodes), Nodes: nodes, ParentPins: pins})
	if p.Parent["d"] != "c" || p.Depth["d"] != 3 || !hasWarning(p, "parent pin b is offline") {
		t.Fatalf("d: %s %d %v", p.Parent["d"], p.Depth["d"], p.Warnings)
	}
	// a pin to a server that is not assigned is ignored
	nodes = append(nodes, node("x", 1))
	pins = map[string][]string{"d": {"x"}}
	p = compute(t, Input{Order: []string{"a", "c", "d"}, Nodes: nodes, ParentPins: pins})
	if p.Parent["d"] != "a" || !hasWarning(p, "parent pin x is not assigned") {
		t.Fatalf("d: %s %v", p.Parent["d"], p.Warnings)
	}
}

func TestPinCycleAndSelfPin(t *testing.T) {
	nodes := []Node{node("a", 9), node("b", 1), node("c", 1), node("d", 1)}
	pins := map[string][]string{"b": {"c"}, "c": {"b"}, "d": {"d"}}
	p := compute(t, Input{Order: ids(nodes), Nodes: nodes, ParentPins: pins})
	if p.Parent["b"] != "a" || p.Parent["c"] != "b" || p.Parent["d"] != "a" {
		t.Fatalf("parents %v", p.Parent)
	}
	if !hasWarning(p, "pin cycle") || !hasWarning(p, "pinned to itself") {
		t.Fatalf("warnings %v", p.Warnings)
	}
	// a longer cycle
	pins = map[string][]string{"b": {"c"}, "c": {"d"}, "d": {"b"}}
	p = compute(t, Input{Order: ids(nodes), Nodes: nodes, ParentPins: pins})
	if p.Parent["b"] != "a" || p.Parent["d"] != "b" || p.Parent["c"] != "d" {
		t.Fatalf("parents %v", p.Parent)
	}
	// the source node pinned to pull from another server: it pulls the provider
	pins = map[string][]string{"a": {"b"}}
	p = compute(t, Input{Order: ids(nodes), Nodes: nodes, ParentPins: pins})
	if p.Parent["a"] != "" || p.Parent["b"] != "a" {
		t.Fatalf("parents %v", p.Parent)
	}
}

func TestBrokenHops(t *testing.T) {
	nodes, pins := chain()
	in := Input{Order: ids(nodes), Nodes: nodes, ParentPins: pins,
		Broken: map[Hop]bool{{"c", "b"}: true}}
	p := compute(t, in)
	if p.Parent["c"] != "a" || p.Parent["d"] != "c" || p.Depth["d"] != 3 || !hasWarning(p, "hop to b is broken") {
		t.Fatalf("parents %v %v", p.Parent, p.Warnings)
	}
	// the hop to the source node broken: detached, and whoever pinned to it moves on
	in.Broken = map[Hop]bool{{"e", "a"}: true, {"b", "a"}: true}
	p = compute(t, in)
	if !reflect.DeepEqual(p.Detached, []string{"b", "e"}) || !hasWarning(p, "detached") {
		t.Fatalf("detached %v", p.Detached)
	}
	if p.Parent["c"] != "a" || p.Parent["d"] != "c" {
		t.Fatalf("parents %v", p.Parent)
	}
	// the hop healed (HopHealth forgets it): the pins apply again
	in.Broken = nil
	if p = compute(t, in); p.Parent["b"] != "a" || p.Parent["c"] != "b" || len(p.Detached) != 0 {
		t.Fatalf("healed: parents %v detached %v", p.Parent, p.Detached)
	}
}

func TestRoles(t *testing.T) {
	nodes := []Node{node("a", 5), node("b", 0), node("c", 0)}
	nodes[0].NIC, nodes[1].NIC, nodes[2].NIC = 0.3, 0.1, 0.2
	p := compute(t, Input{Order: ids(nodes), Nodes: nodes, Timeshift: true, Thumbnail: true})
	if p.Timeshift != "b" || p.Thumbnail != "b" {
		t.Fatalf("roles %s %s", p.Timeshift, p.Thumbnail)
	}
	if p.Parent["b"] != "a" {
		t.Fatal("the role holder is not in the tree")
	}
	if hasWarning(p, "bandwidth conflict") {
		t.Fatal("conflict warning without pins")
	}
	p = compute(t, Input{Order: ids(nodes), Nodes: nodes, Timeshift: true, Thumbnail: true,
		Source: "c", TimeshiftPins: []string{"c"}, ThumbnailPins: []string{"a"}})
	if p.Seed != "c" || p.Timeshift != "c" || p.Thumbnail != "a" || !hasWarning(p, "source and timeshift are both pinned to c") {
		t.Fatalf("seed %s roles %s %s %v", p.Seed, p.Timeshift, p.Thumbnail, p.Warnings)
	}
	// a role pin outside the list is ignored
	nodes = append(nodes, node("x", 0))
	p = compute(t, Input{Order: []string{"a", "b"}, Nodes: nodes, Timeshift: true, TimeshiftPins: []string{"x"}})
	if p.Timeshift != "b" || !hasWarning(p, "timeshift pin x is not assigned") {
		t.Fatalf("timeshift %s %v", p.Timeshift, p.Warnings)
	}
}

func TestDuplicatesFirstWins(t *testing.T) {
	nodes := []Node{node("a", 1), node("a", 99), node("b", 2)}
	nodes[0].Up = false
	p := compute(t, Input{Order: []string{"a", "b", "a"}, Nodes: nodes})
	if p.Seed != "b" {
		t.Fatalf("seed %s", p.Seed)
	}
}

func TestDeterministicAndInvariantsOnRandomInputs(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for round := 0; round < 3000; round++ {
		n := 1 + r.IntN(9)
		var nodes []Node
		var order []string
		for i := range n {
			id := fmt.Sprintf("s%d", i)
			nodes = append(nodes, Node{ID: id, Region: []string{"eu", "us"}[r.IntN(2)], Up: r.IntN(5) > 0,
				NIC: float64(r.IntN(100)) / 100, Viewers: r.IntN(4)})
			if r.IntN(6) > 0 {
				order = append(order, id)
			}
		}
		r.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
		pick := func() string { return fmt.Sprintf("s%d", r.IntN(n+1)) } // s<n> is unknown
		in := Input{Channel: "x", Order: order, Nodes: nodes, ParentPins: map[string][]string{},
			Broken: map[Hop]bool{}, Timeshift: r.IntN(2) == 0, Thumbnail: r.IntN(2) == 0,
			Mode: []SourceMode{"", Single, Multi}[r.IntN(3)], MaxConn: r.IntN(5)}
		if r.IntN(3) == 0 {
			in.Source = pick()
		}
		for range r.IntN(3) {
			in.TimeshiftPins = append(in.TimeshiftPins, pick())
		}
		for range r.IntN(8) {
			c := pick()
			in.ParentPins[c] = append(in.ParentPins[c], pick())
		}
		for range r.IntN(3) {
			in.Broken[Hop{pick(), pick()}] = true
		}
		a := Compute(in, Params{})
		check(t, in, a)
		// the same input with the servers in another order gives the same plan
		shuffled := in
		shuffled.Nodes = slices.Clone(in.Nodes)
		r.Shuffle(len(shuffled.Nodes), func(i, j int) { shuffled.Nodes[i], shuffled.Nodes[j] = shuffled.Nodes[j], shuffled.Nodes[i] })
		b := Compute(shuffled, Params{})
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("round %d: order changes the plan:\n%+v\n%+v", round, a, b)
		}
		// region never changes a decision
		moved := shuffled
		moved.Nodes = slices.Clone(shuffled.Nodes)
		for i := range moved.Nodes {
			moved.Nodes[i].Region = "elsewhere"
		}
		if c := Compute(moved, Params{}); !reflect.DeepEqual(a, c) {
			t.Fatalf("round %d: region changes the plan", round)
		}
	}
}

func TestHopHealth(t *testing.T) {
	var h HopHealth
	hop := Hop{"c", "b"}
	if h.Record(hop, false) || h.Record(hop, false) {
		t.Fatal("broke too early")
	}
	if !h.Record(hop, false) || !h.Broken()[hop] || h.Failures(hop) != 3 {
		t.Fatal("not broken after 3 failures")
	}
	if h.Record(hop, false) { // reports the break once
		t.Fatal("broke twice")
	}
	h.Record(Hop{"d", "c"}, false)
	h.Record(hop, true)
	if h.Broken()[hop] || h.Failures(Hop{"d", "c"}) != 1 {
		t.Fatal("a success does not heal, or healed another hop")
	}
	h.Forget("c")
	if h.Failures(Hop{"d", "c"}) != 0 {
		t.Fatal("Forget kept a hop")
	}
}

func TestMemLease(t *testing.T) {
	ctx := context.Background()
	now := t0
	l := &MemLease{Now: func() time.Time { return now }}
	ga, err := l.Acquire(ctx, "ch", "a")
	if err != nil || ga.Token != 1 || !ga.Expires.Equal(t0.Add(30*time.Second)) {
		t.Fatalf("%+v %v", ga, err)
	}
	if _, err := l.Acquire(ctx, "ch", "b"); !errors.Is(err, ErrHeld) {
		t.Fatalf("second seed: %v", err)
	}
	if g, err := l.Acquire(ctx, "other", "b"); err != nil || g.Token != 1 {
		t.Fatalf("leases are per channel: %+v %v", g, err)
	}
	now = now.Add(20 * time.Second)
	if g, err := l.Acquire(ctx, "ch", "a"); err != nil || g.Token != 1 { // again: extended, same token
		t.Fatalf("%+v %v", g, err)
	}
	now = now.Add(29 * time.Second)
	if ga, err = l.Renew(ctx, ga); err != nil || l.Check(ctx, "ch", 1) != nil {
		t.Fatalf("renew: %v", err)
	}
	now = now.Add(30 * time.Second) // ran out
	if err := l.Check(ctx, "ch", 1); !errors.Is(err, ErrStale) {
		t.Fatalf("expired token checked: %v", err)
	}
	gb, err := l.Acquire(ctx, "ch", "b")
	if err != nil || gb.Token != 2 {
		t.Fatalf("take-over: %+v %v", gb, err)
	}
	if _, err := l.Renew(ctx, ga); !errors.Is(err, ErrLost) {
		t.Fatalf("old holder renewed: %v", err)
	}
	if err := l.Check(ctx, "ch", 1); !errors.Is(err, ErrStale) {
		t.Fatal("fencing let the old token through")
	}
	_ = l.Release(ctx, ga) // the old grant cannot release the new one
	if l.Check(ctx, "ch", 2) != nil {
		t.Fatal("old grant released the new holder")
	}
	_ = l.Release(ctx, gb)
	if l.Check(ctx, "ch", 2) == nil {
		t.Fatal("released token still valid")
	}
	if g, err := l.Acquire(ctx, "ch", "a"); err != nil || g.Token != 3 {
		t.Fatalf("after release: %+v %v", g, err)
	}
	var _ Lease = l
}
