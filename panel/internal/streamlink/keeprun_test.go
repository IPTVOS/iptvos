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
// needs a free one of any of its sources, in the channels' order, and waits
// without one; one that has its connection keeps it, and nobody gets it.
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
	var waits map[string]bool
	old := "" // a channel whose server has an older agent
	kept := func(s string) []string {
		var on map[string]bool
		on, waits = e.keptNow(list, e.chanInfo, func(ch string) bool { return ch != old }, at(s))
		return slices.Sorted(maps.Keys(on))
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
	old = "c1" // its server cannot keep it running: it is in nobody's way
	want("2027-01-15 19:00", "c2")
	if len(waits) != 0 {
		t.Errorf("waiting: %v", waits)
	}
	old = ""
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
	if !waits["c1"] || !waits["c2"] || len(waits) != 2 {
		t.Errorf("waiting: %v", waits)
	}
	// a backup of a provider without a pool: it starts, the agent finds it
	list[1].Sources = append(slices.Clone(list[1].Sources), uplink.Source{URL: "http://b.example/2.ts", Provider: 2})
	want("2027-01-15 19:00", "c2")
	list[1].Sources = list[1].Sources[:1]
	// one is free again, but a viewer is on the way to a channel that needs it
	delete(e.slots, slotKey{5, "c9/1"})
	e.wanted = map[string]int{"c2": 1}
	want("2027-01-15 12:00")
	e.wanted = nil
	want("2027-01-15 12:00", "c1")
	// what the servers hold is not known yet: nothing is let go
	e.poolSince = time.Now().Add(time.Hour)
	want("2027-01-15 19:00", "c1", "c2")
	e.poolSince = time.Time{}
	// a provider without a limit refuses nothing
	e.pools = map[int64]*provPool{}
	want("2027-01-15 19:00", "c1", "c2")
	// nor does one whose limit the panel does not hand out
	loose := keep("", "")
	loose.MaxConn = 2
	e.chanInfo["c1"] = loose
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

// TestIdleForLive: a Live channel that waits for a connection gets that of a
// channel on demand nobody has watched for a while: one each, never a watched
// one and never the one a viewer left just now.
func TestIdleForLive(t *testing.T) {
	e, now := poolEngine(), time.Now()
	opts := store.DefaultChannelOptions()
	live := opts
	live.KeepRunning = true
	e.chanInfo = map[string]liveChannel{"c1": {ID: 1, Opts: live}, "c2": {ID: 2, Opts: opts}, "c3": {ID: 3, Opts: opts}}
	rep := &e.live[5].rep
	*rep = uplink.Report{Protocol: uplink.ProtocolVersion, ChannelStates: []uplink.ChannelState{{ID: "c2", State: uplink.ChannelRunning}, {ID: "c3", State: uplink.ChannelRunning, Viewers: 1}}}
	e.slots[slotKey{5, "c2/1"}] = &poolSlot{ch: "c2", prov: 1, at: now}
	e.slots[slotKey{5, "c3/1"}] = &poolSlot{ch: "c3", prov: 1, acct: 7, at: now}
	waits := map[string]bool{"c1": true}
	at := func(d time.Duration) (out []string) {
		for _, c := range e.idleForLive(waits, now.Add(d)) {
			out = append(out, c.ch)
		}
		return out
	}
	if got := at(0); len(got) != 0 {
		t.Fatalf("just left: %v", got)
	}
	if got := at(liveTakes); !slices.Equal(got, []string{"c2"}) {
		t.Fatalf("after a while: %v", got)
	}
	rep.ChannelStates[0].Viewers = 1 // watched again, and left again
	if got := at(liveTakes + time.Second); len(got) != 0 {
		t.Fatalf("watched: %v", got)
	}
	rep.ChannelStates[0].Viewers, rep.ChannelStates[1].Viewers = 0, 0
	if got := at(liveTakes + 2*time.Second); len(got) != 0 {
		t.Fatalf("left again: %v", got)
	}
	if got := at(2*liveTakes + 2*time.Second); len(got) != 1 {
		t.Fatalf("one channel waits, stopped for it: %v", got)
	}
	waits = nil
	if got := at(3 * liveTakes); len(got) != 0 || e.unwatched != nil {
		t.Fatalf("nobody waits: %v", got)
	}
}

// TestSlotFollowsTheSource: the connection of a channel that runs all the
// time goes with its source to another server, with every account full: when
// the old one is away for slotGrace, and at once when it is a relay now.
func TestSlotFollowsTheSource(t *testing.T) {
	for _, c := range []struct {
		name string
		old  func(l *lbLive, now time.Time)
		live bool
		want bool
	}{
		{"away", func(l *lbLive, now time.Time) { l.connected, l.lostAt = false, now.Add(-slotGrace) }, true, true},
		{"away for a moment", func(l *lbLive, now time.Time) { l.connected, l.lostAt = false, now }, true, false},
		{"away, on demand", func(l *lbLive, now time.Time) { l.connected, l.lostAt = false, now.Add(-slotGrace) }, false, false},
		{"a relay now", func(l *lbLive, _ time.Time) {
			l.routes = map[string]uplink.Route{"c1": {Channel: "c1", Role: uplink.RoleRelay, ParentLB: 6}}
		}, false, true},
		{"a relay that may read the provider", func(l *lbLive, _ time.Time) {
			l.routes = map[string]uplink.Route{"c1": {Channel: "c1", Role: uplink.RoleRelay, ParentLB: 6, Fallback: true}}
		}, true, false},
		{"still a source", func(*lbLive, time.Time) {}, true, false},
	} {
		e, now := poolEngine(), time.Now()
		o := store.DefaultChannelOptions()
		o.KeepRunning = c.live
		e.chanInfo["c1"] = liveChannel{ID: 1, Opts: o}
		e.servers[6] = Server{Status: StatusActive}
		e.live[6] = &lbLive{carry: map[string]bool{"c1": true}, connected: true, repAt: now, rep: uplink.Report{Protocol: uplink.ProtocolVersion}}
		e.sources = map[string]uint32{"c1": 6}
		e.slots[slotKey{5, "c1/1"}] = &poolSlot{ch: "c1", prov: 1, acct: 7, at: now.Add(-time.Minute)}
		e.slots[slotKey{5, "c2/1"}] = &poolSlot{ch: "c2", prov: 1, at: now.Add(-time.Minute)}
		c.old(e.live[5], now)
		if _, err := e.onSlot(6, slotReq("c1")); (err == nil) != c.want {
			t.Errorf("%s: %v", c.name, err)
		}
		if moved := e.slots[slotKey{5, "c1/1"}] == nil; moved != c.want || e.slots[slotKey{5, "c2/1"}] == nil {
			t.Errorf("%s: slots %v", c.name, e.slots)
		}
	}
}
