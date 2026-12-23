package streamlink

import (
	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"log/slog"
	"testing"
)

func TestAssignedRelayCounters(t *testing.T) {
	e := &Engine{log: slog.Default(), live: map[uint32]*lbLive{7: {routes: map[string]uplink.Route{"c1": {Role: uplink.RoleRelay, ParentLB: 9}}}}, hops: map[string]*seed.HopHealth{}, hopSeen: map[hopKey]int{}}
	e.hopReport(7, []uplink.RelayHop{{Channel: "unknown", ParentLB: 9, Unreachable: 1}, {Channel: "c1", ParentLB: 8, Unreachable: 1}, {Channel: "c1", ParentLB: 9, Unreachable: -1}})
	if len(e.hopSeen) > 0 || len(e.hops) > 0 {
		t.Fatal("unassigned hop accepted")
	}
	e.hopReport(7, []uplink.RelayHop{{Channel: "c1", ParentLB: 9, Unreachable: 100}})
	if len(e.hops["c1"].Broken()) != 1 {
		t.Fatal("missed threshold")
	}
	e.hopReport(7, []uplink.RelayHop{{Channel: "c1", ParentLB: 9, Connected: true}})
	if len(e.hops["c1"].Broken()) != 0 {
		t.Fatal("failed to recover")
	}
}
