package streamlink

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/events"
)

type sinkLog struct{ calls []string }

func (s *sinkLog) Begin(ev events.Event) {
	s.calls = append(s.calls, fmt.Sprintf("begin %s c%d s%d p%d", ev.Kind, ev.Stream, ev.Server, ev.Provider))
}
func (s *sinkLog) End(k events.Key, _ time.Time) {
	s.calls = append(s.calls, fmt.Sprintf("end %s c%d s%d", k.Kind, k.Stream, k.Server))
}
func (s *sinkLog) EndServer(server uint32, _ time.Time) {
	s.calls = append(s.calls, fmt.Sprintf("endserver s%d", server))
}
func (s *sinkLog) Note(ev events.Event, n int) {
	s.calls = append(s.calls, fmt.Sprintf("note %s c%d s%d x%d", ev.Kind, ev.Stream, ev.Server, n))
}
func (s *sinkLog) take() string {
	out := strings.Join(s.calls, "; ")
	s.calls = nil
	return out
}

func eventEngine(sink EventSink) *Engine {
	return &Engine{o: Options{Events: sink}, live: map[uint32]*lbLive{}, servers: map[uint32]Server{},
		chanInfo: map[string]liveChannel{"c7": {Name: "Seven", Provider: 3, BackupPrv: []int64{4}}}}
}

// The engine says a change once: a report in which nothing changed says nothing.
func TestEventsOfReports(t *testing.T) {
	sink := &sinkLog{}
	e := eventEngine(sink)
	l := &lbLive{}
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	rep := func(cs uplink.ChannelState) string {
		now = now.Add(5 * time.Second)
		cs.ID = "c7"
		e.eventsReport(2, l, uplink.Report{Protocol: uplink.ProtocolVersion, ChannelStates: []uplink.ChannelState{cs}}, now)
		return sink.take()
	}
	run := uplink.ChannelState{State: uplink.ChannelRunning, UptimeSeconds: 10}
	if got := rep(run); got != "" {
		t.Fatalf("a playing channel: %s", got)
	}
	// the main source fails, the backup plays: one restart, and "on backup"
	onBackup := run
	onBackup.Source, onBackup.Failures, onBackup.FailedSource, onBackup.UptimeSeconds = 1, 1, 0, 15
	if got := rep(onBackup); got != "begin backup c7 s2 p3; note restart c7 s2 x1" {
		t.Fatalf("to the backup: %s", got)
	}
	for i := 0; i < 5; i++ {
		onBackup.UptimeSeconds += 5
		if got := rep(onBackup); got != "" {
			t.Fatalf("nothing changed: %s", got)
		}
	}
	frozen := onBackup
	frozen.Quality = &uplink.ChannelQuality{Frozen: true, Silent: true}
	if got := rep(frozen); got != "begin frozen c7 s2 p4; begin silent c7 s2 p4" {
		t.Fatalf("frozen: %s", got)
	}
	// back on the main source, picture fine
	run.UptimeSeconds, run.Failures = 60, 1
	if got := rep(run); got != "end backup c7 s2; end frozen c7 s2; end silent c7 s2" {
		t.Fatalf("back: %s", got)
	}
	// every source fails
	dead := uplink.ChannelState{State: uplink.ChannelDown, Failures: 4, UptimeSeconds: 65, FailedSource: 1, LastFailure: "timeout"}
	if got := rep(dead); got != "begin down c7 s2 p4; note restart c7 s2 x3" {
		t.Fatalf("down: %s", got)
	}
	// it tries again: still down while it starts
	if got := rep(uplink.ChannelState{State: uplink.ChannelStarting, Failures: 4, UptimeSeconds: 70}); got != "" {
		t.Fatalf("starting: %s", got)
	}
	if got := rep(uplink.ChannelState{State: uplink.ChannelRunning, Failures: 4, UptimeSeconds: 75}); got != "end down c7 s2" {
		t.Fatalf("plays again: %s", got)
	}
}

// A channel that was down and whose server stopped it (nobody waits for it)
// stays down for a while: the next viewer's try goes on with the same problem.
func TestEventsDownHolds(t *testing.T) {
	sink := &sinkLog{}
	e := eventEngine(sink)
	l := &lbLive{}
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	with := []uplink.ChannelState{{ID: "c7", State: uplink.ChannelDown, Quality: nil}}
	e.eventsReport(2, l, uplink.Report{Protocol: uplink.ProtocolVersion, ChannelStates: with}, now)
	if got := sink.take(); got != "begin down c7 s2 p3" {
		t.Fatal(got)
	}
	e.eventsReport(2, l, uplink.Report{Protocol: uplink.ProtocolVersion}, now.Add(5*time.Second))
	e.eventsReport(2, l, uplink.Report{Protocol: uplink.ProtocolVersion}, now.Add(time.Minute))
	if got := sink.take(); got != "" {
		t.Fatalf("stopped for a minute: %s", got)
	}
	e.eventsReport(2, l, uplink.Report{Protocol: uplink.ProtocolVersion, ChannelStates: with}, now.Add(70*time.Second))
	if got := sink.take(); got != "" {
		t.Fatalf("tried again: %s", got)
	}
	e.eventsReport(2, l, uplink.Report{Protocol: uplink.ProtocolVersion}, now.Add(80*time.Second))
	e.eventsReport(2, l, uplink.Report{Protocol: uplink.ProtocolVersion}, now.Add(80*time.Second+downHolds+time.Second))
	if got := sink.take(); got != "end down c7 s2" {
		t.Fatalf("nobody tried any more: %s", got)
	}
	if len(l.events) != 0 {
		t.Fatal("kept in memory")
	}
	// an agent that does not say what the events need is left alone
	e.eventsReport(2, l, uplink.Report{Protocol: adminProtocol - 1, ChannelStates: with}, now)
	if got := sink.take(); got != "" {
		t.Fatalf("older agent: %s", got)
	}
}

// A server is away after the grace time, and its channels' problems end
// with it; a reconnect within the grace time is no event.
func TestEventsServerAway(t *testing.T) {
	sink := &sinkLog{}
	e := eventEngine(sink)
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	e.started = now.Add(-time.Hour)
	e.servers[2] = Server{ID: 2, Name: "edge", Status: StatusActive, CertFP: "x"}
	e.servers[3] = Server{ID: 3, Name: "new", Status: StatusActive} // not enrolled yet
	e.live[2] = &lbLive{connected: true, events: map[string]*chanEvents{"c7": {mask: evDown}}}
	e.eventsTick(now)
	if got := sink.take(); got != "end server_away c0 s2; end server_away c0 s3" && got != "end server_away c0 s3; end server_away c0 s2" {
		t.Fatalf("connected: %s", got)
	}
	e.live[2].connected, e.live[2].lostAt = false, now
	e.eventsTick(now.Add(awayGrace - time.Second))
	if got := sink.take(); got != "end server_away c0 s3" {
		t.Fatalf("within the grace time: %s", got)
	}
	e.eventsTick(now.Add(awayGrace))
	if got := sink.take(); !strings.Contains(got, "begin server_away c0 s2 p0; endserver s2") {
		t.Fatalf("away: %s", got)
	}
	delete(e.servers, 2)
	e.eventsTick(now.Add(time.Hour))
	if got := sink.take(); !strings.Contains(got, "end server_away c0 s2; endserver s2") {
		t.Fatalf("removed: %s", got)
	}
}

// Recording and push alarms become events by their keys.
func TestEventsOfAlarms(t *testing.T) {
	sink := &sinkLog{}
	e := eventEngine(sink)
	e.pushes = map[string][]ChannelPush{"c7": {{ID: 12}}}
	now := time.Now()
	e.eventAlarm("rec/2/c7", "failed", "disk full", now)
	e.eventAlarm("rec/2/c7", "", "", now)
	e.eventAlarm("norec/c7", "x", "", now)
	e.eventAlarm("push/12", "failed", "", now)
	e.eventAlarm("push/99", "failed", "", now)
	e.eventAlarm("vodfault/2", "x", "", now)
	want := "begin record_failed c7 s2 p0; end record_failed c7 s2; begin record_failed c7 s0 p0; begin push_failed c7 s0 p0"
	if got := sink.take(); got != want {
		t.Fatalf("%s", got)
	}
}

// What the alert thresholds see of a channel: down where a server says so,
// lost when its server stops reporting, and playing only when one shows it.
func TestAlertFacts(t *testing.T) {
	e := eventEngine(&sinkLog{})
	e.chanInfo["c8"] = liveChannel{Name: "Eight"}
	now := time.Now()
	e.servers[1] = Server{ID: 1, Name: "one", Status: StatusActive, CertFP: "x"}
	e.servers[2] = Server{ID: 2, Name: "two", Status: StatusActive, CertFP: "y"}
	for id := range e.servers {
		e.live[id] = &lbLive{connected: true, repAt: now, tracks: map[string]*chanTrack{}}
	}
	downOn := func(id uint32) {
		e.eventsReport(id, e.live[id], uplink.Report{Protocol: uplink.ProtocolVersion, ChannelStates: []uplink.ChannelState{{ID: "c7", State: uplink.ChannelDown}}}, now)
	}
	downOn(1)
	downOn(2)
	f := e.AlertFacts([]int64{7, 8, 9})
	if len(f.Down) != 1 || f.Down[0].Lost || f.Down[0].Provider != 3 || len(f.Plays) != 2 || f.Plays[7] {
		t.Fatalf("down on two: %+v", f)
	}
	// server 2 goes away for long: 1 still says so
	e.live[2].connected, e.live[2].lostAt = false, now.Add(-time.Hour)
	e.eventsTick(now)
	if f = e.AlertFacts(nil); len(f.Down) != 1 || f.Down[0].Lost {
		t.Fatalf("still down on one: %+v", f.Down)
	}
	// it is down no longer on 1: nobody knows of 2
	e.live[1].events = map[string]*chanEvents{}
	if f = e.AlertFacts(nil); len(f.Down) != 1 || !f.Down[0].Lost {
		t.Fatalf("lost: %+v", f.Down)
	}
	// it plays on 1: that is known
	e.live[1].tracks["c7"] = &chanTrack{plays: true}
	if f = e.AlertFacts([]int64{7}); len(f.Down) != 0 || !f.Plays[7] {
		t.Fatalf("plays: %+v", f)
	}
	// 2 reports again, and the channel is not started there
	delete(e.live[1].tracks, "c7")
	e.live[2].connected = true
	e.eventsReport(2, e.live[2], uplink.Report{Protocol: uplink.ProtocolVersion}, now)
	if f = e.AlertFacts([]int64{7}); len(f.Down) != 0 || f.Plays[7] {
		t.Fatalf("not started: %+v", f)
	}
}
