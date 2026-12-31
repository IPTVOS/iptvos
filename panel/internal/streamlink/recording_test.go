package streamlink

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/alert"
)

func TestRecAlarmsStep(t *testing.T) {
	var a recAlarms
	t0 := time.Unix(1000, 0)
	after := 30 * time.Second
	// a problem must last
	if _, _, ok := a.step("k", "error", t0, after); ok {
		t.Fatal("raised at once")
	}
	// it went away before: forgotten
	if _, _, ok := a.step("k", "", t0.Add(10*time.Second), after); ok || a.st["k"] != nil {
		t.Fatal("a short problem is kept or cleared")
	}
	a.step("k", "error", t0, after)
	if _, _, ok := a.step("k", "error", t0.Add(after), after); !ok {
		t.Fatal("not raised after it lasted")
	}
	a.st["k"].raised = alert.Event{Key: "x"}
	if _, _, ok := a.step("k", "error", t0.Add(2*after), after); ok {
		t.Fatal("raised twice")
	}
	// fine again must last too (no flapping)
	if _, _, ok := a.step("k", "", t0.Add(2*after), after); ok {
		t.Fatal("cleared at once")
	}
	if _, _, ok := a.step("k", "error", t0.Add(2*after+time.Second), after); ok {
		t.Fatal("raised again while shown")
	}
	a.step("k", "", t0.Add(3*after), after)
	prev, raised, ok := a.step("k", "", t0.Add(4*after), after)
	if !ok || prev != "error" || raised.Key != "x" || a.st["k"] != nil {
		t.Fatalf("all-clear: %v %q %+v", ok, prev, raised)
	}
	// gone: cleared at once
	a.step("g", "stop", t0, 0)
	if prev, _, ok := a.step("g", "", t0, 0); !ok || prev != "stop" {
		t.Fatal("gone alarm not cleared")
	}
	if resolvedKey("disk/3") != "notify.record_disk_ok" || resolvedKey("rec/3/c1") != "notify.record_resumed" ||
		resolvedKey("delay/c1") != "notify.delay_restored" || resolvedKey("norec/c1") != "notify.record_server_back" {
		t.Fatal("resolved keys")
	}
}

func TestDefaultTimeshift(t *testing.T) {
	rec := map[uint32]bool{1: true, 2: true, 3: false}
	prio := []uint32{3, 1, 2}
	cases := []struct {
		pref, cur, want uint32
	}{
		{1, 2, 1}, // the source server while it records
		{3, 2, 2}, // the source cannot record (protocol 4): where it records now
		{0, 2, 2}, // no list: stays where it records
		{0, 0, 1}, // no list, nothing yet: the first that records
		{0, 9, 1}, // the current one left the list
		{3, 3, 1}, // neither: the first that records
	}
	for _, c := range cases {
		if got := defaultTimeshift(c.pref, c.cur, prio, rec); got != c.want {
			t.Errorf("defaultTimeshift(%d, %d) = %d, want %d", c.pref, c.cur, got, c.want)
		}
	}
	if got := defaultTimeshift(1, 0, prio, map[uint32]bool{}); got != 0 {
		t.Errorf("none records: %d", got)
	}
	if d := (recSettings{Days: 1, Delay: 5000}).delay(); d != 1439 {
		t.Errorf("delay clamp: %d", d)
	}
	if d := (recSettings{Days: 0, Delay: 10}).delay(); d != 0 {
		t.Errorf("delay without catch-up: %d", d)
	}
}

// archiveServer: the server whose archive holds the span's start, the
// timeshift server first; else the most of the span; else the timeshift
// server.
func TestArchiveServer(t *testing.T) {
	now := time.Now()
	rep := func(arch ...uplink.RecordArchive) *lbLive {
		return &lbLive{connected: true, repAt: now, rep: uplink.Report{Protocol: ViewerProtocol, Record: &uplink.RecordReport{Archives: arch}}}
	}
	e := &Engine{
		servers: map[uint32]Server{1: {Status: StatusActive, PlayURL: "http://one"}, 2: {Status: StatusActive, PlayURL: "http://two"},
			3: {Status: StatusActive, PlayURL: "http://three"}},
		live: map[uint32]*lbLive{
			1: rep(uplink.RecordArchive{Channel: "c7", First: 5000, Last: 9000, Recording: true}), // the timeshift server now
			2: rep(uplink.RecordArchive{Channel: "c7", First: 1000, Last: 4000}, uplink.RecordArchive{Channel: "c8", First: 0, Last: 9000}),
			3: rep(uplink.RecordArchive{Channel: "c7", First: 1500, Last: 2500}),
		},
		planView: map[string]*seed.Plan{"c7": {Timeshift: "1"}},
	}
	e.live[1].carry = map[string]bool{"c7": true}
	for _, c := range []struct {
		from, to int64
		want     uint32
	}{
		{6000, 7000, 1}, // the timeshift server holds it
		{2000, 3000, 2}, // the old range: the server that holds the start (the longer of two)
		{1200, 3000, 2},
		{4500, 8000, 1}, // the start in no archive: the most of the span
		{3500, 6000, 2}, // 1 holds more, 2 holds the start
		{100, 200, 1},   // before every archive: the timeshift server
	} {
		if got := e.archiveServer("c7", c.from, c.to, viewerAt{}, now); got != c.want {
			t.Errorf("[%d, %d): server %d, want %d", c.from, c.to, got, c.want)
		}
	}
	s2 := e.servers[2]
	s2.Capacity, e.live[2].rep.Viewers = 10, 10 // a full server takes no viewer
	e.servers[2] = s2
	if got := e.archiveServer("c7", 2000, 3000, viewerAt{}, now); got != 3 {
		t.Errorf("server 2 full: %d, want 3", got)
	}
	e.live[2].rep.Viewers = 0
	e.live[2].rep.Draining = true // a draining server takes no viewer
	if got := e.archiveServer("c7", 2000, 3000, viewerAt{}, now); got != 3 {
		t.Errorf("server 2 draining: %d, want 3", got)
	}

	// a server at its Max bandwidth takes no new viewer, but one who seeks
	who := viewerAt{line: 5, ch: 7, ip: "192.0.2.1"}
	e.live[2].rep.Draining, e.live[2].rep.OutBps = false, 20_000_000
	s2.Capacity, s2.MaxMbps = 0, 10
	e.servers[2] = s2
	if got := e.archiveServer("c7", 2000, 3000, who, now); got != 3 {
		t.Errorf("server 2 busy: %d, want 3", got)
	}
	if got := e.archiveServer("c7", 2600, 3000, who, now); got != 0 {
		t.Errorf("the only server that holds it is busy: %d, want none", got)
	}
	e.live[2].rep.Sessions = []uplink.ReportSession{{Session: "a", Line: 5, Channel: 7, IP: "192.0.2.1"}}
	if got := e.archiveServer("c7", 2000, 3000, who, now); got != 2 {
		t.Errorf("a seek on the busy server 2: %d, want 2", got)
	}
}
