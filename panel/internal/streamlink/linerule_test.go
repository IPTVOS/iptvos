package streamlink

import (
	"context"
	"net/netip"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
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
	// what a player left: closed (MPEG-TS: the connection is gone with the
	// next report) or quiet since (HLS: it asks no more)
	closed map[string]bool
	quiet  map[string]time.Time
}

func newHouse(t *testing.T, limit int, rule string) *house {
	e := poolEngine()
	e.snapshot = map[int64]lineInfo{1: {maxConn: limit, rule: rule}}
	e.closing, e.live[5].rep.Protocol = map[string]time.Time{}, idleProtocol
	if rule != "" && rule != store.ConnRefuse {
		e.ruled.Store(1)
	}
	return &house{t: t, e: e, now: time.Now(), max: limit, closed: map[string]bool{}, quiet: map[string]time.Time{}}
}

var (
	homeA  = netip.MustParseAddr("192.0.2.1")
	homeB  = netip.MustParseAddr("198.51.100.7")
	homeC  = netip.MustParseAddr("203.0.113.9")
	home6  = netip.MustParseAddr("2001:db8:1:2::10")
	home6b = netip.MustParseAddr("2001:db8:1:2:aaaa::1") // the same /64
	away6  = netip.MustParseAddr("2001:db8:1:3::10")
)

var takeoverRules = []string{store.ConnNewest, store.ConnLongest, store.ConnHomeMove}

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

// sid is the session of the last request that was let in.
func (h *house) sid() string { return "s" + strconv.FormatUint(h.next, 10) }

// report: the server's next report. The tokens that were not ended are
// sessions now, the sessions that were ended or closed are gone.
func (h *house) report() {
	l := h.e.live[5]
	keep := l.rep.Sessions[:0]
	for _, s := range l.rep.Sessions {
		if h.e.ended(s.Session, h.now) || h.closed[s.Session] {
			continue
		}
		if since, ok := h.quiet[s.Session]; ok {
			if h.now.Sub(since) > 30*time.Second { // the server drops an HLS session nobody asks for
				continue
			}
			if s.Idle = isTitle(s.Channel); !s.Idle {
				s.QuietMS = max(1, h.now.Sub(since).Milliseconds())
				s.Away = s.QuietMS > uplink.AwayAfter(6).Milliseconds()
			}
		}
		keep = append(keep, s)
	}
	for _, t := range h.e.tokens {
		if t.line != 1 {
			continue
		}
		// a player that changes channels closes the one it had
		keep = slices.DeleteFunc(keep, func(s uplink.ReportSession) bool { return s.IP == t.ip.String() && s.Channel != t.ch && h.max == 1 })
		if sid := "s" + strconv.FormatUint(t.nonce, 10); !h.closed[sid] {
			keep = append(keep, uplink.ReportSession{Session: sid, Line: 1, Channel: t.ch, IP: t.ip.String(), Started: t.at})
		}
	}
	l.rep.Sessions, l.repAt, h.e.tokens = keep, h.now, nil
	h.e.noteReport(5, h.now)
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

// plays: the session is in the last report and was not ended.
func (h *house) plays(sid string) bool {
	return slices.ContainsFunc(h.e.live[5].rep.Sessions, func(s uplink.ReportSession) bool {
		return s.Session == sid && !h.e.ended(sid, h.now)
	})
}

// stop: the viewers at ip switch off.
func (h *house) stop(ip netip.Addr) {
	l := h.e.live[5]
	l.rep.Sessions = slices.DeleteFunc(l.rep.Sessions, func(s uplink.ReportSession) bool { return s.IP == ip.String() })
	h.e.tokens = slices.DeleteFunc(h.e.tokens, func(t issued) bool { return t.ip == ip })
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

// hold: the panel itself holds these connections of the line, as read for
// the next request of the viewer at ip.
func (h *house) hold(ip netip.Addr, conns ...PanelHeld) {
	note := heldNote{at: h.now}
	for _, c := range conns {
		if c.IP == ip.String() {
			note.here = true
		} else {
			note.others = append(note.others, c)
		}
	}
	h.e.held = map[lineAt]heldNote{{1, ip}: note}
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
// lost it takes none back while the others watch.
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
		t.Fatal("the address that lost its connection takes one back", h.why(homeA))
	}
	// a connection that is free it gets at once
	h.stop(homeB)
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
	if h.ask(away6, 3) || h.why(away6) != LimitHome {
		t.Fatal("another home plays", h.why(away6))
	}
	if got := len(h.at(home6)) + len(h.at(home6b)); got != 2 {
		t.Fatal("the home lost a connection", got)
	}
	// the viewers of the home change channels as ever, also with a stranger on the line
	h.e.live[5].rep.Sessions = append(h.e.live[5].rep.Sessions, uplink.ReportSession{Session: "x", Line: 1, Channel: 9, IP: away6.String(), Started: h.now})
	h.pass(time.Minute)
	if !h.ask(home6, 5) {
		t.Fatal("the viewer's next channel is refused:", h.why(home6))
	}
	h.report()
	if !h.plays("x") {
		t.Fatal("a change of channels ended another viewer")
	}
	h.stop(away6)
	// nobody is there any more: the next home may come
	for i := range h.e.live[5].rep.Sessions {
		h.e.live[5].rep.Sessions[i].Idle = true
	}
	if !h.ask(homeB, 3) {
		t.Fatal("a home whose viewers have left keeps the line")
	}
	h.report()
	// (the channel its viewer changed away from a moment ago is left to end by itself)
	if got := len(h.at(home6)) + len(h.at(home6b)); got > 1 || slices.Contains(h.at(home6), 5) {
		t.Fatal("what the first home left goes on", got, h.at(home6), h.at(home6b), h.e.live[5].rep.Sessions)
	}
}

// One home with an IPv4 and an IPv6 address. While nothing says which two
// belong together they are taken for one home as long as a connection is
// free, and nobody ends for the other. Once the pair is known (a session its
// server saw from the other kind, or an app that asks the player API from
// one and plays from the other) a device that comes from both is one viewer.
func TestRuleHomeBothFamilies(t *testing.T) {
	for _, rule := range []string{store.ConnHome, store.ConnHomeMove} {
		// not known: generous while there is room, and nobody ends
		h := newHouse(t, 2, rule)
		h.ask(home6, 1)
		h.report()
		first := h.sid()
		if !h.ask(homeA, 2) {
			t.Fatal(rule, ": the other kind of address is refused with a connection free:", h.why(homeA))
		}
		h.report()
		// a third address, IPv4: another home than the IPv4 one for sure
		if got := h.ask(homeB, 3); got != (rule == store.ConnHomeMove) || !h.plays(first) {
			t.Fatal(rule, ": a third address on the full line:", got, h.plays(first))
		}
		// learned from a session the server saw from the other kind
		h = newHouse(t, 1, rule)
		h.ask(home6, 1)
		h.report()
		h.e.live[5].rep.Sessions[0].Peer = homeA.String()
		h.report()
		if !h.e.paired(1, homeA, home6b, h.now) {
			t.Fatal(rule, ": the pair was not learned")
		}
		// … the device changes channels from either address, on a line with one connection
		for i, ip := range []netip.Addr{homeA, home6, homeA, homeA, home6b, homeA} {
			if !h.ask(ip, int64(10+i)) {
				t.Fatalf("%s: change %d of the viewer's own channel from %s is refused: %q", rule, i, ip, h.why(ip))
			}
			h.pass(400 * time.Millisecond)
			if i%2 == 1 {
				h.report()
			}
		}
		// … and an IPv4 address that is not its own is another home
		h.report()
		want := map[string]string{store.ConnHome: LimitHome, store.ConnHomeMove: ""}[rule]
		if got := h.ask(homeB, 3); got != (rule == store.ConnHomeMove) || h.why(homeB) != want {
			t.Fatal(rule, ": another home:", got, h.why(homeB))
		}
		// learned from the player API
		h = newHouse(t, 1, rule)
		h.e.apiSeen = map[uint64]addrAt{1: {homeA, h.now}}
		h.pass(5 * time.Second)
		if !h.ask(home6, 1) || !h.e.paired(1, homeA, home6, h.now) {
			t.Fatal(rule, ": the app's two addresses were not taken for one home")
		}
		h = newHouse(t, 1, rule)
		h.e.apiSeen = map[uint64]addrAt{1: {homeA, h.now}}
		h.pass(pairWindow + time.Second)
		if h.ask(home6, 1); h.e.paired(1, homeA, home6, h.now) {
			t.Fatal(rule, ": two addresses far apart in time are one home")
		}
	}
	// the memory is bounded and ends
	h := newHouse(t, 1, store.ConnHome)
	for i := range 2 * pairMax {
		h.e.pair(1, netip.AddrFrom4([4]byte{192, 0, 2, byte(10 + i)}), home6, h.now.Add(time.Duration(i)*time.Second))
	}
	if n := len(h.e.pairs[1]); n != pairMax {
		t.Fatal("pairs of a line:", n)
	}
	h.e.pruneRules(h.now.Add(pairKeep + time.Minute))
	if len(h.e.pairs) != 0 {
		t.Fatal("old pairs are kept")
	}
	e := newHouse(t, 1, "").e
	if e.SeenAt(1, homeA.String()); len(e.apiSeen) != 0 {
		t.Fatal("a line without a rule is remembered")
	}
}

// A viewer who goes from Wi-Fi to mobile data with an HLS player is another
// home at once, and is not kept out by the session he left behind for longer
// than it takes to see that it is quiet.
func TestRuleHomeLeftBehind(t *testing.T) {
	for _, rule := range []string{store.ConnHome, store.ConnHomeMove} {
		h := newHouse(t, 1, rule)
		h.ask(homeA, 1)
		h.report()
		h.quiet[h.sid()] = h.now // the player asks no more
		h.pass(uplink.AwayAfter(6) + time.Second)
		h.report()
		if !h.ask(homeB, 1) {
			t.Fatal(rule, ": the viewer's own new network is refused:", h.why(homeB))
		}
		if _, kept := h.e.lostAt(lineAt{1, homeA}, h.now); kept {
			t.Fatal(rule, ": a home nobody watched in counts as one that lost its connection")
		}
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
		t.Fatal("the first home takes the line back", h.why(homeA))
	}
	if !h.ask(homeB, 4) {
		t.Fatal("a second device of the new home")
	}
}

// Two players that open their channel again by themselves whenever it ends
// or is refused do not end each other in turns, however long they wait
// between two tries: the one that came last stays and changes channels as
// fast as ever. The other one plays as soon as the first stops, and a person
// who comes back to it after a real pause gets the line.
func TestRuleStubbornPlayers(t *testing.T) {
	for _, rule := range takeoverRules {
		for _, every := range []time.Duration{time.Second, 5 * time.Second, 31 * time.Second, time.Minute, 5 * time.Minute, 10 * time.Minute} {
			h := newHouse(t, 1, rule)
			players := []netip.Addr{homeA, homeB}
			ch := map[netip.Addr]int64{homeA: 1, homeB: 2}
			takeovers, refused := 0, map[netip.Addr]int{}
			last := map[netip.Addr]time.Time{}
			// both start in the same moment, then each asks again whenever it has no picture
			start := h.now
			for h.now.Sub(start) < 2*time.Hour {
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
				h.pass(500 * time.Millisecond)
				if h.now.Sub(start)%(5*time.Second) < 500*time.Millisecond {
					h.report()
					h.e.pruneRules(h.now)
				}
			}
			// the second one took the line once; after that nobody lost a picture
			if takeovers != 1 {
				t.Fatalf("%s, asking every %s: %d takeovers in two hours, want 1 (refused %v)", rule, every, takeovers, refused)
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
			// the winner stops: the other one plays at once
			h.stop(winner)
			if !h.ask(loser, ch[loser]) {
				t.Fatalf("%s: the line is free and still refused: %q", rule, h.why(loser))
			}
			h.report()
			// the first one comes back and takes the line; its owner goes back to the
			// other device after a while: a person, not a retry
			if !h.ask(winner, 2) {
				t.Fatalf("%s: the device that never lost the line is refused", rule)
			}
			h.report()
			h.pass(retakeAfter - time.Minute)
			if h.ask(loser, ch[loser]) {
				t.Fatalf("%s: a retry after less than the pause takes the line", rule)
			}
			h.pass(retakeAfter + time.Second)
			if !h.ask(loser, ch[loser]) {
				t.Fatalf("%s: after a real pause the line is still refused", rule)
			}
		}
	}
}

// A viewer's own next channel is never refused and never waits, with any
// rule: from the same address and from the two addresses of one home, on a
// line with one and with two connections, as MPEG-TS and as HLS, from a film
// to a channel and on and on; while another device keeps asking for the
// line, and without ending what another viewer watches.
func TestRuleZapNeverRefused(t *testing.T) {
	film := int64(uplink.VODChannel(7))
	for _, rule := range store.ConnRules {
		for _, limit := range []int{1, 2} {
			for _, hls := range []bool{false, true} {
				for _, both := range []bool{false, true} {
					if both && rule == store.ConnRefuse {
						continue // without a rule the two addresses of a device are two viewers, as they always were
					}
					name := rule + "/" + strconv.Itoa(limit) + map[bool]string{false: "/ts", true: "/hls"}[hls] + map[bool]string{false: "", true: "/v4+v6"}[both]
					h := newHouse(t, limit, rule)
					mine := []netip.Addr{homeA}
					if both {
						mine = []netip.Addr{homeA, home6}
						h.e.pair(1, homeA, home6, h.now)
					}
					takes := slices.Contains(takeoverRules, rule)
					oneHome := rule == store.ConnHome || rule == store.ConnHomeMove
					// who else is there: a device that had the line before and keeps
					// asking for it, and on a line with two connections a second viewer
					if takes {
						h.ask(homeC, 90)
						h.report()
						h.pass(time.Minute)
					}
					other := ""
					if limit == 2 {
						ip := homeB
						if oneHome { // the second viewer is in the home
							ip = netip.MustParseAddr("2001:db8:1:2::77")
							if !both {
								ip = homeA
							}
						}
						if !h.ask(ip, 50) {
							t.Fatal(name, ": the second viewer")
						}
						other = h.sid()
						h.report()
						h.pass(time.Minute)
					}
					last := ""
					for i, ch := range append([]int64{film}, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12) {
						ip := mine[i%len(mine)]
						if !h.ask(ip, ch) {
							t.Fatalf("%s: change %d of the viewer's own channel from %s is refused: %q", name, i, ip, h.why(ip))
						}
						mineNow := h.sid()
						if h.ask(homeC, 90) { // the other device tries again
							t.Fatalf("%s: at change %d the device that keeps asking got in", name, i)
						}
						if last != "" { // the player leaves what it had
							if hls {
								h.quiet[last] = h.now
							} else {
								h.closed[last] = true
							}
						}
						last = mineNow
						h.pass(350 * time.Millisecond)
						if i%3 == 2 {
							h.pass(5 * time.Second)
							h.report()
							if len(h.at(homeC)) != 0 {
								t.Fatalf("%s: the device that keeps asking got in", name)
							}
							if other != "" && !h.plays(other) {
								t.Fatalf("%s: a change of channels ended the other viewer", name)
							}
						}
					}
				}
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
// rule too: they count with the stream servers' sessions, the one that began
// first ends whichever kind it is, and nothing ends before the new
// connection is there, and never for a request that only looks.
func TestRulePanelConnections(t *testing.T) {
	type ended struct {
		line int64
		id   string
	}
	rig := func(rule string, limit int) (*house, chan ended) {
		h := newHouse(t, limit, rule)
		gone := make(chan ended, 8)
		h.e.panelConns = func(context.Context, int64, string) int { return 0 }
		h.e.panelHeld = func(context.Context, int64) []PanelHeld { return nil }
		h.e.panelEnd = func(_ context.Context, line int64, id string) { gone <- ended{line, id} }
		return h, gone
	}
	none := func(what string, gone chan ended) {
		t.Helper()
		select {
		case g := <-gone:
			t.Fatal(what, ": the panel's connection ended:", g)
		case <-time.After(50 * time.Millisecond):
		}
	}
	one := func(what string, gone chan ended, want ended) {
		t.Helper()
		select {
		case g := <-gone:
			if g != want {
				t.Fatal(what, g)
			}
		case <-time.After(5 * time.Second):
			t.Fatal(what, ": the panel's connection did not end")
		}
	}
	ctx := context.Background()

	// newest, a channel for another address: the film the panel passes on counts,
	// and ends when the channel has its place, not when it is only asked for
	h, gone := rig(store.ConnNewest, 1)
	h.hold(homeB, PanelHeld{"f1", homeA.String(), h.now.Add(-time.Hour)})
	if limited, _ := h.e.overLimit(1, homeB, 2, 1, h.now); limited {
		t.Fatal("newest: refused")
	}
	none("a request that got no place yet", gone)
	if !h.ask(homeB, 2) {
		t.Fatal("newest: refused")
	}
	one("newest", gone, ended{1, "f1"})
	// … and the address that lost it does not take the channel's place back
	h.report()
	if n := h.e.panelPlace(ctx, 1, 1, homeA, h.now); n != 0 || h.why(homeA) != LimitTaken {
		t.Fatal("it took the line back", n, h.why(homeA))
	}

	// a film for another address: what the rule ends for it ends when the
	// film's session is there; a request that only looks, or fails, ends nobody
	h, gone = rig(store.ConnNewest, 1)
	h.ask(homeA, 1)
	h.report()
	first := h.sid()
	if n := h.e.panelPlace(playscheme.Probe(ctx), 1, 1, homeB, h.now); n != 1 {
		t.Fatal("a look", n)
	}
	h.e.panelPlaced(1, homeB, h.now)
	if !h.plays(first) {
		t.Fatal("a request that only looks ended a viewer")
	}
	if n := h.e.panelPlace(ctx, 1, 1, homeB, h.now); n != 1 || !h.plays(first) {
		t.Fatal("before the film's session is there", n)
	}
	h.pass(heldFresh + time.Second) // the start failed
	h.e.panelPlaced(1, homeB, h.now)
	if !h.plays(first) {
		t.Fatal("a start that failed ended a viewer")
	}
	h.e.panelPlace(ctx, 1, 1, homeB, h.now)
	h.e.panelPlaced(1, homeB, h.now)
	if h.plays(first) {
		t.Fatal("the film is there, and the channel it took the place of goes on")
	}

	// both kinds on one line: the one that began first ends
	for _, panelFirst := range []bool{true, false} {
		h, gone = rig(store.ConnNewest, 2)
		film := h.now.Add(-time.Minute)
		if panelFirst {
			film = h.now.Add(-time.Hour)
		}
		h.pass(-10 * time.Minute)
		h.ask(homeA, 1)
		h.report()
		channel := h.sid()
		h.pass(10 * time.Minute)
		h.report()
		h.hold(homeC, PanelHeld{"f2", homeB.String(), film})
		if !h.ask(homeC, 3) {
			t.Fatal("mixed: refused")
		}
		if panelFirst {
			one("mixed", gone, ended{1, "f2"})
			if !h.plays(channel) {
				t.Fatal("mixed: the newer connection ended too")
			}
		} else {
			none("mixed: the film began later", gone)
			if h.plays(channel) {
				t.Fatal("mixed: the older connection goes on")
			}
		}
	}

	// home: a film in another home refuses, one in the same home counts
	h, gone = rig(store.ConnHome, 3)
	h.hold(away6, PanelHeld{"f3", home6.String(), h.now})
	if h.ask(away6, 3) || h.why(away6) != LimitHome {
		t.Fatal("home", h.why(away6))
	}
	h.hold(home6b, PanelHeld{"f3", home6.String(), h.now})
	if !h.ask(home6b, 3) {
		t.Fatal("the same home")
	}
	none("home", gone)

	// home_move: all of the first home ends
	h, gone = rig(store.ConnHomeMove, 3)
	h.hold(homeC, PanelHeld{"f4", homeA.String(), h.now.Add(-time.Hour)}, PanelHeld{"f5", homeA.String(), h.now})
	if !h.ask(homeC, 3) {
		t.Fatal("home_move")
	}
	if a, b := <-gone, <-gone; a.id+b.id != "f4f5" && a.id+b.id != "f5f4" {
		t.Fatal("home_move", a, b)
	}

	// two films in one home, and one connection is wanted: one of them ends
	h, gone = rig(store.ConnNewest, 2)
	h.hold(homeC, PanelHeld{"f4", homeA.String(), h.now.Add(-time.Hour)}, PanelHeld{"f5", homeA.String(), h.now})
	if !h.ask(homeC, 3) {
		t.Fatal("two films")
	}
	one("the film that began first", gone, ended{1, "f4"})
	none("the other film", gone)

	// without a rule the count is as before: what the panel holds itself it
	// counts itself (a box takes over the title its portal app looked at)
	h, _ = rig("", 2)
	h.e.panelConns = func(context.Context, int64, string) int { return 2 }
	h.ask(homeA, 1)
	h.report()
	if n := h.e.PanelPlace(ctx, 1, 2, homeB.String()); n != 1 {
		t.Fatal("without a rule", n)
	}
	// … and with a rule, too
	for _, rule := range store.ConnRules[1:] {
		h, gone = rig(rule, 1)
		h.e.snapshot[1] = lineInfo{maxConn: 1, rule: rule, box: true}
		h.hold(homeA, PanelHeld{"look", homeB.String(), h.now})
		if n := h.e.panelPlace(ctx, 1, 1, homeA, h.now); n != 2 {
			t.Fatal(rule, ": the box's own title after its portal app looked at it:", n, h.why(homeA))
		}
		h.e.panelPlaced(1, homeA, h.now)
		one("the look", gone, ended{1, "look"})
	}

	// a device with both kinds of address goes from film to film, and from a
	// film to a channel, also when a stranger is on the line
	for _, rule := range store.ConnRules[1:] {
		h, gone = rig(rule, 1)
		h.e.pair(1, homeA, home6, h.now)
		h.hold(home6, PanelHeld{"f6", homeA.String(), h.now.Add(-time.Minute)})
		if n := h.e.panelPlace(ctx, 1, 1, home6, h.now); n != 2 { // the last film still counts, and ends
			t.Fatal(rule, ": the viewer's next film from his other address:", n, h.why(home6))
		}
		h.e.panelPlaced(1, home6, h.now)
		one("the last film", gone, ended{1, "f6"})
		if _, kept := h.e.lostAt(lineAt{1, homeA}, h.now); kept {
			t.Fatal(rule, ": the viewer lost his connection to himself")
		}
		h, _ = rig(rule, 2)
		h.hold(homeA, PanelHeld{"f7", homeA.String(), h.now.Add(-time.Minute)})
		h.e.live[5].rep.Sessions = []uplink.ReportSession{{Session: "x", Line: 1, Channel: 9, IP: homeB.String(), Started: h.now}}
		if !h.ask(homeA, 2) || !h.plays("x") {
			t.Fatal(rule, ": from a film to a channel beside a stranger:", h.why(homeA))
		}
	}
}

// A device whose two kinds of address nothing has brought together yet
// changes channels from either, and two players with one kind each do not
// end each other in turns.
func TestRuleTwoFamiliesUnknown(t *testing.T) {
	for _, rule := range []string{store.ConnNewest, store.ConnLongest} {
		h := newHouse(t, 1, rule)
		for i, ip := range []netip.Addr{homeA, home6, homeA, homeA, home6b, homeA, home6} {
			if !h.ask(ip, int64(1+i)) {
				t.Fatalf("%s: change %d from %s is refused: %q", rule, i, ip, h.why(ip))
			}
			h.pass(350 * time.Millisecond)
			if i%3 == 2 {
				h.report()
			}
		}
		h = newHouse(t, 1, rule)
		h.ask(homeA, 1)
		h.report()
		h.ask(home6, 2)
		for range 200 {
			h.report()
			h.pass(31 * time.Second)
			if h.ask(homeA, 1) {
				t.Fatal(rule, ": the player that lost its channel took it back")
			}
		}
	}
}

// A viewer who got a connection again is a viewer like any other: after a
// short pause in which others filled the line his own channel plays.
func TestRuleComesBack(t *testing.T) {
	for _, rule := range takeoverRules {
		h := newHouse(t, 1, rule)
		h.ask(homeA, 1)
		h.report()
		h.ask(homeB, 2) // A lost the line …
		h.report()
		h.stop(homeB)
		if !h.ask(homeA, 1) { // … and has it again
			t.Fatal(rule, ": a free line")
		}
		h.report()
		h.stop(homeA) // a pause
		h.pass(time.Minute)
		h.ask(homeC, 3)
		h.report()
		if !h.ask(homeA, 1) {
			t.Fatal(rule, ": back after a minute:", h.why(homeA))
		}
	}
}

// What a viewer left behind while he changes channels, a film too, is taken
// off the line's count once: it is not one more place for somebody else.
func TestRuleLeftBehindCountsOnce(t *testing.T) {
	h := newHouse(t, 2, store.ConnNewest)
	h.e.live[5].rep.Sessions = []uplink.ReportSession{
		{Session: "b", Line: 1, Channel: 50, IP: homeB.String(), Started: h.now.Add(-time.Hour)},
		{Session: "film", Line: 1, Channel: uplink.VODChannel(7), IP: homeA.String(), Started: h.now.Add(-time.Minute), Idle: true},
		{Session: "a1", Line: 1, Channel: 1, IP: homeA.String(), Started: h.now.Add(-time.Second), QuietMS: 500},
		{Session: "a2", Line: 1, Channel: 2, IP: homeA.String(), Started: h.now},
	}
	h.e.zaps = map[lineAt]*zapState{{1, homeA}: {until: h.now.Add(zapGrace), extra: 2}}
	h.e.oust(loss{lineAt{1, homeC}, 90}, h.now)
	if h.ask(homeC, 90) || h.why(homeC) != LimitTaken {
		t.Fatal("a third viewer on a line with two", h.why(homeC))
	}
}

// Whoever asks again after a quiet moment watches: no rule takes his channel
// for one that was left.
func TestRuleAskedAgain(t *testing.T) {
	h := newHouse(t, 1, store.ConnHome)
	h.ask(homeA, 1)
	h.report()
	h.quiet[h.sid()] = h.now
	h.pass(uplink.AwayAfter(6) + time.Second)
	h.report()
	h.ask(homeA, 1) // the same player goes on, and no report says so yet
	if h.ask(homeB, 2) || h.why(homeB) != LimitHome {
		t.Fatal("another home took a line that is watched")
	}
}
