package streamlink

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

// A paused film leaves the report and comes back: known without a new
// token, also after a restart of the panel; a stranger's session is not.
func TestPausedFilmIsGranted(t *testing.T) {
	now := time.Now()
	ch := uplink.VODChannel(100_000_007)
	film := uplink.ReportSession{Session: "film", Line: 4, Channel: ch, IP: "192.0.2.1", Nonce: 11, Started: now}
	live := uplink.ReportSession{Session: "live", Line: 4, Channel: 9, IP: "192.0.2.1", Nonce: 12, Started: now}
	e := poolEngine()
	e.o.DataDir = t.TempDir()
	e.o.Box, _ = secure.NewBox("local fixture for checkpoints")
	e.servers[5] = Server{Status: StatusActive, CertFP: "x"}
	l := e.live[5]
	l.rep.Sessions = []uplink.ReportSession{film, live}
	step := func(e *Engine, l *lbLive, at time.Time, s ...uplink.ReportSession) int {
		rep := uplink.Report{Protocol: 26, LB: 5, Sessions: s}
		rep.Sessions = e.grantedSessions(l, rep, at)
		e.park(l, s, at)
		l.rep.Sessions = rep.Sessions
		return len(rep.Sessions)
	}
	step(e, l, now)
	if len(l.parked) != 1 {
		t.Fatalf("parked %v", l.parked)
	}
	e.saveGrants()
	film.Started = now.Add(time.Hour)
	other := film
	other.Line = 5
	if step(e, l, now.Add(time.Hour), other) != 0 {
		t.Fatal("another line's session under the same name")
	}
	next := poolEngine()
	next.o = e.o
	next.servers[5] = e.servers[5]
	next.restoreGrants()
	nl := next.live[5]
	if step(next, nl, now.Add(time.Second), live) != 0 {
		t.Fatal("a channel's session came back")
	}
	if !next.remoteGrant(5, uplink.VODSourceRequest{Channel: ch, Nonce: 11, Session: "film"}, now.Add(time.Hour)) ||
		next.remoteGrant(5, uplink.VODSourceRequest{Channel: ch, Nonce: 12, Session: "film"}, now) {
		t.Fatal("the source of a paused film")
	}
	if step(next, nl, now.Add(time.Hour), film) != 1 || len(nl.parked) != 0 || next.reconcileAt.IsZero() {
		t.Fatal("the film does not go on")
	}
	step(next, nl, now.Add(time.Hour))
	if step(next, nl, now.Add(time.Hour+parkedFor+time.Minute), film) != 0 {
		t.Fatal("after its time")
	}
}
