package streamlink

import (
	"context"
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

const filmURL = "http://p.example/movie/line/pw/7.mkv"

// Channels and titles share a provider's connections: poolEngine's provider
// has two, its line's and account 7's.
func TestTitlesTakeProviderConnections(t *testing.T) {
	e := poolEngine()
	now := time.Now()
	num := uint64(100_000_007)
	take := func(lb uint32, session string, line uint64, num uint64) (string, error) {
		_, u, _, err := e.tryTitle(slotKey{lb, titleHolder(1, session)}, 1, titleUse{line: line, ip: "192.0.2.1", num: num}, filmURL, now)
		return u, err
	}
	if _, err := e.onSlot(5, slotReq("c1")); err != nil { // a channel has the line
		t.Fatal(err)
	}
	u, err := take(5, "a", 1, num)
	if err != nil || !strings.Contains(u, "/movie/acc7/pw7/7.mkv") {
		t.Fatalf("%q %v", u, err)
	}
	if again, err := take(5, "a", 1, num); err != nil || again != u || e.ProviderTitles(1) != 1 {
		t.Fatalf("asked again: %q %v", again, err)
	}
	if _, err := take(5, "b", 2, num); !errors.Is(err, uplink.ErrSlotFull) || !e.titlesFull(1, 2, "192.0.2.1", now) {
		t.Fatalf("a third connection: %v", err)
	}
	if _, err := e.onSlot(5, slotReq("c2")); !errors.Is(err, uplink.ErrSlotFull) {
		t.Fatalf("a channel over the limit: %v", err)
	}
	// the player opens the title again to seek: the new session takes the place
	if e.titlesFull(1, 1, "192.0.2.1", now) {
		t.Fatal("the viewer's own seek is refused")
	}
	e.slotReport(5, uplink.Report{Protocol: 26, Slots: []uplink.SlotHeld{{Holder: "c1/1", Provider: 1}, {Holder: titleHolder(1, "a"), Provider: 1, Account: 7, Idle: true}}}, now.Add(3*time.Second))
	if got, err := take(5, "a2", 1, num); err != nil || got != u || e.ProviderTitles(1) != 1 {
		t.Fatalf("a seek: %q %v", got, err)
	}
	// the server's report keeps it; one that leaves it out frees it
	held := uplink.Report{Protocol: 26, Slots: []uplink.SlotHeld{{Holder: "c1/1", Provider: 1}, {Holder: titleHolder(1, "a2"), Provider: 1, Account: 7}}}
	later := now.Add(slotGrace + time.Second)
	e.slotReport(5, held, later)
	if e.ProviderTitles(1) != 1 {
		t.Fatal("a title the server reads lost its place")
	}
	// over a restart of the panel
	e.o.DataDir = t.TempDir()
	e.o.Box, _ = secure.NewBox("local fixture for checkpoints")
	e.servers[5] = Server{Status: StatusActive, CertFP: "x"}
	e.saveGrants()
	next := poolEngine()
	next.o, next.servers = e.o, e.servers
	next.restoreGrants()
	next.slotReport(5, held, later)
	if next.ProviderTitles(1) != 1 || next.titlesFull(1, 1, "192.0.2.1", now) || !next.titlesFull(1, 2, "192.0.2.1", now) {
		t.Fatal("after a restart")
	}
	held.Slots = held.Slots[:1]
	e.slotReport(5, held, later)
	if e.ProviderTitles(1) != 0 {
		t.Fatal("a title that ended keeps its place")
	}
}

// The panel's own titles: one connection per viewer, kept for a moment
// between two requests, given up for the viewer's next film.
func TestPanelTitles(t *testing.T) {
	e := poolEngine()
	ctx := context.Background()
	open := func(line int64, session string, num uint64) (string, func(), error) {
		src := vodremote.Source{URL: filmURL}
		release, err := e.PanelTitle(ctx, line, "192.0.2.1", session, num, 1, &src)
		return src.URL, release, err
	}
	u1, end1, err := open(1, "a", 7)
	if err != nil || u1 != filmURL {
		t.Fatalf("%q %v", u1, err)
	}
	_, end1b, _ := open(1, "a", 7) // a second request of the same viewer
	u2, end2, err := open(2, "b", 8)
	if err != nil || !strings.Contains(u2, "acc7") || e.ProviderTitles(1) != 2 {
		t.Fatalf("%q %v", u2, err)
	}
	if _, _, err := open(3, "c", 9); !errors.Is(err, ErrProviderFull) {
		t.Fatalf("over the limit: %v", err)
	}
	end1()
	e.slotTick(time.Now().Add(time.Hour))
	if e.ProviderTitles(1) != 2 {
		t.Fatal("a title still read lost its place")
	}
	end1b()
	end2()
	if _, end, err := open(1, "d", 10); err != nil || e.ProviderTitles(1) != 2 {
		t.Fatalf("the viewer's next film: %v", err)
	} else {
		end()
	}
	e.slotTick(time.Now().Add(titleLinger + time.Second))
	if e.ProviderTitles(1) != 0 {
		t.Fatal("ended titles keep their places")
	}
	// a provider without a limit
	src := vodremote.Source{URL: filmURL}
	if _, err := e.PanelTitle(ctx, 1, "192.0.2.1", "x", 1, 2, &src); err != nil || src.URL != filmURL || len(e.slots) != 0 {
		t.Fatal("a provider without a limit takes a slot")
	}
}

func titleSession(sid string, line, num uint64, ip string, at time.Time) uplink.ReportSession {
	return uplink.ReportSession{Session: sid, Line: line, Channel: uplink.VODChannel(num), IP: ip, Started: at}
}

// The next film, episode or channel of a viewer takes the place of the last
// one, whose session is still in the reports; another device does not.
func TestNextTitleTakesThePlace(t *testing.T) {
	e, now := poolEngine(), time.Now()
	home := netip.MustParseAddr("192.0.2.1")
	const film, next = 100_000_007, 100_000_008
	l := e.live[5]
	l.rep.Sessions = []uplink.ReportSession{titleSession("a", 1, film, "192.0.2.1", now), titleSession("a2", 1, film, "192.0.2.1", now.Add(time.Second))}
	if limited, _ := e.overLimit(1, netip.MustParseAddr("192.0.2.2"), int64(uplink.VODChannel(next)), 1, now); !limited {
		t.Fatal("another device on a line with one connection")
	}
	if limited, old := e.overLimit(1, netip.MustParseAddr("192.0.2.2"), int64(uplink.VODChannel(next)), 2, now); limited || len(old) != 0 {
		t.Fatal("two requests for one title are two connections", limited, old)
	}
	if limited, old := e.overLimit(1, home, int64(uplink.VODChannel(film)), 1, now); limited || len(old) != 0 {
		t.Fatal("the title itself, opened again", limited, old)
	}
	if limited, old := e.overLimit(1, home, int64(uplink.VODChannel(next)), 2, now); limited || len(old) != 0 {
		t.Fatal("ended although there is room", limited, old)
	}
	for _, ch := range []uint64{uplink.VODChannel(next), 9} { // the next film, or a channel
		if limited, old := e.overLimit(1, home, int64(ch), 1, now); limited || len(old) != 2 {
			t.Fatalf("%d: %v %v", ch, limited, old)
		}
	}
	_, old := e.overLimit(1, home, int64(uplink.VODChannel(next)), 1, now)
	e.replaceSessions(old, now)
	if limited, old := e.overLimit(1, home, int64(uplink.VODChannel(next)), 1, now); limited || len(old) != 0 {
		t.Fatal("an ended session still counts", limited, old)
	}
	e.park(l, nil, now)
	if len(l.parked) != 0 {
		t.Fatal("an ended film can go on")
	}
	// and the next channel that of the last one
	l.rep.Sessions = []uplink.ReportSession{{Session: "live", Line: 1, Channel: 9, IP: "192.0.2.1", Started: now}}
	if limited, old := e.overLimit(1, home, 10, 1, now); limited || len(old) != 1 || old[0].sid != "live" {
		t.Fatal("the next channel", limited, old)
	}
	if limited, _ := e.overLimit(1, netip.MustParseAddr("192.0.2.2"), 10, 1, now); !limited {
		t.Fatal("a channel on another device")
	}
}

// Several sessions of one title are one connection: none is closed.
func TestTitleOpenedTwiceIsOneConnection(t *testing.T) {
	e, now := poolEngine(), time.Now()
	l := e.live[5]
	l.rep.Sessions = []uplink.ReportSession{titleSession("a", 1, 100_000_007, "192.0.2.1", now), titleSession("b", 1, 100_000_007, "192.0.2.1", now)}
	if d := e.reconnections(now, map[uint64]int{1: 1}); len(d) != 0 {
		t.Fatal("cut", d)
	}
	if n := e.LineConnections()[1]; n != 1 {
		t.Fatalf("%d connections", n)
	}
	if n := e.LineConnectionsElsewhere(1, "192.0.2.9"); n != 1 {
		t.Fatalf("%d connections from the panel", n)
	}
	for i := range 40 { // ended films, one after the other
		at := now.Add(time.Duration(i) * time.Second)
		l.rep.Sessions = []uplink.ReportSession{titleSession("s"+strconv.Itoa(i), 1, 100_000_000+uint64(i), "192.0.2.1", at)}
		e.park(l, nil, at)
	}
	if _, ok := l.parked["s39"]; !ok || len(l.parked) > parkedPerLine {
		t.Fatalf("%d parked", len(l.parked))
	}
}

// A server that was away for a while still reads a title: it counts again.
func TestTitleSlotIsAdopted(t *testing.T) {
	e, now := poolEngine(), time.Now()
	k := slotKey{5, titleHolder(1, "a")}
	l := e.live[5]
	l.rep.Sessions = []uplink.ReportSession{titleSession("a", 1, 100_000_007, "192.0.2.1", now)}
	rep := uplink.Report{Protocol: 26, Slots: []uplink.SlotHeld{{Holder: k.holder, Provider: 1, Account: 7}}}
	e.released[k] = now
	e.slotReport(5, rep, now.Add(time.Second))
	if e.ProviderTitles(1) != 0 {
		t.Fatal("a slot that was just given back")
	}
	e.slotReport(5, rep, now.Add(releasedFor+time.Second))
	if e.ProviderTitles(1) != 1 || e.slots[k].title.line != 1 {
		t.Fatal("not counted")
	}
	delete(e.slots, k)
	delete(e.released, k)
	for _, s := range []uplink.SlotHeld{{Holder: titleHolder(1, "stranger"), Provider: 1}, {Holder: k.holder, Provider: 1, Account: 99}, {Holder: k.holder, Provider: 2}, {Holder: k.holder, Provider: 1, Account: 7, Idle: true}} {
		rep.Slots = []uplink.SlotHeld{s}
		e.slotReport(5, rep, now)
		if len(e.slots) != 0 {
			t.Fatalf("%+v", s)
		}
	}
}

// The viewer's idle film on another server makes room; one that is read
// does not. A title keeps its account.
func TestIdleTitleMakesRoom(t *testing.T) {
	e, now := poolEngine(), time.Now()
	e.pools[1].accounts = e.pools[1].accounts[1:] // one connection
	a, b := slotKey{5, titleHolder(1, "a")}, slotKey{6, titleHolder(1, "b")}
	take := func(k slotKey, line, num uint64) error {
		_, _, _, err := e.tryTitle(k, 1, titleUse{line: line, ip: "192.0.2.1", num: num}, filmURL, now)
		return err
	}
	if err := take(a, 1, 100_000_007); err != nil {
		t.Fatal(err)
	}
	if err := take(b, 1, 100_000_007); !errors.Is(err, uplink.ErrSlotFull) {
		t.Fatal("a title that is read lost its connection", err)
	}
	e.slotReport(5, uplink.Report{Protocol: 26, Slots: []uplink.SlotHeld{{Holder: a.holder, Provider: 1, Account: 7, Idle: true}}}, now.Add(time.Second))
	if err := take(b, 1, 100_000_008); !errors.Is(err, uplink.ErrSlotFull) {
		t.Fatal("a report from before its last answer", err)
	}
	e.slotReport(5, uplink.Report{Protocol: 26, Slots: []uplink.SlotHeld{{Holder: a.holder, Provider: 1, Account: 7, Idle: true}}}, now.Add(3*time.Second))
	if err := take(b, 2, 100_000_008); !errors.Is(err, uplink.ErrSlotFull) {
		t.Fatal("another line took it", err)
	}
	if err := take(b, 1, 100_000_008); err != nil {
		t.Fatal(err)
	}
	e = poolEngine()
	e.lastAccount(a, 7, now)
	if acct, _, _, err := e.tryTitle(a, 1, titleUse{line: 1, ip: "192.0.2.1"}, filmURL, now); err != nil || acct != 7 {
		t.Fatal(acct, err)
	}
}

// A second request for a title (HEAD, another range) shares its connection.
func TestPanelTitleShared(t *testing.T) {
	e := poolEngine()
	open := func(session string) func() {
		end, err := e.PanelTitle(context.Background(), 1, "192.0.2.1", session, 7, 1, &vodremote.Source{URL: filmURL})
		if err != nil {
			t.Fatal(err)
		}
		return end
	}
	first, second := open("a"), open("b") // the provider has room: each reads for itself
	if n := e.ProviderTitles(1); n != 2 {
		t.Fatalf("%d connections counted", n)
	}
	first()
	second()
	e = poolEngine()
	e.pools[1].accounts = e.pools[1].accounts[1:] // one connection
	get, head := open("get"), open("head")
	if e.ProviderTitles(1) != 1 {
		t.Fatal("two connections")
	}
	third := open("c")
	if _, err := e.PanelTitle(context.Background(), 1, "192.0.2.1", "d", 7, 1, &vodremote.Source{URL: filmURL}); !errors.Is(err, ErrProviderFull) {
		t.Fatal("shared without a bound", err)
	}
	third()
	head()
	e.slotTick(time.Now().Add(time.Hour))
	if e.ProviderTitles(1) != 1 {
		t.Fatal("the title is read without a connection")
	}
	get()
}

// Two films started before a report showed the first: the newer one stays.
func TestQuickChangeOfTitles(t *testing.T) {
	e, now := poolEngine(), time.Now()
	l := e.live[5]
	live := uplink.ReportSession{Session: "live", Line: 1, Channel: 9, IP: "192.0.2.1", Started: now}
	first := titleSession("first", 1, 100_000_007, "192.0.2.1", now.Add(time.Second))
	last := titleSession("last", 1, 100_000_008, "192.0.2.1", now.Add(2*time.Second))
	l.rep.Sessions = []uplink.ReportSession{last, live, first}
	d := e.reconnections(now, map[uint64]int{1: 1})[5]
	if len(d) != 2 || !d["live"] || !d["first"] {
		t.Fatal(d)
	}
	l.rep.Sessions[1].Idle = true // the viewer left the channel
	if d = e.reconnections(now, map[uint64]int{1: 2})[5]; len(d) != 1 || !d["live"] {
		t.Fatal(d)
	}
	other := last
	other.Session, other.IP = "other", "192.0.2.2" // another device: not this rule's
	l.rep.Sessions = []uplink.ReportSession{first, other}
	if d := e.reconnections(now, map[uint64]int{1: 1}); len(d) != 0 {
		t.Fatal(d)
	}
	second := live
	second.Session, second.Channel, second.Started = "live2", 10, now.Add(time.Second)
	l.rep.Sessions = []uplink.ReportSession{live, second} // two channels: as before
	if d := e.reconnections(now, map[uint64]int{1: 1}); len(d) != 0 {
		t.Fatal(d)
	}
}

// On a line with several connections only what nobody reads makes room.
func TestRoomForTheNextTitle(t *testing.T) {
	e, now := poolEngine(), time.Now()
	home, l := netip.MustParseAddr("192.0.2.1"), e.live[5]
	other := titleSession("other", 1, 100_000_001, "192.0.2.1", now.Add(-2*time.Hour)) // another set of the household
	last := titleSession("last", 1, 100_000_007, "192.0.2.1", now.Add(-time.Hour))
	next := int64(uplink.VODChannel(100_000_008))
	l.rep.Sessions = []uplink.ReportSession{other, last}
	if limited, old := e.overLimit(1, home, next, 2, now); !limited || len(old) != 0 {
		t.Fatal("a running title is cut", limited, old)
	}
	last.Idle = true
	l.rep.Sessions = []uplink.ReportSession{other, last}
	if limited, old := e.overLimit(1, home, next, 2, now); limited || len(old) != 1 || old[0].sid != "last" {
		t.Fatal(limited, old)
	}
	other.Idle = true // paused: what was started last is what the viewer left
	l.rep.Sessions = []uplink.ReportSession{other, last}
	if _, old := e.overLimit(1, home, next, 2, now); len(old) != 1 || old[0].sid != "last" {
		t.Fatal(old)
	}
	started := titleSession("next", 1, 100_000_008, "192.0.2.1", now)
	other.Idle, last.Idle = false, false
	l.rep.Sessions = []uplink.ReportSession{other, last, started}
	if d := e.reconnections(now, map[uint64]int{1: 2}); len(d) != 0 {
		t.Fatal("a running title is cut", d)
	}
	last.Idle = true
	l.rep.Sessions = []uplink.ReportSession{other, last, started}
	if d := e.reconnections(now, map[uint64]int{1: 2})[5]; len(d) != 1 || !d["last"] {
		t.Fatal(d)
	}
}

// One title is one connection for a few sessions only, and per address it
// plays from.
func TestTitleSessionsAreBounded(t *testing.T) {
	e, now := poolEngine(), time.Now()
	home, l := netip.MustParseAddr("192.0.2.1"), e.live[5]
	film := int64(uplink.VODChannel(100_000_007))
	for i := range 6 {
		l.rep.Sessions = append(l.rep.Sessions, titleSession("s"+strconv.Itoa(i), 1, 100_000_007, "192.0.2.1", now))
	}
	if n := e.LineConnections()[1]; n != 2 {
		t.Fatalf("%d connections", n)
	}
	if n := e.LineConnectionsElsewhere(1, "192.0.2.9"); n != 2 {
		t.Fatalf("%d connections from the panel", n)
	}
	if limited, _ := e.overLimit(1, home, film, 2, now); !limited {
		t.Fatal("a seventh session")
	}
	l.rep.Sessions = l.rep.Sessions[:2]
	l.rep.Sessions[0].Peer, l.rep.Sessions[1].Peer = "2001:db8::1", "2001:db8:1::1"
	if n := e.LineConnections()[1]; n != 2 {
		t.Fatalf("two addresses: %d connections", n)
	}
}
