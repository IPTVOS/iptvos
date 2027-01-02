package streamlink

import (
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestKeptNow: which channels the servers keep running. The window follows
// the panel's clock; the provider's connections do not matter.
func TestKeptNow(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no time zone data")
	}
	e := poolEngine()
	e.o.Location = func() *time.Location { return loc }
	keep := func(from, to string) liveChannel {
		o := store.DefaultChannelOptions()
		o.KeepRunning, o.KeepFrom, o.KeepTo = true, from, to
		return liveChannel{Opts: o}
	}
	loose := keep("", "") // its provider's limit is not handed out
	loose.MaxConn = 1
	e.chanInfo = map[string]liveChannel{"c1": loose, "c2": keep("18:00", "02:00"), "c3": {Opts: store.DefaultChannelOptions()}}
	var list []uplink.Channel
	for _, ch := range []string{"c1", "c2", "c3"} {
		list = append(list, uplink.Channel{ID: ch, Sources: e.chanSrc[ch]})
	}
	want := func(when string, ids ...string) {
		t.Helper()
		at, err := time.ParseInLocation("2006-01-02 15:04", when, loc)
		if err != nil {
			t.Fatal(err)
		}
		// the engine's clock is not the panel's
		if got := slices.Sorted(maps.Keys(e.keptNow(list, e.chanInfo, at.UTC()))); !slices.Equal(got, ids) {
			t.Errorf("%s: kept %v, want %v", when, got, ids)
		}
	}
	want("2027-01-15 12:00", "c1")
	want("2027-01-15 18:00", "c1", "c2")
	want("2027-01-16 01:59", "c1", "c2")
	want("2027-01-16 02:00", "c1")
	now := time.Now() // both connections of the provider with other channels
	e.slots[slotKey{5, "c3/1"}] = &poolSlot{ch: "c3", prov: 1, at: now}
	e.slots[slotKey{5, "c9/1"}] = &poolSlot{ch: "c9", prov: 1, acct: 7, at: now}
	want("2027-01-15 19:00", "c1", "c2")

	// only a connected server whose agent knows the order keeps a channel: on an older one
	// the channel is not counted as kept (no "Down", no restart by the tools)
	for _, c := range []struct {
		l    *lbLive
		want bool
	}{
		{nil, false},
		{&lbLive{connected: true, rep: uplink.Report{Protocol: keepRunProtocol - 1}}, false},
		{&lbLive{connected: false, rep: uplink.Report{Protocol: keepRunProtocol}}, false},
		{&lbLive{connected: true, rep: uplink.Report{Protocol: keepRunProtocol}}, true},
	} {
		if got := keepsOn(c.l); got != c.want {
			t.Errorf("keepsOn(%+v) = %v, want %v", c.l, got, c.want)
		}
	}

	// nobody gets the connection of a Live channel; outside its times it is one on demand
	now = time.Date(2027, 1, 15, 12, 0, 0, 0, loc)
	e = poolEngine()
	e.o.Location = func() *time.Location { return loc }
	e.chanInfo = map[string]liveChannel{"c1": keep("", ""), "c2": keep("18:00", "02:00"), "c3": {ID: 3, Opts: store.DefaultChannelOptions()}}
	e.live[5].rep = uplink.Report{Protocol: uplink.ProtocolVersion, ChannelStates: []uplink.ChannelState{
		{ID: "c1", State: uplink.ChannelRunning}, {ID: "c2", State: uplink.ChannelRunning}}}
	e.slots[slotKey{5, "c1/1"}] = &poolSlot{ch: "c1", prov: 1, at: now.Add(-time.Minute)}
	e.slots[slotKey{5, "c2/1"}] = &poolSlot{ch: "c2", prov: 1, acct: 7, at: now.Add(-time.Minute)}
	if got := e.freeable(3, leaving{}, now); len(got) != 1 || got[0].ch != "c2" || got[0].lb != 5 {
		t.Fatalf("free for a viewer at noon: %+v", got)
	}
	if got := e.freeable(3, leaving{}, now.Add(7*time.Hour)); len(got) != 0 {
		t.Fatalf("free for a viewer in the evening: %+v", got)
	}
	// a viewer who leaves it does not stop it either
	e.live[5].rep.ChannelStates[0].Viewers = 1
	if got := e.freeable(3, leaving{reported: map[channelAt]int{{5, "c1"}: 1}}, now.Add(7*time.Hour)); len(got) != 0 {
		t.Fatalf("a Live channel its viewer leaves: %+v", got)
	}
}

// TestLiveOverTheLimit: a Live channel gets a connection with every account
// full, and before Main knows what the servers hold; it counts, so a channel
// on demand is refused. Only its return to the main source beside a playing
// backup waits for a free one.
func TestLiveOverTheLimit(t *testing.T) {
	e, now := poolEngine(), time.Now()
	demand := store.DefaultChannelOptions()
	live := demand
	live.KeepRunning = true
	e.chanInfo = map[string]liveChannel{"c1": {ID: 1, Opts: live}, "c2": {ID: 2, Opts: demand}, "c3": {ID: 3, Opts: demand}}
	e.slots[slotKey{5, "c2/1"}] = &poolSlot{ch: "c2", prov: 1, at: now}
	e.slots[slotKey{5, "c9/1"}] = &poolSlot{ch: "c9", prov: 1, acct: 7, at: now}
	e.slotAcct["c1/1"] = 7
	if e.poolFull(1, now) || !e.poolFull(3, now) {
		t.Fatal("a viewer of a Live channel is refused, or one of another is not")
	}
	back := slotReq("c1")
	back.Holder += "/return"
	if _, err := e.onSlot(5, back); !errors.Is(err, uplink.ErrSlotFull) {
		t.Fatalf("the return beside a backup: %v", err)
	}
	if g, err := e.onSlot(5, slotReq("c1")); err != nil || g.Account != 7 {
		t.Fatalf("with every account full: %+v, %v", g, err)
	}
	if n := e.slotsOn(1, 7); n != 2 || e.poolRoom(1) != 0 {
		t.Fatalf("in use: %d, free: %d", n, e.poolRoom(1))
	}
	if _, err := e.onSlot(5, slotReq("c3")); !errors.Is(err, uplink.ErrSlotFull) {
		t.Fatalf("a channel on demand: %v", err)
	}
	clear(e.slots)
	e.poolSince = now.Add(time.Hour) // the servers have not reported yet
	if _, err := e.onSlot(5, slotReq("c3")); !errors.Is(err, errPoolNotReady) {
		t.Fatalf("a channel on demand, just after the start: %v", err)
	}
	if _, err := e.onSlot(5, slotReq("c1")); err != nil {
		t.Fatalf("just after the start: %v", err)
	}
	clear(e.slots) // it runs, and the panel does not know of it
	if !e.adoptLive(slotKey{5, "c1/1"}, "c1", uplink.SlotHeld{Holder: "c1/1", Provider: 1, Account: 7}, now) || e.slotsOn(1, 7) != 1 {
		t.Fatal("a running Live channel's connection is not taken over")
	}
	if e.adoptLive(slotKey{5, "c2/1"}, "c2", uplink.SlotHeld{Holder: "c2/1", Provider: 1}, now) {
		t.Fatal("an unknown connection of a channel on demand is taken over")
	}
}
