package channel

import (
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Damaged input: what the readers find wrong with a source's MPEG-TS before
// it is passed on (source.Counters): packets dropped, the packet grid found
// again, gaps in the continuity counters, packets the source marked as broken.
// Every one of them is a piece the viewers did not get.
//
// The measure is the errored second: a second in which at least one packet
// was damaged or missing, counted over the last minute. A count of packets
// would not do: one hiccup of the source's own network loses a packet on each
// of its streams at once, and a source that sends damaged packets all the
// time may lose few each time.
//
//   - A healthy source has none, ever: the readers count nothing by guessing.
//   - InputMarked errored seconds in the minute: the input counts as damaged
//     and the channel says so. One hiccup is one errored second (two when it
//     falls on the turn of a second), so a single one never marks a channel.
//   - InputPoor errored seconds in the minute (one second in six), for
//     Timing.PoorFor: the source is poor like one with a frozen picture
//     (Config.LeavePoor, swap.go). Another source takes over only when it
//     has been read beside it for inputJudge seconds and had at most half the
//     errored seconds in that time; the source that was left is not tried
//     again for Timing.PoorAgain and, when it is the main source, comes back
//     only after a trial without damage.
const (
	InputWindow = 60 // seconds looked at
	InputMarked = 3  // errored seconds in them: damaged
	InputPoor   = 10 // errored seconds in them: poor

	inputJudge = 20 // seconds a source is read beside a damaged one before the two are compared
)

// Input is what was wrong with the playing source's packets in the last
// InputWindow seconds.
type Input struct {
	ts.Faults
	Seconds int // seconds of them in which a packet was damaged or missing
}

// Damaged: often enough to tell the operator.
func (in Input) Damaged() bool { return in.Seconds >= InputMarked }

// inputMeter follows one session's counters, a second at a time (run's
// goroutine).
type inputMeter struct {
	src  *source.Counters
	last ts.Faults
	ring [InputWindow]ts.Faults
	at   int
	n    int // seconds metered, at most InputWindow
	sum  Input
}

// follow starts again with the counters of a new session.
func (m *inputMeter) follow(c *source.Counters) { *m = inputMeter{src: c} }

// tick ends a second.
func (m *inputMeter) tick() Input {
	if m.src == nil {
		return Input{}
	}
	now := m.src.Load()
	d, old := now.Sub(m.last), m.ring[m.at]
	m.last, m.ring[m.at] = now, d
	m.at = (m.at + 1) % InputWindow
	m.n = min(m.n+1, InputWindow)
	m.sum.Faults = m.sum.Faults.Sub(old).Add(d)
	if old.Errors() > 0 {
		m.sum.Seconds--
	}
	if d.Errors() > 0 {
		m.sum.Seconds++
	}
	return m.sum
}

// seconds is how many of the last span seconds were errored.
func (m *inputMeter) seconds(span int) int {
	n := 0
	for i := 1; i <= min(span, m.n); i++ {
		if m.ring[(m.at-i+InputWindow)%InputWindow].Errors() > 0 {
			n++
		}
	}
	return n
}

// whyInput is why a source with damaged input is left.
const whyInput = "the input was damaged"

// cleaner is the verdict on the input of a source that is judged beside the
// playing one (its meter is cand); ok is false while it is open. Beside a
// source that is left for its damaged input it must have had at most half
// the errored seconds over the same time; any other judged source (one
// beside a frozen picture, a main source that comes back) must not be poor
// by its input itself, and a main source that was left for it is watched as
// long.
func (c *Channel) cleaner(cand *inputMeter, damaged, wasDamaged bool) (good, ok bool) {
	if (damaged || wasDamaged) && cand.n < inputJudge {
		return false, false
	}
	if damaged {
		return 2*cand.sum.Seconds <= c.in.seconds(cand.n), true
	}
	return cand.sum.Seconds < InputMarked || cand.sum.Seconds*InputWindow < InputPoor*cand.n, true
}

// inputSecond is how long the meters' second lasts (tests shorten it).
func (t Timing) inputSecond() time.Duration {
	if t.inputTick > 0 {
		return t.inputTick
	}
	return time.Second
}
