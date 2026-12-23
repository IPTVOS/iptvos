package streamlink

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestTrackReport: the start history and the health's failures from the
// channel states: nothing for what already ran when the panel first sees a
// server (a panel restart), a start that played, a new start when the
// uptime goes back, failures with "down" only when every source failed.
func TestTrackReport(t *testing.T) {
	e := &Engine{outcomes: map[trackKey]startEvent{}}
	l := &lbLive{}
	rep := func(states ...uplink.ChannelState) uplink.Report {
		return uplink.Report{Protocol: adminProtocol, ChannelStates: states}
	}
	now := time.Now()
	// first report: a channel up for an hour with 5 failures behind it
	e.trackReport(3, l, rep(uplink.ChannelState{ID: "c7", State: uplink.ChannelRunning, UptimeSeconds: 3600, Failures: 5}), now)
	if len(e.starts) != 0 || len(e.fails) != 0 {
		t.Fatalf("a panel restart noted %+v %+v", e.starts, e.fails)
	}
	// a failure of the primary while a backup is tried: not down
	e.trackReport(3, l, rep(uplink.ChannelState{ID: "c7", State: uplink.ChannelDown, Reason: uplink.ReasonSourceFailed, Sources: 2,
		UptimeSeconds: 3605, Failures: 6, FailedSource: 0, LastFailure: "dead: status 404"}), now)
	if len(e.fails) != 1 || e.fails[0] != (failEvent{stream: 7, source: 0, n: 1, down: false}) {
		t.Fatalf("fails %+v", e.fails)
	}
	if len(e.starts) != 1 || e.starts[0].ok || e.starts[0].reason != "source_gone" {
		t.Fatalf("starts %+v", e.starts)
	}
	// every breaker open: down
	e.trackReport(3, l, rep(uplink.ChannelState{ID: "c7", State: uplink.ChannelDown, Reason: uplink.ReasonBreakerOpen, Sources: 2,
		UptimeSeconds: 3610, Failures: 8}), now)
	if len(e.fails) != 2 || e.fails[1] != (failEvent{stream: 7, n: 2, down: true}) {
		t.Fatalf("fails %+v", e.fails)
	}
	// it stopped, then started again (uptime back): a new start that plays
	e.trackReport(3, l, rep(), now)
	e.trackReport(3, l, rep(uplink.ChannelState{ID: "c7", State: uplink.ChannelRunning, UptimeSeconds: 2}), now)
	if len(e.starts) != 2 || !e.starts[1].ok || e.outcomes[trackKey{3, "c7"}] != e.starts[1] {
		t.Fatalf("starts %+v", e.starts)
	}
	// an older agent: nothing
	e.trackReport(4, &lbLive{}, uplink.Report{Protocol: 6, ChannelStates: []uplink.ChannelState{{ID: "c1", State: uplink.ChannelRunning}}}, now)
	if len(e.starts) != 2 {
		t.Fatalf("protocol 6 noted %+v", e.starts)
	}
}
