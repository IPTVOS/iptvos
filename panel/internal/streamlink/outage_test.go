package streamlink

import (
	"fmt"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestReportedOutage: what the health hears of a channel from the reports of
// the servers that run it: down only when it plays on none of them, also
// when the report that shows it has no new failure, and playing each time
// it starts to.
func TestReportedOutage(t *testing.T) {
	now := time.Now()
	e := &Engine{live: map[uint32]*lbLive{}, outcomes: map[trackKey]startEvent{}}
	for _, id := range []uint32{1, 2} {
		e.live[id] = &lbLive{connected: true}
	}
	report := func(id uint32, state, reason string, failures uint64) {
		l := e.live[id]
		rep := uplink.Report{LB: id, Protocol: uplink.ProtocolVersion}
		if state != "" {
			rep.ChannelStates = []uplink.ChannelState{{ID: "c7", State: state, Reason: reason, Failures: failures, UptimeSeconds: 60, Sources: 2}}
		}
		l.rep, l.repAt = rep, now
		e.trackReport(id, l, rep, now)
	}
	heard := func() (out []string) {
		for _, f := range e.fails {
			out = append(out, fmt.Sprintf("n%d plays:%v down:%v", f.n, f.plays, f.down))
		}
		e.fails = nil
		return out
	}
	expect := func(what string, want ...string) {
		t.Helper()
		if got := heard(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	const rest, failed = uplink.ReasonBreakerOpen, uplink.ReasonSourceFailed
	report(1, "", "", 0) // the first report of each server: nothing runs yet
	report(2, "", "", 0)
	report(1, uplink.ChannelRunning, "", 0)
	expect("a start", "n0 plays:true down:false")
	report(2, uplink.ChannelDown, rest, 3)
	expect("down on one server, playing on the other", "n3 plays:true down:false")
	report(1, uplink.ChannelDown, failed, 2)
	expect("one source failed, the next is tried", "n2 plays:false down:false")
	report(1, uplink.ChannelDown, rest, 2)
	expect("every source rests, counted before", "n0 plays:false down:true")
	report(1, uplink.ChannelDown, rest, 2)
	expect("nothing new")
	report(2, uplink.ChannelDown, rest, 4)
	expect("another try", "n1 plays:false down:true")
	report(1, uplink.ChannelRunning, "", 2)
	expect("it plays again", "n0 plays:true down:false")
}
