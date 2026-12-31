package streamlink

import (
	"net/netip"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
)

// closed is what a reconcile closes, with a line 1 of max connections.
func closed(e *Engine, limit int, now time.Time) map[string]bool {
	e.closing, e.kicked = map[string]time.Time{}, nil
	e.snapshot = map[int64]lineInfo{1: {maxConn: limit}}
	e.reconcile(now)
	out := map[string]bool{}
	for sid := range e.closing {
		out[sid] = true
	}
	return out
}

func only(t *testing.T, what string, got map[string]bool, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %v, want %v", what, got, want)
	}
	for _, s := range want {
		if !got[s] {
			t.Fatalf("%s: %v, want %v", what, got, want)
		}
	}
}

// A line over its limit: at the address that went on to another title the
// newest one, which is watched, stays.
func TestWhatIsWatchedStays(t *testing.T) {
	e, now := poolEngine(), time.Now()
	e.hub = &uplink.Hub{}
	l := e.live[5]
	at := func(sid string, num uint64, ip string, ago time.Duration) uplink.ReportSession {
		return titleSession(sid, 1, num, ip, now.Add(-ago))
	}
	const a, b, c = 100_000_001, 100_000_002, 100_000_003
	l.rep.Sessions = []uplink.ReportSession{at("set", c, "192.0.2.1", time.Hour), at("left", a, "192.0.2.1", time.Minute), at("new", b, "192.0.2.1", 5*time.Second)}
	if got := closed(e, 2, now); got["new"] || len(got) != 1 {
		t.Fatal("the title just started is closed", got)
	}
	// another address keeps its turn: it came last
	l.rep.Sessions = []uplink.ReportSession{at("one", a, "192.0.2.1", time.Hour), at("other", b, "192.0.2.2", time.Minute)}
	only(t, "two devices", closed(e, 1, now), "other")
	// a player that opened a title five times at once
	l.rep.Sessions = nil
	for i, sid := range []string{"s1", "s2", "s3", "s4", "s5"} {
		l.rep.Sessions = append(l.rep.Sessions, at(sid, a, "192.0.2.1", time.Duration(10-i)*time.Second))
	}
	only(t, "one title", closed(e, 1, now), "s1", "s2")
	// channels as before: the newest goes
	l.rep.Sessions = []uplink.ReportSession{{Session: "ch1", Line: 1, Channel: 9, IP: "192.0.2.1", Started: now.Add(-time.Hour)},
		{Session: "ch2", Line: 1, Channel: 10, IP: "192.0.2.1", Started: now}}
	only(t, "two channels", closed(e, 1, now), "ch2")
}

// A server that does not say which titles nobody reads: only the newest
// session of one counts.
func TestSessionsWithoutIdle(t *testing.T) {
	e, now := poolEngine(), time.Now()
	home := netip.MustParseAddr("192.0.2.1")
	const film = 100_000_007
	var list []uplink.ReportSession
	for i, sid := range []string{"a", "b", "c", "d"} { // the viewer seeks
		list = append(list, titleSession(sid, 1, film, "192.0.2.1", now.Add(time.Duration(i)*time.Second)))
	}
	list = append(list, uplink.ReportSession{Session: "live", Line: 1, Channel: 9, IP: "192.0.2.7", Started: now})
	idleByAge(list)
	for i, s := range list {
		if s.Idle != (i < 3) {
			t.Fatalf("%s: idle %v", s.Session, s.Idle)
		}
	}
	e.live[5].rep.Sessions = list[:4]
	if limited, _ := e.overLimit(1, home, int64(uplink.VODChannel(film)), 1, now); limited {
		t.Fatal("a fourth seek is refused")
	}
}

// A line waits only for what may still go, and the title itself, left on
// the viewer's other address, is not in its way.
func TestWaitingForTheLine(t *testing.T) {
	e, now := poolEngine(), time.Now()
	e.snapshot = map[int64]lineInfo{1: {maxConn: 2}}
	home, l := netip.MustParseAddr("192.0.2.1"), e.live[5]
	l.rep.Protocol = idleProtocol
	next := int64(uplink.VODChannel(100_000_009))
	mine := titleSession("mine", 1, 100_000_001, "192.0.2.1", now)
	l.rep.Sessions = []uplink.ReportSession{mine, titleSession("x", 1, 100_000_002, "192.0.2.2", now)}
	if !e.mayFree(1, home, next, 2, now, now) {
		t.Fatal("the last title may end")
	}
	l.rep.Sessions = append(l.rep.Sessions, titleSession("y", 1, 100_000_002, "192.0.2.3", now))
	if e.mayFree(1, home, next, 2, now, now) {
		t.Fatal("others fill the line")
	}
	l.rep.Sessions = l.rep.Sessions[:2]
	l.rep.Protocol = idleProtocol - 1
	if e.mayFree(1, home, next, 2, now, now) {
		t.Fatal("this server never says that a title was left")
	}
	l.rep.Protocol = idleProtocol

	start := time.Now()
	e.untilFree(playscheme.NoWait(t.Context()), 1, 2, "192.0.2.1", uint64(next), func() bool { return true })
	e.waiting = map[lineAt]int{{1, home}: limitWaiters}
	e.untilFree(t.Context(), 1, 2, "192.0.2.1", uint64(next), func() bool { return true })
	if time.Since(start) > 300*time.Millisecond {
		t.Fatal("waited")
	}
	e.waiting = nil
	plays := 0
	time.AfterFunc(700*time.Millisecond, func() { // the report that says so
		e.mu.Lock()
		defer e.mu.Unlock()
		left := mine
		left.Idle = true
		l.rep.Sessions = []uplink.ReportSession{left, l.rep.Sessions[1]}
	})
	e.untilFree(t.Context(), 1, 2, "192.0.2.1", uint64(next), func() bool { plays++; return plays == 1 })
	if plays != 2 || len(e.waiting) != 0 {
		t.Fatalf("%d plays, %v", plays, e.waiting)
	}

	film := titleSession("v4", 1, 100_000_009, "192.0.2.1", now)
	film.Idle = true
	six := film
	six.Session, six.Peer = "v6", "2001:db8::1"
	l.rep.Sessions = []uplink.ReportSession{film, six}
	if limited, _ := e.overLimit(1, home, next, 1, now); limited {
		t.Fatal("the title itself, read by nobody")
	}
}
