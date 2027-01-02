package streamlink

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// A channel is out when its sources have failed for a while on every server
// that could play it.
func TestChannelOut(t *testing.T) {
	now := time.Now()
	e := &Engine{live: map[uint32]*lbLive{}, servers: map[uint32]Server{}, outcomes: map[trackKey]startEvent{}, orders: map[string][]uint32{"c7": {1, 2}}}
	for id := uint32(1); id <= 2; id++ {
		e.servers[id] = Server{ID: id, Status: StatusActive, PlayURL: "https://play.example"}
		e.live[id] = &lbLive{connected: true, repAt: now, carry: map[string]bool{"c7": true}, rep: uplink.Report{Protocol: uplink.ProtocolVersion}}
	}
	report := func(lb uint32, ago time.Duration, states ...string) {
		rep := uplink.Report{Protocol: uplink.ProtocolVersion}
		for _, s := range states {
			rep.ChannelStates = append(rep.ChannelStates, uplink.ChannelState{ID: "c7", State: s, UptimeSeconds: int64((time.Hour - ago).Seconds())})
		}
		e.trackReport(lb, e.live[lb], rep, now.Add(-ago))
	}
	want := func(name string, out bool) {
		t.Helper()
		if got := e.ChannelOut(7); got != out {
			t.Errorf("%s: %v", name, got)
		}
	}
	const down, starting, running = uplink.ChannelDown, uplink.ChannelStarting, uplink.ChannelRunning
	want("not started", false)
	report(1, 5*time.Second, down)
	report(1, 0, down)
	want("failed a moment ago", false)
	e.live[1].outs = nil
	for _, ago := range []time.Duration{50, 30, 10} {
		report(1, ago*time.Second, down)
	}
	want("fails on one, the other has not tried", false)
	e.live[2].connected = false
	want("the other is away", true)
	e.live[2].connected = true
	e.live[2].carry = nil
	want("the other does not carry it", true)
	report(1, 5*time.Second, starting)
	want("tries its source again", true)
	report(1, 4*time.Second)
	want("stopped just now", true)
	o := e.live[1].outs["c7"]
	o.since, o.seen = o.since.Add(-outHolds), o.seen.Add(-outHolds)
	e.live[1].outs["c7"] = o
	want("stopped for a minute: the next viewer starts it", false)
	report(1, 2*time.Second, down)
	want("fails anew", false)
	e.live[1].outs = map[string]outMark{"c7": {now.Add(-40 * time.Second), now}}
	want("fails for a while", true)
	report(1, 0, running)
	want("plays again", false)

	// a Live channel the server has no room for was not tried: its viewers start it
	full := uplink.Report{Protocol: uplink.ProtocolVersion, ChannelStates: []uplink.ChannelState{{ID: "c7", State: down, Reason: uplink.ReasonServerFull}}}
	noted := len(e.starts)
	for _, ago := range []time.Duration{50, 30, 0} {
		e.trackReport(1, e.live[1], full, now.Add(-ago*time.Second))
	}
	want("no room on the server", false)
	e.live[1].outs = map[string]outMark{"c7": {now.Add(-40 * time.Second), now}}
	e.trackReport(1, e.live[1], full, now)
	want("failed before, no room now", false)
	if len(e.starts) != noted {
		t.Errorf("starts noted for a channel that was not started: %+v", e.starts[noted:])
	}
}
