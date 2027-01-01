package streamlink

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// A channel is out when its sources have failed for a while wherever it was
// started, and no server still plays or starts it.
func TestChannelOut(t *testing.T) {
	now := time.Now()
	e := &Engine{live: map[uint32]*lbLive{}, outcomes: map[trackKey]startEvent{}}
	report := func(lb uint32, at time.Time, states ...uplink.ChannelState) {
		l := e.live[lb]
		if l == nil {
			l = &lbLive{connected: true}
			e.live[lb] = l
		}
		l.repAt = now
		e.trackReport(lb, l, uplink.Report{Protocol: adminProtocol, ChannelStates: states}, at)
	}
	st := func(state string, up int64) uplink.ChannelState {
		return uplink.ChannelState{ID: "c7", State: state, UptimeSeconds: up}
	}
	want := func(name string, out bool) {
		t.Helper()
		if got := e.ChannelOut(7); got != out {
			t.Errorf("%s: %v", name, got)
		}
	}
	want("not started", false)
	report(1, now.Add(-time.Second), st(uplink.ChannelDown, 30))
	want("failed a moment ago", false)
	report(1, now.Add(-2*time.Minute), st(uplink.ChannelRunning, 40))
	report(1, now.Add(-time.Minute), st(uplink.ChannelDown, 100))
	report(1, now, st(uplink.ChannelDown, 160))
	want("failing for a minute", true)
	report(2, now, st(uplink.ChannelStarting, 2))
	want("starts on another server", false)
	report(2, now)
	want("only the failing one again", true)
	e.live[1].connected = false
	want("its server is away", false)
	e.live[1].connected = true
	report(1, now, st(uplink.ChannelRunning, 170))
	want("plays again", false)
	report(1, now.Add(-time.Minute), st(uplink.ChannelDown, 180))
	report(1, now) // stopped, nobody waits
	want("stopped", false)
}
