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
