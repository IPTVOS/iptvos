package streamlink

import (
	"context"
	"net/netip"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// house is line 1 with a rule, asked for from several addresses as playURL
// does, and a stream server that reports what plays.
type house struct {
	t    *testing.T
	e    *Engine
	now  time.Time
	max  int
	next uint64
}

func newHouse(t *testing.T, limit int, rule string) *house {
	e := poolEngine()
	e.snapshot = map[int64]lineInfo{1: {maxConn: limit, rule: rule}}
	e.closing, e.live[5].rep.Protocol = map[string]time.Time{}, idleProtocol
	if rule == store.ConnLongest {
		e.longest = 1
	}
	return &house{t: t, e: e, now: time.Now(), max: limit}
}

var (
	homeA  = netip.MustParseAddr("192.0.2.1")
	homeB  = netip.MustParseAddr("198.51.100.7")
	homeC  = netip.MustParseAddr("203.0.113.9")
	home6  = netip.MustParseAddr("2001:db8:1:2::10")
	home6b = netip.MustParseAddr("2001:db8:1:2:aaaa::1") // the same /64
	away6  = netip.MustParseAddr("2001:db8:1:3::10")
)

// ask is a request for channel ch from ip at the time h.now.
func (h *house) ask(ip netip.Addr, ch int64) bool {
	h.e.pruneTokens(h.now)
	if limited, _ := h.e.overLimit(1, ip, ch, h.max, h.now); limited {
		h.e.zapRefused(lineAt{1, ip}, uint64(ch), h.now)
		return false
	}
	h.next++
	h.e.tokens = append(h.e.tokens, issued{nonce: h.next, line: 1, ch: uint64(ch), lb: 5, ip: ip, at: h.now})
	h.e.takePlace(1, h.max, ip, ch, "", h.now)
	return true
}

// report: the server's next report. The tokens that were not ended are
// sessions now, the sessions that were ended are gone.
func (h *house) report() {
	l := h.e.live[5]
	keep := l.rep.Sessions[:0]
	for _, s := range l.rep.Sessions {
		if !h.e.ended(s.Session, h.now) {
			keep = append(keep, s)
		}
	}
	for _, t := range h.e.tokens {
		if t.line != 1 {
			continue
		}
		// a player that changes channels closes the one it had
		keep = slices.DeleteFunc(keep, func(s uplink.ReportSession) bool { return s.IP == t.ip.String() && s.Channel != t.ch && h.max == 1 })
		keep = append(keep, uplink.ReportSession{Session: "s" + strconv.FormatUint(t.nonce, 10), Line: 1, Channel: t.ch, IP: t.ip.String(), Started: t.at})
	}
	l.rep.Sessions, l.repAt, h.e.tokens = keep, h.now, nil
	h.e.noteWatching(5, h.now)
}

// at is the channels the address plays by the last report.
func (h *house) at(ip netip.Addr) []uint64 {
	var out []uint64
	for _, s := range h.e.live[5].rep.Sessions {
		if s.IP == ip.String() && !h.e.ended(s.Session, h.now) {
			out = append(out, s.Channel)
		}
	}
	slices.Sort(out)
	return out
}

func (h *house) pass(d time.Duration) {
	h.now = h.now.Add(d)
	h.e.live[5].repAt = h.now
}

// watch lets time pass with a report every half minute.
func (h *house) watch(d time.Duration) {
	h.report()
	for ; d > 0; d -= 30 * time.Second {
		h.pass(30 * time.Second)
		h.report()
	}
}

func (h *house) why(ip netip.Addr) string {
	n := h.e.limitWhy[lineAt{1, ip}]
	return n.why
}

// Without a rule, and with "refuse", another address is refused as it always
// was, and the viewer's own next channel takes the place of his last.
func TestRuleRefuse(t *testing.T) {
	for _, rule := range []string{"", store.ConnRefuse} {
		h := newHouse(t, 1, rule)
		if !h.ask(homeA, 1) {
			t.Fatal("the first viewer")
		}
		h.report()
		if h.ask(homeB, 2) || h.why(homeB) != "" {
			t.Fatal(rule, ": another address plays on a full line", h.why(homeB))
		}
		if !h.ask(homeA, 3) {
			t.Fatal(rule, ": the viewer's next channel")
		}
		h.report()
		if got := h.at(homeA); !slices.Equal(got, []uint64{3}) {
			t.Fatal(rule, got)
		}
	}
}

// "newest": the connection opened first ends, whoever has it; the one that
// lost it cannot take it back at once.
func TestRuleNewest(t *testing.T) {
	h := newHouse(t, 2, store.ConnNewest)
	h.ask(homeA, 1)
	h.report()
	h.pass(time.Minute)
	h.ask(homeB, 2)
	h.report()
	h.pass(time.Minute)
	if !h.ask(homeC, 3) {
		t.Fatal("the newest is refused")
	}
	h.report()
	if len(h.at(homeA)) != 0 || len(h.at(homeB)) != 1 || len(h.at(homeC)) != 1 {
		t.Fatal("the oldest connection goes on, or another one ended", h.at(homeA), h.at(homeB), h.at(homeC))
	}
	if h.ask(homeA, 1) || h.why(homeA) != LimitTaken {
		t.Fatal("the address that lost its connection takes one back at once", h.why(homeA))
	}
	// a connection that is free it gets
	h.e.live[5].rep.Sessions = slices.DeleteFunc(h.e.live[5].rep.Sessions, func(s uplink.ReportSession) bool { return s.IP == homeB.String() })
	if !h.ask(homeA, 1) {
		t.Fatal("a free connection is refused to it")
	}
}

// "longest": what ends is the address that has watched for the longest time,
// not the one whose channel was opened first.
func TestRuleLongest(t *testing.T) {
	for rule, loser := range map[string]netip.Addr{store.ConnLongest: homeA, store.ConnNewest: homeB} {
		h := newHouse(t, 2, rule)
		h.ask(homeA, 1) // A watches from the start …
		h.watch(time.Hour)
		h.ask(homeB, 2)
		h.watch(30 * time.Minute)
		h.ask(homeA, 4) // … and changed the channel a minute ago
		h.e.live[5].rep.Sessions = slices.DeleteFunc(h.e.live[5].rep.Sessions, func(s uplink.ReportSession) bool { return s.Channel == 1 })
		h.watch(time.Minute)
		if !h.ask(homeC, 3) {
			t.Fatal(rule, ": the new viewer is refused")
		}
		h.report()
		if len(h.at(loser)) != 0 || len(h.at(homeA))+len(h.at(homeB)) != 1 {
			t.Fatal(rule, ": the wrong one ended", h.at(homeA), h.at(homeB))
		}
	}
}

// "home": one home at a time. An IPv6 home is its /64.
func TestRuleHome(t *testing.T) {
	h := newHouse(t, 3, store.ConnHome)
	if !h.ask(home6, 1) {
		t.Fatal("the first viewer")
	}
	h.report()
	if !h.ask(home6b, 2) {
		t.Fatal("another device of the home (the same /64) is refused")
	}
	h.report()
	for _, ip := range []netip.Addr{away6, homeB} {
		if h.ask(ip, 3) || h.why(ip) != LimitHome {
			t.Fatal("another home plays", ip, h.why(ip))
		}
	}
	if got := len(h.at(home6)) + len(h.at(home6b)); got != 2 {
		t.Fatal("the home lost a connection", got)
	}
	// nobody is there any more: the next home may come
	for i := range h.e.live[5].rep.Sessions {
		h.e.live[5].rep.Sessions[i].Idle = true
	}
	if !h.ask(homeB, 3) {
		t.Fatal("a home whose viewers have left keeps the line")
	}
	h.report()
	if got := len(h.at(home6)) + len(h.at(home6b)); got != 0 {
		t.Fatal("what the first home left goes on", got)
	}
}

// A session that its stream server saw from the other address family than
// the panel did belongs to both homes.
func TestRuleHomePeer(t *testing.T) {
	h := newHouse(t, 2, store.ConnHome)
	h.ask(home6, 1)
	h.report()
	h.e.live[5].rep.Sessions[0].Peer = homeA.String()
	if !h.ask(homeA, 2) {
		t.Fatal("the home's IPv4 address is taken for another home")
	}
	if h.ask(homeB, 3) {
		t.Fatal("another home plays")
	}
}

// "home_move": another home plays, and what the first one played ends.
func TestRuleHomeMove(t *testing.T) {
	h := newHouse(t, 3, store.ConnHomeMove)
	h.ask(homeA, 1)
	h.ask(homeA, 2)
	h.report()
	if !h.ask(homeB, 3) {
		t.Fatal("the second home is refused")
	}
	h.report()
	if len(h.at(homeA)) != 0 || len(h.at(homeB)) != 1 {
		t.Fatal("the first home goes on", h.at(homeA), h.at(homeB))
	}
	if h.ask(homeA, 1) || h.why(homeA) != LimitTaken {
		t.Fatal("the first home takes the line back at once", h.why(homeA))
	}
	if !h.ask(homeB, 4) {
		t.Fatal("a second device of the new home")
	}
}

// Two players that open their channel again by themselves whenever it ends
// or is refused do not end each other in a circle: the one that came last
// stays, whatever the other one does, and changes channels as fast as ever.
// The other one gets its connection when it has been quiet for a while.
func TestRuleStubbornPlayers(t *testing.T) {
	for _, rule := range []string{store.ConnNewest, store.ConnLongest, store.ConnHomeMove} {
		for _, every := range []time.Duration{200 * time.Millisecond, time.Second, 7 * time.Second, 25 * time.Second} {
			h := newHouse(t, 1, rule)
			players := []netip.Addr{homeA, homeB}
			ch := map[netip.Addr]int64{homeA: 1, homeB: 2}
			takeovers, refused := 0, map[netip.Addr]int{}
			last := map[netip.Addr]time.Time{}
			// both start in the same moment, then each asks again whenever it has no picture
			start := h.now
			for h.now.Sub(start) < 10*time.Minute {
				for _, p := range players {
					if len(h.at(p)) > 0 || h.now.Sub(last[p]) < every && !last[p].IsZero() {
						continue
					}
					last[p] = h.now
					other := players[0]
					if other == p {
						other = players[1]
					}
					had := len(h.at(other)) > 0 || slices.ContainsFunc(h.e.tokens, func(t issued) bool { return t.ip == other })
					if !h.ask(p, ch[p]) {
						refused[p]++
						if h.why(p) != LimitTaken {
							t.Fatalf("%s: refused without a reason for the player: %q", rule, h.why(p))
						}
					} else if had {
						takeovers++
					}
				}
				h.pass(100 * time.Millisecond)
				if h.now.Sub(start)%(5*time.Second) < 100*time.Millisecond {
					h.report()
				}
			}
			// the second one took the line once; after that nobody lost a picture
			if takeovers != 1 {
				t.Fatalf("%s, asking every %s: %d takeovers in ten minutes, want 1 (refused %v)", rule, every, takeovers, refused)
			}
			winner, loser := homeB, homeA
			if len(h.at(winner)) == 0 {
				t.Fatalf("%s: the player that came last has no picture", rule)
			}
			// the winner changes channels while the other one keeps asking
			for i := range int64(20) {
				h.ask(loser, ch[loser])
				if !h.ask(winner, 10+i) {
					t.Fatalf("%s: the viewer's own next channel is refused", rule)
				}
				h.pass(300 * time.Millisecond)
				h.report()
				if got := h.at(winner); !slices.Equal(got, []uint64{uint64(10 + i)}) {
					t.Fatalf("%s: after a change of channels the viewer plays %v", rule, got)
				}
				if len(h.at(loser)) != 0 {
					t.Fatalf("%s: the other player got in", rule)
				}
			}
			// quiet for a while, a viewer there gets the line
			h.pass(oustHold + time.Second)
			if !h.ask(loser, ch[loser]) {
				t.Fatalf("%s: after a quiet time the line is still refused", rule)
			}
		}
	}
}

// The server a line prefers comes first when it can take the viewer, and
// never leaves him without one.
func TestLinePrefersServer(t *testing.T) {
	e := preferRig(t, 3)
	e.snapshot = map[int64]lineInfo{7: {prefer: 3}, 8: {prefer: 9}}
	check := func(what string, line int64, ip, want string) {
		t.Helper()
		if got := goes(t, e, line, ip); got != want {
			t.Errorf("%s: servers %s, want %s", what, got, want)
		}
	}
	// a viewer of the line on server 1, and why he is not on its server
	e.live[1].rep.Sessions = []uplink.ReportSession{{Session: "s", Line: 7, Channel: 1, IP: viewerLAN, Started: time.Now()}}
	why := func(what, want string) {
		t.Helper()
		if got := e.sessions(time.Now()); len(got) == 0 || got[len(got)-1].Session != "s" && got[0].Session != "s" {
			t.Fatalf("%s: sessions %+v", what, got)
		} else {
			for _, g := range got {
				if g.Session == "s" && g.NotPreferred != want {
					t.Errorf("%s: not on its server because %q, want %q", what, g.NotPreferred, want)
				}
			}
		}
	}
	check("its server", 7, viewerLAN, "3 3")
	why("it had room", "room")
	check("a line without one: in turn", 6, viewerLAN, "1 2")
	check("a server that is gone", 8, viewerLAN, "3 1")
	e.full(3, true)
	check("full", 7, viewerLAN, "2 1")
	e.full(3, false)
	e.live[3].connected = false
	check("away", 7, viewerLAN, "2 1")
	why("away", "away")
	e.live[3].connected = true
	s := e.servers[3]
	s.Drain = true
	e.servers[3] = s
	check("drained", 7, viewerLAN, "2 1")
	why("drained", "away")
	s.Drain = false
	e.servers[3] = s
	e.live[3].carry = map[string]bool{}
	check("it does not carry the channel", 7, viewerLAN, "2 1")
	why("it does not carry the channel", "channel")
	e.live[3].carry = map[string]bool{"c1": true}
	e.rule(3, PreferOnly, nil, "DE")
	check("its own rule keeps the viewer out", 7, viewerTR, "1 2")
	check("… and lets this one in", 7, viewerDE, "3 3")
	e.rule(3, PreferFirst, nil, "DE")
	check("a server that prefers others takes the line's viewer", 7, viewerTR, "3 3")
}

// The connections the panel holds itself (titles it passes on) follow the
// rule too.
func TestRulePanelConnections(t *testing.T) {
	type ended struct {
		line int64
		ip   string
	}
	rig := func(rule string, limit int, held ...string) (*house, *[]ended) {
		h := newHouse(t, limit, rule)
		var gone []ended
		h.e.panelConns = func(context.Context, int64, string) int { t.Fatal("the count without a rule was asked"); return 0 }
		h.e.panelAddrs = func(context.Context, int64) []string { return held }
		h.e.panelEnd = func(_ context.Context, line int64, ip string) {
			gone = append(gone, ended{line, ip})
			held = slices.DeleteFunc(held, func(s string) bool { return s == ip })
		}
		return h, &gone
	}
	ctx := context.Background()

	// newest: the panel's connection alone fills the line and ends
	h, gone := rig(store.ConnNewest, 1, homeA.String())
	if n := h.e.panelConnections(ctx, 1, 1, homeB.String()); n != 0 || len(*gone) != 1 || (*gone)[0] != (ended{1, homeA.String()}) {
		t.Fatal("newest", n, *gone)
	}
	if n := h.e.PanelPlace(ctx, 1, 1, homeA.String()); n != 1 {
		t.Fatal("nothing plays any more, and the first address gets no place", n)
	}
	// … and the address that lost it does not take another one's back
	h.ask(homeB, 2)
	h.report()
	if n := h.e.PanelPlace(ctx, 1, 1, homeA.String()); n != 0 || h.e.LimitReason(1, homeA.String()) != LimitTaken {
		t.Fatal("it took the line back at once", n, h.e.LimitReason(1, homeA.String()))
	}

	// home: a title the panel passes on in another home refuses, one in the same home counts
	h, gone = rig(store.ConnHome, 3, home6.String())
	if n := h.e.panelConnections(ctx, 1, 3, homeB.String()); n != 3 || len(*gone) != 0 || h.e.LimitReason(1, homeB.String()) != LimitHome {
		t.Fatal("home", n, *gone)
	}
	if n := h.e.panelConnections(ctx, 1, 3, home6b.String()); n != 1 {
		t.Fatal("the same home", n)
	}

	// home_move: it ends
	h, gone = rig(store.ConnHomeMove, 3, homeA.String(), homeA.String(), homeB.String())
	if n := h.e.panelConnections(ctx, 1, 3, homeC.String()); n != 0 || len(*gone) != 2 {
		t.Fatal("home_move", n, *gone)
	}

	// a title the panel is about to pass on: the stream servers' connections
	// of another home end for it, and the place is the panel's
	h, _ = rig(store.ConnHomeMove, 2)
	h.ask(homeA, 1)
	h.report()
	if n := h.e.PanelPlace(ctx, 1, 2, homeB.String()); n != 2 || !h.e.ended(h.e.live[5].rep.Sessions[0].Session, h.now) {
		t.Fatal("PanelPlace", n)
	}
	// without a rule the count is as before
	h = newHouse(t, 2, "")
	h.ask(homeA, 1)
	h.report()
	if n := h.e.PanelPlace(ctx, 1, 2, homeB.String()); n != 1 {
		t.Fatal("without a rule", n)
	}
}
