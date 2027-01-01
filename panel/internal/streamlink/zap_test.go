package streamlink

import (
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// zapper is a line at one address whose channels are asked for as playURL
// does.
type zapper struct {
	t    *testing.T
	e    *Engine
	now  time.Time
	max  int
	next uint64
}

func newZapper(t *testing.T, limit int) *zapper {
	e := poolEngine()
	e.snapshot = map[int64]lineInfo{1: {maxConn: limit}}
	e.closing, e.live[5].rep.Protocol = map[string]time.Time{}, idleProtocol
	return &zapper{t: t, e: e, now: time.Now(), max: limit}
}

var zapHome = netip.MustParseAddr("192.0.2.1")

// ask is a request for channel ch at the time z.now.
func (z *zapper) ask(ch int64) bool { return z.askBy("", ch) }

func (z *zapper) askBy(agent string, ch int64) bool {
	if limited, _ := z.e.overLimit(1, zapHome, ch, z.max, z.now); limited {
		z.e.zapRefused(lineAt{1, zapHome}, uint64(ch), z.now)
		return false
	}
	z.next++
	z.e.tokens = append(z.e.tokens, issued{nonce: z.next, line: 1, ch: uint64(ch), lb: 5, ip: zapHome, at: z.now})
	z.e.takePlace(1, z.max, zapHome, ch, agent, z.now)
	return true
}

// plays reports sessions of these channels, quiet for as long.
func (z *zapper) plays(quiet map[uint64]time.Duration) {
	l := z.e.live[5]
	l.rep.Sessions, l.repAt = nil, z.now
	for ch, q := range quiet {
		l.rep.Sessions = append(l.rep.Sessions, uplink.ReportSession{Session: "s" + string(rune('0'+ch)), Line: 1, Channel: ch, IP: zapHome.String(),
			Started: z.now.Add(-time.Hour), QuietMS: q.Milliseconds() + 1, Idle: q > 30*time.Second})
	}
	z.e.tokens = nil
}

func (z *zapper) ended(ch string) bool { return z.e.ended("s"+ch, z.now) }

// One connection: the next channel ends the last one at once, also when no
// report shows that one yet.
func TestZapWithOneConnection(t *testing.T) {
	z := newZapper(t, 1)
	z.plays(map[uint64]time.Duration{1: time.Second})
	for _, ch := range []int64{2, 3, 4, 5} {
		if !z.ask(ch) {
			t.Fatal("refused", ch)
		}
		if len(z.e.tokens) != 1 || z.e.tokens[0].ch != uint64(ch) {
			t.Fatal("the channels passed on the way still count", z.e.tokens)
		}
		z.now = z.now.Add(300 * time.Millisecond)
	}
	if !z.ended("1") {
		t.Fatal("the first channel goes on")
	}
	if limited, _ := z.e.overLimit(1, netip.MustParseAddr("192.0.2.2"), 6, 1, z.now); !limited {
		t.Fatal("another address")
	}
}

// Two players that open their channels again by themselves do not end each
// other for ever: the one that came last stays.
func TestZapDoesNotBounce(t *testing.T) {
	z := newZapper(t, 1)
	refused := map[int64]int{}
	for i := range 60 {
		ch := int64(i%2 + 1)
		if !z.ask(ch) {
			refused[ch]++
		}
		z.now = z.now.Add(2 * time.Second)
		z.e.live[5].repAt = z.now
		if n := len(z.e.tokens); n > 0 { // the server reports what plays
			ch := z.e.tokens[n-1].ch
			z.e.kicked = nil
			z.plays(map[uint64]time.Duration{ch: 0})
		}
	}
	if len(refused) != 1 || refused[1]+refused[2] < 20 {
		t.Fatal(refused)
	}
	if !z.ask(7) {
		t.Fatal("another channel is refused")
	}
}

// Several connections: a channel somebody else watches goes on, the next
// one plays at once, and what was left goes when the reports show it.
func TestZapWithSeveralConnections(t *testing.T) {
	z := newZapper(t, 2)
	z.plays(map[uint64]time.Duration{1: time.Second, 2: 4 * time.Second})
	if !z.ask(3) || z.ended("1") || z.ended("2") {
		t.Fatal("the next channel")
	}
	z.now = z.now.Add(2 * time.Second)
	if !z.ask(4) || z.ended("1") || z.ended("2") {
		t.Fatal("the one after")
	}
	// on and on: what was opened last is what was left
	for _, ch := range []int64{5, 6} {
		z.now = z.now.Add(time.Second)
		if !z.ask(ch) || z.ended("1") || z.ended("2") {
			t.Fatal(ch, z.e.tokens)
		}
	}
	if len(z.e.tokens) != 2 {
		t.Fatal(z.e.tokens)
	}
	// the reports show that nobody plays channel 1 any more
	z.now = z.now.Add(10 * time.Second)
	z.plays(map[uint64]time.Duration{1: 21 * time.Second, 2: 5 * time.Second, 6: time.Second})
	if !z.ask(7) || !z.ended("1") || z.ended("2") || z.ended("6") {
		t.Fatal("the quiet one stays")
	}
}

// Two devices behind one address change channels at the same time: each ends
// what it left itself, not what the other one just opened.
func TestZapOfTwoDevicesAtOnce(t *testing.T) {
	z := newZapper(t, 2)
	z.plays(map[uint64]time.Duration{1: time.Second, 2: time.Second})
	for i, ch := range []int64{3, 4, 5, 6, 7} {
		z.now = z.now.Add(700 * time.Millisecond)
		if !z.askBy([]string{"tv", "phone"}[i%2], ch) {
			t.Fatal("refused", ch)
		}
		other := uint64(ch - 1) // the other device's
		if other > 2 && !slices.ContainsFunc(z.e.tokens, func(i issued) bool { return i.ch == other }) {
			t.Fatalf("channel %d ended %d of the other device", ch, other)
		}
	}
}

// Nobody is closed before the reports after the panel's start can show who
// was just changing channels.
func TestReconcileWaitsAfterTheStart(t *testing.T) {
	z := newZapper(t, 2)
	z.e.closeFrom = z.now.Add(zapGrace)
	z.e.hub = &uplink.Hub{}
	watch := map[uint64]time.Duration{1: time.Second, 2: time.Second, 3: time.Second}
	z.plays(watch)
	z.e.reconcile(z.now)
	if len(z.e.closing) != 0 || !z.e.reconcileAt.Equal(z.e.closeFrom) {
		t.Fatal("closed at once", z.e.closing)
	}
	z.now = z.e.closeFrom
	z.plays(watch)
	z.e.reconcile(z.now)
	if len(z.e.closing) != 1 {
		t.Fatal("one device too many goes on", z.e.closing)
	}
}

// One device too many plays only for a while, and not again at once.
func TestZapIsNoExtraConnection(t *testing.T) {
	z := newZapper(t, 2)
	watch := map[uint64]time.Duration{1: time.Second, 2: time.Second}
	z.plays(watch)
	if !z.ask(3) {
		t.Fatal("refused")
	}
	w := lineAt{1, zapHome}
	watch[3] = time.Second
	z.now = z.now.Add(10 * time.Second)
	z.plays(watch)
	z.e.live[5].rep.Sessions = sessionsNewest(z.e.live[5].rep.Sessions, 3, z.now)
	if spare, _ := z.e.zapSpare(z.now); spare[1] != zapOver || z.e.zapsEnded(z.now) {
		t.Fatal("over its limit too soon", spare)
	}
	z.now = z.now.Add(zapGrace)
	z.e.live[5].repAt = z.now
	if !z.e.zapsEnded(z.now) {
		t.Fatal("it goes on")
	}
	z.e.hub = &uplink.Hub{}
	z.e.reconcile(z.now)
	z.e.hub = nil
	if len(z.e.closing) != 1 || z.e.closing["s3"].IsZero() {
		t.Fatal(z.e.closing)
	}
	delete(watch, 3)
	z.now = z.now.Add(10 * time.Second)
	z.plays(watch)
	if !z.now.Before(z.e.zaps[w].barred) || z.ask(3) {
		t.Fatal("again at once")
	}
	z.now = z.now.Add(zapBar + time.Second)
	z.plays(watch)
	if !z.ask(3) {
		t.Fatal("refused for good")
	}
}

func sessionsNewest(list []uplink.ReportSession, ch uint64, now time.Time) []uplink.ReportSession {
	for i := range list {
		if list[i].Channel == ch {
			list[i].Started = now
		}
	}
	return list
}

// A server that does not say which channels were left gets nobody over the
// limit.
func TestZapOnAnOldServer(t *testing.T) {
	z := newZapper(t, 2)
	z.plays(map[uint64]time.Duration{1: 0, 2: 0})
	z.e.live[5].rep.Protocol = idleProtocol - 1
	if z.ask(3) {
		t.Fatal("over the limit without an end")
	}
}

// What was left stays in the reports for longer than the grace: it goes, and
// not the channel that is watched.
func TestZapGraceEndsWhatWasLeft(t *testing.T) {
	z := newZapper(t, 2)
	z.plays(map[uint64]time.Duration{1: time.Second, 2: time.Second})
	if !z.ask(3) {
		t.Fatal("refused")
	}
	z.now = z.now.Add(zapGrace + time.Second)
	z.plays(map[uint64]time.Duration{1: zapGrace, 2: time.Second, 3: time.Second})
	z.e.live[5].rep.Sessions = sessionsNewest(z.e.live[5].rep.Sessions, 3, z.now)
	z.e.reconcile(z.now) // no server is connected: the close is not sent, and tried again
	if len(z.e.closing) != 0 || z.now.Before(z.e.zaps[lineAt{1, zapHome}].barred) {
		t.Fatal("a watched channel ends", z.e.closing)
	}
}

// A household that changes channels takes no connection from another address.
func TestZapLeavesOtherAddressesTheirs(t *testing.T) {
	z := newZapper(t, 2)
	z.plays(map[uint64]time.Duration{1: time.Second, 2: time.Second})
	away := netip.MustParseAddr("192.0.2.2")
	for i := range z.e.live[5].rep.Sessions {
		if s := &z.e.live[5].rep.Sessions[i]; s.Channel == 2 {
			s.IP = away.String()
		}
	}
	if !z.ask(3) {
		t.Fatal("refused")
	}
	for _, ch := range []int64{2, 4} {
		if limited, _ := z.e.overLimit(1, away, ch, 2, z.now); limited {
			t.Fatal("the other address is refused", ch)
		}
	}
	if limited, _ := z.e.overLimit(1, netip.MustParseAddr("192.0.2.3"), 5, 2, z.now); !limited {
		t.Fatal("a third address")
	}
}

// playedFor lets the reports of a household run for a while: want is what its
// devices watch; other sessions grow quiet.
func (z *zapper) playedFor(d time.Duration, quiet map[uint64]time.Duration, want ...uint64) {
	z.now = z.now.Add(d)
	for ch := range quiet {
		quiet[ch] += d
	}
	for _, ch := range want {
		quiet[ch] = time.Second
	}
	newest := want[len(want)-1]
	z.plays(quiet)
	z.e.live[5].rep.Sessions = sessionsNewest(z.e.live[5].rep.Sessions, newest, z.now)
	if z.e.zapsEnded(z.now) {
		z.e.hub = &uplink.Hub{}
		z.e.reconcile(z.now)
		z.e.hub = nil
	}
}

// A device too many has an end, also when it changes channels.
func TestZapGraceHasAnEnd(t *testing.T) {
	for _, same := range []bool{true, false} {
		z := newZapper(t, 2)
		quiet := map[uint64]time.Duration{1: 0, 2: 0}
		z.plays(quiet)
		for i := uint64(0); ; i++ {
			ch := uint64(3)
			if !same {
				ch += i
			}
			if !z.ask(int64(ch)) {
				break
			}
			if i > 3 {
				t.Fatal("it goes on", same)
			}
			z.playedFor(zapGrace+time.Second, quiet, 1, 2, ch)
			if len(z.e.closing) != 1 {
				t.Fatal("it plays on", same)
			}
		}
	}
}

// Somebody who goes through the channels for a long time beside another set
// is never cut.
func TestZapForALongTime(t *testing.T) {
	for _, every := range []time.Duration{3, 8, 12, 15, 20, 30, 45} {
		z := newZapper(t, 2)
		quiet := map[uint64]time.Duration{1: 0, 2: 0}
		z.plays(quiet)
		for i := range 60 {
			ch := uint64(3 + i%20)
			if !z.ask(int64(ch)) {
				t.Fatal("refused", every, i)
			}
			if z.ended("1") {
				t.Fatal("the other set is cut", every, i)
			}
			for c := range quiet {
				if z.e.ended("s"+string(rune('0'+c)), z.now) || quiet[c] > time.Minute {
					delete(quiet, c)
				}
			}
			z.playedFor(every*time.Second, quiet, 1, ch)
			if len(z.e.closing) != 0 {
				t.Fatal("a watched channel is cut", every, i, z.e.closing)
			}
		}
	}
}

// The household with a device too many loses it, not another address.
func TestZapGraceEndsAtItsAddress(t *testing.T) {
	z := newZapper(t, 2)
	away := func() {
		for i := range z.e.live[5].rep.Sessions {
			if s := &z.e.live[5].rep.Sessions[i]; s.Channel == 2 {
				s.IP, s.Started = "192.0.2.2", z.now // it came back last
			}
		}
	}
	all := map[uint64]time.Duration{1: 0, 2: 0}
	z.plays(all)
	away()
	if !z.ask(3) {
		t.Fatal("refused")
	}
	z.now = z.now.Add(zapGrace + time.Second)
	all[3] = 0
	z.plays(all)
	away()
	z.e.live[5].rep.Sessions = sessionsNewest(z.e.live[5].rep.Sessions, 3, z.now.Add(-zapGrace))
	z.e.hub = &uplink.Hub{}
	z.e.reconcile(z.now)
	if len(z.e.closing) != 1 || z.e.closing["s3"].IsZero() {
		t.Fatal(z.e.closing)
	}
}

// Also while another address of the line changes channels.
func TestZapGracesAtTwoAddresses(t *testing.T) {
	away := netip.MustParseAddr("192.0.2.2")
	for _, reported := range []bool{true, false} { // whether the other one's new channel is in a report
		z := newZapper(t, 2)
		plays := func(quiet map[uint64]time.Duration) {
			z.plays(quiet)
			for i := range z.e.live[5].rep.Sessions {
				if s := &z.e.live[5].rep.Sessions[i]; s.Channel == 2 || s.Channel == 4 {
					s.IP, s.Started = away.String(), z.now
				} else if s.Channel == 3 {
					s.Started = z.now.Add(-time.Minute)
				}
			}
		}
		plays(map[uint64]time.Duration{1: 0, 2: 0})
		if !z.ask(3) {
			t.Fatal("refused")
		}
		z.now = z.now.Add(zapGrace - 5*time.Second)
		plays(map[uint64]time.Duration{1: 0, 2: 0, 3: 0})
		if limited, _ := z.e.overLimit(1, away, 4, 2, z.now); limited {
			t.Fatal("the other address is refused")
		}
		z.e.takePlace(1, 2, away, 4, "", z.now)
		z.now = z.now.Add(6 * time.Second)
		if now := map[uint64]time.Duration{1: 0, 2: 5 * time.Second, 3: 0}; reported {
			now[4] = 0
			plays(now)
		} else {
			plays(now)
		}
		z.e.hub = &uplink.Hub{}
		z.e.reconcile(z.now)
		if len(z.e.closing) != 1 || z.e.closing["s3"].IsZero() {
			t.Fatal(reported, z.e.closing)
		}
	}
}

// Within its limit again, an address holds no place over it.
func TestZapGraceIsOverWithTheSurplus(t *testing.T) {
	z := newZapper(t, 2)
	z.plays(map[uint64]time.Duration{1: 0, 2: 0})
	z.ask(3)
	z.now = z.now.Add(6 * time.Second)
	z.plays(map[uint64]time.Duration{1: 31 * time.Second, 2: 0, 3: 31 * time.Second})
	if !z.ask(4) {
		t.Fatal("refused")
	}
	if limited, _ := z.e.overLimit(1, netip.MustParseAddr("192.0.2.2"), 5, 2, z.now); !limited {
		t.Fatal("a third connection")
	}
}

// Nothing ends for a channel that cannot start: every connection of its
// provider is watched. One that nobody else watches is found.
func TestFreeableConnection(t *testing.T) {
	z := newZapper(t, 1)
	e, l := z.e, z.e.live[5]
	e.hub, l.rep.Protocol = &uplink.Hub{}, zapProtocol
	e.pools[1].accounts = e.pools[1].accounts[:1]
	e.slots[slotKey{5, "c1/1"}] = &poolSlot{ch: "c1", prov: 1, at: z.now}
	z.plays(map[uint64]time.Duration{2: time.Second})
	l.rep.ChannelStates = []uplink.ChannelState{{ID: "c1", Viewers: 1}, {ID: "c2", Viewers: 1}}
	free := func() []idleChannel {
		old, ok := e.leaves(lineAt{1, zapHome}, 1, 3, "", z.now)
		if !ok {
			t.Fatal("no place")
		}
		return e.freeable(3, old, z.now)
	}
	if list := free(); len(list) != 0 || z.ended("2") {
		t.Fatal("a watched channel", list)
	}
	l.rep.ChannelStates[0].Viewers = 0
	if list := free(); len(list) != 1 || list[0].ch != "c1" || list[0].own {
		t.Fatal(list)
	}
	z.plays(map[uint64]time.Duration{1: time.Second})
	l.rep.ChannelStates[0].Viewers = 1 // the viewer's own
	if list := free(); len(list) != 1 || !list[0].own {
		t.Fatal(list)
	}
	l.rep.ChannelStates[0].Viewers = 2 // and another server's relay
	if list := free(); len(list) != 0 {
		t.Fatal("a relayed channel", list)
	}
	// asked for just now, and somebody else watches it
	l.rep.Sessions = nil
	l.rep.ChannelStates[0].Viewers = 1
	e.tokens = []issued{{nonce: 9, line: 1, ch: 1, lb: 5, ip: zapHome, at: z.now}}
	if list := free(); len(list) != 0 {
		t.Fatal("somebody else's channel", list)
	}
	l.rep.ChannelStates[0].Viewers = 0
	if list := free(); len(list) != 1 || !list[0].own {
		t.Fatal(list)
	}
}
