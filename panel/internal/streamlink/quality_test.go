package streamlink

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestLiveChannelsQuality (#131): the servers' quality of a channel is
// merged: a problem one server sees counts, the most loops win; a channel
// that is not running has none.
func TestLiveChannelsQuality(t *testing.T) {
	now := time.Now()
	rep := func(states ...uplink.ChannelState) uplink.Report {
		return uplink.Report{Protocol: uplink.ProtocolVersion, ChannelStates: states}
	}
	e := &Engine{servers: map[uint32]Server{1: {ID: 1, Name: "lb1"}, 2: {ID: 2, Name: "lb2"}}, sources: map[string]uint32{"c5": 1},
		live: map[uint32]*lbLive{
			1: {connected: true, repAt: now, rep: rep(
				uplink.ChannelState{ID: "c5", State: uplink.ChannelRunning, Quality: &uplink.ChannelQuality{Frozen: true, Loops: 1}},
				uplink.ChannelState{ID: "c6", State: uplink.ChannelRunning},
				uplink.ChannelState{ID: "c7", State: uplink.ChannelDown, Quality: &uplink.ChannelQuality{Frozen: true}})},
			2: {connected: true, repAt: now, rep: rep(
				uplink.ChannelState{ID: "c5", State: uplink.ChannelRunning, Quality: &uplink.ChannelQuality{Silent: true, Loops: 3}},
				uplink.ChannelState{ID: "c6", State: uplink.ChannelRunning, Quality: &uplink.ChannelQuality{NoAudio: true}})},
		}}
	live := e.LiveChannels()
	if q := live[5].Quality; q != (uplink.ChannelQuality{Frozen: true, Silent: true, Loops: 3}) {
		t.Fatalf("c5: %+v", q)
	}
	if q := live[6].Quality; q != (uplink.ChannelQuality{NoAudio: true}) {
		t.Fatalf("c6: %+v", q)
	}
	if q := live[7].Quality; q != (uplink.ChannelQuality{}) {
		t.Fatalf("c7 (down): %+v", q)
	}
}

// TestLiveChannelsInput: the damaged input of a channel is the word of the
// server that reads the provider; without it, the worst another server
// reports; a channel that is not running has none.
func TestLiveChannelsInput(t *testing.T) {
	now := time.Now()
	rep := func(states ...uplink.ChannelState) uplink.Report {
		return uplink.Report{Protocol: uplink.ProtocolVersion, ChannelStates: states}
	}
	in := func(s int) *uplink.ChannelInput { return &uplink.ChannelInput{Seconds: s, Lost: uint64(s)} }
	e := &Engine{servers: map[uint32]Server{1: {ID: 1, Name: "lb1"}, 2: {ID: 2, Name: "lb2"}, 3: {ID: 3, Name: "lb3"}}, sources: map[string]uint32{"c5": 2},
		live: map[uint32]*lbLive{
			1: {connected: true, repAt: now, rep: rep(
				uplink.ChannelState{ID: "c5", State: uplink.ChannelRunning, Input: in(40)},
				uplink.ChannelState{ID: "c6", State: uplink.ChannelRunning, Input: in(4)},
				uplink.ChannelState{ID: "c7", State: uplink.ChannelDown, Input: in(9)},
				uplink.ChannelState{ID: "c8", State: uplink.ChannelRunning})},
			2: {connected: true, repAt: now, rep: rep(
				uplink.ChannelState{ID: "c5", State: uplink.ChannelRunning, Input: in(12)},
				uplink.ChannelState{ID: "c6", State: uplink.ChannelRunning, Input: in(30)})},
			3: {connected: true, repAt: now, rep: rep(
				uplink.ChannelState{ID: "c5", State: uplink.ChannelRunning, Input: in(50)},
				uplink.ChannelState{ID: "c6", State: uplink.ChannelRunning, Input: in(7)})},
		}}
	live := e.LiveChannels()
	if got := live[5].Input; got == nil || got.Seconds != 12 {
		t.Fatalf("c5 (read by server 2): %+v", got)
	}
	if got := live[6].Input; got == nil || got.Seconds != 30 || got.Lost != 30 {
		t.Fatalf("c6 (no server known to read it): %+v", got)
	}
	if live[7].Input != nil || live[8].Input != nil {
		t.Fatalf("c7 (down) %+v, c8 (clean) %+v", live[7].Input, live[8].Input)
	}
}
