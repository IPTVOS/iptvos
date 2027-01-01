package agent

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestLBKeepRunning: a channel Main wants kept running starts without a
// viewer and stays; Main's yield takes it for another channel, and it comes
// back after its pause; without the flag it is let go (a yield stops it).
func TestLBKeepRunning(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 9, uplink.Policy{}, func(a *Agent) { a.keep.retry, a.keep.yield = 50*time.Millisecond, 700*time.Millisecond })
	waitUntil(t, "connected", 5*time.Second, connected(r))
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	send := func(m9 uplink.Message) {
		t.Helper()
		if !m.hub.Send(9, m9) {
			t.Fatal("not sent")
		}
	}
	list := func(keep bool) uplink.Message {
		return uplink.Message{Type: uplink.MsgChannels, Channels: []uplink.Channel{{ID: "c202", Num: 202, KeepRunning: keep, Sources: []uplink.Source{{URL: src.URL}}}}}
	}
	yield := uplink.Message{Type: uplink.MsgControl, Controls: []uplink.ChannelControl{{Channel: "c202", Action: uplink.ControlYield}}}
	running := func() bool {
		for _, c := range r.a.Status().Channels {
			if c.ID == "c202" {
				return c.Running
			}
		}
		return false
	}
	send(list(true))
	waitUntil(t, "kept running without a viewer", 5*time.Second, running)
	c := r.a.runningChannel("c202")
	if c == nil || c.Unwatched() {
		t.Fatal("the kept channel is not held: it would stop when idle")
	}

	// a viewer's channel needs its connection: it stops at once, and is started again later
	send(yield)
	waitUntil(t, "stopped for another channel", 3*time.Second, func() bool { return !running() })
	time.Sleep(300 * time.Millisecond)
	if running() {
		t.Fatal("started again at once: the other channel would not get the connection")
	}
	waitUntil(t, "kept running again after its pause", 5*time.Second, running)

	// a stop of Main's does not end the keeping: it comes back (as a recorded channel does)
	send(uplink.Message{Type: uplink.MsgControl, Controls: []uplink.ChannelControl{{Channel: "c202", Action: uplink.ControlStop}}})
	waitUntil(t, "running again after a stop", 5*time.Second, func() bool { c2 := r.a.runningChannel("c202"); return c2 != nil && c2 != c && !c2.Unwatched() })

	// no longer kept: nothing holds it, so it stops when idle or asked for
	send(list(false))
	waitUntil(t, "let go", 3*time.Second, func() bool { c := r.a.runningChannel("c202"); return c == nil || c.Unwatched() })
	send(yield)
	waitUntil(t, "stopped", 3*time.Second, func() bool { return !running() })
	time.Sleep(200 * time.Millisecond)
	if running() {
		t.Fatal("a channel that is not kept was started again")
	}
}
