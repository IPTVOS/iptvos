package streamlink

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestProviderShares (#114): each server may hold what it holds plus a part
// of what is free; the free connections go to the servers that carry a
// Direct Stream channel of the provider (the remainder to the one with the
// most Direct Stream viewers); a provider over its limit gives nobody
// more; servers without a fresh protocol 12 report get nothing.
func TestProviderShares(t *testing.T) {
	now := time.Now()
	rep := func(proto int, use ...uplink.ProviderUse) *lbLive {
		return &lbLive{connected: true, repAt: now, rep: uplink.Report{Protocol: proto, Providers: use}}
	}
	direct := store.DefaultChannelOptions()
	direct.DirectStream = true
	e := &Engine{
		provMax: map[int64]int{7: 5, 8: 2, 9: 3},
		live: map[uint32]*lbLive{
			1: rep(12, uplink.ProviderUse{ID: 7, Conns: 1}, uplink.ProviderUse{ID: 8, Conns: 2, Direct: 2}),
			2: rep(12, uplink.ProviderUse{ID: 7, Conns: 1, Direct: 1}, uplink.ProviderUse{ID: 8, Conns: 1, Direct: 1}),
			3: rep(10),                                                                           // too old: no shares
			4: {connected: true, repAt: now.Add(-time.Minute), rep: uplink.Report{Protocol: 12}}, // stale
		},
		chanInfo: map[string]liveChannel{
			"c1": {ID: 1, Opts: direct, First: 7},
			"c2": {ID: 2, Opts: direct, First: 8},
			"c3": {ID: 3, First: 9}, // not direct: no takers for 9
		},
		orders: map[string][]uint32{"c1": {1, 2}, "c2": {1, 2}, "c3": {1, 2}},
	}
	got := e.providerShares(now)
	if len(got) != 2 || got[3] != nil || got[4] != nil {
		t.Fatalf("servers with shares: %v", got)
	}
	want := map[uint32][]uplink.ProviderShare{
		// 7: 2 used, 3 free → 2 to server 2 (more direct viewers), 1 to server 1
		// 8: 3 used of 2 → nothing more; 9: no direct channel → what they hold
		1: {{ID: 7, Conns: 2}, {ID: 8, Conns: 2}, {ID: 9, Conns: 0}},
		2: {{ID: 7, Conns: 3}, {ID: 8, Conns: 1}, {ID: 9, Conns: 0}},
	}
	for id, w := range want {
		if len(got[id]) != len(w) {
			t.Fatalf("server %d: %v, want %v", id, got[id], w)
		}
		for i := range w {
			if got[id][i] != w[i] {
				t.Fatalf("server %d: %v, want %v", id, got[id], w)
			}
		}
	}
	total := 0
	for _, id := range []uint32{1, 2} {
		total += got[id][0].Conns
	}
	if total != 5 {
		t.Fatalf("shares of provider 7 add up to %d, want its limit 5", total)
	}
}
