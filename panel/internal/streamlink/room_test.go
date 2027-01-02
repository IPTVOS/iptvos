package streamlink

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestRoomless: a full server is left out for the channels that do not run
// there while another one has room, for a while after it last was full.
func TestRoomless(t *testing.T) {
	now := time.Now()
	rep := func(full, kept bool) *lbLive {
		l := &lbLive{rep: uplink.Report{Full: full, KeptFull: kept, ChannelStates: []uplink.ChannelState{
			{ID: "runs", State: uplink.ChannelRunning}, {ID: "waits", State: uplink.ChannelDown, Reason: ReasonServerFull}}}}
		l.noteRoom(&l.rep, now)
		return l
	}
	e := &Engine{live: map[uint32]*lbLive{1: rep(true, true), 2: rep(false, true), 3: rep(false, false)}}
	all := func(uint32) bool { return true }
	for _, c := range []struct {
		name, ch string
		live     bool
		order    []uint32
		at       time.Duration
		want     []uint32
	}{
		{"on demand", "x", false, []uint32{1, 2, 3}, 0, []uint32{1}},
		{"live", "x", true, []uint32{1, 2, 3}, 0, []uint32{1, 2}},
		{"it waits there", "waits", true, []uint32{2, 3}, 0, []uint32{2}},
		{"it runs there", "runs", true, []uint32{1, 2, 3}, 0, nil},
		{"all are full", "x", true, []uint32{1, 2}, 0, nil},
		{"later", "x", true, []uint32{1, 3}, fullHolds - time.Second, []uint32{1}},
		{"long after", "x", true, []uint32{1, 3}, fullHolds, nil},
	} {
		got := slices.Sorted(maps.Keys(roomless(e.fullServers(now.Add(c.at)), c.ch, c.live, c.order, all)))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if !startsFull(e.live[1], "x") || startsFull(e.live[1], "runs") || !startsFull(e.live[1], "waits") || startsFull(e.live[2], "x") {
		t.Error("startsFull")
	}
}
