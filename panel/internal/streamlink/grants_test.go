package streamlink

import (
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"net/netip"
	"testing"
	"time"
)

func TestSessionGrantBinding(t *testing.T) {
	now := time.Now()
	ip := netip.MustParseAddr("192.0.2.1")
	e := poolEngine()
	e.tokens = []issued{{line: 4, ch: 9, lb: 5, nonce: 11, ip: ip, at: now}}
	s := uplink.ReportSession{Session: "first", Line: 4, Channel: 9, IP: ip.String(), Nonce: 11, Started: now}
	l := e.live[5]
	rep := uplink.Report{Protocol: 25, LB: 6, Sessions: []uplink.ReportSession{s}}
	if len(e.grantedSessions(l, rep, now)) != 0 {
		t.Fatal("foreign server")
	}
	rep.LB = 5
	rep.Sessions = append(rep.Sessions, s)
	rep.Sessions[1].Session = "other"
	l.rep.Sessions = e.grantedSessions(l, rep, now)
	if len(l.rep.Sessions) != 1 || len(e.grantedSessions(l, rep, now.Add(time.Minute))) != 1 {
		t.Fatal("grant binding")
	}
	l.rep.Sessions = rep.Sessions
	l.rep.Sessions[1].Started = now.Add(time.Second)
	if !e.reconnections(now, map[uint64]int{4: 1})[5]["first"] {
		t.Fatal("older connection not retired")
	}
	delete(l.carry, "c1")
	if _, err := e.onSlot(5, slotReq("c1")); err == nil {
		t.Fatal("unassigned channel")
	}
}

func TestRestoreEnrollmentGrants(t *testing.T) {
	e := poolEngine()
	e.o.DataDir = t.TempDir()
	e.o.Box, _ = secure.NewBox("local fixture for checkpoints")
	e.servers[5] = Server{Status: StatusActive, CertFP: "enrollment-a"}
	e.live[5].rep.Sessions = []uplink.ReportSession{{Line: 1, Session: "active"}}
	if _, err := e.onSlot(5, slotReq("c1")); err != nil {
		t.Fatal(err)
	}
	e.saveGrants()
	for _, fp := range []string{"enrollment-a", "enrollment-b"} {
		next := poolEngine()
		next.o = e.o
		next.servers[5] = Server{Status: StatusActive, CertFP: fp}
		next.restoreGrants()
		want := fp == "enrollment-a"
		if (len(next.live[5].rep.Sessions) == 1) != want || (len(next.slots) == 1) != want {
			t.Fatal("unexpected restored bindings", fp)
		}
	}
}

func TestProviderGrantScope(t *testing.T) {
	e := poolEngine()
	l := e.live[5]
	l.rep.Protocol = 25
	now := time.Now()
	c := liveChannel{ID: 1, First: 1}
	c.Opts.DirectStream = true
	e.chanInfo["c1"] = c
	e.tokens = []issued{{lb: 5, ch: 1, nonce: 99, at: now}}
	req := slotReq("c1")
	req.Holder += "/viewer"
	if _, err := e.onSlot(5, req); err == nil {
		t.Fatal("missing viewer grant")
	}
	req.Nonce = 99
	if _, err := e.onSlot(5, req); err != nil {
		t.Fatal(err)
	}
	req.Holder += "2"
	if _, err := e.onSlot(5, req); err == nil {
		t.Fatal("same grant for a second viewer")
	}
	p := e.assignedProviders(l, uplink.Report{Sessions: []uplink.ReportSession{{Channel: 1}}, Providers: []uplink.ProviderUse{{ID: 1, Conns: 7, Direct: 5}, {ID: 2, Conns: 1}}})
	if len(p) != 1 || p[0].Direct != 1 || p[0].Conns != 3 {
		t.Fatalf("unexpected usage: %+v", p)
	}
}

func TestLegacyDirectGrantOrder(t *testing.T) {
	e := poolEngine()
	now := time.Now()
	l := e.live[5]
	l.rep.Protocol = 24
	c := liveChannel{ID: 1, First: 1}
	c.Opts.DirectStream = true
	e.chanInfo["c1"] = c
	ip := netip.MustParseAddr("192.0.2.7")
	for _, n := range []uint64{1, 2} {
		e.tokens = append(e.tokens, issued{lb: 5, line: n, ch: 1, ip: ip, at: now, nonce: n})
	}
	for _, sid := range []string{"second", "first"} {
		req := slotReq("c1")
		req.Holder += "/" + sid
		if _, err := e.onSlot(5, req); err != nil {
			t.Fatal(err)
		}
	}
	r := uplink.Report{LB: 5, Protocol: 24, Sessions: []uplink.ReportSession{
		{Session: "first", Channel: 1, Line: 1, IP: ip.String()}, {Session: "second", Channel: 1, Line: 2, IP: ip.String()}}}
	if len(e.grantedSessions(l, r, now)) != 2 {
		t.Fatal("legacy report order changed grant matching")
	}
}
