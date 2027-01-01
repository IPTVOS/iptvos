package streamlink

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestKeptNow: which channels the servers keep running. The window follows
// the panel's clock; a channel of a provider that hands out its connections
// is started only while one is free, in the channels' order, and one that
// has its connection keeps it. A viewer who waits for a connection can have
// that of a channel that is only kept running.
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
	e.chanInfo = map[string]liveChannel{"c1": keep("", ""), "c2": keep("18:00", "02:00"), "c3": {Opts: store.DefaultChannelOptions()}}
	var list []uplink.Channel
	for _, ch := range []string{"c1", "c2", "c3"} {
		list = append(list, uplink.Channel{ID: ch, Sources: e.chanSrc[ch]})
	}
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v.UTC() // the engine's clock is not the panel's
	}
	kept := func(s string) []string {
		return slices.Sorted(maps.Keys(e.keptNow(list, e.chanInfo, at(s))))
	}
	want := func(when string, ids ...string) {
		t.Helper()
		if got := kept(when); !slices.Equal(got, ids) {
			t.Errorf("%s: kept %v, want %v", when, got, ids)
		}
	}
	want("2027-01-15 12:00", "c1")
	want("2027-01-15 18:00", "c1", "c2")
	want("2027-01-16 01:59", "c1", "c2")
	want("2027-01-16 02:00", "c1")

	// a viewer's channel has one of the provider's two connections: one is
	// left, and the first channel gets it
	now := time.Now()
	e.slots[slotKey{5, "c3/1"}] = &poolSlot{ch: "c3", prov: 1, at: now}
	want("2027-01-15 19:00", "c1")
	// it runs: it keeps its connection, and there is none for the next
	e.slots[slotKey{5, "c1/1"}] = &poolSlot{ch: "c1", prov: 1, acct: 7, at: now}
	want("2027-01-15 19:00", "c1")
	// the viewer's channel is gone: the next one starts
	delete(e.slots, slotKey{5, "c3/1"})
	want("2027-01-15 19:00", "c1", "c2")
	// both connections with viewers' channels: none is started
	delete(e.slots, slotKey{5, "c1/1"})
	e.slots[slotKey{5, "c3/1"}] = &poolSlot{ch: "c3", prov: 1, at: now}
	e.slots[slotKey{5, "c9/1"}] = &poolSlot{ch: "c9", prov: 1, acct: 7, at: now}
	want("2027-01-15 19:00")
	// a provider without a limit refuses nothing
	e.pools = map[int64]*provPool{}
	want("2027-01-15 19:00", "c1", "c2")
	// a provider with a limit the panel does not hand out: nobody counts its connections and
	// nobody could take one back for a viewer, so nothing is kept running there
	loose := keep("", "")
	loose.MaxConn = 2
	e.chanInfo["c1"] = loose
	want("2027-01-15 19:00", "c2")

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

	// a channel that is only kept running is one nobody watches: the viewer
	// of another channel of the provider gets its connection
	e = poolEngine()
	e.chanInfo = map[string]liveChannel{"c1": keep("", ""), "c3": {ID: 3, Opts: store.DefaultChannelOptions()}}
	e.live[5].rep = uplink.Report{Protocol: uplink.ProtocolVersion, ChannelStates: []uplink.ChannelState{{ID: "c1", State: uplink.ChannelRunning}}}
	e.slots[slotKey{5, "c1/1"}] = &poolSlot{ch: "c1", prov: 1, at: now.Add(-time.Minute)}
	if got := e.freeable(3, leaving{}, now); len(got) != 1 || got[0].ch != "c1" || got[0].lb != 5 {
		t.Fatalf("the connection of a channel that is only kept running: %+v", got)
	}
	e.live[5].rep.ChannelStates[0].Viewers = 1
	if got := e.freeable(3, leaving{}, now); len(got) != 0 {
		t.Fatalf("a kept channel somebody watches gives its connection away: %+v", got)
	}
}
