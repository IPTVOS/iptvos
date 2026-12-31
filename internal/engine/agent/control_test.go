package agent

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// demoView is the test channel in the agent's status.
func demoView(r *lbRig) (ChannelView, bool) {
	for _, c := range r.a.Status().Channels {
		if c.ID == "demo" {
			return c, true
		}
	}
	return ChannelView{}, false
}

// TestLBControlsAndSessionBytes (protocol 7, #82): the report carries what
// each session was sent and its user agent; Main's restart reads the source
// again while the viewer plays on, stop ends the channel and its viewer,
// start runs it with nobody watching.
func TestLBControlsAndSessionBytes(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 7, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	v := play(t, r.srv.URL+"/live/101.ts?t="+m.token(7, 5, testNum, "127.0.0.1"))
	waitUntil(t, "a report with the session's bytes", 5*time.Second, func() bool {
		rep, ok := m.lastReport(7)
		return ok && len(rep.Sessions) == 1 && rep.Sessions[0].Bytes > 0 && rep.Sessions[0].UserAgent == "Go-http-client/1.1" &&
			rep.Protocol == uplink.ProtocolVersion
	})

	// restart: a new source session joined to the output; no failure, the viewer stays
	before, _ := demoView(r)
	m.hub.Send(7, uplink.Message{Type: uplink.MsgControl, Controls: []uplink.ChannelControl{{Channel: "demo", Action: uplink.ControlRestart}}})
	waitUntil(t, "the restart joined", 5*time.Second, func() bool { c, _ := demoView(r); return c.Joints > before.Joints })
	v.stillPlaying(t)
	if c, _ := demoView(r); c.Failures != before.Failures || c.Starts != before.Starts {
		t.Fatalf("the restart counted as a failure or a start: %+v → %+v", before, c)
	}

	// yield: not while somebody watches
	m.hub.Send(7, uplink.Message{Type: uplink.MsgControl, Controls: []uplink.ChannelControl{{Channel: "demo", Action: uplink.ControlYield}}})
	v.stillPlaying(t)

	// stop: the channel ends and its viewer with it
	m.hub.Send(7, uplink.Message{Type: uplink.MsgControl, Controls: []uplink.ChannelControl{{Channel: "demo", Action: uplink.ControlStop}}})
	v.waitEnded(t, 3*time.Second)
	waitUntil(t, "stopped", 3*time.Second, func() bool { c, _ := demoView(r); return !c.Running })

	// start: it runs without a viewer; an unknown channel and action change nothing
	m.hub.Send(7, uplink.Message{Type: uplink.MsgControl, Controls: []uplink.ChannelControl{
		{Channel: "nosuch", Action: uplink.ControlStart}, {Channel: "demo", Action: "explode"}, {Channel: "demo", Action: uplink.ControlStart}}})
	waitUntil(t, "started for Main", 3*time.Second, func() bool { c, _ := demoView(r); return c.Running && c.Viewers == 0 })
	waitUntil(t, "the report's channel state", 5*time.Second, func() bool {
		rep, ok := m.lastReport(7)
		return ok && len(rep.ChannelStates) == 1 && rep.ChannelStates[0].State == uplink.ChannelRunning && rep.ChannelStates[0].Tracks != nil
	})

	// yield: nobody watches it
	m.hub.Send(7, uplink.Message{Type: uplink.MsgControl, Controls: []uplink.ChannelControl{{Channel: "demo", Action: uplink.ControlYield}}})
	waitUntil(t, "stopped for another channel", 3*time.Second, func() bool { c, _ := demoView(r); return !c.Running })
}
