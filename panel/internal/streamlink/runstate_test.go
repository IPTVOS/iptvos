package streamlink

import (
	"fmt"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestRunStates(t *testing.T) {
	now := time.Now()
	demand := store.DefaultChannelOptions()
	live := demand
	live.KeepRunning = true
	server := func(proto int, states ...uplink.ChannelState) *lbLive {
		return &lbLive{connected: true, repAt: now, carry: map[string]bool{}, rep: uplink.Report{Protocol: proto, ChannelStates: states}}
	}
	st := func(id, state, failure string) uplink.ChannelState {
		cs := uplink.ChannelState{ID: id, State: state, LastFailure: failure}
		if state == uplink.ChannelDown {
			cs.Reason = uplink.ReasonSourceFailed
		}
		return cs
	}
	busy := "All connections of this channel's provider are in use. Try again later."
	e := &Engine{poolSince: now.Add(-time.Hour), servers: map[uint32]Server{}, chanInfo: map[string]liveChannel{}, sources: map[string]uint32{}}
	e.live = map[uint32]*lbLive{
		1: server(uplink.ProtocolVersion, st("c1", uplink.ChannelRunning, ""), st("c2", uplink.ChannelDown, "404"), st("c3", uplink.ChannelDown, "404"),
			st("c4", uplink.ChannelStarting, ""), st("c5", uplink.ChannelDown, busy), st("c6", uplink.ChannelDown, busy), st("c14", uplink.ChannelDown, "404")),
		2: server(uplink.ProtocolVersion, st("c1", uplink.ChannelDown, "relay"), st("c2", uplink.ChannelRunning, ""), st("c3", uplink.ChannelStarting, "")),
		3: server(keepRunProtocol-1, st("c11", uplink.ChannelRunning, "")),
		4: {repAt: now, rep: uplink.Report{Protocol: uplink.ProtocolVersion, ChannelStates: []uplink.ChannelState{st("c13", uplink.ChannelRunning, "")}}}, // away
	}
	for id := range e.live {
		e.servers[id] = Server{Status: StatusActive, Role: RoleLB}
	}
	add := func(id int64, src uint32, o store.ChannelOptions) {
		key := chanID(id)
		e.chanInfo[key], e.sources[key] = liveChannel{ID: id, Opts: o}, src
		if e.live[src] != nil && e.live[src].carry != nil {
			e.live[src].carry[key] = true
		}
	}
	for id := int64(1); id <= 6; id++ {
		add(id, 1, live)
	}
	add(6, 1, demand)
	add(7, 1, live)   // not reported: its turn has not come
	add(8, 1, demand) // nobody watches
	add(9, 1, live)   // no connection: it was not ordered
	e.keepWait = map[string]bool{"c9": true, "c2": true}
	add(10, 3, live) // an older agent
	add(11, 3, live) // the same, while a viewer has it
	add(12, 3, demand)
	add(13, 4, live) // its only server is away
	add(14, 1, demand)
	rec := e.chanInfo["c10"]
	rec.ID, rec.Rec.Days = 15, 3
	e.chanInfo["c15"], e.sources["c15"], e.live[3].carry["c15"] = rec, 3, true // recorded: an older agent keeps it running
	e.provOff, e.stoppedNow = []ChannelRef{{ID: 20}}, []int64{21}
	want := map[int64]RunState{
		1: {State: RunRunning}, 2: {State: RunRunning}, // a relay's trouble, and a server that reads it while the source server cannot
		3: {RunDown, uplink.ReasonSourceFailed}, // the source server's word counts
		4: {State: RunStarting}, 5: {State: RunNoConnection}, 6: {State: RunNoConnection}, 7: {State: RunStarting}, 8: {State: RunIdle},
		9: {State: RunNoConnection}, 10: {State: RunAgentOld}, 11: {State: RunRunning}, 12: {State: RunIdle}, 13: {RunDown, ReasonNoServer},
		14: {RunDown, uplink.ReasonSourceFailed}, 15: {State: RunStarting}, 20: {RunDown, ReasonProviderDisabled}, 21: {State: RunStopped},
	}
	got := e.RunStates()
	for id, w := range want {
		if got[id] != w {
			t.Errorf("channel %d: %+v, want %+v", id, got[id], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d states, want %d", len(got), len(want))
	}
	e.poolSince = now // the panel just started: nobody is called down
	if s, ok := e.RunStates()[13]; ok {
		t.Errorf("just after the start: %+v", s)
	}
}

// BenchmarkRunStates: 50,000 channels on five servers, a fifth of them live
// or watched and reported by two servers each.
func BenchmarkRunStates(b *testing.B) {
	now := time.Now()
	e := &Engine{poolSince: now.Add(-time.Hour), servers: map[uint32]Server{}, chanInfo: map[string]liveChannel{}, sources: map[string]uint32{}, live: map[uint32]*lbLive{}}
	for id := uint32(1); id <= 5; id++ {
		e.servers[id] = Server{Status: StatusActive, Role: RoleLB}
		e.live[id] = &lbLive{connected: true, repAt: now, carry: map[string]bool{}, rep: uplink.Report{Protocol: uplink.ProtocolVersion}}
	}
	for i := int64(1); i <= 50_000; i++ {
		key, o := chanID(i), store.DefaultChannelOptions()
		o.KeepRunning = i%10 == 0
		e.chanInfo[key], e.sources[key] = liveChannel{ID: i, Name: fmt.Sprint(i), Opts: o}, uint32(i%5+1)
		for _, l := range e.live {
			l.carry[key] = true
		}
		if i%5 == 0 {
			for k := range int64(2) {
				r := &e.live[uint32((i+k)%5+1)].rep
				r.ChannelStates = append(r.ChannelStates, uplink.ChannelState{ID: key, State: uplink.ChannelRunning})
			}
		}
	}
	b.ResetTimer()
	for range b.N {
		e.RunStates()
	}
}
